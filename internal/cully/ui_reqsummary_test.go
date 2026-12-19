package cully

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestInterimLineIsTheFirstClauseWithoutFiller(t *testing.T) {
	got := uiRequestInterim("okay create this db man and push here at https://github.com/tavric-labs. Then also do more things after that")
	if strings.Contains(got, "okay") || strings.Contains(got, " man") || len([]rune(got)) > 62 || strings.Contains(got, "Then also") {
		t.Fatalf("interim = %q", got)
	}
	if uiRequestInterim("   ") != "A request" {
		t.Fatal("an empty prompt still gets a label")
	}
}

func TestSummaryLinesAreParsedAndBounded(t *testing.T) {
	out := "1|Create the database and push it\n2|\"Compare with other vector databases\"\n3|" + strings.Repeat("x ", 60) + "\n9|not asked for\nnonsense\n4|two\nlines"
	got := uiParseReqSummaries(out, map[int]bool{1: true, 2: true, 3: true, 4: true})
	if got[1] != "Create the database and push it" || got[2] != "Compare with other vector databases" || got[3] != "" || got[9] != "" {
		t.Fatalf("got = %+v", got)
	}
}

func TestToolNudgesAreNotListedAsRequests(t *testing.T) {
	if !uiAutomaticMessage("You have gone quiet. Say what you are doing now.") || uiAutomaticMessage("Continue where we left off.") {
		t.Fatal("only the tool's own nudge is automatic")
	}
}

func TestRequestsShowSummariesNotThePrompt(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	long := "okay so i have an api key man we can create an agent using some lib and use the openai api key and also one more example using something else"
	m.cfg.Advisor = func(harness, cwd string, research bool, prompt string) (string, error) {
		if !strings.Contains(prompt, "api key") {
			t.Errorf("the advisor was not given the request: %q", prompt)
		}
		return "1|Build an example agent with the OpenAI API\n", nil
	}
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: long})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, "waiting")
	list := a.requests()
	m.summariseRequests(a, &list)
	if len(list.Items) == 0 || !list.Items[0].Pending || list.Items[0].Summary != "Summarising…" {
		t.Fatalf("first look: %+v", list.Items)
	}
	uiWaitFor(t, "summary", func() bool {
		l := a.requests()
		m.summariseRequests(a, &l)
		return len(l.Items) > 0 && !l.Items[0].Pending && l.Items[0].Summary == "Build an example agent with the OpenAI API"
	})
	b, _ := json.Marshal(a.requests())
	if strings.Contains(string(b), "api key man") {
		t.Fatalf("the plain prompt reached the page: %s", b)
	}
}

func TestRequestFallsBackToATrimmedClauseWhenSummariesFail(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	calls := 0
	m.cfg.Advisor = func(harness, cwd string, research bool, prompt string) (string, error) {
		calls++
		return "", errors.New("advisor down")
	}
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "please fix the login page redirect. also tidy the css"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, "waiting")
	for i := 0; i < uiReqSumTries+1; i++ {
		l := a.requests()
		m.summariseRequests(a, &l)
		time.Sleep(300 * time.Millisecond)
	}
	l := a.requests()
	m.summariseRequests(a, &l)
	if len(l.Items) == 0 || l.Items[0].Pending || !strings.Contains(l.Items[0].Summary, "fix the login page redirect") || strings.Contains(l.Items[0].Summary, "tidy") {
		t.Fatalf("items = %+v", l.Items)
	}
}
