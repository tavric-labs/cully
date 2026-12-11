package cully

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func uiActTestAgent(t *testing.T, harness string) *uiAgent {
	t.Helper()
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-secret-1")
	a := &uiAgent{id: "act1", title: "t", state: uiWorking, mgr: m, created: time.Now(), uses: map[string]uiToolUse{}, files: map[string]struct{}{}, tokens: m.cfg.Tokens, notify: make(chan struct{})}
	a.req.Harness = harness
	return a
}

func uiActFind(items []uiActItem, kind string) *uiActItem {
	for i := range items {
		if items[i].Kind == kind {
			return &items[i]
		}
	}
	return nil
}

func TestClaudeSubagentIsTrackedFromStartThroughItsOwnCallsToTheResult(t *testing.T) {
	a := uiActTestAgent(t, "claude")
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"ag1","name":"Agent","input":{"description":"Find the retry code","subagent_type":"Explore","prompt":"search"}}]}}`))
	if b := a.snapshot().Activity; b == nil || b.Subagents != 1 || b.Harness != "claude" {
		t.Fatalf("brief after start = %+v", b)
	}
	// The subagent's own calls carry the id of the call that started it.
	a.handleLine([]byte(`{"type":"assistant","parent_tool_use_id":"ag1","message":{"content":[{"type":"tool_use","id":"s1","name":"Grep","input":{"pattern":"retry"}}]}}`))
	a.handleLine([]byte(`{"type":"assistant","parent_tool_use_id":"ag1","message":{"content":[{"type":"tool_use","id":"s2","name":"Read","input":{"file_path":"/x/retry.go"}}]}}`))
	v := a.activitySnapshot()
	it := uiActFind(v.Items, uiActSubagent)
	if it == nil || it.State != "running" || it.Name != "Explore" || it.Title != "Find the retry code" || it.Tools != 2 || !strings.HasPrefix(it.Last, "Read ") {
		t.Fatalf("item = %+v", it)
	}
	if b := a.snapshot().Activity; b == nil || !strings.HasPrefix(b.Latest, "Read ") {
		t.Fatalf("latest action = %+v", b)
	}
	a.handleLine([]byte(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"ag1","content":"found it"}]}}`))
	it = uiActFind(a.activitySnapshot().Items, uiActSubagent)
	if it.State != "done" {
		t.Fatalf("after result: %+v", it)
	}
	if a.snapshot().Activity != nil {
		t.Fatal("nothing runs inside the task now, so the list must carry no activity")
	}
}

func TestClaudeSubagentFailureAndBackgroundAgentLifecycle(t *testing.T) {
	a := uiActTestAgent(t, "claude")
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"ag1","name":"Task","input":{"description":"bad","subagent_type":"general-purpose"}}]}}`))
	a.handleLine([]byte(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"ag1","is_error":true,"content":"boom"}]}}`))
	if it := uiActFind(a.activitySnapshot().Items, uiActSubagent); it.State != "failed" {
		t.Fatalf("failed call = %+v", it)
	}
	// A background agent returns at once; the task lines end it.
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"ag2","name":"Agent","input":{"description":"long review","subagent_type":"reviewer","run_in_background":true}}]}}`))
	a.handleLine([]byte(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"ag2","content":"Async agent launched"}]}}`))
	a.handleLine([]byte(`{"type":"system","subtype":"task_started","task_id":"tk9","tool_use_id":"ag2","description":"long review","task_type":"local_agent"}`))
	a.handleLine([]byte(`{"type":"system","subtype":"task_progress","task_id":"tk9","description":"long review","usage":{"total_tokens":1200,"tool_uses":7,"duration_ms":4000},"summary":"reading the diff"}`))
	var live *uiActItem
	for _, it := range a.activitySnapshot().Items {
		if it.Title == "long review" {
			c := it
			live = &c
		}
	}
	if live == nil || live.State != "running" || live.Tools != 7 || live.Tokens != 1200 || live.Last != "reading the diff" {
		t.Fatalf("background agent = %+v", live)
	}
	a.handleLine([]byte(`{"type":"system","subtype":"task_notification","task_id":"tk9","status":"completed","summary":"done reviewing"}`))
	for _, it := range a.activitySnapshot().Items {
		if it.Title == "long review" && it.State != "done" {
			t.Fatalf("after notification = %+v", it)
		}
	}
}

func TestClaudeWorkflowComesFromTaskLines(t *testing.T) {
	a := uiActTestAgent(t, "claude")
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"wf1","name":"Workflow","input":{"name":"review-changes","run_in_background":true}}]}}`))
	a.handleLine([]byte(`{"type":"system","subtype":"task_started","task_id":"w7","tool_use_id":"wf1","description":"Review changed files","task_type":"local_workflow","workflow_name":"review-changes"}`))
	a.handleLine([]byte(`{"type":"system","subtype":"task_progress","task_id":"w7","usage":{"tool_uses":12,"total_tokens":9000},"summary":"Verify phase"}`))
	v := a.activitySnapshot()
	it := uiActFind(v.Items, uiActWorkflow)
	if it == nil || it.Name != "review-changes" || it.Tools != 12 || it.Last != "Verify phase" || v.Brief.Workflows != 1 {
		t.Fatalf("workflow = %+v brief = %+v", it, v.Brief)
	}
	a.handleLine([]byte(`{"type":"system","subtype":"task_notification","task_id":"w7","status":"failed"}`))
	if it := uiActFind(a.activitySnapshot().Items, uiActWorkflow); it.State != "failed" {
		t.Fatalf("workflow after failure = %+v", it)
	}
}

func TestClaudeBackgroundShellJobIsFollowedAndNeverStoresItsCommand(t *testing.T) {
	a := uiActTestAgent(t, "claude")
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"b1","name":"Bash","input":{"command":"TOKEN=hunter2 ./serve --port 9","description":"Dev server","run_in_background":true}}]}}`))
	a.handleLine([]byte(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b1","content":"Command running in background with ID: bash_42"}]}}`))
	v := a.activitySnapshot()
	it := uiActFind(v.Items, uiActBackground)
	if it == nil || it.State != "running" || it.Title != "Dev server" || v.Brief.Background != 1 {
		t.Fatalf("background job = %+v", it)
	}
	if raw, _ := json.Marshal(v); strings.Contains(string(raw), "hunter2") || strings.Contains(string(raw), "--port") {
		t.Fatalf("the command leaked into the activity: %s", raw)
	}
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"b2","name":"BashOutput","input":{"bash_id":"bash_42"}}]}}`))
	a.handleLine([]byte(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b2","content":"<status>running</status>"}]}}`))
	if it := uiActFind(a.activitySnapshot().Items, uiActBackground); it.State != "running" || it.Last != "checked its output" {
		t.Fatalf("after a check: %+v", it)
	}
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"b3","name":"KillShell","input":{"shell_id":"bash_42"}}]}}`))
	a.handleLine([]byte(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b3","content":"killed"}]}}`))
	if it := uiActFind(a.activitySnapshot().Items, uiActBackground); it.State != "stopped" {
		t.Fatalf("after kill: %+v", it)
	}
	// A plain foreground command is not a background job.
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"b4","name":"Bash","input":{"command":"ls"}}]}}`))
	if n := len(a.activitySnapshot().Items); n != 1 {
		t.Fatalf("a foreground command became an item: %d items", n)
	}
}

func TestActivityTitlesAreRedactedAndTheItemsDoNotOutliveTheTask(t *testing.T) {
	a := uiActTestAgent(t, "claude")
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"ag1","name":"Agent","input":{"description":"use tok-secret-1 to fetch","subagent_type":"x"}}]}}`))
	raw, _ := json.Marshal(a.activitySnapshot())
	if strings.Contains(string(raw), "tok-secret-1") {
		t.Fatalf("a token reached the activity: %s", raw)
	}
	a.mu.Lock()
	a.state = uiDone
	a.mu.Unlock()
	if a.snapshot().Activity != nil {
		t.Fatal("a finished task must show no running activity")
	}
	v := a.activitySnapshot()
	if v.Running || v.Items[0].State != "stopped" {
		t.Fatalf("items of a finished task = %+v running=%v", v.Items, v.Running)
	}
}

func TestCodexAndCursorShowOnlyTheCallsTheyReport(t *testing.T) {
	for _, h := range []string{"codex", "cursor"} {
		a := uiActTestAgent(t, h)
		a.applyParsed(uiParsed{
			Uses:   map[string]uiToolUse{"c1": {Name: "shell"}},
			Events: []uiEvent{{Kind: "tool", Tool: "shell", Text: "npm test", ID: "c1"}},
		})
		// A subagent-looking tool name must not be invented into a subagent for a harness that does not report them.
		a.applyParsed(uiParsed{Uses: map[string]uiToolUse{"c2": {Name: "Agent"}}, Events: []uiEvent{{Kind: "tool", Tool: "Agent", Text: "x", ID: "c2"}}})
		v := a.activitySnapshot()
		if v.Brief.Calls != 2 || v.Brief.Subagents != 0 || uiActFind(v.Items, uiActSubagent) != nil {
			t.Fatalf("%s: brief = %+v items = %+v", h, v.Brief, v.Items)
		}
		if !strings.Contains(v.Note, "does not report subagents") || v.Label == "Claude" {
			t.Fatalf("%s: label %q note %q", h, v.Label, v.Note)
		}
		a.applyParsed(uiParsed{Results: []uiToolResult{{ID: "c1"}}})
		if b := a.snapshot().Activity; b == nil || b.Calls != 1 || b.Latest != "x" {
			t.Fatalf("%s: after one result %+v", h, b)
		}
		a.applyParsed(uiParsed{TurnDone: true}) // a call cannot outlive its turn
		if a.snapshot().Activity != nil {
			t.Fatalf("%s: calls left running after the turn", h)
		}
	}
}

func TestActivityEndpointListPayloadAndRollup(t *testing.T) {
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	srv := httptest.NewServer(newUIServer(m, uiTestToken, false))
	t.Cleanup(srv.Close)
	a := &uiAgent{id: "act9", title: "Inner work", state: uiWorking, mgr: m, created: time.Now(), uses: map[string]uiToolUse{}, files: map[string]struct{}{}, tokens: m.cfg.Tokens, notify: make(chan struct{})}
	m.mu.Lock()
	m.agents["act9"] = a
	m.order = append(m.order, "act9")
	m.mu.Unlock()
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"ag1","name":"Agent","input":{"description":"scan","subagent_type":"Explore"}}]}}`))

	res := uiDo(t, "GET", srv.URL+"/api/agents/act9/activity", nil, uiAuthed)
	var act uiTaskActivity
	if err := json.NewDecoder(res.Body).Decode(&act); err != nil || len(act.Items) != 1 || act.Brief.Subagents != 1 || act.Label != "Claude" || !act.Running {
		t.Fatalf("activity = %+v err = %v", act, err)
	}
	res = uiDo(t, "GET", srv.URL+"/api/agents", nil, uiAuthed)
	var list []uiAgentView
	if err := json.NewDecoder(res.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, v := range list {
		if v.ID == "act9" {
			found = v.Activity != nil && v.Activity.Subagents == 1
		}
	}
	if !found {
		t.Fatalf("the task list did not carry the counts: %+v", list)
	}
	if in := m.running().Inside; len(in) != 1 || in[0].TaskID != "act9" || in[0].Label != "Claude" || in[0].Brief.Subagents != 1 {
		t.Fatalf("running().Inside = %+v", in)
	}
}

func TestActivityIndexesStayBoundedAndTheEndOfATaskClosesEverything(t *testing.T) {
	a := uiActTestAgent(t, "claude")
	for i := 0; i < 400; i++ {
		id := "w" + uiItoa(i)
		a.handleLine([]byte(`{"type":"system","subtype":"task_started","task_id":"` + id + `","tool_use_id":"` + id + `","description":"job","task_type":"local_workflow"}`))
		a.handleLine([]byte(`{"type":"system","subtype":"task_notification","task_id":"` + id + `","status":"completed"}`))
	}
	tr := &a.activity
	tr.mu.Lock()
	n, u, k, s := len(tr.items), len(tr.byUse), len(tr.byTask), len(tr.shells)
	tr.mu.Unlock()
	if n > uiActMaxItems+1 || u > 4*uiActMaxItems || k > 4*uiActMaxItems || s != 0 {
		t.Fatalf("indexes grew: items=%d byUse=%d byTask=%d shells=%d", n, u, k, s)
	}
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"ag1","name":"Agent","input":{"description":"scan","subagent_type":"Explore","run_in_background":true}}]}}`))
	a.setState(uiDone)
	for _, it := range tr.snapshot(time.Now(), true) { // even read as live, nothing is left running
		if it.State == "running" {
			t.Fatalf("still running after the task ended: %+v", it)
		}
	}
}

func TestActivityDoesNotInventAKindAndNeverCopiesCommandsOrQueries(t *testing.T) {
	a := uiActTestAgent(t, "claude")
	a.handleLine([]byte(`{"type":"system","subtype":"task_progress","task_id":"x1","description":"mystery"}`))
	if n := len(a.activitySnapshot().Items); n != 0 {
		t.Fatalf("a task line with no type opened an item: %d", n)
	}
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"ag1","name":"Agent","input":{"description":"d","subagent_type":"x"}}]}}`))
	a.handleLine([]byte(`{"type":"assistant","parent_tool_use_id":"ag1","message":{"content":[{"type":"tool_use","id":"s1","name":"WebFetch","input":{"url":"https://h.example/p?key=sekret"}}]}}`))
	raw, _ := json.Marshal(a.activitySnapshot())
	if strings.Contains(string(raw), "sekret") {
		t.Fatalf("a query string leaked: %s", raw)
	}
	c := uiActTestAgent(t, "codex")
	c.applyParsed(uiParsed{Uses: map[string]uiToolUse{"c1": {Name: "shell"}}, Events: []uiEvent{{Kind: "tool", Tool: "shell", Text: "curl -H 'Authorization: Bearer hunter2' x", ID: "c1"}}})
	raw, _ = json.Marshal(c.activitySnapshot())
	if strings.Contains(string(raw), "hunter2") {
		t.Fatalf("a command line leaked: %s", raw)
	}
}
