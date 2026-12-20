// Package mem0 talks to a separately deployed, self-hosted Mem0 REST server.
package mem0

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

type Client struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}
type Hit struct {
	ID       string         `json:"id"`
	RunID    string         `json:"run_id"`
	UserID   string         `json:"user_id"`
	Metadata map[string]any `json:"metadata"`
}
type hits struct {
	Results []Hit `json:"results"`
}

func New(base, key string) (*Client, error) {
	u, e := url.Parse(base)
	if e == nil && u.Host != "" && memory.RequireSecureURL(u) != nil {
		return nil, memory.RequireSecureURL(u)
	}
	if e != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || key == "" {
		return nil, fmt.Errorf("Mem0 requires a valid server URL and API key")
	}
	return &Client{BaseURL: strings.TrimRight(base, "/"), APIKey: key, HTTP: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func UserID(owner string) string {
	h := sha256.Sum256([]byte(owner))
	return "cully-" + hex.EncodeToString(h[:])
}
func (c *Client) request(ctx context.Context, method, path string, body any, out any) error {
	var data []byte
	var err error
	if body != nil {
		data, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", c.APIKey)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ce := ctx.Err(); ce != nil {
			return ce
		}
		return fmt.Errorf("%w: %w", memory.ErrUnavailable, memory.SanitizeTransportError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("%w: %w: Mem0 returned 401", memory.ErrCredentialsRejected, memory.ErrUnavailable)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: Mem0 returned status %d", memory.ErrUnavailable, resp.StatusCode)
	}
	if out == nil {
		_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return err
	}
	const limit = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fmt.Errorf("%w: read response: %w", memory.ErrUnavailable, memory.SanitizeTransportError(err))
	}
	if len(raw) > limit {
		return memory.ErrPayloadTooLarge
	}
	return json.Unmarshal(raw, out)
}

// projectionPage is the page size requested when listing a source's projections.
const projectionPage = 1000

func (c *Client) projections(ctx context.Context, uid, id string) ([]Hit, error) {
	params := url.Values{"user_id": {uid}, "run_id": {id}, "top_k": {fmt.Sprint(projectionPage)}}
	var out hits
	if err := c.request(ctx, "GET", "/memories?"+params.Encode(), nil, &out); err != nil {
		return nil, err
	}
	for _, h := range out.Results {
		if h.UserID != uid || h.RunID != id {
			return nil, memory.ErrUnavailable
		}
	}
	return out.Results, nil
}

// Reconcile replaces one source projection. The new projection is written
// before the old one is removed so a failed write never leaves the source
// unindexed. infer=false avoids a model call and preserves exact attribution;
// Mem0 still embeds for semantic recall.
func (c *Client) Reconcile(ctx context.Context, owner, id string, e *memory.Entry) error {
	uid := UserID(owner)
	old, err := c.projections(ctx, uid, id)
	if err != nil {
		return err
	}
	stamp := ""
	if e != nil {
		stamp = e.UpdatedAt.Format(time.RFC3339Nano)
		parts := []string{e.Summary}
		for _, v := range []*string{e.Approach, e.Outcome, e.Issue, e.Learning, e.NextSteps} {
			if v != nil && *v != "" {
				parts = append(parts, *v)
			}
		}
		meta := map[string]any{"cully_entry_id": id, "cully_updated_at": stamp, "assistant": e.Assistant, "entry_type": e.EntryType}
		if e.SessionRef != nil {
			meta["session_ref"] = *e.SessionRef
		}
		if e.AgentSessionID != nil {
			meta["agent_session_id"] = *e.AgentSessionID
		}
		body := map[string]any{"messages": []map[string]string{{"role": "user", "content": strings.Join(parts, "\n")}}, "user_id": uid, "run_id": id, "infer": false, "metadata": meta}
		if err := c.request(ctx, "POST", "/memories", body, nil); err != nil {
			return err
		}
	}
	truncated := len(old) >= projectionPage
	for _, h := range old {
		if err := c.request(ctx, "DELETE", "/memories/"+url.PathEscape(h.ID), nil, nil); err != nil {
			return err
		}
	}
	// A full page may hide more projections. Keep removing stale ones, never
	// the just-written projection, until a page is no longer full.
	for rounds := 0; truncated && rounds < 100; rounds++ {
		page, err := c.projections(ctx, uid, id)
		if err != nil {
			return err
		}
		truncated = len(page) >= projectionPage
		deleted := 0
		for _, h := range page {
			if got, _ := h.Metadata["cully_updated_at"].(string); e != nil && got == stamp {
				continue
			}
			if err := c.request(ctx, "DELETE", "/memories/"+url.PathEscape(h.ID), nil, nil); err != nil {
				return err
			}
			deleted++
		}
		if deleted == 0 {
			break
		}
	}
	return nil
}
func (c *Client) Search(ctx context.Context, owner string, input memory.SearchInput) ([]Hit, error) {
	filters := map[string]any{"user_id": UserID(owner)}
	if input.SessionRef != nil {
		filters["session_ref"] = *input.SessionRef
	}
	if input.EntryType != nil {
		filters["entry_type"] = *input.EntryType
	}
	var out hits
	err := c.request(ctx, "POST", "/search", map[string]any{"query": input.Query, "filters": filters, "top_k": input.Limit}, &out)
	return out.Results, err
}
