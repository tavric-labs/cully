package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	starterskills "github.com/mcp-runtime/cully/skills/starter"
)

func TestTheSetupSkillIsInstalledBesideTheMainSkillAndRemovedWhenUnchanged(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	if err := installMemorySkill("claude"); err != nil {
		t.Fatal(err)
	}
	p := setupSkillPath("claude")
	if filepath.Base(filepath.Dir(p)) != "cully-setup" {
		t.Fatalf("path = %s", p)
	}
	b, err := os.ReadFile(p)
	if err != nil || !strings.Contains(string(b), "name: cully-setup") || !strings.Contains(string(b), "<!-- cully:skill:managed -->") {
		t.Fatalf("the setup skill was not installed: %v %q", err, b)
	}
	for _, bad := range []string{"cat ~/.cully", "--local", "docker system prune\n"} {
		if strings.Contains(string(b), bad+"`") {
			t.Errorf("the skill tells the agent to %q", bad)
		}
	}
	// A skill the user edited is left alone on removal; an unchanged one is removed.
	if err := os.WriteFile(p, append(b, []byte("\nmy note\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = removeManagedMemorySkill("claude")
	if _, err := os.Stat(p); err != nil {
		t.Fatal("an edited setup skill was removed")
	}
	_ = os.WriteFile(p, b, 0o644)
	_ = removeManagedMemorySkill("claude")
	if _, err := os.Stat(p); err == nil {
		t.Fatal("an unchanged setup skill was left behind")
	}
}

func TestSetupInstallsTheSessionsAndStarterSkillsAndUninstallRemovesThem(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	if err := installMemorySkill("claude"); err != nil {
		t.Fatal(err)
	}
	want := append([]string{"cully-sessions"}, starterskills.Names...)
	for _, name := range want {
		p := filepath.Join(runtimeAgentDir("claude"), "skills", name, "SKILL.md")
		b, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(b), "cully:skill:managed") {
			t.Fatalf("%s not installed: %v", name, err)
		}
	}
	// A skill the user edited is theirs: setup leaves it, and uninstall does not delete it.
	edited := filepath.Join(runtimeAgentDir("claude"), "skills", "cully-spec", "SKILL.md")
	if err := os.WriteFile(edited, []byte("---\nname: cully-spec\n---\nmy own version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installMemorySkill("claude"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(edited); !strings.Contains(string(b), "my own version") {
		t.Fatalf("setup overwrote an edited skill: %s", b)
	}
	if err := removeManagedMemorySkill("claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(runtimeAgentDir("claude"), "skills", "cully-verify", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("an untouched skill was left behind: %v", err)
	}
	if _, err := os.Stat(edited); err != nil {
		t.Fatalf("uninstall deleted a skill the user edited: %v", err)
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
