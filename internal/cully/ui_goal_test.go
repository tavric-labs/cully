package cully

import (
	"strings"
	"testing"
)

func TestGoalTrivialMessagesNeverCallTheModel(t *testing.T) {
	for _, s := range []string{"ok", "Thanks!", "yes", "continue", "/help", "@reviewer is this safe?", "  ", "go ahead"} {
		if !uiGoalTrivial(s) {
			t.Errorf("%q should not change the goal", s)
		}
	}
	for _, s := range []string{"also make it work for Codex", "use postgres instead", "why did you delete that file?"} {
		if uiGoalTrivial(s) {
			t.Errorf("%q could change the goal", s)
		}
	}
}

func TestParseGoalBoundsAndAppliesLines(t *testing.T) {
	cur := uiGoalState{Main: "Fix login", Done: "tests pass", Reqs: []string{"keep the API", "add a test"}}
	out := "CHANGE|small\nGOAL|Fix login and add SSO\nADD|support Codex\nDROP|add a test\nWHY|SSO added\nIGNORED|x\n" + "ADD|" + strings.Repeat("x", 500)
	kind, next, why := uiParseGoal(out, cur)
	if kind != "small" || why != "SSO added" || next.Main != "Fix login and add SSO" {
		t.Fatalf("kind=%q why=%q next=%+v", kind, why, next)
	}
	if len(next.Reqs) != 3 || next.Reqs[0] != "keep the API" || next.Reqs[1] != "support Codex" {
		t.Fatalf("reqs = %q", next.Reqs)
	}
	if len(next.Dropped) != 1 || next.Dropped[0] != "add a test" {
		t.Fatalf("dropped = %q", next.Dropped)
	}
	if len([]rune(next.Reqs[2])) > uiGoalReqMax+1 {
		t.Fatal("a long line was not clipped")
	}
	if k, n, _ := uiParseGoal("nonsense", cur); k != "" || !uiGoalSame(cur, n) {
		t.Fatal("an unreadable reply must change nothing")
	}
}

func goalAgent(t *testing.T, out string) (*uiManager, *uiAgent, *uiAdviceAdvisor) {
	t.Helper()
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	m.cfg.NoConflictAlerts = true
	m.cfg.TrackGoals = true
	adv := &uiAdviceAdvisor{out: out}
	m.cfg.Advisor = adv.run
	a, err := m.start(uiStartRequest{Repo: repo, Title: "Fix login", Prompt: "make login stricter"})
	if err != nil {
		t.Fatal(err)
	}
	return m, a, adv
}

func TestGoalIsSetFromTheFirstPromptAndEveryChangeWaitsForAccept(t *testing.T) {
	_, a, adv := goalAgent(t, "CHANGE|small\nGOAL|Make login stricter\nDONE|login tests pass\nADD|keep the API\nWHY|first request")
	uiWaitFor(t, "goal", func() bool { return a.goalSnapshot().Done != "" })
	g := a.goalSnapshot()
	if g.Main != "Make login stricter" || len(g.Reqs) != 1 || g.Ask != nil {
		t.Fatalf("goal = %+v", g)
	}
	adv.mu.Lock()
	adv.out = "CHANGE|small\nGOAL|Make login stricter\nADD|also support Codex\nWHY|added Codex"
	adv.mu.Unlock()
	uiWaitState(t, a, "waiting")
	if _, err := a.submit("also support Codex", ""); err != nil {
		t.Fatal(err)
	}
	uiWaitFor(t, "ask", func() bool { return a.goalSnapshot().Ask != nil })
	g = a.goalSnapshot()
	if len(g.Reqs) != 1 {
		t.Fatalf("a change must not apply itself: %+v", g)
	}
	if err := a.goalDecide(g.Ask.ID, "accept"); err != nil {
		t.Fatal(err)
	}
	if len(a.goalSnapshot().Reqs) != 2 {
		t.Fatal("accepting did not apply the change")
	}
	if err := a.goalUndo(); err != nil {
		t.Fatal(err)
	}
	if len(a.goalSnapshot().Reqs) != 1 {
		t.Fatal("undo did not restore the earlier requirements")
	}
}

func TestBigGoalChangeWaitsForThePerson(t *testing.T) {
	_, a, adv := goalAgent(t, "CHANGE|small\nGOAL|Make login stricter\nDONE|tests pass\nWHY|first")
	uiWaitFor(t, "goal", func() bool { return a.goalSnapshot().Done != "" })
	adv.mu.Lock()
	adv.out = "CHANGE|big\nGOAL|Rewrite auth with SSO\nDONE|SSO works\nWHY|a different job"
	adv.mu.Unlock()
	uiWaitState(t, a, "waiting")
	if _, err := a.submit("actually rewrite auth to use SSO", ""); err != nil {
		t.Fatal(err)
	}
	uiWaitFor(t, "ask", func() bool { return a.goalSnapshot().Ask != nil })
	g := a.goalSnapshot()
	if g.Main != "Make login stricter" {
		t.Fatalf("a big change must not apply itself: %+v", g)
	}
	if err := a.goalDecide("wrong", "accept"); err == nil {
		t.Fatal("a stale question id must be refused")
	}
	if err := a.goalDecide(g.Ask.ID, "keep"); err != nil || a.goalSnapshot().Main != "Make login stricter" || a.goalSnapshot().Ask != nil {
		t.Fatalf("keep failed: %v %+v", err, a.goalSnapshot())
	}
}

func TestAdvisorSeesTheGoal(t *testing.T) {
	_, a, _ := goalAgent(t, "CHANGE|small\nGOAL|Make login stricter\nDONE|tests pass\nWHY|first")
	uiWaitFor(t, "goal", func() bool { return a.goalSnapshot().Done != "" })
	if s := a.uiAdviceSignals(); !strings.Contains(s, "Goal: Make login stricter") || !strings.Contains(s, "Done when: tests pass") {
		t.Fatalf("signals = %q", s)
	}
}

func TestSmallChangeNeverTakesAwayFromTheGoal(t *testing.T) {
	_, a, adv := goalAgent(t, "CHANGE|small\nGOAL|Make login stricter\nDONE|login tests pass\nADD|keep the API\nWHY|first")
	uiWaitFor(t, "goal", func() bool { return a.goalSnapshot().Done != "" })
	// The model calls it small but it rewords the job and drops a requirement: it must wait for the person.
	adv.mu.Lock()
	adv.out = "CHANGE|small\nGOAL|Make logout stricter\nDONE|login tests pass\nDROP|keep the API\nWHY|narrowed"
	adv.mu.Unlock()
	uiWaitState(t, a, "waiting")
	if _, err := a.submit("forget the API thing, do logout", ""); err != nil {
		t.Fatal(err)
	}
	uiWaitFor(t, "ask", func() bool { return a.goalSnapshot().Ask != nil })
	g := a.goalSnapshot()
	if g.Main != "Make login stricter" || len(g.Reqs) != 1 {
		t.Fatalf("a removal applied itself: %+v", g)
	}
	if uiGoalRemoves(uiGoalState{Main: "A", Reqs: []string{"x"}}, uiGoalState{Main: "a", Reqs: []string{"X", "y"}}) {
		t.Fatal("adding a requirement counted as a removal")
	}
}
