package cully

import (
	"encoding/json"
	"strings"
	"testing"
)

// Agent evals follow the same harness rules as session evals: nothing is hard-wired to Claude.

func uiOnlyInstalled(t *testing.T, names ...string) {
	t.Helper()
	saved := uiJudgeInstalled
	uiJudgeInstalled = func(a string) bool {
		for _, n := range names {
			if n == a {
				return true
			}
		}
		return false
	}
	t.Cleanup(func() { uiJudgeInstalled = saved })
}

func TestDraftingEvalCasesUsesAnInstalledHarnessNotAlwaysClaude(t *testing.T) {
	t.Setenv("HOME", t.TempDir())                              // state lives under HOME/.cully
	uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1") // a temp HOME so the saved judge choice is empty

	uiOnlyInstalled(t, "codex")
	if got := uiEvalAdvisorHarness(); got != "codex" {
		t.Fatalf("only Codex is installed, drafted with %q", got)
	}
	uiOnlyInstalled(t, "cursor")
	if got := uiEvalAdvisorHarness(); got != "cursor" {
		t.Fatalf("only Cursor is installed, drafted with %q", got)
	}
	uiOnlyInstalled(t, "claude", "codex", "cursor")
	if got := uiEvalAdvisorHarness(); got != "claude" {
		t.Fatalf("all installed, automatic choice should be the first (Claude), got %q", got)
	}
	uiOnlyInstalled(t)
	if got := uiEvalAdvisorHarness(); got != "claude" {
		t.Fatalf("nothing found, the fallback is Claude so the error says so, got %q", got)
	}

	// A chosen judge that is installed wins over the order.
	uiDB().put("evaljudge", "cfg", uiEvalJudgeCfg{Harness: "cursor"})
	t.Cleanup(func() { uiDB().put("evaljudge", "cfg", uiEvalJudgeCfg{Harness: "auto"}) })
	uiOnlyInstalled(t, "claude", "cursor")
	if got := uiEvalAdvisorHarness(); got != "cursor" {
		t.Fatalf("the chosen judge is installed, got %q", got)
	}
	// A chosen judge that is not installed falls back to one that is.
	uiOnlyInstalled(t, "codex")
	if got := uiEvalAdvisorHarness(); got != "codex" {
		t.Fatalf("the chosen judge is missing, got %q", got)
	}
}

func TestAnAgentRunIsJudgedByAnotherHarnessWhenOneIsInstalled(t *testing.T) {
	// An agent's own run starts without a harness choice, so it ran on the default one.
	run := uiHarnessID("")
	all := func(string) bool { return true }
	if p := uiEvalJudgePick(run, "auto", all); p.Harness == run || p.SameFamily {
		t.Fatalf("an agent run was judged by its own family: %+v", p)
	}
	only := func(a string) bool { return a == "claude" }
	p := uiEvalJudgePick(run, "auto", only)
	if !p.SameFamily || !strings.Contains(p.Note, "same family") {
		t.Fatalf("with only the default harness the judge must be flagged same-family: %+v", p)
	}
}

func TestAgentEvalResultNamesItsJudgeWithTheSameFieldsAsASessionRun(t *testing.T) {
	b, err := json.Marshal(uiAgentEvalResult{CaseID: "c1", Status: "pass", JudgeHarness: "codex", JudgeSame: false, JudgeNote: "n"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(b, &got)
	if got["judgeHarness"] != "codex" || got["judgeNote"] != "n" {
		t.Fatalf("the judge is not named in the result JSON: %s", b)
	}
	if _, has := got["judgeSame"]; has {
		t.Fatalf("a different-family judge should not carry judgeSame: %s", b)
	}
}

func TestTheAdvisorAsksTheHarnessYouWorkInNotAlwaysClaude(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m := &uiManager{}
	uiOnlyInstalled(t, "claude", "codex", "cursor")
	if got := m.advisorHarness(false); got != "claude" {
		t.Fatalf("nothing launched, everything installed: want the first (claude), got %q", got)
	}
	m.launchAgents = []string{"codex"}
	if got := m.advisorHarness(false); got != "codex" {
		t.Fatalf("launched with codex: got %q", got)
	}
	m.launchAgents = []string{"cursor", "codex"}
	if got := m.advisorHarness(false); got != "cursor" {
		t.Fatalf("launched with cursor first: got %q", got)
	}
	// A research search is asked of a harness that can search the web.
	if got := m.advisorHarness(true); got != "codex" {
		t.Fatalf("research must skip cursor when another harness is installed, got %q", got)
	}
	// A launch harness that is not installed here is skipped, not trusted.
	uiOnlyInstalled(t, "claude")
	if got := m.advisorHarness(false); got != "claude" {
		t.Fatalf("launched cursor/codex but only claude is installed: got %q", got)
	}
	// Only Cursor installed: used even for research, as the last resort.
	uiOnlyInstalled(t, "cursor")
	if got := m.advisorHarness(true); got != "cursor" {
		t.Fatalf("only cursor installed: got %q", got)
	}
	// Nothing installed: Claude, so the message the person reads names the usual program.
	uiOnlyInstalled(t)
	if got := m.advisorHarness(false); got != "claude" {
		t.Fatalf("nothing installed: got %q", got)
	}
	// Junk in the launch list is ignored.
	uiOnlyInstalled(t, "codex")
	m.launchAgents = []string{"gemini", ""}
	if got := m.advisorHarness(false); got != "codex" {
		t.Fatalf("unknown launch names must be ignored: got %q", got)
	}
}
