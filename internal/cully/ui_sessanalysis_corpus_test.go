package cully

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A corpus of fake sessions for the three harnesses, written to disk the way each harness writes them.
// Each case names the state the counted facts should give. The same corpus feeds the table, prompt,
// idempotency, retry, budget and migration tests, and (with CULLY_CORPUS_OUT set) a manual server run.

type uiCorpusCase struct {
	Name, Agent, ID string
	State, Conf     string // expected outcome from the facts alone
	Path            string
}

type uiClaudeWriter struct {
	t    *testing.T
	id   string
	cwd  string
	base time.Time
	recs []map[string]any
}

func (w *uiClaudeWriter) rec(min int, typ string, content any) {
	w.recs = append(w.recs, map[string]any{"type": typ, "sessionId": w.id, "cwd": w.cwd, "gitBranch": "main",
		"timestamp": w.base.Add(time.Duration(min) * time.Minute).Format(time.RFC3339Nano), "message": map[string]any{"role": typ, "content": content}})
}
func (w *uiClaudeWriter) user(min int, text string) { w.rec(min, "user", text) }
func (w *uiClaudeWriter) say(min int, text string) {
	w.rec(min, "assistant", []any{map[string]any{"type": "text", "text": text}})
}
func (w *uiClaudeWriter) tool(min int, id, name string, in map[string]any) {
	w.rec(min, "assistant", []any{map[string]any{"type": "tool_use", "id": id, "name": name, "input": in}})
}
func (w *uiClaudeWriter) result(min int, id string, bad bool, out string) {
	w.rec(min, "user", []any{map[string]any{"type": "tool_result", "tool_use_id": id, "is_error": bad, "content": out}})
}
func (w *uiClaudeWriter) write(dir string, age time.Duration) string {
	_ = os.MkdirAll(dir, 0o755)
	var b strings.Builder
	for _, r := range w.recs {
		l, _ := json.Marshal(r)
		b.Write(l)
		b.WriteByte('\n')
	}
	p := filepath.Join(dir, w.id+".jsonl")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		w.t.Fatal(err)
	}
	mt := time.Now().Add(-age)
	_ = os.Chtimes(p, mt, mt)
	return p
}

func uiCorpusID(n int) string { return fmt.Sprintf("%08x-aaaa-4000-8000-%012x", n, n) }

// uiWriteFinishedTranscript is one clean session: an edit, a passing test run, a closing message.
func uiWriteFinishedTranscript(t *testing.T, dir, id, cwd string) {
	t.Helper()
	w := &uiClaudeWriter{t: t, id: id, cwd: cwd, base: time.Now().Add(-3 * time.Hour).UTC()}
	w.user(0, "SECRET: please fix the login bug")
	w.say(1, "I will look at the login code")
	w.tool(2, "t1", "Edit", map[string]any{"file_path": cwd + "/login.go"})
	w.tool(3, "t2", "Bash", map[string]any{"command": "go test ./..."})
	w.result(4, "t2", false, "ok")
	w.say(5, "Fixed the login bug; the tests pass.")
	w.write(dir, 2*time.Hour)
}

// uiWriteAnalysisCorpus writes fake sessions into the harnesses' respective homes.
// Only prompt-size tests and manual runs need the large transcript.
func uiWriteAnalysisCorpus(t *testing.T, claude, codexHome, cursorHome, repo string, includeLarge bool) []uiCorpusCase {
	t.Helper()
	var cases []uiCorpusCase
	n := 0
	next := func(name, agent, state, conf string) (*uiClaudeWriter, *uiCorpusCase) {
		n++
		cases = append(cases, uiCorpusCase{Name: name, Agent: agent, ID: uiCorpusID(n), State: state, Conf: conf})
		w := &uiClaudeWriter{t: t, id: uiCorpusID(n), cwd: repo, base: time.Now().Add(-5 * time.Hour).UTC()}
		return w, &cases[len(cases)-1]
	}
	done := func(w *uiClaudeWriter, c *uiCorpusCase, age time.Duration) {
		c.Path = w.write(claude, age)
	}

	// 1. Long, tool heavy, failed then fixed: the last check passed.
	w, c := next("failed-then-fixed", "claude", "done", "high")
	w.user(0, "The login page redirects to /home even when the password is wrong. Please find out why and fix it, then run the tests.")
	w.say(1, "Let me read the handler.")
	for i := 0; i < 6; i++ {
		w.tool(2+i, fmt.Sprintf("r%d", i), "Read", map[string]any{"file_path": fmt.Sprintf("%s/auth/h%d.go", repo, i)})
		w.result(2+i, fmt.Sprintf("r%d", i), false, "package auth")
	}
	w.tool(9, "e1", "Edit", map[string]any{"file_path": repo + "/auth/login.go"})
	w.tool(10, "c1", "Bash", map[string]any{"command": "go test ./auth/..."})
	w.result(11, "c1", true, "FAIL: TestLoginRejectsBadPassword")
	w.tool(12, "e2", "Edit", map[string]any{"file_path": repo + "/auth/login.go"})
	w.tool(13, "c2", "Bash", map[string]any{"command": "go test ./auth/..."})
	w.result(14, "c2", false, "ok  auth 0.2s")
	w.say(15, "The redirect ran before the password check. I moved the check first; the auth tests pass.")
	done(w, c, 2*time.Hour)

	// 2. Tiny question and answer.
	w, c = next("tiny-qa", "claude", "unclear", "low")
	w.user(0, "What does go vet check?")
	w.say(1, "It reports suspicious constructs such as Printf format mismatches.")
	done(w, c, 2*time.Hour)

	// 3. Empty: only a slash-command echo.
	w, c = next("empty", "claude", "empty", "high")
	w.user(0, "<command-name>/clear</command-name><command-message>clear</command-message>")
	done(w, c, 2*time.Hour)

	// 4. Multi topic.
	w, c = next("multi-topic", "claude", "unclear", "low")
	w.user(0, "Rename the Config struct to Settings across the repo")
	w.tool(1, "m1", "Edit", map[string]any{"file_path": repo + "/config.go"})
	w.say(2, "Renamed.")
	w.user(3, "Unrelated: why is the nightly CI job slow? Look at the workflow file")
	w.tool(4, "m2", "Read", map[string]any{"file_path": repo + "/.github/workflows/nightly.yml"})
	w.say(5, "The matrix runs 12 jobs sequentially.")
	w.user(6, "Also draft a changelog entry for the rename")
	w.say(7, "Added: Config is now Settings.")
	done(w, c, 2*time.Hour)

	// 5. Interrupted mid-work.
	w, c = next("interrupted", "claude", "partly", "medium")
	w.user(0, "Migrate the database schema to add an owner column")
	w.tool(1, "i1", "Edit", map[string]any{"file_path": repo + "/migrations/002.sql"})
	w.tool(2, "i2", "Bash", map[string]any{"command": "make migrate"})
	w.user(3, "[Request interrupted by user for tool use]")
	done(w, c, 2*time.Hour)

	// 6. Error only, the same failing call over and over.
	w, c = next("error-loop", "claude", "stuck", "medium")
	w.user(0, "Run the integration tests and fix whatever breaks")
	for i := 0; i < 9; i++ {
		id := fmt.Sprintf("s%d", i)
		w.tool(1+2*i, id, "Bash", map[string]any{"command": "go test ./integration/..."})
		w.result(2+2*i, id, true, "dial tcp: connection refused")
	}
	w.say(20, "The database is not reachable from here.")
	done(w, c, 2*time.Hour)

	// 7. Non-English.
	w, c = next("non-english", "claude", "partly", "medium")
	w.user(0, "ログイン画面のバグを直して、テストも実行してください")
	w.tool(1, "j1", "Edit", map[string]any{"file_path": repo + "/login.go"})
	w.say(2, "修正しました。")
	w.user(3, "次にログアウトも")
	done(w, c, 2*time.Hour)

	// 8. Limit reached.
	w, c = next("limit", "claude", "limit", "high")
	w.user(0, "Write the full documentation site for the API")
	w.tool(1, "l1", "Write", map[string]any{"file_path": repo + "/docs/index.md"})
	w.say(2, "Claude usage limit reached. Your limit will reset at 3pm.")
	done(w, c, 2*time.Hour)

	// 9. Resumed copy: same conversation, new file. Same content as case 1.
	n++
	cases = append(cases, uiCorpusCase{Name: "resumed-copy", Agent: "claude", ID: uiCorpusID(n), State: "done", Conf: "high"})
	raw, err := os.ReadFile(cases[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	cp := filepath.Join(claude, uiCorpusID(n)+".jsonl")
	if err := os.WriteFile(cp, []byte(strings.ReplaceAll(string(raw), cases[0].ID, uiCorpusID(n))), 0o600); err != nil {
		t.Fatal(err)
	}
	mt := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(cp, mt, mt)
	cases[len(cases)-1].Path = cp

	// 10. Credentials and personal data in the prompts.
	w, c = next("secrets", "claude", "done", "high")
	w.user(0, "Deploy with ANTHROPIC_API_KEY=sk-ant-abc123def456ghi789jkl012mno345 and call https://admin:hunter2pass@db.internal/x. Mail ops@example.com\nDATABASE_URL=postgres://u:pw123456@h/db\nAuthorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghij\nthen fix the deploy script")
	w.tool(1, "x1", "Edit", map[string]any{"file_path": repo + "/deploy.sh"})
	w.tool(2, "x2", "Bash", map[string]any{"command": "go build ./..."})
	w.result(3, "x2", false, "ok")
	w.say(4, "Fixed deploy.sh. I used token ghp_abcdefghijklmnopqrstuvwxyz0123456789 from your message.")
	done(w, c, 2*time.Hour)

	// 11. Still in use.
	w, c = next("running", "claude", "unclear", "low")
	w.base = time.Now().Add(-6 * time.Minute).UTC()
	w.user(0, "Add pagination to the sessions endpoint")
	w.tool(1, "p1", "Edit", map[string]any{"file_path": repo + "/api/sessions.go"})
	w.say(2, "Working on it.")
	done(w, c, 2*time.Minute)

	// 12. Ends on a failing check.
	w, c = next("ended-failing", "claude", "failed", "high")
	w.user(0, "Make the parser accept trailing commas")
	w.tool(1, "f1", "Edit", map[string]any{"file_path": repo + "/parser.go"})
	w.tool(2, "f2", "Bash", map[string]any{"command": "go test ./parser/..."})
	w.result(3, "f2", true, "FAIL TestTrailingComma")
	w.say(4, "I could not get the trailing comma test to pass.")
	done(w, c, 2*time.Hour)

	// 13. Abandoned: one request, nothing came back.
	w, c = next("abandoned", "claude", "abandoned", "medium")
	w.user(0, "Refactor the whole billing module to use the new ledger")
	done(w, c, 2*time.Hour)

	// 14. Huge: 300 requests with long text.
	w, c = next("huge", "claude", "unclear", "low")
	if includeLarge {
		w.base = time.Now().Add(-13 * time.Hour).UTC()
		long := strings.Repeat("please reconsider the retry policy for the worker queue and explain the tradeoffs in detail ", 40)
		for i := 0; i < 300; i++ {
			w.user(i*2, fmt.Sprintf("Step %d: %s", i, long))
			w.say(i*2+1, fmt.Sprintf("Reply %d: %s", i, long))
		}
		done(w, c, 2*time.Hour)
	} else {
		cases = cases[:len(cases)-1] // keep subsequent fixture IDs stable
	}

	// 15. User says it is still broken after the last reply.
	w, c = next("user-says-broken", "claude", "failed", "medium")
	w.user(0, "Speed up the image resize")
	w.tool(1, "b1", "Edit", map[string]any{"file_path": repo + "/img/resize.go"})
	w.say(2, "Done, it should be faster.")
	w.user(3, "still broken, it is slower now")
	w.say(4, "Let me look again.")
	// the owner's last message reports a problem and nothing was checked: failed, medium confidence
	cases[len(cases)-1].State, cases[len(cases)-1].Conf = "failed", "medium"
	done(w, c, 2*time.Hour)

	// Codex: finished with exit codes, failed, and a check with no output.
	codexDir := filepath.Join(codexHome, "sessions", "2026", "11", "26")
	_ = os.MkdirAll(codexDir, 0o755)
	codex := func(name, state, conf string, exit string, check bool) {
		n++
		id := uiCorpusID(n)
		cases = append(cases, uiCorpusCase{Name: name, Agent: "codex", ID: id, State: state, Conf: conf})
		base := time.Now().Add(-5 * time.Hour).UTC()
		ts := func(m int) string { return base.Add(time.Duration(m) * time.Minute).Format(time.RFC3339Nano) }
		item := func(m int, p map[string]any) map[string]any {
			return map[string]any{"type": "response_item", "timestamp": ts(m), "payload": p}
		}
		recs := []map[string]any{
			{"type": "session_meta", "timestamp": ts(0), "payload": map[string]any{"id": id, "cwd": repo, "timestamp": ts(0), "originator": "codex-tui", "source": "cli"}},
			item(1, map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "Add a --json flag to the status command"}}}),
			item(2, map[string]any{"type": "custom_tool_call", "name": "apply_patch", "call_id": "c1", "input": "*** Begin Patch\n*** Update File: cmd/status.go\n*** End Patch"}),
			item(3, map[string]any{"type": "custom_tool_call", "name": "exec", "call_id": "c2", "input": "tools.exec_command({cmd:\"go test ./cmd/...\"})"}),
		}
		if check {
			recs = append(recs, item(4, map[string]any{"type": "custom_tool_call_output", "call_id": "c2", "output": "Process exited with code " + exit}))
		}
		recs = append(recs, item(5, map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "Added the flag."}}}))
		var b strings.Builder
		for _, r := range recs {
			l, _ := json.Marshal(r)
			b.Write(l)
			b.WriteByte('\n')
		}
		p := filepath.Join(codexDir, "rollout-2026-11-26T01-00-00-"+id+".jsonl")
		if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		mt := time.Now().Add(-2 * time.Hour)
		_ = os.Chtimes(p, mt, mt)
		cases[len(cases)-1].Path = p
	}
	codex("codex-finished", "done", "high", "0", true)
	codex("codex-failed", "failed", "high", "1", true)
	codex("codex-no-output", "unclear", "low", "", false)

	// Cursor: edits and a test command, no results recorded.
	n++
	cid := uiCorpusID(n)
	cases = append(cases, uiCorpusCase{Name: "cursor-edit", Agent: "cursor", ID: cid, State: "unclear", Conf: "low"})
	slug := strings.ReplaceAll(strings.TrimPrefix(repo, "/"), "/", "-")
	cdir := filepath.Join(cursorHome, "projects", slug, "agent-transcripts", cid)
	_ = os.MkdirAll(cdir, 0o755)
	crec := func(role string, blocks ...map[string]any) string {
		b, _ := json.Marshal(map[string]any{"role": role, "message": map[string]any{"content": blocks}})
		return string(b) + "\n"
	}
	txt := func(s string) map[string]any { return map[string]any{"type": "text", "text": s} }
	tl := func(name string, in map[string]any) map[string]any {
		return map[string]any{"type": "tool_use", "name": name, "input": in}
	}
	body := crec("user", txt("<user_query>\nAdd an export button to the report page\n</user_query>")) +
		crec("assistant", tl("StrReplace", map[string]any{"path": repo + "/ui/export.go"})) +
		crec("assistant", tl("Shell", map[string]any{"command": "go test ./..."})) +
		crec("assistant", txt("Export button added."))
	cp2 := filepath.Join(cdir, cid+".jsonl")
	if err := os.WriteFile(cp2, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(cp2, mt, mt)
	cases[len(cases)-1].Path = cp2
	return cases
}

// uiCorpusManager builds a manager over a fresh corpus.
func uiCorpusManager(t *testing.T) (*uiManager, []uiCorpusCase) {
	t.Helper()
	return uiCorpusManagerWithLarge(t, false)
}

func uiCorpusManagerWithLarge(t *testing.T, includeLarge bool) (*uiManager, []uiCorpusCase) {
	t.Helper()
	m, repo, _ := uiIndexManager(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("CURSOR_HOME", t.TempDir())
	cases := uiWriteAnalysisCorpus(t, filepath.Join(ConfigDir(), "projects", "enc"), os.Getenv("CODEX_HOME"), os.Getenv("CURSOR_HOME"), repo, includeLarge)
	m.indexSessions(1000)
	return m, cases
}

// TestWriteAnalysisCorpusForManualRun writes the corpus under CULLY_CORPUS_OUT (a HOME for a real server).
func TestWriteAnalysisCorpusForManualRun(t *testing.T) {
	out := os.Getenv("CULLY_CORPUS_OUT")
	if out == "" {
		t.Skip("set CULLY_CORPUS_OUT to write the corpus for a manual run")
	}
	repo := filepath.Join(out, "work", "shop")
	_ = os.MkdirAll(repo, 0o755)
	cases := uiWriteAnalysisCorpus(t, filepath.Join(out, ".claude", "projects", "enc"), filepath.Join(out, ".codex"), filepath.Join(out, ".cursor"), repo, true)
	t.Logf("wrote %d sessions", len(cases))
}

func touch(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// appendClaudeTurn adds one request and one reply, ten minutes after the file's last record.
func appendClaudeTurn(t *testing.T, path, id, ask, reply string) {
	t.Helper()
	w := &uiClaudeWriter{t: t, id: id, cwd: "/x", base: time.Now().Add(-4 * time.Hour).UTC()}
	w.user(0, ask)
	w.say(1, reply)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, r := range w.recs {
		l, _ := json.Marshal(r)
		f.Write(append(l, '\n'))
	}
	touch(t, path, time.Now().Add(-90*time.Minute))
}
