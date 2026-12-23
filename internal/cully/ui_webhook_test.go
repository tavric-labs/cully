package cully

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWebhookTask(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	srv, _, repo := uiTestServer(t, false)
	post := func(auth string, body any) *http.Response {
		return uiDo(t, "POST", srv.URL+"/webhook/task", body, func(r *http.Request) {
			if auth != "" {
				r.Header.Set("Authorization", auth)
			}
		})
	}
	if res := post("", map[string]string{"prompt": "hi"}); res.StatusCode != 404 {
		t.Fatalf("disabled webhook = %d, want 404", res.StatusCode)
	}
	tok, err := runUIWebhook(nil)
	if err != nil || len(tok) < 32 {
		t.Fatalf("token %q err %v", tok, err)
	}
	if res := post("Bearer wrong", map[string]string{"prompt": "hi"}); res.StatusCode != 401 {
		t.Fatalf("wrong secret = %d, want 401", res.StatusCode)
	}
	if res := post("Bearer "+uiTestToken, map[string]string{"prompt": "hi"}); res.StatusCode != 401 {
		t.Fatalf("UI sign-in code must not open the webhook, got %d", res.StatusCode)
	}
	if res := post("Bearer "+tok, map[string]string{"prompt": " "}); res.StatusCode != 400 {
		t.Fatalf("empty prompt = %d, want 400", res.StatusCode)
	}
	res := post("Bearer "+tok, map[string]string{"prompt": "summarize the repo", "repo": repo})
	if res.StatusCode != 201 {
		t.Fatalf("valid request = %d", res.StatusCode)
	}
	get := func(auth, id string) *http.Response {
		return uiDo(t, "GET", srv.URL+"/webhook/task/"+id, nil, func(r *http.Request) { r.Header.Set("Authorization", auth) })
	}
	get2 := func(auth, path string) *http.Response {
		return uiDo(t, "GET", srv.URL+path, nil, func(r *http.Request) { r.Header.Set("Authorization", auth) })
	}
	var started struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(res.Body).Decode(&started)
	if r := get("Bearer "+uiTestToken, started.ID); r.StatusCode != 401 {
		t.Fatalf("status with UI code = %d, want 401", r.StatusCode)
	}
	if r := get("Bearer "+tok, "nope"); r.StatusCode != 404 {
		t.Fatalf("unknown task = %d, want 404", r.StatusCode)
	}
	if r := get("Bearer "+tok, started.ID); r.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", r.StatusCode)
	}
	lr := get2("Bearer "+tok, "/webhook/tasks")
	var listed []map[string]any
	if lr.StatusCode != 200 || json.NewDecoder(lr.Body).Decode(&listed) != nil || len(listed) == 0 {
		t.Fatalf("list = %d %v", lr.StatusCode, listed)
	}
	if _, leaked := listed[0]["worktree"]; leaked {
		t.Fatal("webhook list must not expose the worktree path")
	}
	if r := get2("Bearer "+uiTestToken, "/webhook/tasks"); r.StatusCode != 401 {
		t.Fatalf("list with UI code = %d, want 401", r.StatusCode)
	}
	pm := func(auth, path string, body any) *http.Response {
		return uiDo(t, "POST", srv.URL+path, body, func(r *http.Request) { r.Header.Set("Authorization", auth) })
	}
	if r := pm("Bearer "+uiTestToken, "/webhook/task/"+started.ID+"/stop", nil); r.StatusCode != 401 {
		t.Fatalf("stop with UI code = %d, want 401", r.StatusCode)
	}
	if r := pm("Bearer "+tok, "/webhook/task/nope/message", map[string]string{"text": "hi"}); r.StatusCode != 404 {
		t.Fatalf("message to unknown task = %d, want 404", r.StatusCode)
	}
	if r := pm("Bearer "+tok, "/webhook/task/"+started.ID+"/stop", nil); r.StatusCode != 204 {
		t.Fatalf("stop = %d, want 204", r.StatusCode)
	}
	if res := post("Bearer "+tok, map[string]string{"prompt": "x", "mode": "root"}); res.StatusCode != 400 {
		t.Fatalf("bad mode = %d, want 400", res.StatusCode)
	}
	again, _ := runUIWebhook(nil)
	rotated, _ := runUIWebhook([]string{"--rotate"})
	if again != tok || rotated == tok || strings.TrimSpace(rotated) == "" {
		t.Fatal("token should be stable until rotated")
	}
	if res := post("Bearer "+tok, map[string]string{"prompt": "x"}); res.StatusCode != 401 {
		t.Fatalf("old secret after rotate = %d, want 401", res.StatusCode)
	}
}

// A phone can allow or deny one waiting tool call, never "allow for the rest of the task", and an allow
// must quote the hash of what it was shown.
func TestWebhookPermission(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	a := &uiAgent{id: "t1", tokens: m.cfg.Tokens, notify: make(chan struct{}), done: make(chan struct{})}
	if a.startPermServer() == "" {
		t.Fatal("the permission socket could not be made")
	}
	t.Cleanup(a.stopPermServer)
	m.mu.Lock()
	m.agents["t1"] = a
	m.mu.Unlock()
	uiDB().put(webhookTaskNS, "t1", true)
	sock := filepath.Join(a.perm.dir, "p.sock")

	ans := uiAskSocket(t, sock, "Bash", `{"command":"go test ./...","description":"run tests"}`)
	pend := uiWaitPending(t, a, 1)
	shown := webhookPermissions(a)
	if len(shown) != 1 || shown[0]["id"] != pend[0].ID || shown[0]["hash"] != pend[0].Hash || shown[0]["tool"] != "Bash" {
		t.Fatalf("shown to the phone: %+v", shown)
	}
	if err := m.webhookPermission("t1", pend[0].ID, "allow_always", pend[0].Hash); err == nil {
		t.Fatal("the phone must not grant allow-for-the-task")
	}
	if err := m.webhookPermission("t1", pend[0].ID, "allow", "not-the-hash"); err == nil {
		t.Fatal("an allow for something other than what was shown was accepted")
	}
	if err := m.webhookPermission("nope", pend[0].ID, "deny", ""); !errors.Is(err, errWebhookNoTask) {
		t.Fatalf("unknown task = %v", err)
	}
	if err := m.webhookPermission("t1", pend[0].ID, "allow", pend[0].Hash); err != nil {
		t.Fatal(err)
	}
	if v := <-ans; v["behavior"] != "allow" {
		t.Fatalf("answer = %v", v)
	}
	if got := webhookPermissions(a); len(got) != 0 {
		t.Fatalf("still shown after the answer: %+v", got)
	}

	ans = uiAskSocket(t, sock, "Bash", `{"command":"rm -rf build","description":"clean"}`)
	pend = uiWaitPending(t, a, 1)
	if err := m.webhookPermission("t1", pend[0].ID, "deny", ""); err != nil {
		t.Fatal(err)
	}
	if v := <-ans; v["behavior"] != "deny" {
		t.Fatalf("deny answer = %v", v)
	}
}

// A plan approval reaches the phone as the plan's text, not as the JSON it arrived in.
func TestWebhookPermissionsShowThePlanAsText(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	a := &uiAgent{id: "t1", tokens: m.cfg.Tokens, notify: make(chan struct{}), done: make(chan struct{})}
	if a.startPermServer() == "" {
		t.Fatal("the permission socket could not be made")
	}
	t.Cleanup(a.stopPermServer)
	_ = uiAskSocket(t, filepath.Join(a.perm.dir, "p.sock"), "ExitPlanMode", `{"plan":"# Plan\n\n1. Add a line"}`)
	uiWaitPending(t, a, 1)
	got := webhookPermissions(a)
	if len(got) != 1 || got[0]["tool"] != "ExitPlanMode" || got[0]["summary"] != "# Plan\n\n1. Add a line" || strings.Contains(got[0]["input"].(string), `"plan"`) {
		t.Fatalf("plan approval = %+v", got)
	}
}

func TestWebhookListsTasksSavedBeforeARestart(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	repo := t.TempDir()
	now := time.Now().UTC()
	uiDB().put("task", "oldtask1", uiTaskRecord{ID: "oldtask1", Title: "How many VMs", Repo: repo, State: uiStopped, Stop: "restart", Created: now.Add(-time.Hour), Updated: now.Add(-time.Minute), Last: "I checked three hosts"})
	uiDB().put("task", "browser1", uiTaskRecord{ID: "browser1", Title: "Started in the browser", Repo: repo, State: uiStopped, Created: now.Add(-time.Hour), Updated: now.Add(-time.Minute)})
	uiDB().put(webhookTaskNS, "oldtask1", true)
	for _, task := range m.webhookList() {
		if task["id"] == "browser1" {
			t.Fatalf("a task not started through the webhook is listed: %v", task)
		}
	}
	if _, err := m.webhookDetail("browser1"); err == nil {
		t.Fatal("a task not started through the webhook has a detail")
	}
	var found map[string]any
	for _, task := range m.webhookList() {
		if task["id"] == "oldtask1" {
			found = task
		}
	}
	if found == nil || found["title"] != "How many VMs" || found["state"] != uiStopped {
		t.Fatalf("a saved task is missing from the list: %v", found)
	}
	d, err := m.webhookDetail("oldtask1")
	if err != nil {
		t.Fatalf("a saved task answers no such task: %v", err)
	}
	if ev, _ := d["events"].([]map[string]any); len(ev) != 1 || !strings.Contains(ev[0]["text"].(string), "before the last restart") {
		t.Fatalf("detail events = %v", d["events"])
	}
	if _, err := m.webhookDetail("nope"); err == nil {
		t.Fatal("an unknown task was found")
	}
}

func TestAMessageResumesATaskSavedBeforeARestart(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	m, _, repo := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	now := time.Now().UTC()
	uiDB().put("task", "phone001", uiTaskRecord{ID: "phone001", Title: "Check the VMs", Repo: repo, State: uiStopped, Stop: "restart", Mode: "plan", Created: now.Add(-time.Hour), Updated: now.Add(-time.Minute), Last: "I listed three hosts", Prompt: "check the vms"})
	uiDB().put(webhookTaskNS, "phone001", true)
	if _, err := m.webhookMessage("phone001", " "); err == nil {
		t.Fatal("an empty message resumed the task")
	}
	if _, err := m.webhookMessage("browser-only", "hello"); err == nil {
		t.Fatal("a task not started through the webhook was resumed")
	}
	if _, err := m.webhookMessage("phone001", "carry on with the second host"); err != nil {
		t.Fatalf("resume: %v", err)
	}
	a, ok := m.webhookAgent("phone001")
	if !ok {
		t.Fatal("the resumed task has no run")
	}
	uiWaitFor(t, "the resumed task to run", func() bool { return a.snapshot().State != uiStopped })
	count := 0
	for _, task := range m.webhookList() {
		if task["id"] == "phone001" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("the resumed task is listed %d times, want once", count)
	}
	if d, err := m.webhookDetail("phone001"); err != nil || d["id"] != "phone001" {
		t.Fatalf("detail after resume: %v %v", d["id"], err)
	}
}
