package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClaudeSubscriptionContinuesOnThirdAccount(t *testing.T) {
	const fake = `#!/bin/sh
case "$CLAUDE_CODE_OAUTH_TOKEN" in
  *1) echo "account 1 should have been skipped" >&2; exit 1 ;;
  *2)
    echo 2 >> "$FAKE_OUT/accounts"
    echo '{"type":"system","subtype":"init","session_id":"saved-session"}'
    read -r line
    echo "kept work" > work.txt
    echo '{"type":"assistant","message":{"content":[{"type":"tool_use","id":"edit","name":"Write","input":{"file_path":"work.txt"}}]}}'
    echo '{"type":"assistant","error":"rate_limit","message":{"content":[{"type":"text","text":"You have hit your usage limit."}]}}'
    echo '{"type":"result","is_error":true,"api_error_status":429,"result":"You have hit your usage limit.","total_cost_usd":0.2}'
    while read -r line; do :; done
    ;;
  *3)
    echo 3 >> "$FAKE_OUT/accounts"
    case " $* " in *" --resume saved-session "*) ;; *) exit 2 ;; esac
    test -f work.txt || exit 3
    read -r line
    case "$line" in *"outstanding request"*"write the fix"*) ;; *) exit 4 ;; esac
    echo '{"type":"system","subtype":"init","session_id":"saved-session"}'
    echo '{"type":"result","is_error":false,"result":"fix complete","total_cost_usd":0.5}'
    while read -r line; do :; done
    ;;
esac
`
	m, repo, out := uiTestManager(t, uiWriteScript(t, fake), "test-1", "test-2", "test-3")
	m.setLimits(1, uiLimits{FiveHour: uiWindow{Known: true, Used: 100, ResetsAt: time.Now().Add(time.Hour).Unix()}})
	if _, exhausted := m.harnessExhaustion("claude", time.Now()); exhausted {
		t.Fatal("two unreported accounts should still be eligible")
	}
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "write the fix"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, uiWaiting)
	if account := a.snapshot().Token; account != 3 {
		t.Fatalf("active account = %d, want 3", account)
	}
	if cost := a.snapshot().Cost; cost != 0.5 {
		t.Fatalf("cost across both attempts = %v, want 0.5", cost)
	}
	got, err := os.ReadFile(filepath.Join(out, "accounts"))
	if err != nil || string(got) != "2\n3\n" {
		t.Fatalf("accounts used = %q, err = %v", got, err)
	}
	userEvents := 0
	for _, e := range a.allEvents() {
		if e.Kind == "user" {
			userEvents++
		}
		if strings.Contains(e.Text, "test-2") || strings.Contains(e.Text, "test-3") {
			t.Fatalf("credential leaked in event: %+v", e)
		}
	}
	if userEvents != 1 {
		t.Fatalf("user events = %d, want one original request", userEvents)
	}
}

func TestClaudeSubscriptionWaitsUntilAnAccountIsAvailable(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "test-1", "test-2", "test-3")
	reset := time.Now().Add(time.Hour).Unix()
	for i := 1; i <= 3; i++ {
		m.setLimits(i, uiLimits{FiveHour: uiWindow{Known: true, Used: 100, ResetsAt: reset}})
	}
	if until, exhausted := m.harnessExhaustion("claude", time.Now()); !exhausted || until.Unix() != reset {
		t.Fatalf("pool exhaustion = %v, reset = %v", exhausted, until)
	}
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "begin when possible"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitFor(t, "task waiting for subscription quota", func() bool {
		for _, e := range a.allEvents() {
			if strings.Contains(e.Text, "All configured Claude subscription accounts") {
				return true
			}
		}
		return false
	})
	if v := a.snapshot(); v.State != uiPreparing || v.Token != 0 {
		t.Fatalf("task started while quota was exhausted: %s on %d", v.State, v.Token)
	}
	m.markClaudeQuotaRejected(3, time.Unix(reset, 0))
	m.setLimits(3, uiLimits{Status: "allowed", FiveHour: uiWindow{Known: true, Used: 10, ResetsAt: reset}})
	uiWaitState(t, a, uiWaiting)
	if account := a.snapshot().Token; account != 3 {
		t.Fatalf("active account = %d, want 3", account)
	}
}

func TestClaudeSubscriptionCanStopWhileWaitingForQuota(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "test-1")
	m.markClaudeQuotaRejected(1, time.Now().Add(time.Hour))
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "wait then stop"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitFor(t, "subscription wait", func() bool {
		m.limitMu.Lock()
		defer m.limitMu.Unlock()
		return m.limitsChanged != nil
	})
	a.stop()
	uiWaitState(t, a, uiStopped)
}

// A token Claude refuses (expired, revoked, mistyped) must not fail the task while another token works.
func TestClaudeRejectedTokenFallsOverToTheNextOne(t *testing.T) {
	const fake = `#!/bin/sh
case "$CLAUDE_CODE_OAUTH_TOKEN" in
  *1)
    echo 1 >> "$FAKE_OUT/accounts"
    echo "API Error: 401 invalid bearer token" >&2
    exit 1 ;;
  *2)
    echo 2 >> "$FAKE_OUT/accounts"
    echo '{"type":"system","subtype":"init","session_id":"s2"}'
    read -r line
    echo '{"type":"result","is_error":false,"result":"done on two","total_cost_usd":0.1}'
    while read -r line; do :; done
    ;;
esac
`
	m, repo, out := uiTestManager(t, uiWriteScript(t, fake), "test-1", "test-2")
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, uiWaiting)
	if account := a.snapshot().Token; account != 2 {
		t.Fatalf("active account = %d, want 2", account)
	}
	got, _ := os.ReadFile(filepath.Join(out, "accounts"))
	if string(got) != "1\n2\n" {
		t.Fatalf("accounts used = %q", got)
	}
	noted := false
	for _, e := range a.allEvents() {
		if e.Kind == "error" {
			t.Fatalf("unexpected error: %+v", e)
		}
		if strings.Contains(e.Text, "rejected subscription token 1") {
			noted = true
		}
		if strings.Contains(e.Text, "test-1") || strings.Contains(e.Text, "test-2") {
			t.Fatalf("credential leaked in event: %+v", e)
		}
	}
	if !noted {
		t.Fatal("no note said which token was skipped")
	}
	// The next task does not try the refused token again.
	b, err := m.start(uiStartRequest{Repo: repo, Prompt: "again"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, b, uiWaiting)
	got, _ = os.ReadFile(filepath.Join(out, "accounts"))
	if string(got) != "1\n2\n2\n" {
		t.Fatalf("a refused token was used again: %q", got)
	}
}

func TestClaudeFailsOnlyWhenEveryTokenIsRejected(t *testing.T) {
	const fake = `#!/bin/sh
echo "API Error: 401 invalid bearer token" >&2
exit 1
`
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fake), "test-1", "test-2", "test-3")
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, uiFailed)
	var msg string
	for _, e := range a.allEvents() {
		if e.Kind == "error" {
			msg = e.Text
		}
	}
	if !strings.Contains(msg, "rejected all 3 subscription tokens") {
		t.Fatalf("error = %q", msg)
	}
	// With one token the original wording is kept.
	m1, repo1, _ := uiTestManager(t, uiWriteScript(t, fake), "test-1")
	b, err := m1.start(uiStartRequest{Repo: repo1, Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, b, uiFailed)
	for _, e := range b.allEvents() {
		if e.Kind == "error" && !strings.Contains(e.Text, "Claude rejected the subscription token.") {
			t.Fatalf("single-token error = %q", e.Text)
		}
	}
}

// A quota-limited token is waited for, while a refused one never comes back by waiting.
func TestClaudePoolWaitIgnoresRejectedTokens(t *testing.T) {
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "test-1", "test-2")
	reset := time.Now().Add(time.Hour)
	m.markClaudeQuotaRejected(2, reset)
	if m.markClaudeTokenRejected(1) != true {
		t.Fatal("token 2 is only limited, so one token is still usable")
	}
	m.limitMu.Lock()
	defer m.limitMu.Unlock()
	if m.claudeAllRejectedLocked() {
		t.Fatal("not every token is rejected")
	}
	if at := m.claudePoolResetLocked(time.Now()); at.IsZero() || at.After(reset.Add(time.Minute)) {
		t.Fatalf("pool should come back when token 2's limit resets, got %v", at)
	}
}

// A refused token can make Claude exit before it reads the task. With a prompt larger than the pipe buffer the send
// is certain to fail then; that must not show as "could not send the task" while the task moves to another token.
func TestRefusedTokenThatExitsBeforeReadingTheTaskShowsNoSendError(t *testing.T) {
	const fake = `#!/bin/sh
case "$CLAUDE_CODE_OAUTH_TOKEN" in
  *1)
    echo "API Error: 401 invalid bearer token" >&2
    exit 1 ;;
  *2)
    echo '{"type":"system","subtype":"init","session_id":"s2"}'
    read -r line
    echo '{"type":"result","is_error":false,"result":"done on two","total_cost_usd":0.1}'
    while read -r line; do :; done
    ;;
esac
`
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fake), "test-1", "test-2")
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "start " + strings.Repeat("\U0001D538", 19000)})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, uiWaiting)
	if account := a.snapshot().Token; account != 2 {
		t.Fatalf("active account = %d, want 2", account)
	}
	for _, e := range a.allEvents() {
		if e.Kind == "error" {
			t.Fatalf("a refused token that exited early showed an error: %+v", e.Text[:min(len(e.Text), 120)])
		}
	}
}
