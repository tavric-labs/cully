package cully

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func fakeAppServer(t *testing.T, html string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     *int   `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var res any
		switch req.Method {
		case "initialize":
			res = map[string]any{"protocolVersion": "2025-06-18"}
		case "tools/list":
			res = map[string]any{"tools": []any{
				map[string]any{"name": "plain"},
				map[string]any{"name": "chart", "_meta": map[string]any{"ui": map[string]any{"resourceUri": "ui://x/chart"}}},
				map[string]any{"name": "old", "_meta": map[string]any{"ui/resourceUri": "ui://x/old"}},
			}}
		case "resources/read":
			res = map[string]any{"contents": []any{map[string]any{
				"uri": "ui://x/chart", "mimeType": uiAppMime, "text": html,
				"_meta": map[string]any{"ui": map[string]any{"prefersBorder": true, "csp": map[string]any{
					"resourceDomains": []any{"https://cdn.example.com", "http://evil.test", "https://a b"},
					"connectDomains":  []any{"https://api.example.com"}}}},
			}}}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": *req.ID, "result": res})
		_, _ = w.Write([]byte("event: message\ndata: " + string(b) + "\n\n"))
	}))
}

func TestUIFetchAppReadsDeclaredApp(t *testing.T) {
	srv := fakeAppServer(t, "<html>hi</html>")
	defer srv.Close()
	a, err := uiFetchApp(context.Background(), map[string]any{"url": srv.URL}, "demo", "chart")
	if err != nil {
		t.Fatal(err)
	}
	if a.HTML != "<html>hi</html>" || !a.Border || a.Hash == "" {
		t.Fatalf("unexpected app %+v", a)
	}
	if len(a.Resource) != 1 || a.Resource[0] != "https://cdn.example.com" {
		t.Fatalf("only https domains without spaces are kept: %v", a.Resource)
	}
	csp := uiAppCSP(a)
	for _, want := range []string{"connect-src 'none'", "frame-src 'none'", "https://cdn.example.com", "form-action 'none'"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("csp missing %q: %s", want, csp)
		}
	}
	if strings.Contains(csp, "api.example.com") || strings.Contains(csp, "evil.test") {
		t.Fatalf("csp grants a domain it should not: %s", csp)
	}
	if _, err := uiFetchApp(context.Background(), map[string]any{"url": srv.URL}, "demo", "old"); err != nil {
		t.Fatalf("the deprecated flat key is read: %v", err)
	}
}

func TestUIFetchAppRefusals(t *testing.T) {
	srv := fakeAppServer(t, "x")
	defer srv.Close()
	def := map[string]any{"url": srv.URL}
	if _, err := uiFetchApp(context.Background(), def, "demo", "plain"); err == nil || !strings.Contains(err.Error(), "no app") {
		t.Fatalf("a tool without an app: %v", err)
	}
	if _, err := uiFetchApp(context.Background(), def, "demo", "missing"); err == nil {
		t.Fatal("an unknown tool must fail")
	}
	big := fakeAppServer(t, strings.Repeat("a", uiAppMaxHTML+1))
	defer big.Close()
	if _, err := uiFetchApp(context.Background(), map[string]any{"url": big.URL}, "demo", "chart"); err == nil {
		t.Fatal("an oversized app must be refused")
	}
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer auth.Close()
	if _, err := uiFetchApp(context.Background(), map[string]any{"url": auth.URL}, "demo", "chart"); err == nil || !strings.Contains(err.Error(), "sign in") {
		t.Fatalf("a server that needs sign-in: %v", err)
	}
}

func TestUIParseToolName(t *testing.T) {
	if s, tl, ok := uiParseToolName("mcp__my_server__do_it"); !ok || s != "my_server" || tl != "do_it" {
		t.Fatalf("got %q %q %v", s, tl, ok)
	}
	for _, bad := range []string{"Bash", "mcp__x", "mcp____t", "mcp__a/b__t"} {
		if _, _, ok := uiParseToolName(bad); ok {
			t.Fatalf("%q must not parse", bad)
		}
	}
}

func TestUIAppRoutesAreOffByDefaultAndSandboxed(t *testing.T) {
	st := newUIAppStore()
	a := &uiApp{Server: "s", Tool: "t", URI: "ui://x", Hash: "h", HTML: "<b>app</b>", Resource: []string{"https://cdn.example.com"}}
	st.add(a)
	s := &uiServer{apps: st}
	req := httptest.NewRequest("GET", "/mcpapp/"+a.ID, nil)
	req.SetPathValue("id", a.ID)

	t.Setenv("CULLY_MCP_APPS", "")
	w := httptest.NewRecorder()
	s.mcpAppFrame(w, req)
	if w.Code != 404 {
		t.Fatalf("off by default, got %d", w.Code)
	}
	t.Setenv("CULLY_MCP_APPS", "1")
	w = httptest.NewRecorder()
	s.mcpAppFrame(w, req)
	if w.Code != 200 || w.Body.String() != "<b>app</b>" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "connect-src 'none'") {
		t.Fatalf("got %d %q %q", w.Code, w.Body.String(), w.Header().Get("Content-Security-Policy"))
	}
	req2 := httptest.NewRequest("GET", "/mcpapp/nope", nil)
	req2.SetPathValue("id", "nope")
	w = httptest.NewRecorder()
	s.mcpAppFrame(w, req2)
	if w.Code != 404 {
		t.Fatalf("unknown id, got %d", w.Code)
	}
}

func TestUIAppStorePinsHash(t *testing.T) {
	st := newUIAppStore()
	if st.add(&uiApp{Server: "s", URI: "u", Hash: "1"}) {
		t.Fatal("first view is not a change")
	}
	if st.add(&uiApp{Server: "s", URI: "u", Hash: "1"}) {
		t.Fatal("same hash is not a change")
	}
	if !st.add(&uiApp{Server: "s", URI: "u", Hash: "2"}) {
		t.Fatal("a different hash is a change")
	}
}

func TestUIDialHTTPRefusesRemotePlainHTTPAndRedirects(t *testing.T) {
	if _, err := uiDialHTTP(map[string]any{"url": "http://example.com/mcp"}); err == nil {
		t.Fatal("plain http to a remote host was allowed")
	}
	if _, err := uiDialHTTP(map[string]any{"url": "https://example.com/mcp"}); err != nil {
		t.Fatal(err)
	}
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c, err := uiDialHTTP(map[string]any{"url": srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.post(context.Background(), map[string]any{"jsonrpc": "2.0"})
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode != http.StatusTemporaryRedirect {
			t.Fatalf("status %d", resp.StatusCode)
		}
	}
	if hit {
		t.Fatal("redirect was followed")
	}
}
