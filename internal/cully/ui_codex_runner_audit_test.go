package cully

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type uiCountingWriter struct {
	mu    sync.Mutex
	lines []string
}

func (w *uiCountingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.lines = append(w.lines, string(p))
	w.mu.Unlock()
	return len(p), nil
}
func (w *uiCountingWriter) Close() error { return nil }

func (w *uiCountingWriter) turnStarts() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, l := range w.lines {
		if strings.Contains(l, `"turn/start"`) {
			n++
		}
	}
	return n
}

// Two messages sent at once (a double click) must not start two concurrent turns.
func TestCodexRunnerConcurrentSendStartsOneTurn(t *testing.T) {
	w := &uiCountingWriter{}
	r := &uiCodexRunner{stdin: w, ready: true, threadID: "th", exited: make(chan struct{})}
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _ = r.Send("hi") }()
	}
	wg.Wait()
	if n := w.turnStarts(); n != 1 {
		t.Fatalf("turn/start sent %d times, want 1", n)
	}
	r.mu.Lock()
	q := len(r.queue)
	r.mu.Unlock()
	if q != 199 {
		t.Fatalf("queued %d, want 199", q)
	}
}

const fakeCodexRefuse = `#!/usr/bin/env python3
import json, os, sys, time
out = os.environ["FAKE_OUT"]
def log(s):
    open(out + "/codex.log", "a").write(s + "\n")
def send(o):
    sys.stdout.write(json.dumps(o) + "\n"); sys.stdout.flush()
tid = "01a21c07-9011-72e1-a80c-73d877a9c666"
for line in sys.stdin:
    m = json.loads(line)
    meth = m.get("method")
    if meth == "initialize":
        send({"id": m["id"], "result": {}})
    elif meth in ("thread/start", "thread/resume"):
        send({"id": m["id"], "result": {"thread": {"id": tid}, "model": "gpt-fake"}})
    elif meth == "turn/start":
        text = m["params"]["input"][0]["text"]
        log("turn " + text)
        if text == "slow":
            time.sleep(1)
            send({"id": m["id"], "error": {"code": -1, "message": "busy"}})
        else:
            send({"id": m["id"], "result": {"turn": {"id": "t2", "status": "inProgress"}}})
            send({"method": "turn/started", "params": {"turn": {"id": "t2"}}})
            send({"method": "turn/completed", "params": {"turn": {"id": "t2", "status": "completed"}}})
`

// A message queued behind a turn that Codex refuses must still be sent.
func TestCodexRunnerQueuedMessageSentAfterRefusedTurn(t *testing.T) {
	m, _, out := uiCodexManager(t)
	m.cfg.CodexBin = uiWriteScript(t, fakeCodexRefuse)
	a, err := m.start(uiStartRequest{Prompt: "slow", Harness: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitFor(t, "first turn sent", func() bool {
		b, _ := os.ReadFile(filepath.Join(out, "codex.log"))
		return strings.Contains(string(b), "turn slow")
	})
	if err := a.send("later"); err != nil {
		t.Fatal(err)
	}
	uiWaitFor(t, "queued message sent", func() bool {
		b, _ := os.ReadFile(filepath.Join(out, "codex.log"))
		return strings.Contains(string(b), "turn later")
	})
	a.stop()
}
