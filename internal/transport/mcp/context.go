package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

// ContextInput requests a small, task-oriented preview of owned records. The
// underlying search/recent request still passes through memory.Service so its
// validation and owner scoping are identical to the full MCP tools.
type ContextInput struct {
	Query      string  `json:"query,omitempty"`
	SessionRef *string `json:"session_ref,omitempty"`
	Mode       string  `json:"mode,omitempty"`  // text, semantic, or recent
	Since      string  `json:"since,omitempty"` // recent mode only; inclusive RFC3339
	Until      string  `json:"until,omitempty"` // recent mode only; exclusive RFC3339
	Limit      int     `json:"limit,omitempty"`
	Kind       string  `json:"kind,omitempty"`
	Area       string  `json:"area,omitempty"`
	Project    string  `json:"project,omitempty"`
	Status     string  `json:"status,omitempty"`
	MaxTokens  int     `json:"max_tokens,omitempty"` // caps the text of the returned notes, about four characters per token
}

type ContextNote struct {
	ID             string   `json:"id"`
	OccurredAt     string   `json:"occurred_at"`
	Date           string   `json:"date"`
	EntryType      string   `json:"entry_type"`
	Assistant      string   `json:"assistant"`
	SessionRef     *string  `json:"session_ref,omitempty"`
	AgentSessionID *string  `json:"agent_session_id,omitempty"`
	Summary        string   `json:"summary"`
	Approach       string   `json:"approach,omitempty"`
	Outcome        string   `json:"outcome,omitempty"`
	Issue          string   `json:"issue,omitempty"`
	Learning       string   `json:"learning,omitempty"`
	NextSteps      string   `json:"next_steps,omitempty"`
	Kind           string   `json:"kind,omitempty"`
	Key            string   `json:"key,omitempty"`
	Status         string   `json:"status,omitempty"`
	Rev            int      `json:"rev,omitempty"`
	Updated        string   `json:"updated,omitempty"`
	Confidence     *float64 `json:"confidence,omitempty"`
}

type ContextResult struct {
	Since   string        `json:"since,omitempty"`
	Until   string        `json:"until,omitempty"`
	Source  string        `json:"source"`
	Notes   []ContextNote `json:"notes"`
	HasMore bool          `json:"has_more"`
	// Truncated reports that max_tokens dropped or shortened notes.
	Truncated bool `json:"truncated,omitempty"`
}

func compactContext(ctx context.Context, service memory.Service, owner string, in ContextInput) (ContextResult, error) {
	if in.MaxTokens < 0 || in.MaxTokens > memory.MaxTokensLimit {
		return ContextResult{}, fmt.Errorf("%w: max_tokens must be between 0 and %d", memory.ErrInvalid, memory.MaxTokensLimit)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 3
	}
	if limit > 5 {
		limit = 5
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		if strings.TrimSpace(in.Query) != "" {
			mode = "text"
		} else {
			mode = "recent"
		}
	}
	var request memory.Request
	switch mode {
	case "recent":
		if strings.TrimSpace(in.Query) != "" {
			return ContextResult{}, fmt.Errorf("%w: recent mode does not use query", memory.ErrInvalid)
		}
		request = memory.Request{Operation: "recent", Recent: &memory.RecentInput{SessionRef: in.SessionRef, Since: in.Since, Until: in.Until, Limit: limit + 1, Kind: in.Kind, Area: in.Area, Project: in.Project, Status: in.Status}}
	case "text", "semantic":
		if in.Since != "" || in.Until != "" {
			return ContextResult{}, fmt.Errorf("%w: time windows require recent mode", memory.ErrInvalid)
		}
		operation := "search"
		if mode == "semantic" {
			operation = "recall"
		}
		request = memory.Request{Operation: operation, Search: &memory.SearchInput{Query: in.Query, SessionRef: in.SessionRef, Limit: limit + 1, Kind: in.Kind, Area: in.Area, Project: in.Project, Status: in.Status}}
	default:
		return ContextResult{}, fmt.Errorf("%w: mode must be text, semantic, or recent", memory.ErrInvalid)
	}
	result, err := service.Execute(ctx, owner, request)
	if err != nil {
		return ContextResult{}, err
	}
	// Refuse mixed-version deployments whose private data API ignores window fields.
	if (in.Since != "" && result.Since != in.Since) || (in.Until != "" && result.Until != in.Until) {
		return ContextResult{}, fmt.Errorf("%w: recent store does not support the requested time window", memory.ErrUnavailable)
	}
	out := ContextResult{Since: result.Since, Until: result.Until, Source: mode, Notes: make([]ContextNote, 0, limit), HasMore: len(result.Entries) > limit}
	for i, entry := range result.Entries {
		if i >= limit {
			break
		}
		out.Notes = append(out.Notes, ContextNote{
			ID: entry.ID, OccurredAt: entry.OccurredAt.Format(time.RFC3339), Date: entry.OccurredAt.Format(time.DateOnly), EntryType: entry.EntryType,
			Assistant: entry.Assistant, SessionRef: entry.SessionRef, AgentSessionID: entry.AgentSessionID, Summary: preview(entry.Summary, 180),
			Approach: previewPtr(entry.Approach, 120), Outcome: previewPtr(entry.Outcome, 120),
			Issue: previewPtr(entry.Issue, 120), Learning: previewPtr(entry.Learning, 120),
			NextSteps: previewPtr(entry.NextSteps, 120),
			Kind:      entry.Kind, Key: entry.Key, Status: entry.Status, Rev: entry.Rev, Confidence: entry.Confidence,
		})
		if !entry.UpdatedAt.IsZero() {
			out.Notes[len(out.Notes)-1].Updated = entry.UpdatedAt.Format(time.RFC3339)
		}
	}
	if in.MaxTokens > 0 {
		out.limitTokens(in.MaxTokens)
	}
	return out, nil
}

func previewPtr(s *string, max int) string {
	if s == nil {
		return ""
	}
	return preview(*s, max)
}

func preview(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return strings.TrimSpace(string(r[:max-1])) + "…"
}

func (n ContextNote) tokens() int {
	t := 0
	for _, s := range []string{n.Summary, n.Approach, n.Outcome, n.Issue, n.Learning, n.NextSteps} {
		t += memory.EstimateTokens(s)
	}
	return t
}

// limitTokens keeps whole notes while their text fits; the first note is kept and shortened if it alone is too long.
func (r *ContextResult) limitTokens(max int) {
	used := 0
	for i := range r.Notes {
		n := r.Notes[i].tokens()
		if used+n <= max {
			used += n
			continue
		}
		if i == 0 {
			chars := max * 4
			r.Notes[0].Summary = preview(r.Notes[0].Summary, chars)
			left := max - memory.EstimateTokens(r.Notes[0].Summary)
			for _, f := range []*string{&r.Notes[0].Approach, &r.Notes[0].Outcome, &r.Notes[0].Issue, &r.Notes[0].Learning, &r.Notes[0].NextSteps} {
				if left <= 0 {
					*f = ""
					continue
				}
				*f = preview(*f, left*4)
				left -= memory.EstimateTokens(*f)
			}
			r.Notes = r.Notes[:1]
		} else {
			r.Notes = r.Notes[:i]
		}
		r.Truncated, r.HasMore = true, true
		return
	}
}
