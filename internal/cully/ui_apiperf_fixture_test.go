package cully

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Fixtures for measuring the page's API at scale: many past sessions on disk and many stored tasks.
// With CULLY_FIXTURE_OUT set (a HOME for a real server) TestWriteAPIPerfFixture writes 1000 Claude
// sessions and 300 task records there, so a real `cully ui` run can be timed against them.

const (
	uiPerfSessions = 1000
	uiPerfTasks    = 300
)

// uiWriteSessionFixture writes n Claude transcripts of mixed size under dir, newest first by file time.
func uiWriteSessionFixture(t testing.TB, dir, cwd string, n int) {
	t.Helper()
	_ = os.MkdirAll(dir, 0o755)
	base := time.Now().Add(-48 * time.Hour).UTC()
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("%08x-bbbb-4000-8000-%012x", 0x5000+i, i)
		var b []byte
		add := func(min int, typ string, content string) {
			b = append(b, fmt.Sprintf(`{"type":%q,"sessionId":%q,"cwd":%q,"gitBranch":"main","timestamp":%q,"message":{"role":%q,"content":%s}}`+"\n",
				typ, id, cwd, base.Add(time.Duration(i*3+min)*time.Minute).Format(time.RFC3339Nano), typ, content)...)
		}
		add(0, "user", fmt.Sprintf("%q", fmt.Sprintf("Task %d: please change module %d and run the checks", i, i%37)))
		turns := 2 + i%14
		for k := 0; k < turns; k++ {
			add(1+k, "assistant", fmt.Sprintf(`[{"type":"tool_use","id":"t%d","name":"Read","input":{"file_path":"%s/m%d.go"}}]`, k, cwd, k))
			add(1+k, "user", fmt.Sprintf(`[{"type":"tool_result","tool_use_id":"t%d","is_error":false,"content":"package m%d"}]`, k, k))
		}
		if i%3 == 0 {
			add(20, "assistant", fmt.Sprintf(`[{"type":"tool_use","id":"e%d","name":"Edit","input":{"file_path":"%s/m.go"}}]`, i, cwd))
			add(21, "assistant", fmt.Sprintf(`[{"type":"tool_use","id":"c%d","name":"Bash","input":{"command":"go test ./..."}}]`, i))
			add(22, "user", fmt.Sprintf(`[{"type":"tool_result","tool_use_id":"c%d","is_error":false,"content":"ok"}]`, i))
		}
		add(30, "assistant", `[{"type":"text","text":"Done. The change is in and the checks pass."}]`)
		p := filepath.Join(dir, id+".jsonl")
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		mt := time.Now().Add(-time.Duration(i) * time.Minute)
		_ = os.Chtimes(p, mt, mt)
	}
}

// uiWriteTaskFixture stores n finished task records in the database.
func uiWriteTaskFixture(n int, repo string) {
	now := time.Now().UTC()
	for i := 1; i <= n; i++ {
		id := fmt.Sprintf("tk%06d", i)
		rec := uiTaskRecord{ID: id, Title: fmt.Sprintf("Task %d: change module %d", i, i%37), Repo: repo, State: uiDone,
			Created: now.Add(-time.Duration(i) * time.Hour), Updated: now.Add(-time.Duration(i) * time.Minute),
			Prompt: "Please change the module and run the checks.", Last: "Done. The checks pass.", Files: 3, Runs: 1,
			Sessions: []uiTaskSession{{ID: fmt.Sprintf("%08x-bbbb-4000-8000-%012x", 0x5000+i, i), Agent: "claude", At: now, Role: "run", Run: id, State: uiDone, Turns: 4}}}
		uiDB().put("task", id, rec)
	}
}

func TestWriteAPIPerfFixture(t *testing.T) {
	out := os.Getenv("CULLY_FIXTURE_OUT")
	if out == "" {
		t.Skip("set CULLY_FIXTURE_OUT to write the perf fixture for a manual run")
	}
	t.Setenv("HOME", out)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	repo := os.Getenv("CULLY_FIXTURE_REPO")
	uiWriteSessionFixture(t, filepath.Join(out, ".claude", "projects", "enc"), filepath.Join(out, "work", "shop"), uiPerfSessions)
	uiWriteTaskFixture(uiPerfTasks, repo)
	uiCloseStores()
}
