package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/sqlite"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func diagSession(t *testing.T, cfg AuthConfig) (*sdk.ClientSession, context.Context) {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	svc := memory.Service{Store: store}
	if _, err := svc.Execute(context.Background(), "me", memory.Request{Operation: "log", Log: &memory.LogInput{Summary: "one record", Assistant: "claude"}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	cfg.Mode, cfg.Owner = "none", "me"
	server := NewServer(svc, cfg, "test")
	st, ct := sdk.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs, ctx
}

func callJSON(t *testing.T, cs *sdk.ClientSession, ctx context.Context, name string, args any, out any) *sdk.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError && out != nil {
		raw, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatal(err)
		}
	}
	return res
}

func TestVerifyAndStatsToolsReportTheOwnersMemory(t *testing.T) {
	cs, ctx := diagSession(t, AuthConfig{})
	var h memory.Health
	if res := callJSON(t, cs, ctx, "cully_verify", map[string]any{}, &h); res.IsError || !h.OK || h.Entries != 1 || h.Backend != "sqlite" {
		t.Fatalf("verify = %+v (%+v)", h, res)
	}
	var s memory.Stats
	if res := callJSON(t, cs, ctx, "cully_stats", map[string]any{}, &s); res.IsError || s.Entries != 1 {
		t.Fatalf("stats = %+v (%+v)", s, res)
	}
}

func TestLogsToolNeedsALogSource(t *testing.T) {
	cs, ctx := diagSession(t, AuthConfig{})
	if res := callJSON(t, cs, ctx, "cully_logs", map[string]any{}, nil); !res.IsError {
		t.Fatal("a server with no log answered cully_logs")
	}
	var seen string
	cs, ctx = diagSession(t, AuthConfig{Logs: func(_ context.Context, boot string, limit int) (LogsResult, error) {
		seen = boot
		return LogsResult{Boot: boot, Lines: []string{"a line"}}, nil
	}})
	var out LogsResult
	if res := callJSON(t, cs, ctx, "cully_logs", map[string]any{"boot": "abc12345"}, &out); res.IsError || seen != "abc12345" || len(out.Lines) != 1 || out.Runs == nil {
		t.Fatalf("logs = %+v, boot = %q (%+v)", out, seen, res)
	}
}

func TestBrowseAndRevisionsToolsAreReadOnlyAndOwnerScoped(t *testing.T) {
	cs, ctx := diagSession(t, AuthConfig{})
	var page memory.BrowseResult
	if res := callJSON(t, cs, ctx, "cully_browse", map[string]any{"limit": 500}, &page); res.IsError || page.Total != 1 || len(page.Entries) != 1 {
		t.Fatalf("browse = %+v (%+v)", page, res)
	}
	var revs RevisionsResult
	if res := callJSON(t, cs, ctx, "cully_revisions", map[string]any{"entry_id": page.Entries[0].ID}, &revs); res.IsError || len(revs.Revisions) != 1 {
		t.Fatalf("revisions = %+v (%+v)", revs, res)
	}
	var none RevisionsResult
	if res := callJSON(t, cs, ctx, "cully_revisions", map[string]any{"entry_id": "00000000-0000-0000-0000-000000000000"}, &none); res.IsError || len(none.Revisions) != 0 {
		t.Fatalf("a record that is not the owner's listed revisions: %+v (%+v)", none, res)
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if (tool.Name == "cully_browse" || tool.Name == "cully_revisions") && (tool.Annotations == nil || !tool.Annotations.ReadOnlyHint) {
			t.Fatalf("%s is not marked read-only", tool.Name)
		}
		if tool.Name == "cully_lock" || tool.Name == "cully_forget" {
			t.Fatalf("%s must stay out of MCP: an agent could pin or delete memory", tool.Name)
		}
	}
}
