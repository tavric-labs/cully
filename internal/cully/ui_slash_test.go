package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSlashFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSlashItemsListYourAndProjectCommandsAndSkills(t *testing.T) {
	cfg, codex, repo := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	t.Setenv("CODEX_HOME", codex)
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	writeSlashFile(t, filepath.Join(cfg, "commands", "ship.md"), "ship it")
	writeSlashFile(t, filepath.Join(cfg, "skills", "cully", "SKILL.md"), "---\nname: cully\ndescription: Manage Cully\n---\nbody")
	writeSlashFile(t, filepath.Join(repo, ".claude", "commands", "lint-fix.md"), "fix lint")
	writeSlashFile(t, filepath.Join(codex, "prompts", "review.md"), "review")
	writeSlashFile(t, filepath.Join(codex, "skills", "deploy", "SKILL.md"), "---\nname: deploy\ndescription: Deploy\n---\n")

	m := &uiManager{}
	got := map[string]uiSlashItem{}
	for _, it := range m.slashItems("claude", repo).Items {
		got[it.Name] = it
	}
	if got["/ship"].Insert != "/ship" || got["/ship"].Scope != "yours" || got["/lint-fix"].Scope != "project" {
		t.Fatalf("claude commands = %+v", got)
	}
	if sk := got["cully"]; sk.Kind != "skill" || sk.Insert != "/cully" || sk.Description != "Manage Cully" {
		t.Fatalf("claude skill = %+v", sk)
	}
	cx := map[string]uiSlashItem{}
	for _, it := range m.slashItems("codex", "").Items {
		cx[it.Name] = it
	}
	if cx["/prompts:review"].Insert != "/prompts:review" || !strings.HasPrefix(cx["deploy"].Insert, "Use the deploy skill") {
		t.Fatalf("codex items = %+v", cx)
	}
	// Project items sort before your own.
	if first := m.slashItems("claude", repo).Items[0]; first.Scope != "project" {
		t.Fatalf("project items do not come first: %+v", first)
	}
}

func TestSlashItemsUseWhatClaudeReported(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	writeSlashFile(t, filepath.Join(cfg, "skills", "review", "SKILL.md"), "---\nname: review\ndescription: Review code\n---\n")
	m := &uiManager{initNames: &uiInitNames{Commands: []string{"/review", "/mcp__cully__brief"}}}
	kinds, n := map[string]string{}, 0
	for _, it := range m.slashItems("claude", "").Items {
		kinds[it.Name] = it.Kind
		if it.Insert == "/review" {
			n++
		}
	}
	if n != 1 || kinds["review"] != "skill" {
		t.Fatalf("a skill that Claude also reports as a command is listed %d times: %v", n, kinds)
	}
	delete(kinds, "review")
	kinds["/review"] = "command"
	if kinds["/review"] != "command" || kinds["/mcp__cully__brief"] != "mcp" {
		t.Fatalf("kinds = %v", kinds)
	}
}

func TestEffortIsCheckedAgainstTheHarness(t *testing.T) {
	for _, tc := range []struct {
		effort, harness string
		ok              bool
	}{
		{"", "codex", true}, {"high", "claude", true}, {" XHigh ", "claude", true}, {"max", "claude", true},
		{"extreme", "claude", false}, {"high", "codex", false}, {"low", "cursor", false},
	} {
		req := uiStartRequest{Effort: tc.effort, Harness: tc.harness}
		if err := uiCheckEffort(&req); (err == nil) != tc.ok {
			t.Errorf("effort %q on %q: err = %v, want ok = %v", tc.effort, tc.harness, err, tc.ok)
		}
	}
}

func TestSlashItemsListCodexSharedProjectSkills(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	repo := t.TempDir()
	writeSlashFile(t, filepath.Join(repo, ".agents", "skills", "shared", "SKILL.md"), "---\nname: shared\ndescription: Shared skill\n---\n")
	m := &uiManager{}
	for _, it := range m.slashItems("codex", repo).Items {
		if it.Name == "shared" && it.Scope == "project" {
			return
		}
	}
	t.Fatal("the .agents/skills skill is not listed for Codex")
}

func TestSlashItemsNoteSaysCodexAndCursorInsertPlainText(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	m := &uiManager{}
	for _, agent := range []string{"codex", "cursor"} {
		if n := m.slashItems(agent, "").Note; !strings.Contains(n, "plain") {
			t.Errorf("%s note does not say entries are inserted as plain text: %q", agent, n)
		}
	}
}
