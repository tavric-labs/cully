package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/sqlite"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProxyForwardsEveryToolAndTheToken(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	upstream := Handler(memory.Service{Store: store}, AuthConfig{Mode: "none", Owner: "me"}, "/mcp", "test")
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		upstream.ServeHTTP(w, r)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	proxy, closeUp, err := NewProxy(ctx, srv.URL+"/mcp", "sign-in-code", "test")
	if err != nil {
		t.Fatal(err)
	}
	defer closeUp()
	st, ct := sdk.NewInMemoryTransports()
	if _, err := proxy.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != len(toolRegistrations()) {
		t.Fatalf("proxy offers %d tools, want %d (%v)", len(tools.Tools), len(toolRegistrations()), err)
	}
	if res := callJSON(t, cs, ctx, "cully_log", map[string]any{"summary": "saved through the proxy", "assistant": "claude"}, nil); res.IsError {
		t.Fatalf("log through the proxy failed: %+v", res)
	}
	var s memory.Stats
	if res := callJSON(t, cs, ctx, "cully_stats", map[string]any{}, &s); res.IsError || s.Entries != 1 {
		t.Fatalf("the record did not reach the upstream database: %+v (%+v)", s, res)
	}
	if auth != "Bearer sign-in-code" {
		t.Fatalf("upstream saw Authorization %q", auth)
	}
}

// A redirect from the upstream must not carry the sign-in token to another host: the token is added by the
// round tripper on every hop, so the client must refuse to follow redirects.
func TestUpstreamClientsDoNotForwardTokenOnRedirect(t *testing.T) {
	var leaked string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNotFound)
	}))
	defer other.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/mcp", http.StatusTemporaryRedirect)
	}))
	defer redir.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, _, err := NewProxy(ctx, redir.URL+"/mcp", "secret-code", "test"); err == nil {
		t.Fatal("NewProxy followed a redirect")
	}
	if leaked != "" {
		t.Fatalf("proxy sent the token to the redirect target: %q", leaked)
	}
	if _, _, err := RemoteCaller(ctx, redir.URL+"/mcp", "secret-code", "test"); err == nil {
		t.Fatal("RemoteCaller followed a redirect")
	}
	if leaked != "" {
		t.Fatalf("remote caller sent the token to the redirect target: %q", leaked)
	}
}
