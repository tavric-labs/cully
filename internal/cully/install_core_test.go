package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallCombinedMemorySkill(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	if err := installMemorySkill("codex"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".cully-runtime", "skills", "cully", "SKILL.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"cully status", "cully_log", "cully_recall"} {
		if !strings.Contains(string(data), required) {
			t.Fatalf("combined skill missing %s", required)
		}
	}
	if err := os.WriteFile(path, []byte("user-owned skill"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := installMemorySkill("codex"); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil || string(data) != "user-owned skill" {
		t.Fatal("user-owned skill overwritten")
	}
}

func TestUninstallRemovesOnlyUnchangedManagedSkills(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // the shared skill source lives under HOME/.cully
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	path := filepath.Join(dir, ".cully-runtime", "skills", "cully", "SKILL.md")
	if err := installMemorySkill("codex"); err != nil {
		t.Fatal(err)
	}
	if err := removeManagedMemorySkill("codex"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unchanged managed skill remains: %v", err)
	}
	if err := installMemorySkill("codex"); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("\n# My notes\n"); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := removeManagedMemorySkill("codex"); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(content), "# My notes") {
		t.Fatalf("modified skill was removed or changed: %v", err)
	}
}

func TestSettingsMergePreservesAndDedups(t *testing.T) {
	// existing settings: other keys + foreign Stop hook + old statusLine.
	m := map[string]any{
		"model":       "opus",
		"permissions": map[string]any{"allow": []any{"Bash(ls:*)"}},
		"hooks": map[string]any{
			"Stop": []any{
				map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "/foreign/tool.sh"}}},
			},
		},
	}
	cmd := "'/x/cully' analyze"
	setEventHook(m, "Stop", cmd, "analyze")
	setEventHook(m, "Stop", cmd, "analyze") // twice -> must not duplicate

	stop := toList(m["hooks"].(map[string]any)["Stop"])
	cmds := map[string]int{}
	for _, g := range stop {
		for _, h := range toList(g.(map[string]any)["hooks"]) {
			cmds[h.(map[string]any)["command"].(string)]++
		}
	}
	if cmds["/foreign/tool.sh"] != 1 {
		t.Errorf("foreign hook not preserved: %v", cmds)
	}
	if cmds[scopedHookCommand(cmd)] != 1 {
		t.Errorf("cully hook should appear exactly once, got %d", cmds[scopedHookCommand(cmd)])
	}
	if m["model"] != "opus" {
		t.Error("unrelated key 'model' lost")
	}

	// uninstall removes only ours, keeps foreign + other keys.
	removeEventHook(m, "Stop", cmd, "analyze")
	stop = toList(m["hooks"].(map[string]any)["Stop"])
	if len(stop) != 1 {
		t.Fatalf("want 1 remaining (foreign) group, got %d", len(stop))
	}
	if m["model"] != "opus" {
		t.Error("uninstall dropped unrelated key")
	}
}

func TestSetStopHookReplacesOldCullyPath(t *testing.T) {
	m := map[string]any{
		"hooks": map[string]any{
			"Stop": []any{
				map[string]any{"hooks": []any{
					map[string]any{"type": "command", "command": quote("/old path/cully") + " analyze"},
					map[string]any{"type": "command", "command": "/foreign/tool.sh"},
				}},
			},
		},
	}
	setEventHook(m, "Stop", quote("/new path/o'connor/cully")+" analyze", "analyze")

	stop := toList(m["hooks"].(map[string]any)["Stop"])
	cmds := map[string]int{}
	for _, g := range stop {
		for _, h := range toList(g.(map[string]any)["hooks"]) {
			cmds[h.(map[string]any)["command"].(string)]++
		}
	}
	if cmds[quote("/old path/cully")+" analyze"] != 0 {
		t.Fatalf("old cully hook was not removed: %v", cmds)
	}
	if cmds[scopedHookCommand(quote("/new path/o'connor/cully")+" analyze")] != 1 {
		t.Fatalf("new cully hook missing: %v", cmds)
	}
	if cmds["/foreign/tool.sh"] != 1 {
		t.Fatalf("foreign hook not preserved: %v", cmds)
	}
}

func TestMalformedStopHookReplaced(t *testing.T) {
	m := map[string]any{"hooks": map[string]any{"Stop": map[string]any{"bad": true}}}
	setEventHook(m, "Stop", quote("/x/cully")+" analyze", "analyze")
	stop := toList(m["hooks"].(map[string]any)["Stop"])
	if len(stop) != 1 {
		t.Fatalf("want one hook group, got %#v", stop)
	}
}

func TestInstallCodexAndCursorUserFiles(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // the shared skill source lives under HOME/.cully
	home := t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex-home"))
	t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(home, "cursor-home"))
	if err := os.MkdirAll(CodexConfigDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	const custom = "# My instructions\n\nPreserve my preferences.\n"
	if err := os.WriteFile(codexInstructionsPath(), []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		project := t.TempDir()
		t.Chdir(project)
		if err := installCodex(); err != nil {
			t.Fatal(err)
		}
		if err := installCursor(); err != nil {
			t.Fatal(err)
		}
		for _, agent := range []string{"codex", "cursor"} {
			if err := installMemorySkill(agent); err != nil {
				t.Fatal(err)
			}
		}
		entries, err := os.ReadDir(project)
		if err != nil || len(entries) != 0 {
			t.Fatalf("setup changed project: %v, %v", entries, err)
		}
	}
	agents, err := os.ReadFile(codexInstructionsPath())
	if err != nil {
		t.Fatal(err)
	}
	if string(agents) != custom {
		t.Fatalf("native instructions changed by setup: %s", agents)
	}
	for _, dir := range []string{CodexConfigDir(), CursorConfigDir()} {
		skill, err := os.ReadFile(filepath.Join(dir, ".cully-runtime", "skills", "cully", "SKILL.md"))
		if err != nil || !strings.Contains(string(skill), "cully apply <n> --dry-run") {
			t.Fatalf("runtime skill: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "skills", "cully")); !os.IsNotExist(err) {
			t.Fatalf("native skill directory contains Cully skill: %v", err)
		}
	}
	for _, path := range []string{codexPromptPath(), cursorCommandPath()} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	// Uninstall from another project; it must not create project files.
	project := t.TempDir()
	t.Chdir(project)
	if err := Uninstall("codex", "cursor"); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(project); err != nil || len(entries) != 0 {
		t.Fatalf("uninstall changed project: %v, %v", entries, err)
	}
	agents, err = os.ReadFile(codexInstructionsPath())
	if err != nil || string(agents) != custom {
		t.Fatalf("uninstall lost user guidance: %q, %v", agents, err)
	}
	for _, path := range []string{codexPromptPath(), cursorCommandPath(), filepath.Join(CodexConfigDir(), "skills", "cully", "SKILL.md"), filepath.Join(CursorConfigDir(), "skills", "cully", "SKILL.md")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("managed user file remains: %s: %v", path, err)
		}
	}
}

func TestCodexInstallPreservesExistingPromptAndStatusLine(t *testing.T) {
	dir := t.TempDir()
	codexHome := filepath.Join(dir, "codex-home")
	t.Setenv("CODEX_HOME", codexHome)
	if err := os.MkdirAll(codexHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(codexPromptPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexPromptPath(), []byte("user prompt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	originalConfig := "[tui]\nstatus_line = [\"current-dir\"]\n"
	if err := os.WriteFile(codexConfigPath(), []byte(originalConfig), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := installCodex(); err != nil {
		t.Fatal(err)
	}
	prompt, err := os.ReadFile(codexPromptPath())
	if err != nil || string(prompt) != "user prompt\n" {
		t.Fatalf("existing Codex prompt was overwritten: %v %q", err, prompt)
	}
	config, err := os.ReadFile(codexConfigPath())
	if err != nil || string(config) != originalConfig {
		t.Fatalf("existing Codex status line was overwritten: %v %q", err, config)
	}

	if err := uninstallCodex(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(codexPromptPath()); err != nil {
		t.Fatalf("user-owned prompt should survive uninstall: %v", err)
	}
	config, err = os.ReadFile(codexConfigPath())
	if err != nil || string(config) != originalConfig {
		t.Fatalf("user-owned status line should survive uninstall: %v %q", err, config)
	}
}

func TestDetectedInstallTargets(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(home, ".cursor"))
	t.Setenv("PATH", bin)

	if err := os.MkdirAll(filepath.Join(dir, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# project"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	if got := strings.Join(detectedInstallTargets(), ","); got != "claude" {
		t.Fatalf("empty machine should fall back to claude, got %q", got)
	}

	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(detectedInstallTargets(), ","); got != "codex,cursor" {
		t.Fatalf("should detect installed/configured agents, got %q", got)
	}

	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(detectedInstallTargets(), ","); got != "claude,codex,cursor" {
		t.Fatalf("should preserve stable install order, got %q", got)
	}
}
