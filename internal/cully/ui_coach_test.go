package cully

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCoachParsesOnlyWellFormedSuggestions(t *testing.T) {
	items := uiParseCoach("SUGGEST|job|Nightly test run|Tests were skipped in 5 sessions|Add a job that runs go test each night\nSUGGEST|banana|x|y|z\nSUGGEST|skill|only three|parts\nnoise\nSUGGEST|habit|Plan first|Two sessions drifted|Start in plan mode")
	if len(items) != 2 || items[0].Kind != "job" || items[1].Title != "Plan first" {
		t.Fatalf("items = %+v", items)
	}
}

func TestCoachNeedsNamedSessionsThenSavesAndRunsOncePerHour(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	dir := filepath.Join(ConfigDir(), "projects", "enc")
	ids := []string{uiTestSessA, uiTestSessB, uiTestSessC}
	for _, id := range ids {
		uiWriteRichTranscript(t, dir, id, repo)
	}
	asked := 0
	m.cfg.Advisor = func(_ string, _ string, _ bool, prompt string) (string, error) {
		if strings.Contains(prompt, "You coach a developer") {
			asked++
			return "SUGGEST|job|Nightly tests|Tests were skipped|Add a nightly job", nil
		}
		return "TITLE: T\nSUMMARY: S\nDIFFERENTLY: D\nCOMPLETED: yes\nON_TASK: yes\nDRIFT: None.\nTASK: x\nCHECKS: y", nil
	}
	m.cfg.AdvisorIsolated = func(a, cwd, prompt string) (string, error) { return m.cfg.Advisor(a, cwd, false, prompt) }
	m.indexSessions(10)
	if _, err := m.coachRun(); err == nil {
		t.Fatal("the coach ran with nothing named")
	}
	m.setAnalysis(true)
	for i := 0; i < 3; i++ {
		m.analyzeNext()
	}
	m.coachIfDue()
	if asked != 1 {
		t.Fatalf("asked = %d", asked)
	}
	c := m.coachGet()
	if len(c.Items) != 1 || c.Based != 3 {
		t.Fatalf("coach = %+v", c)
	}
	m.coachIfDue()
	if asked != 1 {
		t.Fatalf("the coach ran again within the hour: %d", asked)
	}
	var kept uiCoach
	if !uiDB().get("coach", "latest", &kept) || len(kept.Items) != 1 {
		t.Fatal("the coach's suggestions were not kept in the database")
	}
	if st, err := os.Stat(uiStorePath()); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("database file: %v %v", st, err)
	}
	_ = time.Now
}

func TestCoachParserToleratesFormattingAndDropsUnactionableItems(t *testing.T) {
	out := "- SUGGEST|job|Nightly tests|Skipped in 3 sessions|Run `a | b` nightly\n" +
		"**SUGGEST**|habit|No reason||Do it\n" +
		"SUGGEST|habit|nightly TESTS|Same title again|Do it\n" +
		"SUGGEST|skill|Release notes|Written by hand in 2 sessions|Add a skill\nNONE"
	items := uiParseCoach(out)
	if len(items) != 2 || items[0].How != "Run `a | b` nightly" || items[1].Title != "Release notes" {
		t.Fatalf("items = %+v", items)
	}
	if f := coachField("a|b\nSUGGEST|job|x|y|z", 40); strings.ContainsAny(f, "|\n") {
		t.Fatalf("field can forge a line: %q", f)
	}
}

func TestCoachRunsWithoutCullyToolsAndIsNotRetriedAfterAFailure(t *testing.T) {
	m, repo, _ := uiIndexManager(t)
	dir := filepath.Join(ConfigDir(), "projects", "enc")
	for _, id := range []string{uiTestSessA, uiTestSessB, uiTestSessC} {
		uiWriteRichTranscript(t, dir, id, repo)
	}
	m.cfg.Advisor = func(_ string, _ string, _ bool, prompt string) (string, error) {
		return "TITLE: T\nSUMMARY: S\nDIFFERENTLY: D\nCOMPLETED: yes\nON_TASK: yes\nDRIFT: None.\nTASK: x\nCHECKS: y", nil
	}
	m.indexSessions(10)
	m.setAnalysis(true)
	for i := 0; i < 3; i++ {
		m.analyzeNext()
	}
	isolated, plain := 0, 0
	m.cfg.AdvisorIsolated = func(_, _, prompt string) (string, error) {
		isolated++
		return "", errors.New("down")
	}
	m.cfg.Advisor = func(_ string, _ string, _ bool, prompt string) (string, error) {
		plain++
		return "", errors.New("must not use the tool-enabled advisor")
	}
	m.coachIfDue()
	m.coachIfDue()
	if isolated != 1 || plain != 0 {
		t.Fatalf("isolated=%d plain=%d", isolated, plain)
	}
	coachRunning.Store(true)
	defer coachRunning.Store(false)
	if _, err := m.coachRun(); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("a second run started: %v", err)
	}
}
