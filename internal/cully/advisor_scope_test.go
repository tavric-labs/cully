package cully

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAdvisorCapabilitiesStayWithinHarness(t *testing.T) {
	root, project := t.TempDir(), t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(root, ".codex"))
	t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(root, ".cursor"))
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, agent := range []string{"claude", "codex", "cursor"} {
		write(filepath.Join(root, "."+agent, "skills", agent+"-skill", "SKILL.md"), "skill")
		write(filepath.Join(project, "."+agent, "agents", agent+"-reviewer", "agent.md"), "agent")
		write(filepath.Join(root, "."+agent, "skills", agent+"-plugin", ".claude-plugin", "plugin.json"), `{}`)
	}
	write(filepath.Join(project, ".mcp.json"), `{"mcpServers":{"claude-mcp":{}}}`)
	write(filepath.Join(root, ".codex", "config.toml"), "[mcp_servers.codex-mcp]\ncommand='example'\n[mcp_servers.disabled-mcp]\nenabled=false\n")
	write(filepath.Join(root, ".cursor", "mcp.json"), `{"mcpServers":{"cursor-mcp":{}}}`)
	write(filepath.Join(sharedSkillRoot(project), "shared-skill", "SKILL.md"), "shared")
	for _, agent := range []string{"claude", "codex", "cursor", "custom-agent"} {
		sig := advisorSignals(toolStats{}, sessionView{Agent: agent, Project: project})
		if agent == "claude" {
			// The richer Claude transcript collector must use the same scope.
			sig += gatherSignals(stopInput{Cwd: project}, 1)
		}
		for _, other := range []string{"claude", "codex", "cursor"} {
			for _, capability := range []string{"skill", "reviewer", "plugin", "mcp"} {
				if other != agent && strings.Contains(sig, other+"-"+capability) {
					t.Errorf("%s received %s capability %s:\n%s", agent, other, capability, sig)
				}
			}
		}
		if agent != "custom-agent" && (!strings.Contains(sig, agent+"-skill") || !strings.Contains(sig, agent+"-mcp") || !strings.Contains(sig, "shared-skill")) {
			t.Errorf("%s lost own/shared capabilities:\n%s", agent, sig)
		}
		if strings.Contains(sig, "disabled-mcp") {
			t.Errorf("%s received disabled MCP capability", agent)
		}
	}
}

func TestAdvisorLocalAdviceNamesInvokedHarness(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "cursor", "custom-agent"} {
		got := strings.Join(statsAdviceWithStatus(toolStats{}, sessionView{Agent: agent}), "\n")
		if !strings.Contains(got, "Awaiting "+agentDisplayName(agent)+" tool signals") {
			t.Errorf("%s: %s", agent, got)
		}
	}
}

func TestCodexBindingIgnoresOtherHarnessPanes(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	cwd := t.TempDir()
	for _, agent := range []string{"claude", "cursor"} {
		if err := registerPane(agent+"-pane", cwd, agent); err != nil {
			t.Fatal(err)
		}
	}
	bindPane(cwd, "codex-thread")
	for _, agent := range []string{"claude", "cursor"} {
		if _, err := os.Stat(paneBindingFile(agent + "-pane")); !os.IsNotExist(err) {
			t.Fatalf("Codex bound to %s: %v", agent, err)
		}
	}
	if err := registerPane("codex-pane", cwd, "codex"); err != nil {
		t.Fatal(err)
	}
	bindPane(cwd, "codex-thread")
	if got := activePaneSession(cwd, "codex-thread"); got != "codex-pane" {
		t.Fatalf("Codex binding with other harnesses open = %q", got)
	}
	RunSignalHook(strings.NewReader(fmt.Sprintf(`{"cwd":%q,"session_id":"codex-thread","tool_name":"Bash","tool_input":{"command":"rg example"}}`, cwd)))
	if got := readToolStats("codex-pane").Searches; got != 1 {
		t.Fatalf("Codex event was not routed to its own pane: %d", got)
	}
	if got := readToolStats("claude-pane").Tools; got != 0 {
		t.Fatalf("Codex event reached Claude pane: %d", got)
	}
}

func TestHooksIgnoreOtherHarnessInsideWrappedSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CULLY_PANE_SESSION", "claude-pane")
	t.Setenv("CULLY_AGENT", "claude")
	RunPaneSignalHook("codex", strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"go test ./..."}}`))
	RunContinuityHook("codex", "turn", strings.NewReader(`{"session_id":"foreign-thread"}`), io.Discard)
	if got := readToolStats("claude-pane").Tools; got != 0 {
		t.Fatalf("foreign hook changed foreground counters: %d", got)
	}
	dispatchAdvisor("agent=codex\n", "claude-pane", t.TempDir())
	if _, err := os.Stat(sessionSignalsFile("claude-pane")); !os.IsNotExist(err) {
		t.Fatalf("foreign harness queued advisor work: %v", err)
	}
	RunPaneSignalHook("claude", strings.NewReader(`{"tool_name":"Read"}`))
	if got := readToolStats("claude-pane").Tools; got != 1 {
		t.Fatalf("active harness hook was discarded: %d", got)
	}
}

func TestAdvisorReportsRejectForeignAndLegacyAdvice(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	const session = "scope"
	for _, reportAgent := range []string{"", "codex", "claude"} {
		report := suggestionReport{sessionStamp: sessionStamp{session, "/project"}, Agent: reportAgent, Lines: []string{
			"ADV|Use Codex exec for this task.", "ADV|Use the Claude Code hooks.", "CAUT|Run a focused check.",
		}}
		data, _ := json.Marshal(report)
		if err := os.WriteFile(sessionReportFile(session), data, 0o600); err != nil {
			t.Fatal(err)
		}
		got := readSuggestionsLimit(session, maxReportLines, "claude")
		if reportAgent != "claude" && len(got) != 0 {
			t.Fatalf("%q report leaked into Claude: %v", reportAgent, got)
		}
		if reportAgent == "claude" && (len(got) != 2 || strings.Contains(strings.Join(got, "\n"), "Codex")) {
			t.Fatalf("mixed report advice was not filtered: %v", got)
		}
	}
	// Foreground CLI readers use the launcher identity as well.
	t.Setenv("CULLY_AGENT", "codex")
	if got := readSuggestions(session); len(got) != 0 {
		t.Fatalf("Claude report reached Codex CLI: %v", got)
	}
	for _, agent := range []string{"claude", "codex", "cursor"} {
		incoming := []classifiedSuggestion{
			{Level: AlertAdv, Text: "Audit Codex hooks."},
			{Level: AlertAdv, Text: "Audit Claude Code hooks."},
			{Level: AlertAdv, Text: "Audit Cursor hooks."},
			{Level: AlertCaut, Text: "Run a focused check."},
		}
		mergeSuggestions(session+agent, "/project", incoming, agent)
		got := readSuggestionsLimit(session+agent, maxReportLines, agent)
		if len(got) != 2 || !strings.Contains(strings.Join(got, "\n"), agentDisplayName(agent)) {
			t.Fatalf("%s merged report = %v", agent, got)
		}
	}
}

func TestAdvisorPanelIgnoresForeignAnalysisStatus(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	writeSnapshot("panel", cullySnapshot{AdvisorAgent: "codex", AdvisorAt: time.Now().UTC().Format(time.RFC3339), AdvisorOK: true})
	got := strings.Join(combinedAdvice("panel", toolStats{}, sessionView{Agent: "claude"}), "\n")
	if strings.Contains(strings.ToLower(got), "codex") || !strings.Contains(got, "Awaiting Claude") {
		t.Fatalf("Claude panel used foreign status: %s", got)
	}
}

func TestClaudeWorkerDiscardsCodexAdviceAndRetainedFixes(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	root := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", root)
	t.Setenv("PATH", root)
	t.Setenv("CULLY_DISCOVERY", "off")
	script := "#!/bin/sh\n/bin/cat >/dev/null\nprintf 'ADV|🔎 Use Codex exec for this task.\\nCAUT|🔎 Inspect the repeated failure.\\n'\n"
	if err := os.WriteFile(filepath.Join(root, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	const session = "claude-worker"
	if err := writeReportLines(session, root, []string{"ADV|Audit Codex hooks."}, "codex"); err != nil {
		t.Fatal(err)
	}
	path := sessionSignalsFile(session)
	if err := os.WriteFile(path, []byte("agent=claude\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	RunWorker(path, session, root)
	got := strings.Join(readSuggestionsLimit(session, maxReportLines, "claude"), "\n")
	if !strings.Contains(got, "Inspect the repeated failure") || strings.Contains(got, "Codex") {
		t.Fatalf("Claude worker kept foreign advice: %s", got)
	}
}

func TestAdvisorWorkerRejectsJobForAnotherHarness(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	root := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", root)
	t.Setenv("PATH", root) // No real agent may be launched by this fixture.
	const session = "misrouted-job"
	if err := registerPane(session, root, "claude"); err != nil {
		t.Fatal(err)
	}
	path := sessionSignalsFile(session)
	if err := os.WriteFile(path, []byte("agent=codex\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	RunWorker(path, session, root)
	if snap := readSnapshot(session); snap.AdvisorAt != "" {
		t.Fatalf("foreign harness job ran in Claude pane: %+v", snap)
	}
	if got := readSuggestions(session); len(got) > 0 {
		t.Fatalf("foreign job wrote advice: %v", got)
	}
}

func TestReportRewriteKeepsOwnerFromUnwrappedTerminal(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CULLY_AGENT", "")
	const session = "owner-kept"
	if err := writeReportLines(session, "/project", []string{"ADV|One.", "ADV|Two."}, "claude"); err != nil {
		t.Fatal(err)
	}
	if err := removeSuggestion(session, 1); err != nil { // plain terminal: no CULLY_AGENT
		t.Fatal(err)
	}
	if got := readSuggestionsLimit(session, maxReportLines, "claude"); len(got) != 1 {
		t.Fatalf("wrapped Claude lost its report after an unwrapped rewrite: %v", got)
	}
	info, err := os.Stat(sessionReportFile(session))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("report must be private: %v %v", info, err)
	}
}
