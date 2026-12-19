package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeQuotaClaude = `#!/bin/bash
set -eu
session=12345678-1234-1234-1234-123456789abc
acct=${CLAUDE_CODE_OAUTH_TOKEN: -1}
printf '%s %s %s\n' "$acct" "$PWD" "$*" >> "$FAKE_OUT/attempts"
echo '{"type":"system","subtype":"init","session_id":"'"$session"'"}'
while IFS= read -r line; do
  printf '%s %s\n' "$acct" "$line" >> "$FAKE_OUT/inputs"
  if [[ "$acct" = 1 && "$line" = *follow-up* && ! -e "$FAKE_OUT/rejected" ]]; then
    touch "$FAKE_OUT/rejected" "$PWD/partial"
    reset=$(( $(date +%s) + FAKE_RESET_SECONDS ))
    printf '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%s}}\n' "$reset"
    printf '{"type":"result","is_error":true,"errors":["usage limit %s"]}\n' "$CLAUDE_CODE_OAUTH_TOKEN"
    continue
  fi
  echo '{"type":"result","result":"ready"}'
done
`

func uiWaitForClaudeQuota(t *testing.T, a *uiAgent) {
	t.Helper()
	uiWaitFor(t, "quota wait", func() bool {
		for _, event := range a.allEvents() {
			if event.Kind == "note" && strings.HasPrefix(event.Text, "All configured Claude subscription accounts") {
				return true
			}
		}
		return false
	})
}

func TestClaudePoolResumesSameTaskOnNextAvailableAccount(t *testing.T) {
	m, repo, out := uiTestManager(t, uiWriteScript(t, fakeQuotaClaude), "fake-first1", "fake-second2", "fake-third3")
	t.Setenv("FAKE_RESET_SECONDS", "3600")
	m.setLimits(2, uiLimits{SevenDay: uiWindow{Used: 100, Known: true, ResetsAt: time.Now().Add(time.Hour).Unix()}})
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "first"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, uiWaiting)
	if err := a.send("follow-up"); err != nil {
		t.Fatal(err)
	}
	uiWaitFor(t, "resumed task on account 3", func() bool {
		v := a.snapshot()
		return v.State == uiWaiting && v.Token == 3
	})
	attempts, err := os.ReadFile(filepath.Join(out, "attempts"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(attempts)), "\n")
	worktree := a.snapshot().Worktree
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "1 "+worktree+" ") ||
		!strings.HasPrefix(lines[1], "3 "+worktree+" ") ||
		!strings.Contains(lines[1], "--resume 12345678-1234-1234-1234-123456789abc") {
		t.Fatalf("unexpected attempts: %q", attempts)
	}
	if _, err := os.Stat(filepath.Join(worktree, "partial")); err != nil {
		t.Fatal(err)
	}
	inputs, err := os.ReadFile(filepath.Join(out, "inputs"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(inputs), "follow-up") != 2 || strings.Count(string(inputs), "first") != 1 ||
		!strings.Contains(string(inputs), "Continue the interrupted turn") {
		t.Fatalf("unexpected replay: %q", inputs)
	}
	a.mu.Lock()
	turns := a.doneTurns
	a.mu.Unlock()
	if turns != 2 {
		t.Fatalf("got %d completed turns, want 2", turns)
	}
	var redacted bool
	for _, e := range a.allEvents() {
		if strings.Contains(e.Text, "fake-first1") {
			t.Fatal("an event leaked the fake credential")
		}
		redacted = redacted || e.Failed && strings.Contains(e.Text, "[redacted]")
	}
	if !redacted {
		t.Fatal("the rejection was not recorded with the credential redacted")
	}
}

func TestClaudePoolWaitsForResetAndResumes(t *testing.T) {
	m, repo, out := uiTestManager(t, uiWriteScript(t, fakeQuotaClaude), "fake-first1")
	t.Setenv("FAKE_RESET_SECONDS", "4")
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "first"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, uiWaiting)
	if err := a.send("follow-up"); err != nil {
		t.Fatal(err)
	}
	uiWaitForClaudeQuota(t, a)
	attempts, err := os.ReadFile(filepath.Join(out, "attempts"))
	if err != nil || strings.Count(string(attempts), "\n") != 1 {
		t.Fatalf("attempts before reset = %q, %v", attempts, err)
	}
	uiWaitState(t, a, uiWaiting)
	attempts, err = os.ReadFile(filepath.Join(out, "attempts"))
	if err != nil || strings.Count(string(attempts), "\n") != 2 || !strings.Contains(string(attempts), "--resume ") {
		t.Fatalf("attempts after reset = %q, %v", attempts, err)
	}
}

func TestClaudePoolDoesNotRetryOrdinaryFailure(t *testing.T) {
	bin := uiWriteScript(t, `#!/bin/bash
echo attempt >> "$FAKE_OUT/attempts"
read -r line
echo 'Disk quota exceeded' >&2
exit 3
`)
	m, repo, out := uiTestManager(t, bin, "fake-first1", "fake-second2")
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "first"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, uiFailed)
	attempts, err := os.ReadFile(filepath.Join(out, "attempts"))
	if err != nil || string(attempts) != "attempt\n" {
		t.Fatalf("attempts = %q, %v", attempts, err)
	}
}

func TestClaudeTaskRetriesATemporaryServiceErrorThenGivesUp(t *testing.T) {
	saved := uiTransientDelays
	uiTransientDelays = []time.Duration{10 * time.Millisecond}
	t.Cleanup(func() { uiTransientDelays = saved })
	bin := uiWriteScript(t, `#!/bin/bash
echo attempt >> "$FAKE_OUT/attempts"
read -r line
if [ "$(wc -l < "$FAKE_OUT/attempts")" -lt "$FAKE_FLAKY" ]; then
  echo 'API Error: 529 overloaded_error' >&2
  exit 1
fi
echo '{"type":"result","result":"ready"}'
sleep 1
`)
	t.Setenv("FAKE_FLAKY", "3") // the third attempt works
	m, repo, out := uiTestManager(t, bin, "fake-first1")
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "first"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, uiWaiting)
	if b, _ := os.ReadFile(filepath.Join(out, "attempts")); strings.Count(string(b), "attempt") != 3 {
		t.Fatalf("attempts = %q", b)
	}

	t.Setenv("FAKE_FLAKY", "99") // never works: it stops after the retry limit and fails visibly
	m2, repo2, out2 := uiTestManager(t, bin, "fake-first1")
	b2, err := m2.start(uiStartRequest{Repo: repo2, Prompt: "first"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, b2, uiFailed)
	if b, _ := os.ReadFile(filepath.Join(out2, "attempts")); strings.Count(string(b), "attempt") != uiTransientRetryMax+1 {
		t.Fatalf("attempts = %q", b)
	}
}
