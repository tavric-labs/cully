package cully

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const uiGoodAnswer = `{"title": "Fix login redirect on a wrong password", "task": "Stop the redirect after a bad password.", "did": "Moved the password check ahead of the redirect in auth/login.go.", "result": "The auth tests pass.", "different": "Nothing notable.", "completed": "yes", "on_task": "yes", "drift": "None.", "checks": ["auth tests pass"], "items": [{"title": "Fix login redirect", "status": "done", "story": "Asked for the fix, moved the check, tests pass."}]}`

type uiPromptLog struct {
	mu      sync.Mutex
	prompts []string
	reply   func(prompt string) (string, error)
}

func (r *uiPromptLog) advisor(_ string, _ string, _ bool, prompt string) (string, error) {
	r.mu.Lock()
	r.prompts = append(r.prompts, prompt)
	r.mu.Unlock()
	if r.reply != nil {
		return r.reply(prompt)
	}
	return uiGoodAnswer, nil
}

func (r *uiPromptLog) calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.prompts)
}

func uiEntry(m *uiManager, id string) uiIndexed {
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	return *m.index.Sessions[id]
}

// The state comes from the facts. Every case of the corpus, for all three harnesses.
func TestOutcomeIsCountedFromFactsForEveryHarness(t *testing.T) {
	m, cases := uiCorpusManager(t)
	for _, c := range cases {
		e := uiEntry(m, c.ID)
		if c.Name == "running" {
			if st, conf, _ := uiViewState(e); st != uiStateRunning || conf != "high" {
				t.Errorf("running: view state = %s/%s, want running/high", st, conf)
			}
			continue
		}
		if e.State != c.State || e.Confidence != c.Conf {
			t.Errorf("%s (%s): state %s/%s, want %s/%s; evidence %v", c.Name, c.Agent, e.State, e.Confidence, c.State, c.Conf, e.Evidence)
		}
		if len(e.Evidence) == 0 {
			t.Errorf("%s: no evidence", c.Name)
		}
	}
}

func TestCursorOutcomeSaysNotRecordedAndNeverGuesses(t *testing.T) {
	m, cases := uiCorpusManager(t)
	for _, c := range cases {
		if c.Agent != "cursor" {
			continue
		}
		e := uiEntry(m, c.ID)
		joined := strings.Join(e.Evidence, " | ")
		if !strings.Contains(joined, "not recorded") || e.State == "done" || e.State == "failed" {
			t.Fatalf("cursor outcome = %s %v", e.State, e.Evidence)
		}
	}
}

func TestClassifyOutcomeTable(t *testing.T) {
	ok := uiSessionFacts{Turns: 2, Tools: 4, Edits: 1, Checks: 1}
	cases := []struct {
		name   string
		agent  string
		f      uiSessionFacts
		tail   uiEnding
		idle   time.Duration
		state  string
		conf   string
		wantEv string
	}{
		{"no requests", "claude", uiSessionFacts{}, uiEnding{}, -1, "empty", "high", "No request"},
		{"in use", "claude", ok, uiEnding{EndedOn: "assistant", LastCheck: "pass"}, 3 * time.Minute, "running", "high", "may still be in use"},
		{"limit wins over a passing check", "claude", ok, uiEnding{Limit: true, LastCheck: "pass"}, -1, "limit", "high", "usage limit"},
		{"failed then fixed", "claude", ok, uiEnding{EndedOn: "assistant", LastCheck: "pass", ChecksPassed: 1, ChecksFailed: 2}, -1, "done", "high", "Earlier failing checks"},
		{"passed but edited after", "claude", uiSessionFacts{Turns: 1, Tools: 3, Edits: 2, Checks: 1, Unverified: true}, uiEnding{EndedOn: "assistant", LastCheck: "pass"}, -1, "partly", "medium", "changed after"},
		{"ends failing", "codex", ok, uiEnding{EndedOn: "assistant", LastCheck: "fail", ChecksFailed: 1}, -1, "failed", "high", "failed"},
		{"failing and looping", "claude", uiSessionFacts{Turns: 1, Tools: 9, Checks: 9, MaxFailRepeat: 9}, uiEnding{EndedOn: "assistant", LastCheck: "fail"}, -1, "stuck", "medium", "failed 9 times"},
		{"interrupted with work", "claude", ok, uiEnding{EndedOn: "user", Interrupted: true}, -1, "partly", "medium", "interrupted"},
		{"interrupted with none", "claude", uiSessionFacts{Turns: 1}, uiEnding{EndedOn: "user", Interrupted: true}, -1, "abandoned", "medium", "interrupted"},
		{"request unanswered", "claude", uiSessionFacts{Turns: 1}, uiEnding{EndedOn: "user"}, -1, "abandoned", "medium", "no reply"},
		{"thanks at the end", "claude", ok, uiEnding{EndedOn: "user", FinalUser: "positive"}, -1, "done", "medium", "thanks"},
		{"checks without results on cursor", "cursor", uiSessionFacts{Turns: 1, Tools: 3, Edits: 1, Checks: 1}, uiEnding{EndedOn: "assistant"}, -1, "unclear", "low", "not recorded"},
		{"checks with no result on claude", "claude", uiSessionFacts{Turns: 1, Tools: 3, Edits: 1, Checks: 1}, uiEnding{EndedOn: "assistant"}, -1, "unclear", "low", "no result was seen"},
		{"edits and no checks", "claude", uiSessionFacts{Turns: 1, Tools: 2, Edits: 1, Unverified: true}, uiEnding{EndedOn: "assistant"}, -1, "unclear", "low", "no check after"},
		{"conversation only", "claude", uiSessionFacts{Turns: 1}, uiEnding{EndedOn: "assistant"}, -1, "unclear", "low", "No tool use"},
		{"owner says broken", "claude", uiSessionFacts{Turns: 2, Tools: 2}, uiEnding{EndedOn: "assistant", FinalUser: "negative"}, -1, "failed", "medium", "reports a problem"},
	}
	for _, c := range cases {
		o := uiClassifyOutcome(c.agent, c.f, c.tail, c.idle)
		if o.State != c.state || o.Confidence != c.conf || !strings.Contains(strings.Join(o.Evidence, "|"), c.wantEv) {
			t.Errorf("%s: got %s/%s %v; want %s/%s containing %q", c.name, o.State, o.Confidence, o.Evidence, c.state, c.conf, c.wantEv)
		}
	}
}

func TestStateMapsToTheOlderCompletedValues(t *testing.T) {
	for state, want := range map[string]string{"done": "yes", "partly": "partly", "failed": "no", "stuck": "no", "limit": "no", "abandoned": "no", "unclear": "unclear", "empty": "unclear", "running": "unclear"} {
		if got := uiStateCompleted(state); got != want {
			t.Errorf("%s -> %s, want %s", state, got, want)
		}
	}
}

func TestTitlesAreSpecificShortAndFallBackToFacts(t *testing.T) {
	if got, ok := uiCleanTitle("Deploy with KEY=abc to [redacted] host"); ok {
		t.Errorf("a title with a redaction mark or a pair was accepted: %q", got)
	}
	if got := uiFallbackTitle("repo", "Deploy with ANTHROPIC_API_KEY=abc and call https://x.example/y then fix the deploy script", uiSessionFacts{Turns: 1}); strings.ContainsAny(got, "=/") {
		t.Errorf("fallback kept junk: %q", got)
	}
	for _, bad := range []string{"Fix bug", "fix the bug", "Update code", "Coding session", "Help", "Session", "Changes", "Debugging", "Login", "", "Work on it"} {
		if got, ok := uiCleanTitle(bad); ok {
			t.Errorf("%q accepted as %q", bad, got)
		}
	}
	long := "Rewrite the retry policy of the background worker queue so that failures back off and eventually go to a dead letter"
	got, ok := uiCleanTitle(long)
	if !ok || len([]rune(got)) > uiTitleMax {
		t.Errorf("long title = %q (%d) ok=%v", got, len([]rune(got)), ok)
	}
	if got, ok := uiCleanTitle(`"Fix the login redirect after a bad password."`); !ok || got != "Fix the login redirect after a bad password" {
		t.Errorf("quoted title = %q ok=%v", got, ok)
	}
	for in, want := range map[string]string{
		"Can you please fix the login redirect. It is broken when the password is wrong": "Fix the login redirect",
		"I want you to add pagination to the sessions endpoint":                          "Add pagination to the sessions endpoint",
		"ログイン画面のバグを直して、テストも実行してください":                                                     "ログイン画面のバグを直して、テストも実行してください",
	} {
		if got := uiFallbackTitle("repo", in, uiSessionFacts{}); got != want {
			t.Errorf("fallback(%q) = %q, want %q", in, got, want)
		}
	}
	if got := uiFallbackTitle("repo", "/clear", uiSessionFacts{Turns: 1, Tools: 1, FocusFile: "a.go", Edits: 1}); got != "Edits to a.go" {
		t.Errorf("facts fallback = %q", got)
	}
	if got := uiFallbackTitle("repo", "", uiSessionFacts{Turns: 1}); got != "Session in repo" {
		t.Errorf("last fallback = %q", got)
	}
}

func TestADescriptionThatRestatesTheRequestIsReplacedByTheFacts(t *testing.T) {
	m, cases := uiCorpusManager(t)
	m.setAnalysis(true)
	rec := &uiPromptLog{reply: func(string) (string, error) {
		return `{"title":"Fix","did":"The login page redirects to home even when the password is wrong please find out why and fix it then run the tests","result":""}`, nil
	}}
	m.cfg.Advisor = rec.advisor
	if n, why := m.analyzeSessionWhy(uiEntry(m, cases[0].ID), true); n != 1 {
		t.Fatalf("not analysed: %s", why)
	}
	e := uiEntry(m, cases[0].ID)
	if strings.Contains(e.Description, "password is wrong") || !strings.Contains(e.Description, "check run passed") {
		t.Fatalf("description = %q", e.Description)
	}
	if e.Title == "Fix" || !strings.HasPrefix(e.Title, "The login page redirects") && !strings.Contains(e.Title, "login") {
		t.Fatalf("title = %q", e.Title)
	}
}

// What leaves the machine: no credentials, no personal addresses, bounded size.
func TestPromptsCarryNoSecretsAndAreBounded(t *testing.T) {
	m, cases := uiCorpusManagerWithLarge(t, true)
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	for _, c := range cases {
		if c.Name == "secrets" || c.Name == "huge" {
			m.analyzeSessionWhy(uiEntry(m, c.ID), true)
		}
	}
	if rec.calls() != 2 {
		t.Fatalf("calls = %d", rec.calls())
	}
	for _, p := range rec.prompts {
		if len(p) > uiAnalysisPromptMaxChars {
			t.Errorf("prompt is %d bytes, over %d", len(p), uiAnalysisPromptMaxChars)
		}
		for _, secret := range []string{"sk-ant-abc123", "hunter2pass", "ops@example.com", "pw123456", "eyJhbGciOiJIUzI1NiJ9", "ghp_abcdefghijkl", "DATABASE_URL"} {
			if strings.Contains(p, secret) {
				t.Errorf("prompt contains %q", secret)
			}
		}
	}
	// Golden shape: the framing lines are all there, in order.
	p := rec.prompts[0]
	if !strings.Contains(p, "Observed outcome: ") {
		p = rec.prompts[1]
	}
	last := -1
	for _, want := range []string{"DATA:", "Harness: Claude", "Folder: repo", "Measured activity:", "Observed outcome:", "Original request:", "Latest assistant update:"} {
		i := strings.Index(p, want)
		if i < 0 || i < last {
			t.Fatalf("prompt lacks %q in order:\n%s", want, p)
		}
		last = i
	}
	if !strings.Contains(p, "deploy script") {
		t.Fatalf("the request itself was lost:\n%s", p)
	}
}

func TestScrubRemovesCredentialsEnvLinesHeadersAndAddresses(t *testing.T) {
	for _, c := range []struct{ in, gone string }{
		{"API_KEY=abcd1234efgh5678", "abcd1234efgh5678"},
		{"export DB_PASSWORD='s3cr3tvalue'", "s3cr3tvalue"},
		{"Authorization: Basic dXNlcjpwYXNz", "dXNlcjpwYXNz"},
		{"X-Api-Key: 9f8e7d6c5b4a", "9f8e7d6c5b4a"},
		{"Cookie: sid=abcdef123456; other=1", "abcdef123456"},
		{"postgres://admin:topsecret@db/x", "topsecret"},
		{"mail me at jane.doe@corp.example", "jane.doe@corp.example"},
		{"-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----", "MIIEow"},
		{"key AKIAABCDEFGHIJKLMNOP here", "AKIAABCDEFGHIJKLMNOP"},
		{"password: hunter22222", "hunter22222"},
	} {
		if got := uiScrub(c.in, nil); strings.Contains(got, c.gone) {
			t.Errorf("uiScrub(%q) = %q still holds %q", c.in, got, c.gone)
		}
	}
	if got := uiScrub("please refactor the parser in src/parse.go", nil); got != "please refactor the parser in src/parse.go" {
		t.Errorf("ordinary text changed: %q", got)
	}
}

func TestAnswersAreParsedFromJSONOrLinesAndBadOnesRejected(t *testing.T) {
	a, ok := uiParseModelAnswer("Here you go:\n```json\n" + uiGoodAnswer + "\n```")
	if !ok || a.Title == "" || a.Completed != "yes" || len(a.Items) != 1 || len(a.Checks) != 1 {
		t.Fatalf("json answer = %+v ok=%v", a, ok)
	}
	a, ok = uiParseModelAnswer("TITLE: Fix login\nSUMMARY: Fixed it.\nCOMPLETED: partly")
	if !ok || a.Did != "Fixed it." || a.Completed != "partly" {
		t.Fatalf("line answer = %+v ok=%v", a, ok)
	}
	for _, bad := range []string{"", "I cannot help with that", `{"title": 5}`, `{"title":"A thing","did":""}`, "{not json"} {
		if _, ok := uiParseModelAnswer(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

// Second pass sends nothing; a changed session is sent once; a copy shares its twin's analysis.
func TestSecondRunSendsZeroModelCallsAndChangeTriggersOne(t *testing.T) {
	m, cases := uiCorpusManager(t)
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	m.setAnalysis(true)
	m.cfg.Advisor = rec.advisor
	m.idxMu.Lock()
	m.index.DailyTokens = 10_000_000
	m.idxMu.Unlock()
	for i := 0; i < 200 && m.analyzeNext() > 0; i++ {
	}
	// Hourly limit applies; lift it for the test by clearing the window.
	for round := 0; round < 3; round++ {
		m.analyzedAt = nil
		for i := 0; i < 200 && m.analyzeNext() > 0; i++ {
		}
	}
	first := rec.calls()
	// 19 sessions: one empty (never sent), one running (waits), one resumed copy (shared with its twin).
	if first != len(cases)-3 {
		t.Fatalf("first pass sent %d prompts for %d sessions, want %d", first, len(cases), len(cases)-3)
	}
	dup := ""
	for _, c := range cases {
		if c.Name == "resumed-copy" {
			dup = c.ID
		}
	}
	twin, copyE := uiEntry(m, cases[0].ID), uiEntry(m, dup)
	if (twin.DupOf == dup) == (copyE.DupOf == cases[0].ID) || (twin.DupOf != "" && copyE.DupOf != "") {
		t.Fatalf("exactly one of the two must share the other's analysis: %q %q", twin.DupOf, copyE.DupOf)
	}
	if !strings.HasPrefix(copyE.Title, strings.TrimSuffix(strings.Split(twin.Title, " (")[0], "")) {
		t.Fatalf("titles %q and %q", twin.Title, copyE.Title)
	}
	// Touch every file (same content) and index again, then run again: nothing is sent.
	m.indexSessions(1000)
	now := time.Now().Add(-90 * time.Minute)
	for _, c := range cases {
		touch(t, c.Path, now)
	}
	m.indexSessions(1000)
	m.analyzedAt = nil
	for i := 0; i < 50; i++ {
		m.analyzeNext()
	}
	if rec.calls() != first {
		t.Fatalf("second pass sent %d more prompts", rec.calls()-first)
	}
	// New content in one session: exactly one call.
	appendClaudeTurn(t, cases[1].Path, cases[1].ID, "And explain gofmt too", "gofmt rewrites source into canonical form.")
	m.indexSessions(1000)
	m.analyzedAt = nil
	for i := 0; i < 50; i++ {
		m.analyzeNext()
	}
	if rec.calls() != first+1 {
		t.Fatalf("a changed session sent %d prompts, want 1", rec.calls()-first)
	}
}

// An entry whose stored facts differ from a fresh scan (an older counting version, or an index that has not
// caught up) must be analysed once, not once per round. A success has to leave the entry matching the key it
// stored, or the same sessions are sent to the model again every run.
func TestAnalysisLeavesTheEntryMatchingItsKeySoItIsNotRepeated(t *testing.T) {
	m, cases := uiCorpusManager(t)
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	m.setAnalysis(true)
	m.idxMu.Lock()
	m.index.DailyTokens = 10_000_000
	m.idxMu.Unlock()
	drain := func() {
		for round := 0; round < 4; round++ {
			m.analyzedAt = nil
			for i := 0; i < 200 && m.analyzeNext() > 0; i++ {
			}
		}
	}
	drain()
	old := time.Now().Add(-90 * time.Minute)
	for _, c := range cases {
		touch(t, c.Path, old)
	}
	m.indexSessions(1000)
	drain()
	settled := rec.calls()

	// Make one analysed entry disagree with its file, as an older counting version leaves it.
	var id string
	for _, c := range cases {
		if e := uiEntry(m, c.ID); e.Source == "ai" && e.Completed != "" && e.DupOf == "" && e.AnaKey != "" {
			id = c.ID
			break
		}
	}
	if id == "" {
		t.Fatal("no analysed session in the corpus")
	}
	m.idxMu.Lock()
	m.index.Sessions[id].Turns++
	m.index.Sessions[id].EndKey = "stale"
	m.idxMu.Unlock()

	drain()
	if got := rec.calls() - settled; got != 1 {
		t.Fatalf("a session whose stored facts were stale sent %d prompts over four runs, want exactly 1", got)
	}
	if e := uiEntry(m, id); uiNeedsAnalysis(&e) {
		t.Fatalf("after a successful analysis the entry still needs analysis: key %q, entry key %q", e.AnaKey, uiFactsKey(e))
	}
}

// The analysis worker's run record and daily usage must show its model calls, not zero.
func TestAnalysisCallsAreCountedInTheWorkerUsage(t *testing.T) {
	m, _ := uiCorpusManager(t)
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	m.setAnalysis(true)
	m.idxMu.Lock()
	m.index.DailyTokens = 10_000_000
	m.idxMu.Unlock()
	for i := 0; i < 200 && m.analyzeNext() > 0; i++ {
	}
	if rec.calls() == 0 {
		t.Fatal("no model call was made")
	}
	got := m.workers().usage()[workerDay(time.Now())]["session-analysis"]
	if got.Calls != rec.calls() || got.Tokens <= 0 {
		t.Fatalf("usage = %+v after %d model calls", got, rec.calls())
	}
}

// A second request to analyse (the button, or the terminal) must say what is already done, not run it again.
func TestRepeatedAnalyseRequestsAreAnsweredNotRerun(t *testing.T) {
	m, _ := uiCorpusManager(t)
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	m.setAnalysis(true)
	m.idxMu.Lock()
	m.index.DailyTokens = 10_000_000
	m.idxMu.Unlock()
	for i := 0; i < 200 && m.analyzeNext() > 0; i++ {
	}
	var id string
	for _, e := range m.sessionLibrary().Sessions {
		if e.Source == "ai" && e.DupOf == "" && !uiNeedsAnalysis(&e) {
			id = e.ID
			break
		}
	}
	if id == "" {
		t.Fatal("no analysed session")
	}
	sent := rec.calls()
	if _, err := m.summarizeOne(id); err == nil || !strings.Contains(err.Error(), "already analysed") {
		t.Fatalf("a repeat request should be refused with the reason, got %v", err)
	}
	if rec.calls() != sent {
		t.Fatalf("a repeat request sent %d more prompts", rec.calls()-sent)
	}
	if _, err := m.summarizeOneWith(id, true); err != nil && rec.calls() == sent {
		t.Fatalf("force must analyse again: %v", err)
	}
	on := true
	if got := uiAnalysisNotice(&on, nil, true, false, 5, 3, 8); !strings.Contains(got, "already running: 5 of 8") {
		t.Fatalf("notice = %q", got)
	}
	if got := uiAnalysisNotice(&on, nil, false, false, 5, 3, 8); got != "" {
		t.Fatalf("turning analysis on changes something, notice = %q", got)
	}
	if got := uiAnalysisRunningLine(8, 0, 8); !strings.Contains(got, "up to date") {
		t.Fatalf("line = %q", got)
	}
}

// A session that was analysed after its last activity is not sent to the model again because its stored key is
// stale or missing: it is re-keyed for free.
func TestAnalysedSessionWithAStaleKeyIsRekeyedWithoutAModelCall(t *testing.T) {
	m, _ := uiCorpusManager(t)
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	m.setAnalysis(true)
	m.idxMu.Lock()
	m.index.DailyTokens = 10_000_000
	m.idxMu.Unlock()
	for i := 0; i < 200 && m.analyzeNext() > 0; i++ {
	}
	var id string
	m.idxMu.Lock()
	for _, e := range m.index.Sessions {
		if e.Source == "ai" && e.DupOf == "" && !e.Provisional && !uiNeedsAnalysis(e) {
			e.AnaKey, e.FactsV = "", 1 // what an entry analysed under an older version looks like
			id = e.ID
			break
		}
	}
	m.idxMu.Unlock()
	if id == "" {
		t.Fatal("no analysed session")
	}
	sent := rec.calls()
	for i := 0; i < 5; i++ {
		m.analyzeNext()
	}
	if rec.calls() != sent {
		t.Fatalf("a stale key cost %d model calls, want 0", rec.calls()-sent)
	}
	e, _ := m.sessionEntry(id)
	if uiNeedsAnalysis(&e) {
		t.Fatal("the entry still needs analysis after being re-keyed")
	}
}

func TestFailuresBackOffThenGoToTheDeadLetterAndRefreshRevives(t *testing.T) {
	m, cases := uiCorpusManager(t)
	rec := &uiPromptLog{reply: func(string) (string, error) { return "", errors.New("overloaded token=abcdefgh12345678") }}
	m.cfg.Advisor = rec.advisor
	m.setAnalysis(true)
	m.cfg.Advisor = rec.advisor
	id := cases[0].ID
	only := func() {
		m.idxMu.Lock()
		for k, e := range m.index.Sessions {
			if k != id {
				e.AnaState = "skipped" // keep the test to one session
			}
		}
		m.idxMu.Unlock()
	}
	only()
	if m.analyzeNext() != 0 || rec.calls() != 1 {
		t.Fatalf("first try: calls = %d", rec.calls())
	}
	if e := uiEntry(m, id); e.AnaState != "retry" || e.Tries != 1 || !e.NextTry.After(time.Now()) || strings.Contains(e.AnaErr, "abcdefgh12345678") {
		t.Fatalf("after one failure = %+v", e)
	}
	m.analyzeNext()
	if rec.calls() != 1 {
		t.Fatal("retried before the delay passed")
	}
	for try := 2; try <= uiAnalyzeMaxTries; try++ {
		m.idxMu.Lock()
		m.index.Sessions[id].NextTry = time.Time{}
		m.idxMu.Unlock()
		m.analyzeNext()
	}
	e := uiEntry(m, id)
	if e.AnaState != "dead" || e.Tries != uiAnalyzeMaxTries || e.AnaErr == "" || rec.calls() != uiAnalyzeMaxTries {
		t.Fatalf("not dead after %d tries: %+v calls=%d", uiAnalyzeMaxTries, e, rec.calls())
	}
	m.analyzeNext()
	m.analyzeNext()
	if rec.calls() != uiAnalyzeMaxTries {
		t.Fatal("a dead-lettered session was tried again")
	}
	if lib := m.sessionLibrary(); lib.Totals.Failed != 1 {
		t.Fatalf("failed total = %d", lib.Totals.Failed)
	}
	if e.State == "" || e.Title == "" {
		t.Fatalf("a dead session still needs a deterministic state and title: %+v", e)
	}
	// Refresh summary is the way back.
	rec.reply = nil
	got, err := m.summarizeOne(id)
	if err != nil || got.AnaState != "" || got.Source != "ai" || got.Tries != 0 {
		t.Fatalf("refresh: %+v %v", got, err)
	}
}

func TestDailyBudgetStopsTheWorkerAndRefreshStillWorks(t *testing.T) {
	m, cases := uiCorpusManager(t)
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	m.setAnalysis(true)
	m.cfg.Advisor = rec.advisor
	m.setAnalysisBudget(400)
	for i := 0; i < 20; i++ {
		m.analyzeNext()
	}
	used := m.sessionLibrary().Analysis.Budget
	if rec.calls() < 1 || rec.calls() > 3 || used.Used < 400 || used.Limit != 400 {
		t.Fatalf("calls = %d, budget = %+v", rec.calls(), used)
	}
	before := rec.calls()
	for i := 0; i < 5; i++ {
		m.analyzeNext()
	}
	if rec.calls() != before {
		t.Fatal("the worker kept going past the daily budget")
	}
	if _, err := m.summarizeOne(cases[0].ID); err != nil {
		t.Fatalf("an explicit refresh must still work: %v", err)
	}
	m.idxMu.Lock()
	m.index.BudgetDay = "2000-01-01"
	m.idxMu.Unlock()
	if u := m.sessionLibrary().Analysis.Budget.Used; u != 0 {
		t.Fatalf("budget did not reset on a new day: %d", u)
	}
}

func TestOpenedSessionsGoFirstAndRunningOnesWait(t *testing.T) {
	m, cases := uiCorpusManager(t)
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	m.setAnalysis(true)
	m.cfg.Advisor = rec.advisor
	var target, running string
	for _, c := range cases {
		if c.Name == "failed-then-fixed" {
			target = c.ID
		}
		if c.Name == "running" {
			running = c.ID
		}
	}
	m.prioritize(target)
	if m.analyzeNext() != 1 || uiEntry(m, target).Source != "ai" {
		t.Fatal("the opened session was not analysed first")
	}
	for i := 0; i < 30; i++ {
		m.analyzeNext()
	}
	if uiEntry(m, running).Source == "ai" {
		t.Fatal("a session still in use was analysed by the worker")
	}
}

func TestVersionTwoAnalysisMigratesWithoutAModelCall(t *testing.T) {
	m, cases := uiCorpusManager(t)
	id := cases[0].ID
	e := uiEntry(m, id)
	e.Source, e.AnalysisV, e.Completed, e.Title, e.Description, e.State, e.AnaKey = "ai", 2, "partly", "Fix login redirect on wrong password", "Fixed it.", "", ""
	raw, _ := json.Marshal(e)
	_ = raw
	uiDB().put("session", id, e)
	m.idxMu.Lock()
	m.index = nil
	m.loadIndexLocked()
	m.idxMu.Unlock()
	got := uiEntry(m, id)
	if got.AnalysisV != uiAnalysisVersion || got.AnaKey != uiFactsKey(got) || got.State != "partly" || got.Title != "Fix login redirect on wrong password" || got.Confidence != "low" {
		t.Fatalf("migrated = %+v", got)
	}
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	m.setAnalysis(true)
	m.cfg.Advisor = rec.advisor
	if uiNeedsAnalysis(&got) || rec.calls() != 0 {
		t.Fatal("a migrated entry was queued for analysis")
	}
	// Older than version 2 is analysed again.
	old := got
	old.AnalysisV = 1
	if !uiNeedsAnalysis(&old) {
		t.Fatal("version 1 should be analysed again")
	}
}

func TestSameTitleInOneFolderGetsTheDate(t *testing.T) {
	m, cases := uiCorpusManager(t)
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	m.analyzeSessionWhy(uiEntry(m, cases[0].ID), true)
	m.analyzeSessionWhy(uiEntry(m, cases[1].ID), true)
	a, b := uiEntry(m, cases[0].ID), uiEntry(m, cases[1].ID)
	if a.Title == b.Title || !strings.HasPrefix(b.Title, a.Title) || len([]rune(b.Title)) > uiTitleMax {
		t.Fatalf("titles %q and %q", a.Title, b.Title)
	}
}

func TestEmptySessionsAreSkippedWithAReasonAndNeverSent(t *testing.T) {
	m, cases := uiCorpusManager(t)
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	for _, c := range cases {
		if c.Name == "empty" {
			if n, _ := m.analyzeSessionWhy(uiEntry(m, c.ID), true); n != 0 || rec.calls() != 0 {
				t.Fatal("an empty session was sent")
			}
		}
	}
}

func TestInterruptAndCommandEchoesAreNotRequests(t *testing.T) {
	_, cases := uiCorpusManager(t)
	for _, c := range cases {
		if c.Name != "interrupted" && c.Name != "empty" {
			continue
		}
		f, dg, _ := uiScanAgent("claude", c.Path, true)
		if c.Name == "empty" && (f.Turns != 0 || dg.First != "") {
			t.Errorf("a slash-command echo counted as a request: %+v", f)
		}
		if c.Name == "interrupted" && (f.Turns != 1 || dg.LatestRequest != dg.First || !dg.Tail.Interrupted) {
			t.Errorf("interrupt handling: %+v %+v", f, dg)
		}
	}
}

func TestPagesShowStateEvidenceBudgetAndReanalyse(t *testing.T) {
	b, _ := uiStaticFS.ReadFile("ui_static/app.js")
	for _, want := range []string{"function stateChip", "Budget today", "Reanalyse", "Analysis gave up"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
}

func TestModelVerdictNeverRaisesConfidenceOrPromotesCursorUnclearToDone(t *testing.T) {
	// Cursor records no results: a lazy "yes" cannot turn unclear into done.
	st, conf, note := uiApplyModelVerdict("cursor", uiStateUnclear, "low", "yes")
	if st != uiStateUnclear || conf != "low" || !strings.Contains(note, "Cursor records no tool results") {
		t.Fatalf("cursor yes -> %s/%s %q", st, conf, note)
	}
	// A cautious verdict is still taken, still low.
	if st, conf, _ := uiApplyModelVerdict("cursor", uiStateUnclear, "low", "partly"); st != uiStatePartly || conf != "low" {
		t.Fatalf("cursor partly -> %s/%s", st, conf)
	}
	if st, conf, _ := uiApplyModelVerdict("cursor", uiStateUnclear, "low", "no"); st != uiStateFailed || conf != "low" {
		t.Fatalf("cursor no -> %s/%s", st, conf)
	}
	// Claude records results, so the model may settle an open outcome, but only at low confidence.
	if st, conf, _ := uiApplyModelVerdict("claude", uiStateUnclear, "low", "yes"); st != uiStateDone || conf != "low" {
		t.Fatalf("claude yes -> %s/%s", st, conf)
	}
	// Whatever confidence came in, it never comes out higher than low.
	for _, agent := range []string{"claude", "codex", "cursor"} {
		for _, said := range []string{"yes", "partly", "no", "unclear"} {
			if _, conf, _ := uiApplyModelVerdict(agent, uiStateUnclear, "medium", said); conf != "low" {
				t.Fatalf("%s %s raised confidence to %s", agent, said, conf)
			}
		}
	}
}

func TestCursorSessionStaysUnclearWhenTheModelSaysYes(t *testing.T) {
	// A Cursor transcript with no recorded results ends unclear/low, the only state the model is asked about.
	o := uiClassifyOutcome("cursor", uiSessionFacts{Turns: 1, Tools: 3, Edits: 1, Checks: 1}, uiEnding{EndedOn: "assistant"}, -1)
	if o.State != uiStateUnclear || o.Confidence != "low" {
		t.Fatalf("outcome = %+v", o)
	}
	if st, _, _ := uiApplyModelVerdict("cursor", o.State, o.Confidence, "yes"); st != uiStateUnclear {
		t.Fatalf("state = %s", st)
	}
}

func TestNonEnglishLastMessageIsSentimentUnknownNotNeutral(t *testing.T) {
	for in, want := range map[string]bool{"ありがとう、完璧です": true, "спасибо большое": true, "gracias, está perfecto": false, "ok": false, "why is the build red": false, "danke schön, läuft": false} {
		if got := uiNotEnglish(in); got != want {
			t.Errorf("%q = %v, want %v", in, got, want)
		}
	}
	var d uiDigest
	d.Turns = append(d.Turns, uiDigestTurn{})
	d.noteRequest("ありがとう、完璧です")
	if d.Tail.FinalUser != "unknown" {
		t.Fatalf("FinalUser = %q", d.Tail.FinalUser)
	}
	o := uiClassifyOutcome("claude", uiSessionFacts{Turns: 2, Tools: 2}, d.Tail, -1)
	if !strings.Contains(strings.Join(o.Evidence, "|"), "Sentiment unknown") {
		t.Fatalf("evidence = %v", o.Evidence)
	}
	d.noteRequest("thanks, perfect")
	if d.Tail.FinalUser != "positive" {
		t.Fatalf("English thanks = %q", d.Tail.FinalUser)
	}
}

func TestAnalysisBudgetCountsTheWorkflowContextTheAdvisorAppends(t *testing.T) {
	m, repo, _ := uiIndexManager(t)
	p := filepath.Join(ConfigDir(), "skills", "dev-workflow-rules", "SKILL.md")
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte(strings.Repeat("Prefer small changes. ", 200)), 0o644)
	ctx := workflowAdvisorContext()
	if len(ctx) < 4000 {
		t.Fatalf("the test workflow context was not found (%d bytes)", len(ctx))
	}
	dir := filepath.Join(ConfigDir(), "projects", "enc")
	uiWriteRichTranscript(t, dir, uiTestSessA, repo)
	var sent string
	reply := "TITLE: Fix login and logout\nSUMMARY: Repaired the login bug, then logout.\nDIFFERENTLY: Run the tests first."
	m.cfg.Advisor = func(_, _ string, _ bool, prompt string) (string, error) { sent = prompt; return reply, nil }
	m.indexSessions(100)
	m.setAnalysis(true)
	if m.analyzeNext() != 1 {
		t.Fatal("not analysed")
	}
	got := m.sessionLibrary().Sessions[0].TokensUsed
	if want := uiEstimateTokens(sent, ctx, reply); got != want || got < uiEstimateTokens(sent, reply)+len(ctx)/4-2 {
		t.Fatalf("tokens = %d, want %d (the appended workflow context is %d bytes)", got, want, len(ctx))
	}
}

// A provisional analysis (made while the session was open) is redone once the session is idle. When that redo is
// satisfied by an identical copy's analysis, the entry must stop being provisional, or the worker picks it again on
// every tick and, being the newest, starves every older session.
func TestSharedAnalysisClearsTheProvisionalFlag(t *testing.T) {
	m, cases := uiCorpusManager(t)
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	m.setAnalysis(true)
	dup := ""
	for _, c := range cases {
		if c.Name == "resumed-copy" {
			dup = c.ID
		}
	}
	if n, why := m.analyzeSessionWhy(uiEntry(m, cases[0].ID), true); n != 1 {
		t.Fatalf("twin not analysed: %s", why)
	}
	m.idxMu.Lock()
	e := m.index.Sessions[dup]
	e.Provisional, e.Source, e.Completed, e.Title = true, "ai", "unclear", "Earlier provisional title"
	e.AnalysisV = uiAnalysisVersion
	m.saveIndexLocked()
	m.idxMu.Unlock()
	if n, why := m.analyzeSessionWhy(uiEntry(m, dup), false); n != 1 {
		t.Fatalf("copy not analysed: %s", why)
	}
	got := uiEntry(m, dup)
	if got.DupOf == "" {
		t.Skip("copy was analysed on its own, not shared")
	}
	if got.Provisional {
		t.Fatalf("entry shared from an identical copy is still provisional, so it is re-picked forever")
	}
}

// The library's analysed count must agree with the worker: an entry analysed under an older analysis version is
// still waiting for the worker, so it is pending, not analysed.
func TestLibraryCountsAnEntryFromAnOlderAnalysisVersionAsPending(t *testing.T) {
	m, cases := uiCorpusManager(t)
	rec := &uiPromptLog{}
	m.cfg.Advisor = rec.advisor
	if n, why := m.analyzeSessionWhy(uiEntry(m, cases[0].ID), true); n != 1 {
		t.Fatalf("not analysed: %s", why)
	}
	before := m.sessionLibrary().Totals
	m.idxMu.Lock()
	m.index.Sessions[cases[0].ID].AnalysisV = uiAnalysisVersion - 1
	m.saveIndexLocked()
	m.idxMu.Unlock()
	after := m.sessionLibrary().Totals
	if after.Analyzed != before.Analyzed-1 || after.Pending != before.Pending+1 {
		t.Fatalf("analysed %d -> %d, pending %d -> %d; the stale entry should move from analysed to pending", before.Analyzed, after.Analyzed, before.Pending, after.Pending)
	}
}
