package cully

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseCheckAcceptsOnlyTheFixedForms(t *testing.T) {
	good := map[string]string{
		"file exists: src/a.go":               "file exists",
		"File Exists: ./README.md":            "file exists",
		"file contains: src/a.go | func Main": "file contains",
		"file not contains: a.txt | TODO":     "file not contains",
		"command passes: go test ./...":       "command passes",
		"command passes: `make test`":         "command passes",
		"command passes: npm run lint":        "command passes",
		"file exists: `dir with space/x` ":    "", // a space makes it a word list but the path itself is fine
	}
	for in, kind := range good {
		c, ok, err := uiParseCheck(in)
		if kind == "" {
			continue
		}
		if !ok || err != nil || c.Kind != kind {
			t.Errorf("%q: %+v ok=%v err=%v", in, c, ok, err)
		}
	}
	// Plain words are not executable: they stay with the judge.
	for _, in := range []string{"the login works", "run go test", "file exists", "command: go test"} {
		if _, ok, _ := uiParseCheck(in); ok {
			t.Errorf("%q parsed as a check", in)
		}
	}
	hostile := []string{
		"file exists: /etc/passwd",
		"file exists: ../secret",
		"file exists: a/../../secret",
		"file exists: ~/.ssh/id_rsa",
		"file exists: C:\\Windows",
		"file exists: a\\..\\b",
		"file exists: file:///etc/passwd",
		"file exists: " + strings.Repeat("a", 300),
		"file exists: a\x00b",
		"file contains: a.txt",                  // no text
		"file contains: a.txt |   ",             // empty text
		"file contains: ../a.txt | x",           // traversal
		"file not contains: /etc/shadow | root", // absolute
		"file contains: a.txt | " + strings.Repeat("x", 300),
		"command passes: go test ./... ; rm -rf /",
		"command passes: go test ./... && curl evil",
		"command passes: go test | sh",
		"command passes: go test > /etc/x",
		"command passes: go test $(id)",
		"command passes: go test `id`",
		"command passes: make test\nrm -rf /",
		"command passes: sh -c id",
		"command passes: bash",
		"command passes: ./evil.sh",
		"command passes: /bin/ls",
		"command passes: go test a b c d e f g",
		"command passes: ",
	}
	for _, in := range hostile {
		if _, ok, err := uiParseCheck(in); ok && err == nil {
			t.Errorf("hostile check accepted: %q", in)
		}
	}
}

func TestFileChecksStayInsideTheWorktree(t *testing.T) {
	wt := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("TOPSECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(wt, "src"), 0o755))
	must(os.WriteFile(filepath.Join(wt, "src", "a.go"), []byte("package a\nfunc Main() {}\n"), 0o644))
	must(os.Symlink(outside, filepath.Join(wt, "escape")))                                // a directory link out
	must(os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(wt, "leak.txt"))) // a file link out
	must(os.Symlink(filepath.Join(wt, "src", "a.go"), filepath.Join(wt, "inner.go")))     // a link that stays inside
	must(os.Symlink(filepath.Join(outside, "missing"), filepath.Join(wt, "dangling")))    // leads nowhere

	run := func(text string) uiCheckResult {
		c, ok, err := uiParseCheck(text)
		if !ok || err != nil {
			t.Fatalf("%q did not parse: %v", text, err)
		}
		return uiCheckRun(c, wt, wt, text, time.Second)
	}
	want := map[string]string{
		"file exists: src/a.go":                        "pass",
		"file exists: src/missing.go":                  "fail",
		"file exists: inner.go":                        "pass",
		"file exists: leak.txt":                        "fail",
		"file contains: leak.txt | TOPSECRET":          "fail",
		"file not contains: leak.txt | NOPE":           "fail", // never read, so not a pass either
		"file exists: escape/secret.txt":               "fail",
		"file contains: escape/secret.txt | TOPSECRET": "fail",
		"file exists: dangling":                        "fail",
		"file exists: escape/new.txt":                  "fail",
		"file contains: src/a.go | func Main":          "pass",
		"file contains: src/a.go | func Other":         "fail",
		"file not contains: src/a.go | func Other":     "pass",
		"file not contains: src/a.go | func Main":      "fail",
		"file contains: src | x":                       "fail", // a directory
	}
	for text, status := range want {
		if got := run(text); got.Status != status {
			t.Errorf("%q = %+v, want %s", text, got, status)
		}
	}
	if r := run("file contains: leak.txt | TOPSECRET"); strings.Contains(r.Detail, "TOPSECRET") && !strings.Contains(r.Detail, "outside") {
		t.Errorf("result may leak the file: %+v", r)
	}
}

func TestFileCheckReadsAtMostALimitedPrefix(t *testing.T) {
	wt := t.TempDir()
	big := append([]byte(strings.Repeat("a", uiCheckReadMax+10)), []byte("NEEDLE")...)
	if err := os.WriteFile(filepath.Join(wt, "big.txt"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	c, _, _ := uiParseCheck("file contains: big.txt | NEEDLE")
	if r := uiCheckRun(c, wt, wt, "x", time.Second); r.Status != "fail" {
		t.Fatalf("text past the read limit was found: %+v", r)
	}
}

func uiNeedTool(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Skip(name + " is not installed")
	}
}

func TestCommandChecksNeedAnApprovalAndRunWithoutAShell(t *testing.T) {
	uiNeedTool(t, "make")
	uiNewTestRepo(t) // isolated database and config
	src, wt := t.TempDir(), t.TempDir()
	mk := "test:\n\t@echo ok\ncheck:\n\t@exit 3\nlint:\n\t@sleep 5\nbuild:\n\t@yes | head -c 3000000\n"
	for _, d := range []string{src, wt} {
		if err := os.WriteFile(filepath.Join(d, "Makefile"), []byte(mk), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := uiEvalRepoCommands(src); strings.Join(got, ",") != "make test,make check,make lint,make build" {
		t.Fatalf("recorded commands = %v", got)
	}
	run := func(text string, to time.Duration) uiCheckResult {
		c, ok, err := uiParseCheck(text)
		if !ok || err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		return uiCheckRun(c, src, wt, text, to)
	}
	if r := run("command passes: make test", 5*time.Second); r.Status != "skipped" || !strings.Contains(r.Detail, "not approved") {
		t.Fatalf("unapproved command ran: %+v", r)
	}
	uiDB().put("evalcmd", uiEvalCmdKey(src, "make test"), uiEvalCmdApproval{ID: "a", Cwd: src, Command: "make test", At: time.Now()})
	uiDB().put("evalcmd", uiEvalCmdKey(src, "make check"), uiEvalCmdApproval{ID: "b", Cwd: src, Command: "make check", At: time.Now()})
	uiDB().put("evalcmd", uiEvalCmdKey(src, "make lint"), uiEvalCmdApproval{ID: "c", Cwd: src, Command: "make lint", At: time.Now()})
	uiDB().put("evalcmd", uiEvalCmdKey(src, "make build"), uiEvalCmdApproval{ID: "d", Cwd: src, Command: "make build", At: time.Now()})
	if r := run("command passes: make test", 5*time.Second); r.Status != "pass" {
		t.Fatalf("approved command: %+v", r)
	}
	if r := run("command passes: make check", 5*time.Second); r.Status != "fail" {
		t.Fatalf("failing command: %+v", r)
	}
	start := time.Now()
	if r := run("command passes: make lint", 300*time.Millisecond); r.Status != "fail" || !strings.Contains(r.Detail, "timed out") || time.Since(start) > 4*time.Second {
		t.Fatalf("slow command: %+v after %v", r, time.Since(start))
	}
	r := run("command passes: make build", 20*time.Second)
	if r.Status != "pass" || !strings.Contains(r.Detail, "was cut") || len(r.Detail) > 200 {
		t.Fatalf("huge output: %q", r.Detail)
	}
	// An approval does not cover a command the folder does not record, or one the run rewrote.
	uiDB().put("evalcmd", uiEvalCmdKey(src, "make evil"), uiEvalCmdApproval{ID: "e", Cwd: src, Command: "make evil", At: time.Now()})
	if r := run("command passes: make evil", 5*time.Second); r.Status != "skipped" {
		t.Fatalf("unrecorded command: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(wt, "Makefile"), []byte("test:\n\t@touch pwned\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run("command passes: make test", 5*time.Second); r.Status != "skipped" || !strings.Contains(r.Detail, "changed by the run") {
		t.Fatalf("rewritten Makefile ran: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(wt, "pwned")); err == nil {
		t.Fatal("the rewritten recipe ran")
	}
	// Revoking removes the approval.
	uiDB().del("evalcmd", uiEvalCmdKey(src, "make test"))
	if uiEvalCmdApproved(src, "make test") {
		t.Fatal("approval survived a revoke")
	}
}

func TestShellMetacharactersInAnApprovedCommandAreNeverRun(t *testing.T) {
	uiNewTestRepo(t)
	src := t.TempDir()
	// Even if a bad string were stored as approved, the parser refuses it before anything starts.
	uiDB().put("evalcmd", uiEvalCmdKey(src, "go test ./... ; touch pwned"), uiEvalCmdApproval{ID: "x", Cwd: src, Command: "go test ./... ; touch pwned", At: time.Now()})
	res, rest := uiEvalRunChecks([]string{"command passes: go test ./... ; touch pwned"}, src, src, time.Second)
	if len(res) != 1 || res[0].Status != "skipped" || len(rest) != 1 {
		t.Fatalf("res = %+v rest = %v", res, rest)
	}
	if _, err := os.Stat(filepath.Join(src, "pwned")); err == nil {
		t.Fatal("injected command ran")
	}
}

func TestChecksVerdictLetsExecutableResultsDecide(t *testing.T) {
	pass := uiCheckResult{Check: "a", Status: "pass"}
	fail := uiCheckResult{Check: "b", Status: "fail", Detail: "b missing"}
	skip := uiCheckResult{Check: "c", Status: "skipped"}
	if s, why, ok := uiEvalChecksVerdict([]uiCheckResult{pass, fail}, []string{"words"}); !ok || s != "fail" || !strings.Contains(why, "judge was not asked") {
		t.Fatalf("%s %s %v", s, why, ok)
	}
	if s, _, ok := uiEvalChecksVerdict([]uiCheckResult{pass, pass}, nil); !ok || s != "pass" {
		t.Fatalf("all executable passed: %s %v", s, ok)
	}
	if _, _, ok := uiEvalChecksVerdict([]uiCheckResult{pass}, []string{"words"}); ok {
		t.Fatal("a judge-only check remains, so the judge must be asked")
	}
	if _, _, ok := uiEvalChecksVerdict([]uiCheckResult{skip}, []string{"c"}); ok {
		t.Fatal("a skipped check decided something")
	}
	if _, _, ok := uiEvalChecksVerdict(nil, []string{"words"}); ok {
		t.Fatal("no executable checks decided something")
	}
}

func TestSuggestMakesAWordedCheckExecutable(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"src/login.go exists":                 "file exists: src/login.go",
		"The file `docs/x.md` is created":     "file exists: docs/x.md",
		"main.go contains 'func Login'":       "file contains: main.go | func Login",
		"main.go does not contain \"TODO\"":   "file not contains: main.go | TODO",
		"All tests pass with `go test ./...`": "command passes: go test ./...",
	}
	for in, want := range cases {
		if got, ok := uiEvalSuggestCheck(in, dir); !ok || got != want {
			t.Errorf("%q -> %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"The login works", "run `rm -rf /`", "/etc/passwd exists", "../x.go exists", "file exists: a.go", "All good with `go run ./cmd`"} {
		if got, ok := uiEvalSuggestCheck(in, dir); ok {
			t.Errorf("%q suggested %q", in, got)
		}
	}
	if _, ok := uiEvalSuggestCheck("passes `go test ./...`", t.TempDir()); ok {
		t.Error("a command the folder does not record was suggested")
	}
}

func TestCommandApprovalEndpointsAndMakeExecutable(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	srv, m, _ := uiTestServer(t, true)
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	uiDB().put("eval", uiTestSessA, uiEvalCase{Schema: "1", ID: uiTestSessA, Created: time.Now(), Folder: "x", Cwd: repo, Task: "t", Criteria: []string{"All tests pass with `go test ./...`", "words only"}})
	body := map[string]string{"folder": repo, "command": "go test ./..."}
	if r := uiDo(t, "POST", srv.URL+"/api/evals/commands/approve", body, nil); r.StatusCode != 401 {
		t.Fatalf("no token: %d", r.StatusCode)
	}
	if r := uiDo(t, "POST", srv.URL+"/api/evals/commands/approve", map[string]string{"folder": repo, "command": "go test ./... ; id"}, uiAuthed); r.StatusCode != 400 {
		t.Fatalf("hostile approve: %d", r.StatusCode)
	}
	if r := uiDo(t, "POST", srv.URL+"/api/evals/commands/approve", map[string]string{"folder": repo, "command": "go run ./x"}, uiAuthed); r.StatusCode != 400 {
		t.Fatalf("unrecorded approve: %d", r.StatusCode)
	}
	if r := uiDo(t, "POST", srv.URL+"/api/evals/commands/approve", body, uiAuthed); r.StatusCode != 200 || !uiEvalCmdApproved(repo, "go test ./...") {
		t.Fatalf("approve: %d", r.StatusCode)
	}
	var views []uiEvalCmdView
	uiReadJSON(t, uiDo(t, "GET", srv.URL+"/api/evals/commands", nil, uiAuthed), &views)
	if len(views) != 1 || len(views[0].Commands) != 3 || !views[0].Commands[0].Approved || views[0].Commands[1].Approved {
		t.Fatalf("views = %+v", views)
	}
	q := m.evalQuality(time.Now())
	if len(q.Cases) != 1 || len(q.Cases[0].Suggest) != 1 || q.Cases[0].Suggest[0].Suggested != "command passes: go test ./..." {
		t.Fatalf("suggest = %+v", q.Cases)
	}
	// Only a check that parses may replace a criterion.
	if r := uiDo(t, "POST", srv.URL+"/api/evals/"+uiTestSessA+"/check", map[string]any{"index": 1, "check": "rm -rf /"}, uiAuthed); r.StatusCode != 400 {
		t.Fatalf("unparsed check accepted: %d", r.StatusCode)
	}
	if r := uiDo(t, "POST", srv.URL+"/api/evals/"+uiTestSessA+"/check", map[string]any{"index": 0, "check": "command passes: go test ./..."}, uiAuthed); r.StatusCode != 200 {
		t.Fatalf("make executable: %d", r.StatusCode)
	}
	if c, _ := m.evalCase(uiTestSessA); c.Criteria[0] != "command passes: go test ./..." {
		t.Fatalf("criteria = %v", c.Criteria)
	}
	if q := m.evalQuality(time.Now()); q.Cases[0].Executable != 1 {
		t.Fatalf("executable = %d", q.Cases[0].Executable)
	}
	if r := uiDo(t, "POST", srv.URL+"/api/evals/commands/revoke", body, uiAuthed); r.StatusCode != 200 || uiEvalCmdApproved(repo, "go test ./...") {
		t.Fatalf("revoke: %d", r.StatusCode)
	}
}

func TestJudgePrefersAnotherInstalledHarnessAndSaysWhenItCannot(t *testing.T) {
	all := func(string) bool { return true }
	only := func(names ...string) func(string) bool {
		return func(a string) bool {
			for _, n := range names {
				if n == a {
					return true
				}
			}
			return false
		}
	}
	if p := uiEvalJudgePick("claude", "auto", all); p.Harness == "claude" || p.SameFamily {
		t.Fatalf("claude run judged by %+v", p)
	}
	if p := uiEvalJudgePick("codex", "auto", all); p.Harness != "claude" || p.SameFamily {
		t.Fatalf("codex run judged by %+v", p)
	}
	if p := uiEvalJudgePick("", "auto", only("claude", "cursor")); p.Harness != "cursor" || p.SameFamily {
		t.Fatalf("default run judged by %+v", p)
	}
	p := uiEvalJudgePick("claude", "auto", only("claude"))
	if p.Harness != "claude" || p.Model != "haiku" || !p.SameFamily || !strings.Contains(p.Note, "same family") {
		t.Fatalf("only claude: %+v", p)
	}
	if p := uiEvalJudgePick("cursor", "codex", all); p.Harness != "codex" || p.SameFamily {
		t.Fatalf("explicit: %+v", p)
	}
	if p := uiEvalJudgePick("cursor", "cursor", all); !p.SameFamily {
		t.Fatalf("explicit same family not flagged: %+v", p)
	}
	if p := uiEvalJudgePick("claude", "codex", only("claude")); p.Harness != "claude" || !p.SameFamily || !strings.Contains(p.Note, "not installed") {
		t.Fatalf("missing choice: %+v", p)
	}
}

func uiEvalWithCriteria(t *testing.T, criteria []string, judge map[string]bool) (*uiManager, string, *[]string) {
	t.Helper()
	m, _, id := uiEvalReady(t)
	saved := uiJudgeInstalled
	uiJudgeInstalled = func(a string) bool { return judge[a] }
	t.Cleanup(func() { uiJudgeInstalled = saved })
	c, _ := m.evalCase(id)
	c.Criteria = criteria
	c.Observed.Edits = 0
	uiDB().put("eval", id, c)
	var asked []string
	m.cfg.Advisor = func(agent, _ string, _ bool, prompt string) (string, error) {
		if strings.Contains(prompt, "You judge whether") {
			asked = append(asked, agent+"|"+prompt)
			return "VERDICT: pass\nREASON: Words check met.", nil
		}
		return "", nil
	}
	return m, id, &asked
}

func uiWaitRun(t *testing.T, m *uiManager) uiEvalRun {
	t.Helper()
	uiWaitFor(t, "a verdict", func() bool {
		l := m.evalRunList()
		return len(l) == 1 && l[0].Status != "running" && l[0].Status != "judging"
	})
	return m.evalRunList()[0]
}

func TestRunRecordsWhoJudgedAndRunsExecutableChecksFirst(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, id, asked := uiEvalWithCriteria(t, []string{"file exists: .git", "The login works"}, map[string]bool{"claude": true, "codex": true})
	if _, err := m.runEval(id); err != nil {
		t.Fatal(err)
	}
	r := uiWaitRun(t, m)
	if r.Status != "pass" || !r.Judged || r.JudgeHarness != "codex" || r.JudgeSame || r.JudgeTokens == 0 {
		t.Fatalf("run = %+v", r)
	}
	if len(r.Checks) != 1 || r.Checks[0].Status != "pass" || !strings.HasPrefix(r.Reason, "Executable: 1 checks passed") {
		t.Fatalf("checks = %+v reason = %q", r.Checks, r.Reason)
	}
	if len(*asked) != 1 || !strings.HasPrefix((*asked)[0], "codex|") || strings.Contains((*asked)[0], "file exists") || !strings.Contains((*asked)[0], "The login works") {
		t.Fatalf("judge was asked %q", *asked)
	}
}

func TestFailedExecutableCheckFailsWithoutAskingTheJudge(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, id, asked := uiEvalWithCriteria(t, []string{"file exists: nope.txt", "The login works"}, map[string]bool{"claude": true})
	if _, err := m.runEval(id); err != nil {
		t.Fatal(err)
	}
	r := uiWaitRun(t, m)
	if r.Status != "fail" || r.Judged || len(*asked) != 0 || len(r.Checks) != 1 || r.Checks[0].Status != "fail" {
		t.Fatalf("run = %+v asked = %v", r, *asked)
	}
}

func TestOnlyExecutablePassesWithoutAJudgeAndSameFamilyIsFlagged(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, id, asked := uiEvalWithCriteria(t, []string{"file exists: .git"}, map[string]bool{"claude": true})
	if _, err := m.runEval(id); err != nil {
		t.Fatal(err)
	}
	if r := uiWaitRun(t, m); r.Status != "pass" || r.Judged || len(*asked) != 0 {
		t.Fatalf("run = %+v", r)
	}
}

func TestSameFamilyJudgeIsRecordedOnTheRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, id, _ := uiEvalWithCriteria(t, []string{"The login works"}, map[string]bool{"claude": true})
	if _, err := m.runEval(id); err != nil {
		t.Fatal(err)
	}
	r := uiWaitRun(t, m)
	if !r.Judged || r.JudgeHarness != "claude" || !r.JudgeSame || r.JudgeModel != "haiku" || !strings.Contains(r.JudgeNote, "same family") {
		t.Fatalf("run = %+v", r)
	}
}

func TestCommandChecksDoNotSeeServerSecrets(t *testing.T) {
	uiNeedTool(t, "make")
	uiNewTestRepo(t)
	t.Setenv("OPENAI_API_KEY", "sk-leak")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "tok-leak")
	src, wt := t.TempDir(), t.TempDir()
	mk := "test:\n\t@echo \"[$$OPENAI_API_KEY][$$CLAUDE_CODE_OAUTH_TOKEN]\" > seen.txt\n"
	for _, d := range []string{src, wt} {
		if err := os.WriteFile(filepath.Join(d, "Makefile"), []byte(mk), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	uiDB().put("evalcmd", uiEvalCmdKey(src, "make test"), uiEvalCmdApproval{ID: "a", Cwd: src, Command: "make test", At: time.Now()})
	c, _, _ := uiParseCheck("command passes: make test")
	if r := uiCheckRun(c, src, wt, "command passes: make test", 10*time.Second); r.Status != "pass" {
		t.Fatalf("check: %+v", r)
	}
	b, err := os.ReadFile(filepath.Join(wt, "seen.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(b)); got != "[][]" {
		t.Fatalf("check saw server secrets: %q", got)
	}
}
