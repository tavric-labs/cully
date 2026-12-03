package cully

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPServerOfToolNamesTheServer(t *testing.T) {
	for in, want := range map[string]string{"mcp__gitlab__list_pipelines": "gitlab", "mcp__claude_ai_Slack__send": "claude_ai_Slack", "Bash": "", "mcp__": ""} {
		if got := uiMCPServerOfTool(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestSessionScansCountMCPCallsPerServer(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, recs ...map[string]any) string {
		var b strings.Builder
		for _, r := range recs {
			l, _ := json.Marshal(r)
			b.Write(l)
			b.WriteByte('\n')
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	claude := write("c.jsonl",
		map[string]any{"type": "user", "sessionId": "c1", "cwd": dir, "timestamp": "2026-12-01T10:00:00Z", "message": map[string]any{"role": "user", "content": "check the pipeline"}},
		map[string]any{"type": "assistant", "sessionId": "c1", "cwd": dir, "timestamp": "2026-12-01T10:01:00Z", "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": "a", "name": "mcp__gitlab__list_pipelines", "input": map[string]any{}},
			map[string]any{"type": "tool_use", "id": "b", "name": "mcp__gitlab__get_pipeline", "input": map[string]any{}},
			map[string]any{"type": "tool_use", "id": "c", "name": "Bash", "input": map[string]any{"command": "ls"}}}}})
	f, _, ok := uiScanAgent("claude", claude, false)
	if !ok || f.MCPCalls["gitlab"] != 2 || len(f.MCPCalls) != 1 {
		t.Fatalf("claude facts = %+v ok=%v", f.MCPCalls, ok)
	}
	codex := write("x.jsonl",
		map[string]any{"type": "event_msg", "timestamp": "2026-12-01T10:00:00Z", "payload": map[string]any{"type": "item_completed", "item": map[string]any{"type": "McpToolCall", "server": "cully", "tool": "cully_context"}}},
		map[string]any{"type": "event_msg", "timestamp": "2026-12-01T10:00:05Z", "payload": map[string]any{"type": "item_completed", "item": map[string]any{"type": "CommandExecution"}}})
	f, _, _ = uiScanAgent("codex", codex, false)
	if f.MCPCalls["cully"] != 1 || len(f.MCPCalls) != 1 {
		t.Fatalf("codex facts = %+v", f.MCPCalls)
	}
}

func TestMCPVerdictIsCautiousWithFewSessions(t *testing.T) {
	if v, _ := uiMCPVerdict(0, 0, 3, 30); v != "unknown" {
		t.Fatalf("3 sessions cannot show a server is unused, got %q", v)
	}
	if v, a := uiMCPVerdict(0, 0, 40, 30); v != "unused" || !strings.Contains(a, "Switch it off") {
		t.Fatalf("got %q %q", v, a)
	}
	if v, _ := uiMCPVerdict(2, 2, 40, 30); v != "rare" {
		t.Fatalf("2 calls in 30 days is rare, got %q", v)
	}
	if v, _ := uiMCPVerdict(80, 12, 40, 30); v != "used" {
		t.Fatalf("got %q", v)
	}
}

func TestMCPAuditJoinsUsageWithCost(t *testing.T) {
	m, repo := setupFixture(t)
	seedSessions(t, m, repo, 12, "x")
	m.idxMu.Lock()
	m.loadIndexLocked()
	for _, e := range m.index.Sessions {
		e.MCPCalls = map[string]int{"gitlab": 3}
	}
	m.saveIndexLocked()
	m.idxMu.Unlock()
	a := m.mcpAudit()
	if a.Sessions != 12 || a.Days != uiMCPAuditDays || a.Rows == nil {
		t.Fatalf("audit = %+v", a)
	}
}
