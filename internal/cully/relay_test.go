package cully

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type relayRig struct {
	t        *testing.T
	rs       *relayServer
	srv      *httptest.Server
	app, hos string
	skew     atomic.Int64 // nanoseconds the relay's clock is ahead
}

func newRelayRig(t *testing.T) *relayRig {
	t.Helper()
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	rg := &relayRig{t: t, rs: newRelayServer(time.Minute)}
	rg.rs.now = func() time.Time { return time.Now().Add(time.Duration(rg.skew.Load())) }
	var err error
	if rg.app, err = createTokenFile("relay-app-token", false); err != nil {
		t.Fatal(err)
	}
	if rg.hos, err = createTokenFile("relay-host-token", false); err != nil {
		t.Fatal(err)
	}
	rg.srv = httptest.NewServer(rg.rs.handler())
	t.Cleanup(rg.srv.Close)
	return rg
}

func (rg *relayRig) do(method, path, token string, body any) (int, []byte) {
	rg.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, rg.srv.URL+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		rg.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

// register makes the relay know a machine, as its first poll does.
func (rg *relayRig) register(name string) {
	rg.t.Helper()
	if code, _ := rg.do("GET", "/relay/commands?host="+name, rg.hos, nil); code != 200 {
		rg.t.Fatalf("register %s = %d", name, code)
	}
}

func (rg *relayRig) list() []map[string]any {
	rg.t.Helper()
	code, b := rg.do("GET", "/webhook/tasks", rg.app, nil)
	var out []map[string]any
	if code != 200 || json.Unmarshal(b, &out) != nil {
		rg.t.Fatalf("list = %d %s", code, b)
	}
	return out
}

func relayEventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if f() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestRelayEndToEnd(t *testing.T) {
	rg := newRelayRig(t)
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runRelayClient(ctx, m, rg.srv.URL, rg.hos, "laptop", t.Logf)

	relayEventually(t, "the machine to connect", func() bool {
		code, b := rg.do("GET", "/webhook/hosts", rg.app, nil)
		return code == 200 && strings.Contains(string(b), `"laptop"`) && strings.Contains(string(b), `"online":true`)
	})

	code, b := rg.do("POST", "/webhook/task", rg.app, map[string]string{"prompt": "summarize the repo", "repo": repo})
	var started struct{ ID string }
	if code != 201 || json.Unmarshal(b, &started) != nil || !strings.HasPrefix(started.ID, "laptop~") {
		t.Fatalf("start = %d %s", code, b)
	}
	// The stub id the app holds keeps working once the machine has started the task.
	var realID string
	relayEventually(t, "the task to appear", func() bool {
		for _, task := range rg.list() {
			if task["host"] == "laptop" && task["state"] != "queued" {
				realID, _ = task["id"].(string)
				return strings.HasPrefix(realID, "laptop~") && realID != started.ID
			}
		}
		return false
	})
	relayEventually(t, "the task to finish a turn", func() bool {
		code, b := rg.do("GET", "/webhook/task/"+started.ID, rg.app, nil)
		var d struct {
			State  string
			Host   string
			Events []map[string]any
		}
		return code == 200 && json.Unmarshal(b, &d) == nil && d.Host == "laptop" && (d.State == "waiting" || d.State == "done") && len(d.Events) > 0
	})
	if code, b := rg.do("POST", "/webhook/task/"+started.ID+"/message", rg.app, map[string]string{"text": "and again"}); code != 202 {
		t.Fatalf("message = %d %s", code, b)
	}
	if code, b := rg.do("POST", "/webhook/task/"+realID+"/stop", rg.app, nil); code != 202 {
		t.Fatalf("stop = %d %s", code, b)
	}
	relayEventually(t, "the queue to drain", func() bool {
		_, b := rg.do("GET", "/webhook/hosts", rg.app, nil)
		return strings.Contains(string(b), `"pending":0`)
	})
}

func TestRelayAuthIsSeparate(t *testing.T) {
	// Each case gets its own relay: repeated failures from one address trip the rate limiter.
	for _, c := range []struct{ method, path, token string }{
		{"GET", "/webhook/tasks", ""},
		{"GET", "/webhook/tasks", "host"},
		{"GET", "/webhook/tasks", uiTestToken},
		{"GET", "/relay/commands?host=x", "app"},
		{"PUT", "/relay/state?host=x", "app"},
		{"POST", "/relay/commands/r1/done?host=x", "app"},
	} {
		rg := newRelayRig(t)
		tok := c.token
		switch tok {
		case "host":
			tok = rg.hos
		case "app":
			tok = rg.app
		}
		if code, _ := rg.do(c.method, c.path, tok, nil); code != 401 {
			t.Fatalf("%s %s with the wrong secret = %d, want 401", c.method, c.path, code)
		}
	}
	rg := newRelayRig(t)
	for _, name := range []string{"../x", "a b", "", strings.Repeat("a", 41)} {
		if code, _ := rg.do("GET", "/relay/commands?host="+strings.ReplaceAll(name, " ", "%20"), rg.hos, nil); code != 400 {
			t.Fatalf("host name %q = %d, want 400", name, code)
		}
	}
	for _, body := range []map[string]string{{"prompt": " "}, {"prompt": "x", "mode": "root"}, {"prompt": "x", "harness": "rm"}} {
		rg.register("desk")
		if code, _ := rg.do("POST", "/webhook/task", rg.app, body); code != 400 {
			t.Fatalf("start %v = %d, want 400", body, code)
		}
	}
	// Without its secret file an endpoint does not exist.
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	if code, _ := rg.do("GET", "/webhook/tasks", rg.app, nil); code != 404 {
		t.Fatalf("no secret file = %d, want 404", code)
	}
}

func TestRelayRoutesByMachine(t *testing.T) {
	rg := newRelayRig(t)
	rg.register("a")
	rg.register("b")
	// With no host named, the relay picks: here "b" is online and "a" has gone quiet.
	rg.skew.Store(0)
	rg.rs.mu.Lock()
	rg.rs.hosts["a"].seen = rg.rs.now().Add(-time.Hour)
	rg.rs.mu.Unlock()
	if code, b := rg.do("POST", "/webhook/task", rg.app, map[string]string{"prompt": "any machine"}); code != 201 || !strings.Contains(string(b), `"b~`) {
		t.Fatalf("start with no host = %d %s, want it on the online machine b", code, b)
	}
	rg.do("GET", "/relay/commands?host=b", rg.hos, nil) // b collects it
	if code, _ := rg.do("POST", "/webhook/task", rg.app, map[string]string{"prompt": "x", "host": "nope"}); code != 400 {
		t.Fatalf("start on an unknown machine = %d, want 400", code)
	}
	code, b := rg.do("POST", "/webhook/task", rg.app, map[string]string{"prompt": "for b", "host": "b"})
	if code != 201 || !strings.Contains(string(b), `"b~`) {
		t.Fatalf("start on b = %d %s", code, b)
	}
	if _, b := rg.do("GET", "/relay/commands?host=a", rg.hos, nil); strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("machine a was offered b's command: %s", b)
	}
	if _, b := rg.do("GET", "/relay/commands?host=b", rg.hos, nil); !strings.Contains(string(b), `"type":"start"`) {
		t.Fatalf("machine b was not offered its command: %s", b)
	}
	if list := rg.list(); len(list) != 2 || list[0]["host"] != "b" || list[0]["state"] != "queued" {
		t.Fatalf("list = %v", list)
	}
}

func TestRelayQueuesWhileOfflineThenRuns(t *testing.T) {
	rg := newRelayRig(t)
	rg.register("desk")
	code, b := rg.do("POST", "/webhook/task", rg.app, map[string]string{"prompt": "wait for me"})
	if code != 201 {
		t.Fatalf("start = %d %s", code, b)
	}
	if list := rg.list(); len(list) != 1 || list[0]["state"] != "queued" {
		t.Fatalf("queued list = %v", list)
	}
	// The machine comes online later and finds the command waiting.
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	_ = repo
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runRelayClient(ctx, m, rg.srv.URL, rg.hos, "desk", t.Logf)
	relayEventually(t, "the waiting command to run", func() bool {
		for _, task := range rg.list() {
			if task["state"] != "queued" && task["state"] != "failed" {
				return true
			}
		}
		return false
	})
}

func TestRelayDropsStaleCommands(t *testing.T) {
	rg := newRelayRig(t)
	rg.register("desk")
	if code, _ := rg.do("POST", "/webhook/task", rg.app, map[string]string{"prompt": "too late"}); code != 201 {
		t.Fatal("start failed")
	}
	rg.skew.Store(int64(2 * time.Minute)) // past the one-minute test TTL
	if _, b := rg.do("GET", "/relay/commands?host=desk", rg.hos, nil); strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("an expired command was delivered: %s", b)
	}
	list := rg.list()
	if len(list) != 1 || list[0]["state"] != "failed" || !strings.Contains(list[0]["last"].(string), "in time") {
		t.Fatalf("list after expiry = %v", list)
	}
}

func TestRelayRedeliversAnUnacknowledgedCommandOnce(t *testing.T) {
	rg := newRelayRig(t)
	rg.rs.lease = 30 * time.Second
	rg.register("desk")
	rg.do("POST", "/webhook/task", rg.app, map[string]string{"prompt": "once"})
	_, first := rg.do("GET", "/relay/commands?host=desk", rg.hos, nil)
	if _, again := rg.do("GET", "/relay/commands?host=desk", rg.hos, nil); strings.TrimSpace(string(again)) != "[]" {
		t.Fatalf("a leased command was offered again at once: %s", again)
	}
	rg.skew.Store(int64(40 * time.Second))
	_, second := rg.do("GET", "/relay/commands?host=desk", rg.hos, nil)
	if string(first) != string(second) {
		t.Fatalf("the command was not offered again after its lease:\nfirst  %s\nsecond %s", first, second)
	}

	// A command offered twice still runs once on the machine.
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	c := &relayClient{base: rg.srv.URL, token: rg.hos, name: "desk", m: m, hc: &http.Client{}, logf: t.Logf,
		kick: make(chan struct{}, 1), results: map[string]relayResult{}}
	cmd := relayCommand{ID: "r1", Type: "start", Start: &webhookStartReq{Prompt: "run once", Repo: repo}}
	c.run(context.Background(), cmd)
	c.run(context.Background(), cmd)
	if n := len(m.list()); n != 1 {
		t.Fatalf("a command offered twice made %d tasks, want 1", n)
	}
}

// The app's answer to a waiting tool call is checked at the relay and queued for the machine; a bad
// decision or an allow without the shown hash never reaches it.
func TestRelayPermissionRoute(t *testing.T) {
	rg := newRelayRig(t)
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runRelayClient(ctx, m, rg.srv.URL, rg.hos, "laptop", t.Logf)
	relayEventually(t, "the machine to connect", func() bool {
		code, b := rg.do("GET", "/webhook/hosts", rg.app, nil)
		return code == 200 && strings.Contains(string(b), `"online":true`)
	})
	code, b := rg.do("POST", "/webhook/task", rg.app, map[string]string{"prompt": "hi", "repo": repo})
	var started struct{ ID string }
	if code != 201 || json.Unmarshal(b, &started) != nil {
		t.Fatalf("start = %d %s", code, b)
	}
	var id string
	relayEventually(t, "the task to appear", func() bool {
		for _, task := range rg.list() {
			if task["state"] != "queued" {
				id, _ = task["id"].(string)
				return id != "" && id != started.ID
			}
		}
		return false
	})
	path := "/webhook/task/" + id + "/permission/p1"
	for name, body := range map[string]map[string]string{
		"always":     {"decision": "allow_always", "hash": "h"},
		"no hash":    {"decision": "allow"},
		"empty":      {},
		"odd choice": {"decision": "maybe"},
	} {
		if code, b := rg.do("POST", path, rg.app, body); code != 400 {
			t.Fatalf("%s = %d %s, want 400", name, code, b)
		}
	}
	if code, _ := rg.do("POST", path, "", map[string]string{"decision": "deny"}); code != 401 {
		t.Fatalf("no token = %d, want 401", code)
	}
	if code, b := rg.do("POST", path, rg.app, map[string]string{"decision": "deny"}); code != 202 {
		t.Fatalf("deny = %d %s, want 202", code, b)
	}
	if code, b := rg.do("POST", path, rg.app, map[string]string{"decision": "allow", "hash": "abc"}); code != 202 {
		t.Fatalf("allow = %d %s, want 202", code, b)
	}
}

// What a machine pushes about a task's waiting tool calls reaches the app unchanged, so the app can show
// Allow and Deny; a regression here left the phone saying "approve on the laptop" with no buttons.
func TestRelayDetailCarriesPermissions(t *testing.T) {
	rg := newRelayRig(t)
	push := map[string]any{
		"tasks": []map[string]any{{"id": "t1", "title": "x", "state": "working", "approvals": 1}},
		"details": map[string]any{"t1": map[string]any{
			"events":      []map[string]any{{"seq": 1, "kind": "user", "text": "hi"}},
			"permissions": []map[string]any{{"id": "p1", "tool": "Bash", "summary": "rm -rf build", "hash": "h1", "risk": "high"}},
		}},
	}
	if code, b := rg.do("PUT", "/relay/state?host=laptop", rg.hos, push); code != 204 {
		t.Fatalf("push = %d %s", code, b)
	}
	code, b := rg.do("GET", "/webhook/task/laptop~t1", rg.app, nil)
	var got struct {
		Permissions []struct {
			ID, Tool, Hash, Risk string
		}
	}
	if code != 200 || json.Unmarshal(b, &got) != nil || len(got.Permissions) != 1 || got.Permissions[0].ID != "p1" || got.Permissions[0].Hash != "h1" || got.Permissions[0].Risk != "high" {
		t.Fatalf("detail = %d %s", code, b)
	}
}
