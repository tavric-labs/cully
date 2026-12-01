package cully

import (
	"slices"
	"strings"
	"testing"
)

func TestClaudeUsesConfiguredCredentials(t *testing.T) {
	const key = "test-application-key"
	t.Setenv("ANTHROPIC_API_KEY", key)
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN_1", "unused-test-token")

	env, secrets := uiClaudeEnv("")
	if !slices.Contains(env, "ANTHROPIC_API_KEY="+key) || secrets.redact(key) == key {
		t.Fatal("Claude should inherit and redact the configured API key")
	}
	if slices.Contains(env, "CLAUDE_CODE_OAUTH_TOKEN_1=unused-test-token") {
		t.Fatal("the Claude subprocess received another account's credential")
	}
	poolEnv, _ := uiClaudeEnv("pool-test-token")
	if !slices.Contains(poolEnv, "CLAUDE_CODE_OAUTH_TOKEN=pool-test-token") || slices.Contains(poolEnv, "ANTHROPIC_API_KEY="+key) {
		t.Fatal("a selected subscription account must take precedence")
	}
	if slices.Contains(uiAgentEnv(""), "ANTHROPIC_API_KEY="+key) {
		t.Fatal("a non-Claude harness inherited Claude credentials")
	}

	const fake = `#!/bin/sh
read -r line
if [ "$ANTHROPIC_API_KEY" != "test-application-key" ]; then exit 1; fi
printf '{"type":"result","is_error":false,"result":"verified %s"}\n' "$ANTHROPIC_API_KEY"
while read -r line; do :; done
`
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fake))
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "verify API key inheritance"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, uiWaiting)
	for _, event := range a.allEvents() {
		if strings.Contains(event.Text, key) {
			t.Fatal("the API key leaked in a task event")
		}
	}
}

func TestClaudePromptsForNativeLoginAfterAuthenticationFailure(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	const fake = `#!/bin/sh
read -r line
echo '{"type":"result","is_error":true,"api_error_status":401,"result":"Not logged in"}'
while read -r line; do :; done
`
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fake))
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "requires login"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, uiFailed)
	for _, event := range a.allEvents() {
		if event.Kind == "error" && strings.Contains(event.Text, "claude auth login") {
			return
		}
	}
	t.Fatal("the failed task should tell the user to sign in to Claude Code")
}
