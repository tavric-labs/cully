package cully

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPythonCheckResultsReachTaskAndTerminalFeedback(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude))
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "check"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, uiWaiting)
	defer a.stop()
	for _, command := range []string{"python3 -m unittest -v", "/bin/zsh -lc 'python3 -m unittest -v'", "python -m pytest -q"} {
		event := toolEvent{ToolName: "exec_command", ToolInput: json.RawMessage(`{"cmd":` + quoteUIRegressionCommand(command) + `}`)}
		if toolClass(event) != 'T' {
			t.Fatalf("terminal missed %q", command)
		}
		a.journalToolResult(uiToolUse{Name: "Bash", Command: command, Sig: commandSig(command)}, false)
	}
	got := a.summary()
	if got.Checks.Passed != 3 || got.Checks.Last != "passed" || got.EditsSinceCheck != 0 {
		t.Fatalf("task checks: %+v", got)
	}
	a.journalToolResult(uiToolUse{Name: "Bash", Command: "python3 -m unittest -v"}, true)
	if got := a.summary(); got.Checks.Failed != 1 || got.Checks.Last != "failed" {
		t.Fatalf("failed check lost: %+v", got)
	}
}

func quoteUIRegressionCommand(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestCursorTimestampedSnapshotDoesNotRepeatProgress(t *testing.T) {
	r := &uiCursorRunner{}
	parse := func(raw string) uiParsed {
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatal(err)
		}
		return r.event(m)
	}
	parse(`{"type":"assistant","timestamp_ms":1,"message":{"content":[{"type":"text","text":"I will "}]}}`)
	parse(`{"type":"assistant","timestamp_ms":2,"message":{"content":[{"type":"text","text":"check it."}]}}`)
	complete := parse(`{"type":"assistant","timestamp_ms":3,"model_call_id":"call-1","message":{"content":[{"type":"text","text":"I will check it."}]}}`)
	tool := parse(`{"type":"tool_call","subtype":"started","call_id":"tool-1","tool_call":{"shellToolCall":{"args":{"command":"ls"}}}}`)
	var texts []string
	for _, p := range []uiParsed{complete, tool} {
		for _, e := range p.Events {
			if e.Kind == "text" {
				texts = append(texts, e.Text)
			}
		}
	}
	if len(texts) != 1 || texts[0] != "I will check it." {
		t.Fatalf("duplicated progress: %q", texts)
	}
}

func TestSavedReportSurvivesManagerRestartWithoutConversationOrSecrets(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude))
	a, err := m.start(uiStartRequest{Repo: repo, Title: "Invoice", Prompt: "Repair invoice"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, uiWaiting)
	a.add(uiEvent{Kind: "text", Text: "Verified. Authorization: Bearer abcdefghijklmnop123456"})
	a.stop()
	uiWaitState(t, a, uiStopped)
	m.saveTask(a) // wait for the durable stop snapshot before simulating a new process
	// A new manager has no live agents, but reads the same durable store.
	next := newUIManager(m.cfg)
	srv := &uiServer{m: next}
	req := httptest.NewRequest("GET", "/api/agents/"+a.id+"/report?download=1&transcript=1", nil)
	req.SetPathValue("id", a.id)
	rec := httptest.NewRecorder()
	srv.reportGet(rec, req)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "Invoice") || !strings.Contains(body, "Saved at the end") || strings.Contains(body, "Conversation,") || strings.Contains(body, "abcdefghijklmnop123456") {
		t.Fatalf("unsafe or missing saved report: %d %s", rec.Code, body)
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "invoice-report.html") {
		t.Fatal("download name lost")
	}
	next.cfg.HideSessionsIn = []string{repo}
	hidden := httptest.NewRecorder()
	srv.reportGet(hidden, req)
	if hidden.Code != 404 {
		t.Fatalf("hidden repository report exposed: %d", hidden.Code)
	}
}
