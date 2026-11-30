package cully

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// With CULLY_FEED_FIXTURE set to a file path, TestServeFeedFixture serves a real UI server holding one long task
// ("long1", 3000 events: messages, tool calls and turn ends) and writes its sign-in URL to that file. It adds a
// live message every second until the file is removed, so a browser can check the task page: the latest page
// only, Show earlier, live streaming, and bounded retention.
func TestServeFeedFixture(t *testing.T) {
	out := os.Getenv("CULLY_FEED_FIXTURE")
	if out == "" {
		t.Skip("set CULLY_FEED_FIXTURE to a file path to serve the long-task fixture for a browser run")
	}
	srv, m, repo := uiTestServer(t, true)
	a := &uiAgent{id: "long1", title: "Long task", repo: repo, tokens: m.cfg.Tokens, notify: make(chan struct{}), state: uiDone,
		uses: map[string]uiToolUse{}, files: map[string]struct{}{}, done: make(chan struct{}), created: time.Now()}
	for i := 1; i <= 750; i++ {
		a.addEvent(uiEvent{Time: time.Now(), Kind: "user", Text: fmt.Sprintf("message %d from you", i)})
		a.addEvent(uiEvent{Time: time.Now(), Kind: "tool", Tool: "Read", Text: fmt.Sprintf("/src/m%d.go", i)})
		a.addEvent(uiEvent{Time: time.Now(), Kind: "tool_result", Text: "package m"})
		a.addEvent(uiEvent{Time: time.Now(), Kind: "text", Text: fmt.Sprintf("reply %d from the agent", i)})
	}
	m.mu.Lock()
	m.agents[a.id] = a
	m.order = append(m.order, a.id)
	m.mu.Unlock()
	if err := os.WriteFile(out, []byte(srv.URL+"/?token="+uiTestToken+"#/task/long1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 600; n++ {
		time.Sleep(time.Second)
		if _, err := os.Stat(out); err != nil {
			return
		}
		a.addEvent(uiEvent{Time: time.Now(), Kind: "text", Text: fmt.Sprintf("live %d", n)})
	}
}
