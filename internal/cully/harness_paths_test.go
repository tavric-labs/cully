package cully

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestHarnessPathsTable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "c"))
	t.Setenv("CODEX_HOME", filepath.Join(home, "x"))
	t.Setenv("CURSOR_HOME", filepath.Join(home, "u"))
	t.Setenv("CURSOR_CONFIG_DIR", "")
	repo := "/repo"
	want := map[string][]string{
		"claude": {filepath.Join(home, "c", "skills"), "/repo/.claude/skills"},
		"codex":  {filepath.Join(home, "x", "skills"), filepath.Join(home, ".agents", "skills"), "/repo/.codex/skills", "/repo/.agents/skills"},
		"cursor": {filepath.Join(home, "u", "skills"), "/repo/.cursor/skills"},
	}
	for agent, dirs := range want {
		var got []string
		for _, r := range harnessPathsFor(agent, repo).SkillRoots {
			got = append(got, r.Dir)
		}
		if strings.Join(got, "|") != strings.Join(dirs, "|") {
			t.Errorf("%s roots = %v, want %v", agent, got, dirs)
		}
	}
	if r := harnessPathsFor("cursor", repo).RuleDirs; len(r) != 1 || r[0] != "/repo/.cursor/rules" {
		t.Errorf("cursor rules = %v", r)
	}
	if !harnessSeesSkill("codex", filepath.Join(home, ".agents", "skills", "cully", "SKILL.md")) {
		t.Error("codex should see ~/.agents/skills")
	}
	if harnessSeesSkill("claude", filepath.Join(home, "c", ".cully-runtime", "skills", "cully", "SKILL.md")) {
		t.Error("runtime folder is not scanned")
	}
}

func TestReportSkillLocationWarns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	var b bytes.Buffer
	reportSkillLocation(&b, "claude", filepath.Join(home, ".cully-runtime", "skills", "cully", "SKILL.md"))
	out := b.String()
	if !strings.Contains(out, "installed at") || !strings.Contains(out, "Warning") || !strings.Contains(out, filepath.Join(home, "skills", "cully", "SKILL.md")) {
		t.Errorf("output: %s", out)
	}
	b.Reset()
	reportSkillLocation(&b, "claude", filepath.Join(home, "skills", "cully", "SKILL.md"))
	if strings.Contains(b.String(), "Warning") {
		t.Errorf("unexpected warning: %s", b.String())
	}
}
