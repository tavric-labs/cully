package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupInstallsOnlyTheCullySkillAndRetiresTheOthers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	// An earlier release installed these beside cully, each a link to one source under ~/.cully/skills.
	for _, name := range retiredSkills {
		src := filepath.Join(home, ".cully", "skills", name, "SKILL.md")
		if _, err := writeOwnedFile(src, managedSkillMarker, "old "+name+"\n"+managedSkillMarker+"\n"); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(runtimeAgentDir("claude"), "skills", name)
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Dir(src), link); err != nil {
			t.Fatal(err)
		}
	}
	// A copy the user wrote under a retired name is theirs.
	mine := filepath.Join(runtimeAgentDir("codex"), "skills", "cully-spec", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, []byte("---\nname: cully-spec\n---\nmy own version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installMemorySkill("claude"); err != nil {
		t.Fatal(err)
	}
	if err := installMemorySkill("codex"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(runtimeSkillPath("claude"))
	if err != nil || !strings.Contains(string(b), "name: cully") || !strings.Contains(string(b), "<!-- cully:skill:managed -->") {
		t.Fatalf("the cully skill was not installed: %v", err)
	}
	for _, name := range retiredSkills {
		if _, err := os.Lstat(filepath.Join(runtimeAgentDir("claude"), "skills", name)); !os.IsNotExist(err) {
			t.Errorf("retired skill %s is still installed: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(home, ".cully", "skills", name)); !os.IsNotExist(err) {
			t.Errorf("retired skill source %s is still on disk: %v", name, err)
		}
	}
	if got, _ := os.ReadFile(mine); !strings.Contains(string(got), "my own version") {
		t.Fatalf("a skill the user wrote was removed: %q", got)
	}
	// Exactly one skill is installed for the harness.
	entries, _ := os.ReadDir(filepath.Join(runtimeAgentDir("claude"), "skills"))
	if len(entries) != 1 || entries[0].Name() != "cully" {
		t.Fatalf("skills installed for claude = %v, want only cully", entries)
	}
	if err := removeManagedMemorySkill("claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(runtimeSkillPath("claude")); !os.IsNotExist(err) {
		t.Fatalf("uninstall left the cully skill: %v", err)
	}
}

func TestSetGuardHookIsIdempotentForAnyBinaryName(t *testing.T) {
	m := map[string]any{}
	setGuardHook(m, "/opt/tools/agent-helper", "claude", "Read|Bash")
	setGuardHook(m, "/opt/tools/agent-helper", "claude", "Read|Bash")
	if got := toList(m["hooks"].(map[string]any)["PreToolUse"]); len(got) != 1 {
		t.Fatalf("guard hooks after two installs = %d, want 1", len(got))
	}
}

func TestBackupKeepsTheEarlierCopyWhenRunTwiceInOneSecond(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(path, []byte("original"), 0o644)
	if err := backup(path); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, []byte("changed"), 0o644)
	if err := backup(path); err != nil {
		t.Fatal(err)
	}
	baks, _ := filepath.Glob(path + ".bak.*")
	if len(baks) == 0 {
		t.Fatal("no backup")
	}
	for _, b := range baks {
		if got, _ := os.ReadFile(b); string(got) != "original" {
			// a second-boundary crossing gives a second file, which may hold the changed copy; the first must still be the original
			continue
		}
		return
	}
	t.Fatal("the original content was lost from the backups")
}

func TestBackupKeepsTheSourceFilePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"env":{"K":"v"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := backup(path); err != nil {
		t.Fatal(err)
	}
	baks, _ := filepath.Glob(path + ".bak.*")
	if len(baks) != 1 {
		t.Fatalf("backups = %v", baks)
	}
	fi, err := os.Stat(baks[0])
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("backup mode = %o, want no group/other access like the 0600 source", fi.Mode().Perm())
	}
}

func isolateAgentHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(home, ".cursor"))
	t.Setenv("CULLY_STATE_DIR", filepath.Join(home, "state"))
	return home
}

func TestInstallChecksTheMCPEntryBeforeWritingAnyHooks(t *testing.T) {
	home := isolateAgentHome(t)
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", ".claude.json"), []byte(`{"mcpServers":{"cully":{"command":"/other/cully","args":["mcp","serve"],"type":"stdio"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := installAgents("stdio:/new/cully", false, "claude")
	if err == nil || !strings.Contains(err.Error(), "different cully server") {
		t.Fatalf("err = %v", err)
	}
	for _, p := range []string{filepath.Join(home, ".claude", "settings.json"), filepath.Join(home, ".claude", "skills")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s was written although the MCP entry check fails", p)
		}
	}
}

func TestInstallRejectsAnInvalidCodexConfigBeforeWritingAnything(t *testing.T) {
	home := isolateAgentHome(t)
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("[mcp_servers\nbroken ="), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"stdio:/new/cully", ""} {
		if err := installAgents(endpoint, false, "codex"); err == nil {
			t.Fatalf("endpoint %q: invalid config.toml was accepted", endpoint)
		}
	}
	for _, p := range []string{filepath.Join(home, ".codex", "hooks.json"), filepath.Join(home, ".codex", "skills")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s was written next to an invalid config.toml", p)
		}
	}
}

func TestInstallBacksUpSettingsOnlyWhenTheyChange(t *testing.T) {
	home := isolateAgentHome(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := installClaude(); err != nil {
		t.Fatal(err)
	}
	baks, _ := filepath.Glob(settings + ".bak.*")
	if len(baks) != 1 {
		t.Fatalf("a changing install must back up: %v", baks)
	}
	for _, b := range baks {
		os.Remove(b)
	}
	if err := installClaude(); err != nil {
		t.Fatal(err)
	}
	if baks, _ := filepath.Glob(settings + ".bak.*"); len(baks) != 0 {
		t.Fatalf("an unchanged rerun left backups: %v", baks)
	}
}

func TestInstallWithNoDetectedAgentCreatesNothing(t *testing.T) {
	home := isolateAgentHome(t)
	t.Setenv("PATH", t.TempDir())
	if err := installAgents("stdio:/new/cully", false); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{".claude", ".claude.json", ".codex", ".cursor"} {
		if _, err := os.Stat(filepath.Join(home, p)); err == nil {
			t.Fatalf("%s was created with no agent installed", p)
		}
	}
}
