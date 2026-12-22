package cully

// MCP Apps, phase 1 (see docs/superpowers/specs/2026-11-27-mcp-apps-design.md): a read-only viewer.
// When a task calls an MCP tool that declares a ui:// resource, Cully connects to that server itself
// (stdio or plain HTTP), reads the resource, and serves it to the page in a sandboxed frame under a
// per-app Content-Security-Policy. The page never receives server credentials, and the app cannot
// call tools in this phase. Off unless CULLY_MCP_APPS=1.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	uiAppMaxHTML = 1 << 20
	uiAppTTL     = 2 * time.Hour
	uiAppMaxKeep = 40
	uiAppMime    = "text/html;profile=mcp-app"
)

func uiMCPAppsOn() bool { return os.Getenv("CULLY_MCP_APPS") == "1" }

// uiAppDomain admits an https host with at least two labels, optionally with one leading "*." wildcard
// that must itself sit above a registrable name (so "https://*", "https://*.com" and "https://a*b.com"
// are refused: a bare wildcard would let the app load, and so leak data to, any site).
var uiAppDomain = regexp.MustCompile(`^https://(\*\.)?[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+(:\d{1,5})?$`)

// ---- a minimal MCP client ----

type uiMCPConn interface {
	call(ctx context.Context, method string, params any) (json.RawMessage, error)
	notify(ctx context.Context, method string) error
	close()
}

type uiRPCErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type uiRPCMsg struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *uiRPCErr       `json:"error,omitempty"`
}

type uiStdioConn struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	n   int
}

func uiDialStdio(ctx context.Context, def map[string]any) (*uiStdioConn, error) {
	command, _ := def["command"].(string)
	if command == "" {
		return nil, errors.New("the server has no command")
	}
	var args []string
	if a, ok := def["args"].([]any); ok {
		for _, x := range a {
			if s, ok := x.(string); ok {
				args = append(args, s)
			}
		}
	}
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Env = os.Environ()
	if e, ok := def["env"].(map[string]any); ok {
		for k, v := range e {
			if s, ok := v.(string); ok {
				cmd.Env = append(cmd.Env, k+"="+s)
			}
		}
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, errors.New("could not start the server")
	}
	return &uiStdioConn{cmd: cmd, in: in, out: bufio.NewReaderSize(out, 1<<16)}, nil
}

func (c *uiStdioConn) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = c.in.Write(append(b, '\n'))
	return err
}

func (c *uiStdioConn) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.n++
	id := c.n
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	type res struct {
		raw json.RawMessage
		err error
	}
	done := make(chan res, 1)
	go func() {
		for {
			line, err := c.out.ReadBytes('\n')
			if err != nil {
				done <- res{nil, errors.New("the server closed the connection")}
				return
			}
			var m uiRPCMsg
			if json.Unmarshal(bytes.TrimSpace(line), &m) != nil || len(m.ID) == 0 || string(m.ID) != fmt.Sprint(id) {
				continue // a log line, a notification, or a request from the server
			}
			if m.Error != nil {
				done <- res{nil, errors.New(m.Error.Message)}
				return
			}
			done <- res{m.Result, nil}
			return
		}
	}()
	select {
	case r := <-done:
		return r.raw, r.err
	case <-ctx.Done():
		return nil, errors.New("the server did not answer in time")
	}
}

func (c *uiStdioConn) notify(_ context.Context, method string) error {
	return c.send(map[string]any{"jsonrpc": "2.0", "method": method})
}

func (c *uiStdioConn) close() {
	_ = c.in.Close()
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	_ = c.cmd.Wait()
}

type uiHTTPConn struct {
	url     string
	session string
	n       int
	client  *http.Client
}

func uiDialHTTP(def map[string]any) (*uiHTTPConn, error) {
	raw, _ := def["url"].(string)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, errors.New("the server has no usable address")
	}
	if u.Scheme == "http" && !uiLoopbackHost(u.Hostname()) {
		return nil, errors.New("plain http is only allowed for a local server")
	}
	client := &http.Client{
		Timeout: 30 * time.Second,
		// A redirect could carry the request, and any session header, to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &uiHTTPConn{url: raw, client: client}, nil
}

func (c *uiHTTPConn) post(ctx context.Context, body map[string]any) (*http.Response, error) {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, errors.New("could not reach the server")
	}
	if s := resp.Header.Get("Mcp-Session-Id"); s != "" {
		c.session = s
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		resp.Body.Close()
		return nil, errors.New("the server needs you to sign in, which Cully does not do for apps")
	}
	return resp, nil
}

func (c *uiHTTPConn) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.n++
	resp, err := c.post(ctx, map[string]any{"jsonrpc": "2.0", "id": c.n, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*uiAppMaxHTML))
	if err != nil {
		return nil, errors.New("the server's answer was cut off")
	}
	var payloads [][]byte
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		for _, line := range bytes.Split(body, []byte("\n")) {
			if d, ok := bytes.CutPrefix(line, []byte("data:")); ok {
				payloads = append(payloads, bytes.TrimSpace(d))
			}
		}
	} else {
		payloads = [][]byte{body}
	}
	for _, p := range payloads {
		var m uiRPCMsg
		if json.Unmarshal(p, &m) != nil || string(m.ID) != fmt.Sprint(c.n) {
			continue
		}
		if m.Error != nil {
			return nil, errors.New(m.Error.Message)
		}
		return m.Result, nil
	}
	return nil, fmt.Errorf("the server answered %d with nothing usable", resp.StatusCode)
}

func (c *uiHTTPConn) notify(ctx context.Context, method string) error {
	resp, err := c.post(ctx, map[string]any{"jsonrpc": "2.0", "method": method})
	if err == nil {
		resp.Body.Close()
	}
	return err
}

func (c *uiHTTPConn) close() {}

func uiDialMCP(ctx context.Context, def map[string]any) (uiMCPConn, error) {
	if _, ok := def["url"].(string); ok {
		return uiDialHTTP(def)
	}
	return uiDialStdio(ctx, def)
}

func uiMCPInit(ctx context.Context, c uiMCPConn) error {
	_, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{"extensions": map[string]any{"io.modelcontextprotocol/ui": map[string]any{"mimeTypes": []string{uiAppMime}}}},
		"clientInfo":      map[string]any{"name": "cully", "version": "1"},
	})
	if err != nil {
		return err
	}
	return c.notify(ctx, "notifications/initialized")
}

// ---- finding and reading an app ----

type uiAppMeta struct {
	Server, Tool, URI string
}

// uiParseToolName splits mcp__server__tool; the server name may hold single underscores.
func uiParseToolName(name string) (server, tool string, ok bool) {
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return "", "", false
	}
	server, tool, ok = strings.Cut(rest, "__")
	if !ok || !uiMCPName.MatchString(server) || tool == "" {
		return "", "", false
	}
	return server, tool, true
}

// uiToolAppURI returns the ui:// resource a tool declares, from the current or the deprecated key.
func uiToolAppURI(meta map[string]any) string {
	if ui, ok := meta["ui"].(map[string]any); ok {
		if u, _ := ui["resourceUri"].(string); u != "" {
			return u
		}
	}
	u, _ := meta["ui/resourceUri"].(string)
	return u
}

type uiApp struct {
	ID, Server, Tool, URI, Hash string
	HTML                        string
	Border                      bool
	Resource                    []string // resourceDomains, https only
	Connect                     []string // declared, not granted in phase 1
	Created                     time.Time
}

type uiAppStore struct {
	mu   sync.Mutex
	apps map[string]*uiApp
	// hashes pinned on first view: a changed resource is reported
	pins map[string]string
}

func newUIAppStore() *uiAppStore {
	return &uiAppStore{apps: map[string]*uiApp{}, pins: map[string]string{}}
}

func (s *uiAppStore) add(a *uiApp) (changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, o := range s.apps {
		if time.Since(o.Created) > uiAppTTL {
			delete(s.apps, id)
		}
	}
	for len(s.apps) >= uiAppMaxKeep {
		oldest := ""
		for id, o := range s.apps {
			if oldest == "" || o.Created.Before(s.apps[oldest].Created) {
				oldest = id
			}
		}
		delete(s.apps, oldest)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	a.ID = hex.EncodeToString(b)
	a.Created = time.Now()
	key := a.Server + "|" + a.URI
	if p, ok := s.pins[key]; ok && p != a.Hash {
		changed = true
	}
	s.pins[key] = a.Hash
	s.apps[a.ID] = a
	return changed
}

func (s *uiAppStore) get(id string) *uiApp {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.apps[id]
	if a != nil && time.Since(a.Created) > uiAppTTL {
		delete(s.apps, id)
		return nil
	}
	return a
}

func uiDomains(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			if s, ok := x.(string); ok && uiAppDomain.MatchString(s) && len(out) < 8 {
				out = append(out, s)
			}
		}
	}
	return out
}

// uiFetchApp connects to the named server, finds the tool's app resource and reads it.
func uiFetchApp(ctx context.Context, def map[string]any, server, tool string) (*uiApp, error) {
	conn, err := uiDialMCP(ctx, def)
	if err != nil {
		return nil, err
	}
	defer conn.close()
	if err := uiMCPInit(ctx, conn); err != nil {
		return nil, err
	}
	uri := ""
	cursor := ""
	for page := 0; page < 10 && uri == ""; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := conn.call(ctx, "tools/list", params)
		if err != nil {
			return nil, err
		}
		var l struct {
			Tools []struct {
				Name string         `json:"name"`
				Meta map[string]any `json:"_meta"`
			} `json:"tools"`
			Next string `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &l) != nil {
			return nil, errors.New("the server's tool list was not understood")
		}
		for _, t := range l.Tools {
			if t.Name == tool {
				uri = uiToolAppURI(t.Meta)
				if uri == "" {
					return nil, errors.New("this tool has no app")
				}
			}
		}
		if cursor = l.Next; cursor == "" {
			break
		}
	}
	if uri == "" {
		return nil, errors.New("the server does not list this tool")
	}
	if !strings.HasPrefix(uri, "ui://") {
		return nil, errors.New("the app is not a ui:// resource")
	}
	raw, err := conn.call(ctx, "resources/read", map[string]any{"uri": uri})
	if err != nil {
		return nil, err
	}
	var rr struct {
		Contents []struct {
			URI  string         `json:"uri"`
			Mime string         `json:"mimeType"`
			Text string         `json:"text"`
			Blob string         `json:"blob"`
			Meta map[string]any `json:"_meta"`
		} `json:"contents"`
	}
	if json.Unmarshal(raw, &rr) != nil || len(rr.Contents) == 0 {
		return nil, errors.New("the app resource was empty")
	}
	c := rr.Contents[0]
	if !strings.HasPrefix(c.Mime, "text/html") || c.Text == "" {
		return nil, errors.New("the app is not HTML text")
	}
	if len(c.Text) > uiAppMaxHTML {
		return nil, errors.New("the app is too large to show")
	}
	a := &uiApp{Server: server, Tool: tool, URI: uri, HTML: c.Text}
	sum := sha256.Sum256([]byte(c.Text))
	a.Hash = hex.EncodeToString(sum[:8])
	if ui, ok := c.Meta["ui"].(map[string]any); ok {
		if csp, ok := ui["csp"].(map[string]any); ok {
			a.Resource = uiDomains(csp["resourceDomains"])
			a.Connect = uiDomains(csp["connectDomains"])
		}
		a.Border, _ = ui["prefersBorder"].(bool)
	}
	return a, nil
}

// uiAppCSP lets an app run its own inline script and style and load only the resource domains it
// declared. There is no connect-src, no nested frame and no form: phase 1 grants the app no network.
func uiAppCSP(a *uiApp) string {
	src := strings.Join(a.Resource, " ")
	return "default-src 'none'; script-src 'unsafe-inline' " + src + "; style-src 'unsafe-inline' " + src +
		"; img-src data: " + src + "; font-src data: " + src + "; media-src data: " + src +
		"; connect-src 'none'; frame-src 'none'; frame-ancestors 'self'; base-uri 'none'; form-action 'none'; sandbox allow-scripts"
}

// ---- routes ----

func (s *uiServer) mcpAppOpen(w http.ResponseWriter, r *http.Request) {
	if !uiMCPAppsOn() {
		uiError(w, http.StatusNotFound, "MCP Apps are off. Start Cully with CULLY_MCP_APPS=1 to turn them on.")
		return
	}
	var in struct {
		Tool string `json:"tool"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		uiError(w, http.StatusBadRequest, "bad request")
		return
	}
	server, tool, ok := uiParseToolName(in.Tool)
	if !ok {
		uiError(w, http.StatusBadRequest, "not an MCP tool")
		return
	}
	var def map[string]any
	if raw, ok := uiMCPDefs()[server]; ok {
		_ = json.Unmarshal(raw, &def)
	}
	if def == nil {
		uiError(w, http.StatusNotFound, "Cully cannot find the definition of "+server)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	a, err := uiFetchApp(ctx, def, server, tool)
	if err != nil {
		uiError(w, http.StatusBadGateway, err.Error())
		return
	}
	changed := s.apps.add(a)
	uiJSON(w, http.StatusOK, map[string]any{
		"id": a.ID, "server": a.Server, "tool": a.Tool, "hash": a.Hash, "border": a.Border,
		"changed": changed, "wantsNetwork": a.Connect, "domains": a.Resource,
	})
}

// mcpAppFrame serves the app's HTML. The address holds a 128-bit random id, so the page can hand it
// to a frame that has no cookies; the app's own policy is set here and replaces the page's.
func (s *uiServer) mcpAppFrame(w http.ResponseWriter, r *http.Request) {
	a := s.apps.get(r.PathValue("id"))
	if a == nil || !uiMCPAppsOn() {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", uiAppCSP(a))
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	_, _ = io.WriteString(w, a.HTML)
}
