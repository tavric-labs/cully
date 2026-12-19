package cully

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUIAdvisorUsesConfiguredClaudeSubscriptionAccounts(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("ANTHROPIC_API_KEY", "unrelated-api-key")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "unrelated-ambient-token")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN_1", "unrelated-numbered-token")
	t.Setenv("OPENAI_API_KEY", "unrelated-openai-key")
	script := `#!/bin/sh
[ -z "$ANTHROPIC_API_KEY$CLAUDE_CODE_OAUTH_TOKEN_1$OPENAI_API_KEY" ] || exit 10
case "$CLAUDE_CODE_OAUTH_TOKEN" in
fake-expired) printf 'API Error: 401 Invalid bearer token\n'; exit 1 ;;
fake-limited) printf 'API Error: 429 Too many requests\n' >&2; exit 1 ;;
fake-available) printf 'analysis complete %s\n' "$CLAUDE_CODE_OAUTH_TOKEN" ;;
*) exit 11 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	m := newUIManager(uiConfig{Tokens: &uiTokenPool{vals: []string{"fake-expired", "fake-limited", "fake-available"}}})
	for i := 0; i < 2; i++ {
		out, err := m.cfg.Advisor("claude", dir, false, "Analyze this synthetic session.")
		if err != nil || strings.TrimSpace(out) != "analysis complete [redacted]" {
			t.Fatalf("attempt %d: expected the available account and redacted output, got %q, %v", i, out, err)
		}
	}
	if !m.claudeRejected[1] || m.claudeRetryAt[2].IsZero() {
		t.Fatal("expected the rejected and limited accounts to be skipped by later jobs")
	}
}

func TestUIClaudeJobDoesNotReplayAToolCallAfterQuotaFailure(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	script := `#!/bin/sh
if [ "$CLAUDE_CODE_OAUTH_TOKEN" = first-account ]; then
  printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tool-1","name":"mcp__cully__cully_log","input":{}}]}}'
  printf '%s\n' '{"type":"result","is_error":true,"result":"Usage limit reached"}'
  exit 1
fi
printf 'second account ran\n'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	m := newUIManager(uiConfig{ClaudeBin: bin, Tokens: &uiTokenPool{vals: []string{"first-account", "second-account"}}})
	out, err := m.claudeJobOutput(context.Background(), dir, "Call the test tool.")
	if err == nil || !strings.Contains(err.Error(), "usage limit reached") || strings.Contains(string(out), "second account ran") {
		t.Fatalf("expected one attempt and a quota error, got %q, %v", out, err)
	}
}
