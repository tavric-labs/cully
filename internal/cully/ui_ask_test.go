package cully

import "testing"

func TestAskTargetMatchesAgentNamesNotFiles(t *testing.T) {
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	id, err := m.identityCreate(uiIdentityInput{Name: "Deploy Check", Role: "Deploys and verifies", Scope: "global", Mode: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.identityApprove(id.ID); err != nil {
		t.Fatal(err)
	}
	if x, q, ok := m.askTarget("@deploy check: did the smoke test pass?"); !ok || x.ID != id.ID || q != "did the smoke test pass?" {
		t.Fatalf("got %v %q %v", x.Name, q, ok)
	}
	for _, s := range []string{"@src/main.go explain this", "@Deploy Checker hello", "deploy check", "@nobody hi"} {
		if _, _, ok := m.askTarget(s); ok {
			t.Errorf("%q should not match an agent", s)
		}
	}
}

func TestAskAgentPutsItsAnswerInTheTaskChatAndSendsOnRequest(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	m.cfg.NoConflictAlerts = true
	id, err := m.identityCreate(uiIdentityInput{Name: "Deploy Check", Role: "Deploys and verifies", Scope: "global", Mode: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.identityApprove(id.ID); err != nil {
		t.Fatal(err)
	}
	a, err := m.start(uiStartRequest{Repo: repo, Title: "Ship it", Prompt: "deploy the service"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, "waiting")
	ident, q, ok := m.askTarget("@Deploy Check did the smoke test pass?")
	if !ok {
		t.Fatal("agent not found")
	}
	if _, err := m.askAgent(a, ident, q); err != nil {
		t.Fatal(err)
	}
	var says uiEvent
	uiWaitFor(t, "answer", func() bool {
		for _, e := range a.allEvents() {
			if e.Kind == "agent_says" {
				says = e
				return true
			}
		}
		return false
	})
	if says.Tool != "Deploy Check" || says.ID == "" {
		t.Fatalf("event = %+v", says)
	}
	if says.Failed {
		return // the fake harness gave no text; the card still names the agent and says it could not answer
	}
	if err := m.sendAsk(a, says.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := m.askTarget("@Deploy Check"); !ok {
		t.Fatal("a bare @name should still name the agent")
	}
	if ask, err := m.askAgent(a, ident, "  "); err != nil || ask.Question == "" {
		t.Fatalf("a bare @name should ask for a look at the task: %v %+v", err, ask)
	}
}
