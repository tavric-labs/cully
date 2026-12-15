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
