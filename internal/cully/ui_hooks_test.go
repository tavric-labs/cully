package cully

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func hookFixture(t *testing.T) (*uiManager, string) {
	t.Helper()
	m, repo := setupFixture(t)
	if err := os.WriteFile(filepath.Join(repo, "Makefile"), []byte("test:\n\t@echo ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	seedSessions(t, m, repo, 12, "x")
	m.idxMu.Lock()
	m.loadIndexLocked()
	for _, e := range m.index.Sessions {
		e.Edits = 3
	}
	m.saveIndexLocked()
	m.idxMu.Unlock()
	return m, repo
}

func TestUncheckedSessionsInAProjectGetAStopHookProposal(t *testing.T) {
	m, repo := hookFixture(t)
	list := m.hookSuggestionsList()
	if len(list) != 1 || list[0].Folder != repo || list[0].Verify != "make test" || list[0].Event != "Stop" || len(list[0].Evidence) == 0 {
		t.Fatalf("list = %+v", list)
	}
	if !strings.Contains(list[0].Command, "_internal hook-check stop --id "+list[0].ID+" -- 'make test'") || !strings.Contains(list[0].Snippet, `"Stop"`) {
		t.Fatalf("command/snippet = %q / %q", list[0].Command, list[0].Snippet)
	}
	found := false
	for _, s := range m.suggestions() {
		found = found || (s.Kind == "hook" && s.ID == list[0].ID)
	}
	if !found {
		t.Fatal("the hook is not in the Advisor's list")
	}
}

func TestNoProposalWithoutAKnownCheckOrWithAHookAlready(t *testing.T) {
	m, repo := hookFixture(t)
	for _, f := range []string{"Makefile", "go.mod", "package.json", "pyproject.toml"} {
		os.Remove(filepath.Join(repo, f))
	}
	if got := m.hookSuggestionsList(); len(got) != 0 {
		t.Fatalf("no build file means no known check: %+v", got)
	}
	os.WriteFile(filepath.Join(repo, "Makefile"), []byte("test:\n\t@echo ok\n"), 0o600)
	os.MkdirAll(filepath.Join(repo, ".claude"), 0o700)
	os.WriteFile(filepath.Join(repo, ".claude", "settings.json"), []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"true"}]}]}}`), 0o600)
	if got := m.hookSuggestionsList(); len(got) != 0 {
		t.Fatalf("a project that already has a Stop hook is left alone: %+v", got)
	}
}

func TestAcceptingAHookKeepsOtherSettingsAndCanBeUndone(t *testing.T) {
	m, repo := hookFixture(t)
	file := filepath.Join(repo, ".claude", "settings.local.json")
	os.MkdirAll(filepath.Dir(file), 0o700)
	os.WriteFile(file, []byte(`{"permissions":{"allow":["Bash(ls)"]}}`), 0o600)
	id := m.hookSuggestionsList()[0].ID
	if _, err := m.hookApply("hk-nope"); err == nil {
		t.Fatal("an id that is not a waiting proposal must be refused")
	}
	if got, err := m.hookApply(id); err != nil || got != file {
		t.Fatalf("apply: %v %v", got, err)
	}
	var cfg map[string]any
	b, _ := os.ReadFile(file)
	if err := json.Unmarshal(b, &cfg); err != nil || cfg["permissions"] == nil || !strings.Contains(string(b), " --id "+id+" ") {
		t.Fatalf("file = %s (%v)", b, err)
	}
	if _, err := os.Stat(file + ".cully-backup"); err != nil {
		t.Fatal("the original file was not backed up")
	}
	if len(m.hookSuggestionsList()) != 0 {
		t.Fatal("an added hook must not be proposed again")
	}
	if err := m.hookRemove(id); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(file)
	if strings.Contains(string(b), "hook-check") || !strings.Contains(string(b), "permissions") {
		t.Fatalf("undo left %s", b)
	}
	if err := m.hookRemove("hk-other"); err == nil {
		t.Fatal("only a hook Cully added can be removed")
	}
}

func TestDismissedHookIsNotProposedAgain(t *testing.T) {
	m, _ := hookFixture(t)
	m.hookDismiss(m.hookSuggestionsList()[0].ID)
	if len(m.hookSuggestionsList()) != 0 {
		t.Fatal("dismissed")
	}
}

func hookCheckRun(t *testing.T, dir, stdin, verify string) (int, string) {
	t.Helper()
	in, _ := os.CreateTemp(t.TempDir(), "in")
	in.WriteString(strings.ReplaceAll(stdin, "DIR", dir))
	in.Seek(0, 0)
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	code := RunHookCheck(in, errf, verify)
	b, _ := os.ReadFile(errf.Name())
	return code, string(b)
}

func TestHookCheckBlocksOnAFailureOnceAndNeverLoops(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "Makefile"), []byte("check:\n\t@echo boom-output\n\t@exit 1\ntest:\n\t@echo fine\n"), 0o600)
	if code, msg := hookCheckRun(t, dir, `{"cwd":"DIR"}`, "make check"); code != 2 || !strings.Contains(msg, "boom-output") || !strings.Contains(msg, "failed") {
		t.Fatalf("a failing check must exit 2 with its output: %d %q", code, msg)
	}
	if code, _ := hookCheckRun(t, dir, `{"cwd":"DIR","stop_hook_active":true}`, "make check"); code != 0 {
		t.Fatal("a stop that follows this hook must be allowed, or the agent loops")
	}
	if code, _ := hookCheckRun(t, dir, `{"cwd":"DIR"}`, "make test"); code != 0 {
		t.Fatal("a passing check lets the agent stop")
	}
	if code, _ := hookCheckRun(t, dir, `{"cwd":"DIR"}`, "rm -rf /"); code != 0 {
		t.Fatal("anything that is not one of Cully's own checks must not run")
	}
}

func TestHookIsNeverWrittenThroughASymbolicLink(t *testing.T) {
	m, repo := hookFixture(t)
	outside := filepath.Join(t.TempDir(), "victim.json")
	os.WriteFile(outside, []byte(`{"keep":true}`), 0o600)
	os.MkdirAll(filepath.Join(repo, ".claude"), 0o700)
	file := filepath.Join(repo, ".claude", "settings.local.json")
	if err := os.Symlink(outside, file); err != nil {
		t.Skip("symlinks unavailable")
	}
	if _, err := m.hookApply(m.hookSuggestionsList()[0].ID); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("a linked settings file must be refused: %v", err)
	}
	if b, _ := os.ReadFile(outside); string(b) != `{"keep":true}` {
		t.Fatalf("the file behind the link was changed: %s", b)
	}
	os.Remove(file)
	backupTarget := filepath.Join(t.TempDir(), "backup-target")
	os.WriteFile(file, []byte(`{}`), 0o600)
	os.Symlink(backupTarget, file+".cully-backup")
	if _, err := m.hookApply(m.hookSuggestionsList()[0].ID); err == nil {
		t.Fatal("a linked backup path must be refused")
	}
	if _, err := os.Stat(backupTarget); err == nil {
		t.Fatal("the backup was written through the link")
	}
	os.Remove(file + ".cully-backup")
	os.Remove(file)
	os.RemoveAll(filepath.Join(repo, ".claude"))
	linkDir := t.TempDir()
	os.Symlink(linkDir, filepath.Join(repo, ".claude"))
	if _, err := m.hookApply(m.hookSuggestionsList()[0].ID); err == nil {
		t.Fatal("a linked .claude folder must be refused")
	}
	if entries, _ := os.ReadDir(linkDir); len(entries) != 0 {
		t.Fatalf("something was written behind the .claude link: %v", entries)
	}
}

func TestHookCheckTimeoutKillsGrandchildrenAndReturns(t *testing.T) {
	old := uiHookCheckLimit
	uiHookCheckLimit = 300 * time.Millisecond
	defer func() { uiHookCheckLimit = old }()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "Makefile"), []byte("slow:\n\t@sleep 8\n"), 0o600)
	start := time.Now()
	done := make(chan int, 1)
	go func() { c, _ := hookCheckRun(t, dir, `{"cwd":"DIR"}`, "make slow"); done <- c }()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("a timed-out check must not block the agent: %d", code)
		}
	case <-time.After(4 * time.Second):
		t.Fatalf("hook-check hung after its time limit (%v): a child kept the output pipe open", time.Since(start))
	}
}

func TestHookCheckEnvDropsCullyCredentials(t *testing.T) {
	got := uiHookCheckEnv([]string{"PATH=/bin", "CULLY_UI_TOKEN=x", "CULLY_TEST_DATABASE_URL=y", "CULLY_SESSION=s", "HOME=/h"})
	if strings.Join(got, ",") != "PATH=/bin,CULLY_SESSION=s,HOME=/h" {
		t.Fatalf("got %v", got)
	}
}

func TestHookCheckTimeoutReturnsWhenADescendantLeftTheGroup(t *testing.T) {
	old := uiHookCheckLimit
	uiHookCheckLimit = 300 * time.Millisecond
	defer func() { uiHookCheckLimit = old }()
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("no setsid")
	}
	dir := t.TempDir()
	done := make(chan int, 1)
	go func() { c, _ := hookCheckRun(t, dir, `{"cwd":"DIR"}`, "setsid sleep 8 & sleep 8"); done <- c }()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("code %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("hung on a descendant outside the process group")
	}
}
