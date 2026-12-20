package cully

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTeamParseReply(t *testing.T) {
	r := parseTeamReply("OUT_OF_SCOPE|Sec\nnot mine")
	if !r.Declined || r.Owner != "sec" || r.Text != "not mine" {
		t.Fatalf("%+v", r)
	}
	if r := parseTeamReply("OUT_OF_SCOPE|none"); !r.Declined || r.Owner != "" {
		t.Fatalf("%+v", r)
	}
	r = parseTeamReply("STANCE|db|use sqlite\nhello")
	if r.Declined || !strings.HasPrefix(r.Text, "STANCE|db") {
		t.Fatalf("%+v", r)
	}
	long := parseTeamReply(strings.Repeat("x", teamMaxReplyChars*2))
	if len([]rune(long.Text)) > teamMaxReplyChars {
		t.Fatal("not truncated")
	}
}

func TestTeamPromptContents(t *testing.T) {
	roster := []Teammate{{Name: "a", Role: "r", Responsibility: "x", Memory: "none"}, {Name: "sec", Role: "security", Responsibility: "auth"}}
	p := teamPrompt(roster[0], roster, "q?", "sig=1")
	for _, want := range []string{"read-only", "OUT_OF_SCOPE|", "STANCE|", "@sec", "do not read memory", "never raw prompts"} {
		if !strings.Contains(strings.ToLower(p), strings.ToLower(want)) {
			t.Errorf("missing %q", want)
		}
	}
	roster[0].Memory = "task"
	if !strings.Contains(teamPrompt(roster[0], roster, "q", "s"), "cully_context") {
		t.Error("task memory should allow cully_context")
	}
}

func TestTeamRunTeammate(t *testing.T) {
	var gotAgent, gotProbe string
	old := teamAgentRun
	defer func() { teamAgentRun = old }()
	teamAgentRun = func(_ context.Context, agent, _ string, opts advisorRunOptions, _ string) (string, error) {
		gotAgent, gotProbe = agent, opts.ProbeSession
		if opts.Research {
			t.Error("research must be off")
		}
		return "fine", nil
	}
	r := runTeammate(context.Background(), Teammate{Name: "a"}, "/tmp", "q", "agent=codex")
	if r.Text != "fine" || gotAgent != "codex" || gotProbe == "" {
		t.Fatalf("%+v %s %s", r, gotAgent, gotProbe)
	}
	runTeammate(context.Background(), Teammate{Name: "a", Agent: "cursor"}, "/tmp", "q", "agent=codex")
	if gotAgent != "cursor" {
		t.Fatal(gotAgent)
	}
	teamAgentRun = func(context.Context, string, string, advisorRunOptions, string) (string, error) {
		return "secret stderr", &advisorProcessError{Agent: "x", Reason: "timed out", Cause: errors.New("secret")}
	}
	r = runTeammate(context.Background(), Teammate{Name: "a"}, "/tmp", "q", "")
	if r.Error != "timed out" || r.Text != "" {
		t.Fatalf("%+v", r)
	}
	teamAgentRun = func(context.Context, string, string, advisorRunOptions, string) (string, error) {
		return "", exec.ErrNotFound
	}
	if r = runTeammate(context.Background(), Teammate{Name: "a"}, "/tmp", "q", ""); r.Error != "agent executable missing" {
		t.Fatalf("%+v", r)
	}
}

func TestTeamNewRunnerAdmission(t *testing.T) {
	var calls int32
	old := teamAgentRun
	defer func() { teamAgentRun = old }()
	teamAgentRun = func(context.Context, string, string, advisorRunOptions, string) (string, error) {
		atomic.AddInt32(&calls, 1)
		return "ok", nil
	}
	run := newTeamRunner("/tmp", func(t Teammate, _ time.Time) string {
		if t.Name == "b" {
			return "hourly limit"
		}
		return ""
	})
	if r := run(context.Background(), Teammate{Name: "p", Paused: true}, "q", ""); r.Skipped != "paused" {
		t.Fatalf("%+v", r)
	}
	if r := run(context.Background(), Teammate{Name: "b"}, "q", ""); r.Skipped != "hourly limit" {
		t.Fatalf("%+v", r)
	}
	if r := run(context.Background(), Teammate{Name: "a"}, "q", ""); r.Text != "ok" {
		t.Fatalf("%+v", r)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestTeamMemoryNoneStripsTools(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	root := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", root)
	t.Setenv("CODEX_HOME", root)
	if err := os.WriteFile(filepath.Join(root, ".mcp.json"), []byte(`{"mcpServers":{"cully":{"command":"memory-client"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte("[mcp_servers.cully]\nurl=\"https://example.org/cully\"\n[mcp_servers.other]\ncommand=\"x\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var seen advisorRunOptions
	old := teamAgentRun
	defer func() { teamAgentRun = old }()
	teamAgentRun = func(_ context.Context, _, _ string, opts advisorRunOptions, _ string) (string, error) {
		seen = opts
		return "ok", nil
	}
	runTeammate(context.Background(), Teammate{Name: "a", Memory: "none"}, root, "q", "agent=claude")
	if !seen.NoMemory || !seen.NoWorkflowContext || seen.Research || seen.ProbeSession == "" {
		t.Fatalf("%+v", seen)
	}
	runTeammate(context.Background(), Teammate{Name: "a", Memory: "task"}, root, "q", "agent=claude")
	if seen.NoMemory || !seen.NoWorkflowContext {
		t.Fatalf("%+v", seen)
	}

	// Claude: no cully tools and an empty MCP server set.
	_, args, cleanup, err := advisorInvocation("claude", root, advisorRunOptions{ProbeSession: teamProbeSession, NoMemory: true})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "mcp__cully__") {
		t.Fatal(joined)
	}
	cfg := args[len(args)-1]
	data, _ := os.ReadFile(cfg)
	cleanup()
	if strings.Contains(string(data), "memory-client") || !strings.Contains(string(data), `"mcpServers":{}`) {
		t.Fatal(string(data))
	}
	// Claude with task memory keeps read tools but never the write tool.
	_, args, cleanup, err = advisorInvocation("claude", root, advisorRunOptions{ProbeSession: teamProbeSession})
	if err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(args[len(args)-1])
	cleanup()
	joined = strings.Join(args, " ")
	if !strings.Contains(joined, "mcp__cully__cully_context") || strings.Contains(joined, "optimization_save") || !strings.Contains(string(data), "memory-client") {
		t.Fatal(joined, string(data))
	}
	// Codex: every configured server disabled.
	_, args, cleanup, err = advisorInvocation("codex", root, advisorRunOptions{ProbeSession: teamProbeSession, NoMemory: true})
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	joined = strings.Join(args, " ")
	if !strings.Contains(joined, "mcp_servers.cully.enabled=false") || !strings.Contains(joined, "mcp_servers.other.enabled=false") || strings.Contains(joined, "enabled_tools") {
		t.Fatal(joined)
	}
}

func TestTeammatePromptOmitsWorkflowContextButAdvisorKeepsIt(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	t.Setenv("PATH", root)
	home := t.TempDir()
	t.Setenv("HOME", home)
	skill := filepath.Join(home, ".cully", "skills", "dev-workflow-rules")
	if err := os.MkdirAll(skill, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("PRIVATE-WORKFLOW-MARKER prefers tabs\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cursor-agent"), []byte("#!/bin/sh\nfor a; do last=\"$a\"; done\nprintf '%s' \"$last\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	marker := "PRIVATE-WORKFLOW-MARKER"
	team, err := runAdvisorAgentOptions(context.Background(), "cursor", root, advisorRunOptions{ProbeSession: teamProbeSession, NoWorkflowContext: true, NoMemory: true}, "hello")
	if err != nil || strings.Contains(team, marker) {
		t.Fatal(team, err)
	}
	normal, err := runAdvisorAgentContext(context.Background(), "cursor", root, false, "hello")
	if err != nil || !strings.Contains(normal, marker) {
		t.Fatal(normal, err)
	}
}

func TestCursorAdvisorTrustsOnlyFoldersWithoutPrograms(t *testing.T) {
	plain := t.TempDir()
	_, args, cleanup, err := advisorInvocation("cursor", plain, advisorRunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	if !slices.Contains(args, "--trust") || !slices.Contains(args, "ask") {
		t.Fatalf("plain folder should be trusted in ask mode: %v", args)
	}
	risky := t.TempDir()
	if err := os.MkdirAll(filepath.Join(risky, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(risky, ".cursor", "hooks.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, args, cleanup, _ = advisorInvocation("cursor", risky, advisorRunOptions{})
	cleanup()
	if slices.Contains(args, "--trust") {
		t.Fatalf("a folder that can start programs must not be auto-trusted: %v", args)
	}
}

func TestTeamStanceOnlyReplyIsEmpty(t *testing.T) {
	if _, _, body := splitStance(parseTeamReply("STANCE|db|use sqlite").Text); body != "" {
		t.Fatalf("body %q", body)
	}
	roster := []Teammate{{Name: "a"}}
	run := func(_ context.Context, tm Teammate, _, _ string) TeamReply {
		return TeamReply{Teammate: tm.Name, Text: "STANCE|db|use sqlite"}
	}
	disc := routeTeam(context.Background(), roster, "q?", "sig", run)
	if len(disc.Replies) != 1 || disc.Replies[0].Error != "empty reply" || disc.Replies[0].Text != "" {
		t.Fatalf("%+v", disc.Replies)
	}
}
