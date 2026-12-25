package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHeadlessCodingSessionsActivateCullyMemory(t *testing.T) {
	for _, tc := range []struct {
		agent, binary string
		args          []string
		active        bool
	}{
		{"claude", "claude", []string{"--print", "review"}, true},
		{"cursor", "cursor-agent", []string{"--print", "review"}, true},
		{"codex", "codex", []string{"exec", "review"}, true},
		{"codex", "codex", []string{"--model", "mcp", "exec", "review"}, true},
		{"claude", "claude", []string{"mcp", "list"}, false},
		{"cursor", "cursor-agent", []string{"models"}, false},
		{"codex", "codex", []string{"exec", "--help"}, false},
		{"claude", "claude", []string{"--model", "mcp", "--print", "review"}, true},
		{"claude", "claude", []string{"--print", "mcp"}, true},
		{"cursor", "cursor-agent", []string{"--mode", "ask", "--print", "models"}, true},
		{"codex", "codex", []string{"--no-alt-screen", "review my code"}, true},
	} {
		t.Run(tc.agent+strings.Join(tc.args, "_"), func(t *testing.T) {
			t.Setenv("CULLY_RUN_ACTIVE", "")
			t.Setenv("CULLY_AGENT", "")
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, tc.binary), []byte("#!/bin/sh\nprintf '%s:%s' \"${CULLY_RUN_ACTIVE:-}\" \"${CULLY_AGENT:-}\"\n"), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			in, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			out, err := os.Create(filepath.Join(dir, "out"))
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			if err := RunAgent(tc.agent, tc.args, in, out, out); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(out.Name())
			if err != nil {
				t.Fatal(err)
			}
			want := ":"
			if tc.active {
				want = "1:" + tc.agent
			}
			if string(data) != want {
				t.Fatalf("activation=%q, want %q", data, want)
			}
			if os.Getenv("CULLY_RUN_ACTIVE") != "" {
				t.Fatal("activation leaked into parent")
			}
		})
	}
}

func TestEveryHarnessStartsWithSkillAndMemoryInstructions(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "cursor"} {
		prompt := continuityPrompt(continuityStart, agent, continuityHookInput{})
		for _, required := range []string{"Before substantive work, read and follow", runtimeSkillPath(agent), "cully_context", "cully_log", "Never save transcripts or secrets"} {
			if !strings.Contains(prompt, required) {
				t.Errorf("%s start guidance missing %q", agent, required)
			}
		}
	}
}
