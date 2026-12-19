package cully

import (
	"errors"
	"os/exec"
	"testing"
	"time"
)

// Claude's print mode writes "Not logged in" and usage-limit messages to stdout and exits 1; stderr stays empty.
func TestAdvisorFailureReasonReadsWhatTheAgentPrinted(t *testing.T) {
	err := exec.Command("sh", "-c", "exit 1").Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("setup: %v", err)
	}
	for out, want := range map[string]string{
		"Not logged in · Please run /login": "agent authentication required",
		"Claude usage limit reached":        "agent usage limit reached",
		"something unrecognised":            "agent exited unsuccessfully",
		"":                                  "agent exited unsuccessfully",
	} {
		if got := advisorFailureReasonWith(err, out); got != want {
			t.Errorf("stdout %q gave %q, want %q", out, got, want)
		}
	}
}

func TestAccountLevelFailureDoesNotUseUpASessionsTries(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	m := &uiManager{idxWritten: map[string]string{}, index: &uiIndexFile{Sessions: map[string]*uiIndexed{"s1": {ID: "s1"}, "s2": {ID: "s2"}}}}
	for i := 0; i < uiAnalyzeMaxTries+2; i++ {
		m.analysisFailed(uiIndexed{ID: "s1"}, "the model call failed: claude advisor failed: agent authentication required", 0)
	}
	e := m.index.Sessions["s1"]
	if e.AnaState != "retry" || e.Tries != 0 || !e.NextTry.After(time.Now().Add(20*time.Minute)) {
		t.Fatalf("a signed-out account dead-lettered or counted against the session: %+v", e)
	}
	for i := 0; i < uiAnalyzeMaxTries; i++ {
		m.analysisFailed(uiIndexed{ID: "s2"}, "the model call failed: the answer was empty", 0)
	}
	if m.index.Sessions["s2"].AnaState != "dead" {
		t.Fatalf("a failure about the session itself must still dead-letter: %+v", m.index.Sessions["s2"])
	}
}

func TestGenericFailuresAreRevivedOnce(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	m := &uiManager{idxWritten: map[string]string{}, index: &uiIndexFile{Sessions: map[string]*uiIndexed{
		"old":   {ID: "old", AnaState: "dead", AnaErr: "the model call failed: claude advisor failed: agent exited unsuccessfully", Tries: 3},
		"other": {ID: "other", AnaState: "dead", AnaErr: "the answer was empty", Tries: 3},
	}}}
	m.idxMu.Lock()
	m.uiReviveGenericFailuresLocked()
	m.idxMu.Unlock()
	if o := m.index.Sessions["old"]; o.AnaState != "" || o.Tries != 0 {
		t.Fatalf("the misclassified failure was not revived: %+v", o)
	}
	if o := m.index.Sessions["other"]; o.AnaState != "dead" {
		t.Fatalf("an unrelated dead session was revived: %+v", o)
	}
	m.index.Sessions["old"].AnaState = "dead"
	m.idxMu.Lock()
	m.uiReviveGenericFailuresLocked()
	m.idxMu.Unlock()
	if m.index.Sessions["old"].AnaState != "dead" {
		t.Fatal("revival ran twice")
	}
}

func TestSignedOutAgentDoesNotSpendTheBudgetOrTheHourlyCap(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	m := &uiManager{idxWritten: map[string]string{}, index: &uiIndexFile{Sessions: map[string]*uiIndexed{"s1": {ID: "s1"}}}}
	for i := 0; i < 50; i++ {
		m.analysisFailed(uiIndexed{ID: "s1"}, "the model call failed: claude advisor failed: agent authentication required", 5000)
	}
	if used, tried := m.budgetUsedLocked(), len(m.analyzedAt); used != 0 || tried != 0 {
		t.Fatalf("a signed-out agent never ran the model but was charged %d tokens and %d attempts", used, tried)
	}
	m.analysisFailed(uiIndexed{ID: "s1"}, "the model call failed: the answer was empty", 5000)
	if used, tried := m.budgetUsedLocked(), len(m.analyzedAt); used != 5000 || tried != 1 {
		t.Fatalf("a call that did run must still be charged: %d tokens, %d attempts", used, tried)
	}
}

func TestAnalysisTriesAnotherAgentWhenOneIsSignedOut(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	uiOnlyInstalled(t, "claude", "codex")
	m := &uiManager{}
	if got := m.advisorHarness(false); got != "claude" {
		t.Fatalf("with both installed the usual order starts with claude, got %q", got)
	}
	m.markAdvisorDown("claude")
	if got := m.advisorHarness(false); got != "codex" {
		t.Fatalf("a signed-out claude should be passed over for codex, got %q", got)
	}
	m.markAdvisorDown("codex")
	if got := m.advisorHarness(false); got != "claude" {
		t.Fatalf("when every agent is down the usual first choice is asked again, got %q", got)
	}
	m.advDownMu.Lock()
	m.advDown["claude"] = time.Now().Add(-2 * uiAdvisorDownFor)
	m.advDownMu.Unlock()
	if got := m.advisorHarness(false); got != "claude" {
		t.Fatalf("after the pause claude is tried again, got %q", got)
	}
}
