package cully

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestLocalMemoryCommandsShareRecordsAcrossInvocations(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Setenv("USER", "local-cli-test")
	t.Setenv("CULLY_MCP_TOKEN", "unused")
	var out bytes.Buffer
	run := func(command, input string) string {
		t.Helper()
		out.Reset()
		if err := RunMemory(&out, strings.NewReader(input), []string{command}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := run("log", `{"summary":"Reviewed sqlite transport","assistant":"codex"}`); !strings.Contains(got, "Reviewed sqlite transport") {
		t.Fatal(got)
	}
	if got := run("context", `{"query":"sqlite transport","limit":3}`); !strings.Contains(got, "Reviewed sqlite transport") {
		t.Fatal(got)
	}
	t.Setenv("USER", "different-owner")
	if got := run("recent", `{"limit":3}`); strings.Contains(got, "Reviewed sqlite transport") {
		t.Fatal("another owner's entry was visible")
	}
}

func TestLocalMemoryRejectsUnknownFieldsBeforeWriting(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	for _, input := range []string{
		`{"summary":"Must not be saved","assistant":"codex","owner":"someone-else"}`,
		`{"summary":"Must not be saved","assistant":"codex"} {}`,
		`null`,
	} {
		if err := RunMemory(&bytes.Buffer{}, strings.NewReader(input), []string{"log"}); err == nil {
			t.Fatalf("accepted invalid input %q", input)
		}
	}
}

func TestLocalMemoryContinuityUsesCLI(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	if err := setLocalMemoryCLI(true); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"claude", "codex", "cursor"} {
		prompt := continuityPrompt(continuityStart, agent, continuityHookInput{SessionID: "example"})
		if !strings.Contains(prompt, "cully memory context") || !strings.Contains(prompt, "cully memory log") ||
			strings.Contains(prompt, "cully_context") || !strings.Contains(prompt, "agent_session_id") {
			t.Errorf("%s emitted unexpected prompt %q", agent, prompt)
		}
	}
}

func TestEnableCLIMemoryRemovesManagedStdioOnly(t *testing.T) {
	enableTestHome(t)
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	var out bytes.Buffer
	if err := RunEnable(&out, []string{"memory", "--local", "--agent", "all"}); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"claude", "codex", "cursor"} {
		if err := AddMCP(io.Discard, agent, "https://elsewhere.invalid/mcp", false); err == nil {
			t.Fatalf("%s did not have an existing Cully registration", agent)
		}
	}
	if err := RunEnable(&out, []string{"memory", "--local", "--no-mcp", "--agent", "all"}); err != nil {
		t.Fatal(err)
	}
	if !LocalMemoryCLIEnabled() {
		t.Fatal("CLI choice was not saved")
	}
	for _, agent := range []string{"claude", "codex", "cursor"} {
		spec, _ := lookupAgentSpec(agent)
		if _, _, present, err := cullyMCPEntry(spec); present || err != nil {
			t.Fatalf("%s still has a Cully MCP registration: %v", agent, err)
		}
	}
	if err := RunEnable(&out, []string{"agents", "--agent", "all"}); err != nil || !LocalMemoryCLIEnabled() {
		t.Fatalf("repair lost the CLI choice: %v", err)
	}
	if err := RunEnable(&out, []string{"memory", "--local", "--agent", "all"}); err != nil || LocalMemoryCLIEnabled() {
		t.Fatalf("explicit switch back to stdio failed: %v", err)
	}
}

func TestEnableCLIMemoryRefusesHostedRegistration(t *testing.T) {
	enableTestHome(t)
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	const endpoint = "https://hosted.invalid/mcp"
	if err := AddMCP(io.Discard, "cursor", endpoint, false); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := RunEnable(&out, []string{"memory", "--local", "--no-mcp", "--agent", "all"}); err == nil {
		t.Fatal("overwrote a hosted connection")
	}
	if LocalMemoryCLIEnabled() || fileExists(runtimeSkillPath("claude")) {
		t.Fatal("setup changed other agent settings before detecting the conflict")
	}
	if conflict, err := MCPConflictFor("cursor", endpoint); conflict != nil || err != nil {
		t.Fatalf("hosted registration was changed: %v %v", conflict, err)
	}
}
