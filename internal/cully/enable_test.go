package cully

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func enableTestHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(home, ".cursor"))
}

func TestEnableAgentsRepairsAllHarnessesWithoutStartingServices(t *testing.T) {
	enableTestHome(t)
	var output bytes.Buffer
	if err := RunEnable(&output, []string{"agents", "--agent", "all"}); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"claude", "codex", "cursor"} {
		if !fileExists(runtimeSkillPath(agent)) {
			t.Fatalf("%s missing skill", agent)
		}
	}
	if err := os.Remove(runtimeSkillPath("cursor")); err != nil {
		t.Fatal(err)
	}
	if err := RunEnable(&output, []string{"agents", "--agent", "all"}); err != nil {
		t.Fatal(err)
	}
	if !fileExists(runtimeSkillPath("cursor")) {
		t.Fatal("missing component was not repaired")
	}
	if !strings.Contains(output.String(), "not verified") {
		t.Fatal("must distinguish configuration from authenticated MCP access")
	}
	if fileExists(nativeMemoryMarker()) {
		t.Fatal("repair unexpectedly enabled native sessions")
	}
}

func TestEnableMemoryRegistersAllAndPreservesConflictingConfig(t *testing.T) {
	enableTestHome(t)
	var output bytes.Buffer
	if err := RunEnable(&output, []string{"memory", "--agent", "all", "--local"}); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"claude", "codex", "cursor"} {
		c, err := MCPConflictFor(agent, "https://different.invalid/mcp")
		if err != nil || c == nil {
			t.Fatalf("%s has no registered local MCP: %+v %v", agent, c, err)
		}
	}
	if err := RunEnable(&output, []string{"memory", "--agent", "all", "--mcp-url", "https://different.invalid/mcp"}); err == nil {
		t.Fatal("conflicting MCP overwritten")
	}
}

func TestEnableRejectsInvalidOptionsBeforeWriting(t *testing.T) {
	for _, args := range [][]string{
		{"memory"}, {"memory", "--local", "--mcp-url", "https://example.invalid/mcp"},
		{"agents", "--mcp-url", "https://example.invalid/mcp"}, {"agents", "--agent", "unknown"},
		{"unknown"}, {"agents", "extra"}, {"advisor", "--agent", "all"},
		{"agents", "--agent="},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			enableTestHome(t)
			var output bytes.Buffer
			if err := RunEnable(&output, args); err == nil {
				t.Fatalf("accepted %v", args)
			}
			if fileExists(runtimeSkillPath("claude")) || fileExists(nativeMemoryMarker()) {
				t.Fatal("invalid input mutated installation")
			}
		})
	}
}

func TestEnableNativeMemoryIsExplicitAndRefreshesAllStartHooks(t *testing.T) {
	enableTestHome(t)
	var output bytes.Buffer
	if err := RunEnable(&output, []string{"native-memory", "--agent", "all"}); err != nil {
		t.Fatal(err)
	}
	if !nativeMemoryEnabled() {
		t.Fatal("native memory choice not saved")
	}
	var skillReport bytes.Buffer
	reportSkillLocation(&skillReport, "cursor", runtimeSkillPath("cursor"))
	if !strings.Contains(skillReport.String(), "native session-start hook") || strings.Contains(skillReport.String(), "will not see") {
		t.Fatalf("native memory guidance misreported: %s", skillReport.String())
	}
	for _, path := range []string{filepath.Join(ConfigDir(), "settings.json"), filepath.Join(CodexConfigDir(), "hooks.json"), filepath.Join(CursorConfigDir(), "hooks.json")} {
		starts := 0
		walkHookCommands(readJSON(t, path), func(command string) {
			if strings.Contains(command, " continuity ") && strings.HasSuffix(command, " start") {
				starts++
				if strings.HasPrefix(command, "if [") {
					t.Errorf("native start hook still gated: %s", path)
				}
			}
		})
		if starts == 0 {
			t.Errorf("no start hook in %s", path)
		}
	}
}
