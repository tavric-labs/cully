package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoversRecognisesAHabitAnAlreadyWrittenRule(t *testing.T) {
	file := "Always run the full test suite before you commit.\nNever push to main without asking."
	if !uiCovers(file, "run the test suite before commit") {
		t.Fatal("a rule that is written down should count as covered")
	}
	if uiCovers(file, "prefers small pull requests with screenshots") {
		t.Fatal("a habit nobody wrote down is not covered")
	}
	if uiCovers(file, "ok") {
		t.Fatal("a habit with no meaningful words is not covered")
	}
}

func TestWorkflowAdviceFlagsALongFileAndMissingChecks(t *testing.T) {
	m, repo := setupFixture(t)
	if err := os.WriteFile(filepath.Join(repo, "CLAUDE.md"), []byte(strings.Repeat("a rule that is rather long\n", 300)), 0o600); err != nil {
		t.Fatal(err)
	}
	seedSessions(t, m, repo, 12, "x")
	m.idxMu.Lock()
	m.loadIndexLocked()
	for _, e := range m.index.Sessions {
		e.Edits = 3 // seedSessions marks every second session unverified
	}
	m.saveIndexLocked()
	m.idxMu.Unlock()
	a := m.workflowAdvice()
	var long, verify bool
	for _, it := range a.Items {
		switch it.Kind {
		case "context":
			long = strings.Contains(it.Title, "CLAUDE.md") && strings.Contains(it.Detail, "300") == false
		case "verify":
			verify = it.Snippet != "" && strings.Contains(it.Snippet, "exit 2") && it.Where != ""
		}
	}
	if !long {
		t.Fatalf("a 300-line CLAUDE.md should be flagged long: %+v", a)
	}
	if a.WithEdits != 12 || a.Unverified != 6 || !verify {
		t.Fatalf("verification advice = %d/%d, item=%v", a.Unverified, a.WithEdits, verify)
	}
}

func TestWorkflowAdviceStaysQuietWithFewSessions(t *testing.T) {
	m, repo := setupFixture(t)
	seedSessions(t, m, repo, 3, "x")
	for _, it := range m.workflowAdvice().Items {
		if it.Kind == "verify" {
			t.Fatalf("three sessions are too few to advise a hook: %+v", it)
		}
	}
}
