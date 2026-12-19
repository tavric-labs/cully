package cully

import (
	"strings"
	"testing"
	"time"
)

func TestParsePatternsKeepsOnlyWhatTheSessionsBearOut(t *testing.T) {
	now := time.Now()
	mk := func(id, cwd string, daysAgo int) uiIndexed {
		return uiIndexed{ID: id, Cwd: cwd, Title: "t " + id, Updated: now.AddDate(0, 0, -daysAgo)}
	}
	pick := []uiIndexed{mk("s1", "/p/a", 1), mk("s2", "/p/a", 2), mk("s3", "/p/b", 2), mk("s4", "/p/a", 5), mk("s5", "/p/a", 5)}
	out := strings.Join([]string{
		"PATTERN|Deploy and verify a release|1,2,3|Each deploys then runs smoke checks.",
		"PATTERN|Invented from nothing|1,9,10|Cites sessions that do not exist.",
		"PATTERN|Too few|1,2|Only two.",
		"PATTERN|One day only|4,5,4|Both on the same day.",
		"not a pattern line",
	}, "\n")
	got := uiParsePatterns(out, pick)
	if len(got) != 1 {
		t.Fatalf("kept %d patterns: %+v", len(got), got)
	}
	r := got[0]
	if r.Kind != "mined" || r.Count != 3 || r.Days != 2 || r.Path != "/p/a" || len(r.Evidence) != 3 || !strings.Contains(r.Examples[0], "Deploy and verify") {
		t.Fatalf("pattern = %+v", r)
	}
}

func TestAnswerFeedbackReachesTheAgentsNotesAndCounts(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	id, err := m.identityCreate(uiIdentityInput{Name: "Deploy Check", Role: "Deploys and verifies", Scope: "global", Mode: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	m.noteAskFeedback("deploy check", "is the canary healthy?", true)
	m.noteAskFeedback("Deploy Check", "what changed?", false)
	var got uiIdentity
	for _, x := range m.identityList() {
		if x.ID == id.ID {
			got = x
		}
	}
	if got.Asks.Sent != 1 || got.Asks.Unhelpful != 1 || len(got.Feedback) != 2 || !strings.Contains(got.Memory, "is the canary healthy?") || !strings.Contains(got.Memory, "did not find the answer") {
		t.Fatalf("agent = %+v", got)
	}
	if uiAgentSnapSame(uiAgentSuggestion{Instructions: got.Instructions, Groups: got.Groups, Schedule: got.Schedule}, got) != true {
		t.Fatal("an unchanged proposal was not recognised as unchanged")
	}
}

func TestReviewedAgentChangeCannotWidenToolsOrSchedule(t *testing.T) {
	id := uiIdentity{Groups: map[string]bool{"read": true}, Schedule: "daily"}
	g, sched := uiNarrowOnly(map[string]bool{"read": true, "commands": true, "edit": true}, "hourly", id)
	if len(g) != 1 || !g["read"] || sched != "daily" {
		t.Fatalf("widened: %v %q", g, sched)
	}
	if _, sched := uiNarrowOnly(map[string]bool{"read": true}, "", uiIdentity{Groups: map[string]bool{"read": true}}); sched != "" {
		t.Fatal("a schedule appeared for an agent that had none")
	}
	if _, sched := uiNarrowOnly(map[string]bool{"read": true}, "daily", uiIdentity{Groups: map[string]bool{"read": true}, Schedule: "weekdays"}); sched != "weekdays" {
		t.Fatalf("weekdays became %q", sched)
	}
	if _, sched := uiNarrowOnly(map[string]bool{"read": true}, "every 12h", id); sched != "daily" {
		t.Fatalf("a schedule change was accepted: %q", sched)
	}
	if _, sched := uiNarrowOnly(map[string]bool{"read": true}, "", id); sched != "" {
		t.Fatalf("turning a schedule off was refused: %q", sched)
	}
}
