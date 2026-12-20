package cully

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDiffShowsCommittedAndUncommittedChanges(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	a, _ := m.start(uiStartRequest{Repo: repo, Prompt: "go"})
	uiWaitState(t, a, "waiting")
	wt := a.snapshot().Worktree
	os.WriteFile(filepath.Join(wt, "f.txt"), []byte("committed line\n"), 0o644)
	for _, args := range [][]string{{"add", "f.txt"}, {"commit", "-q", "-m", "add f"}} {
		if out, err := exec.Command("git", append([]string{"-C", wt}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	os.WriteFile(filepath.Join(wt, "f.txt"), []byte("committed line\nlater edit\n"), 0o644)
	os.WriteFile(filepath.Join(wt, "g.txt"), []byte("untracked\n"), 0o644)
	got := a.diff()
	for _, want := range []string{"f.txt", "+committed line", "+later edit", "Untracked files", "g.txt", "+untracked"} {
		if !strings.Contains(got, want) {
			t.Fatalf("diff lacks %q:\n%s", want, got)
		}
	}
}

func TestDiffIsBounded(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	a, _ := m.start(uiStartRequest{Repo: repo, Prompt: "go"})
	uiWaitState(t, a, "waiting")
	wt := a.snapshot().Worktree
	os.WriteFile(filepath.Join(wt, "big.txt"), []byte(strings.Repeat("x\n", uiDiffMax)), 0o644)
	exec.Command("git", "-C", wt, "add", "big.txt").Run()
	got := a.diff()
	if len(got) > uiDiffMax+200 || !strings.Contains(got, "truncated") {
		t.Fatalf("diff length %d, truncated marker missing", len(got))
	}
}

func TestPermissionModePassedToClaude(t *testing.T) {
	m, repo, out := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1", "tok-bbb2")
	a1, _ := m.start(uiStartRequest{Repo: repo, Prompt: "default"})
	a2, _ := m.start(uiStartRequest{Repo: repo, Prompt: "plan", Mode: "plan"})
	uiWaitState(t, a1, "waiting")
	uiWaitState(t, a2, "waiting")
	b, _ := os.ReadFile(filepath.Join(out, "args.log"))
	if !strings.Contains(string(b), "--permission-mode acceptEdits") || !strings.Contains(string(b), "--permission-mode plan") {
		t.Fatalf("args.log = %s", b)
	}
}

func TestInvalidModeRejected(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	for _, bad := range []string{"bypassPermissions", "full", "plan --dangerously-skip-permissions"} {
		if _, err := m.start(uiStartRequest{Repo: repo, Prompt: "x", Mode: bad}); err == nil {
			t.Fatalf("mode %q accepted", bad)
		}
	}
}

func TestDiffSkipsLargeUntrackedFileContent(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	a, _ := m.start(uiStartRequest{Repo: repo, Prompt: "go"})
	uiWaitState(t, a, "waiting")
	wt := a.snapshot().Worktree
	os.WriteFile(filepath.Join(wt, "huge.bin"), []byte(strings.Repeat("y", uiUntrackedMax+10)), 0o644)
	got := a.diff()
	if !strings.Contains(got, "huge.bin") || strings.Contains(got, strings.Repeat("y", 100)) {
		t.Fatalf("large untracked file handling wrong:\n%.300s", got)
	}
	if !strings.Contains(got, "too large to show") {
		t.Fatalf("no size note:\n%.300s", got)
	}
}

func TestAgentsLaunchWithOutboundCommandsAskingAndBlockedWithoutTheCard(t *testing.T) {
	m, repo, out := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	// With the permission card (the default), outbound commands are questions in the task's own settings.
	a, _ := m.start(uiStartRequest{Repo: repo, Prompt: "go"})
	uiWaitState(t, a, "waiting")
	b, _ := os.ReadFile(filepath.Join(out, "args.log"))
	args := string(b)
	i := strings.Index(args, "--disallowedTools ")
	if i < 0 {
		t.Fatalf("no --disallowedTools in %q", args)
	}
	if strings.Contains(args[i:i+60], "git push") {
		t.Fatalf("git push is still a block when the task can ask: %q", args)
	}
	// Without the card they are blocks, exactly as before.
	off := false
	if err := m.setToolPolicy(uiPolicyInput{Presets: map[string]bool{}, AskRisky: &off}); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(out, "args.log"))
	c, _ := m.start(uiStartRequest{Repo: repo, Prompt: "go again"})
	uiWaitState(t, c, "waiting")
	b, _ = os.ReadFile(filepath.Join(out, "args.log"))
	args = string(b)
	i = strings.Index(args, "--disallowedTools ")
	for _, want := range []string{"Bash(git push:*)", "Bash(curl:*)", "Bash(wget:*)", "Bash(ssh:*)"} {
		if i < 0 || !strings.Contains(args[i:], want) {
			t.Fatalf("%s not denied with the switch off: %q", want, args)
		}
	}
}

// A new file with a non-ASCII name must show its content, not just a quoted, escaped name.
func TestDiffShowsUntrackedFilesWithUnicodeNames(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	a, _ := m.start(uiStartRequest{Repo: repo, Prompt: "go"})
	uiWaitState(t, a, "waiting")
	wt := a.snapshot().Worktree
	os.MkdirAll(filepath.Join(wt, "sp ace"), 0o755)
	os.WriteFile(filepath.Join(wt, "sp ace", "ü.txt"), []byte("unicode body\n"), 0o644)
	got := a.diff()
	if !strings.Contains(got, "sp ace/ü.txt") || !strings.Contains(got, "+unicode body") || strings.Contains(got, `\303`) {
		t.Fatalf("diff:\n%s", got)
	}
}

// Files a command changed (git mv, rm, a generator) count as changes even though no Edit call named them.
func TestFilesIncludeChangesMadeByCommands(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	a, _ := m.start(uiStartRequest{Repo: repo, Prompt: "go"})
	uiWaitState(t, a, "waiting")
	wt := a.snapshot().Worktree
	os.WriteFile(filepath.Join(wt, "made-by-command.txt"), []byte("x\n"), 0o644)
	a.mergeGitFiles()
	got := strings.Join(a.snapshot().Files, ",")
	if !strings.Contains(got, "made-by-command.txt") {
		t.Fatalf("files = %q", got)
	}
}

func TestUITruncateUTF8KeepsRunes(t *testing.T) {
	s := strings.Repeat("é", 10) // 2 bytes each
	for n := 0; n <= len(s); n++ {
		if got := uiTruncateUTF8(s, n); !utf8.ValidString(got) || len(got) > n {
			t.Fatalf("n=%d: %q", n, got)
		}
	}
}

func TestDiffReportsGitFailure(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	a, _ := m.start(uiStartRequest{Repo: repo, Prompt: "go"})
	uiWaitState(t, a, "waiting")
	a.mu.Lock()
	a.base = "0000000000000000000000000000000000000bad"
	a.mu.Unlock()
	got := a.diff()
	if !strings.HasPrefix(got, "Could not read the change") {
		t.Fatalf("diff = %q", got)
	}
}
