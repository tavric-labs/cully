package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyUIAuthMode(t *testing.T) {
	both := "# subscription\nCLAUDE_CODE_OAUTH_TOKEN_1=sub-one\nCLAUDE_CODE_OAUTH_TOKEN_2=sub-two\n# api\nANTHROPIC_API_KEY='file-key'\n"
	subOnly := "CLAUDE_CODE_OAUTH_TOKEN_1=sub-one\n"
	cases := []struct {
		name, mode, file string
		env              map[string]string
		wantTokens       int
		wantAPIKey       string
		wantErr          string
	}{
		{"subscription uses the file's tokens and drops the other secrets", "subscription", both, map[string]string{"ANTHROPIC_API_KEY": "env-key", "CLAUDE_CODE_OAUTH_TOKEN": "env-sub"}, 2, "", ""},
		{"subscription without tokens fails fast", "subscription", "ANTHROPIC_API_KEY=k\n", nil, 0, "", "--mode subscription needs"},
		{"api uses the file's key and no pool", "api", both, nil, 0, "file-key", ""},
		{"api falls back to the environment", "api", subOnly, map[string]string{"ANTHROPIC_API_KEY": "env-key"}, 0, "env-key", ""},
		{"api without a key fails fast", "api", subOnly, nil, 0, "", "--mode api needs"},
		{"login clears every secret", "login", both, map[string]string{"ANTHROPIC_API_KEY": "env-key", "CLAUDE_CODE_OAUTH_TOKEN": "env-sub"}, 0, "", ""},
		{"auto keeps subscription tokens when present", "auto", both, nil, 2, "", ""},
		{"auto uses the file's api key when there are no tokens", "auto", "ANTHROPIC_API_KEY=file-key\n", nil, 0, "file-key", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "OPENAI_API_KEY"} {
				t.Setenv(k, "")
				os.Unsetenv(k)
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			pool, _, err := applyUIAuthMode(tc.mode, writeTokenFile(t, tc.file))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := pool.count(); got != tc.wantTokens {
				t.Fatalf("tokens = %d, want %d", got, tc.wantTokens)
			}
			if got := os.Getenv("ANTHROPIC_API_KEY"); got != tc.wantAPIKey {
				t.Fatalf("ANTHROPIC_API_KEY set = %v, want %v", got != "", tc.wantAPIKey != "")
			}
			if tc.mode != "auto" && os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") != "" {
				t.Fatal("a chosen mode must clear the stray CLAUDE_CODE_OAUTH_TOKEN")
			}
		})
	}
}

func TestApplyUIAuthModeLoadsCodexKeyIndependently(t *testing.T) {
	for _, tc := range []struct {
		name, mode, file, wantOpenAI, wantAnthropic string
		accounts                                    int
	}{
		{"both APIs", "api", "ANTHROPIC_API_KEY=claude-key\nOPENAI_API_KEY='codex-file-key'\n", "codex-file-key", "claude-key", 0},
		{"OpenAI only", "api", "", "codex-env-key", "", 0},
		{"OpenAI and Claude subscriptions", "subscription", "CLAUDE_CODE_OAUTH_TOKEN_1=claude-sub\n", "codex-env-key", "", 1},
		{"OpenAI and Claude login", "login", "OPENAI_API_KEY=codex-file-key\n", "codex-file-key", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OPENAI_API_KEY", "codex-env-key")
			t.Setenv("ANTHROPIC_API_KEY", "")
			t.Setenv("ANTHROPIC_AUTH_TOKEN", "old-claude-auth")
			t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "old-claude-sub")
			pool, key, err := applyUIAuthMode(tc.mode, writeTokenFile(t, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if key != tc.wantOpenAI || os.Getenv("ANTHROPIC_API_KEY") != tc.wantAnthropic || pool.count() != tc.accounts {
				t.Fatal("credential selection did not match the requested modes")
			}
			if _, ok := os.LookupEnv("OPENAI_API_KEY"); ok {
				t.Fatal("the configured OpenAI key is still available to child processes")
			}
		})
	}
}

func TestParseUIFlagsModeValidation(t *testing.T) {
	if _, err := parseUIFlags([]string{"--mode", "bogus"}); err == nil || !strings.Contains(err.Error(), "--mode must be") {
		t.Fatalf("an unknown --mode must be rejected, got %v", err)
	}
	o, err := parseUIFlags([]string{"--mode", "login", "--token-file", "/x/y.env"})
	if err != nil || o.Mode != "login" || o.Tokens != "/x/y.env" {
		t.Fatalf("flags not parsed: %+v %v", o, err)
	}
	o, err = parseUIFlags([]string{"--tokens", "/old/t.env"})
	if err != nil || o.Tokens != "/old/t.env" || o.Mode != "auto" {
		t.Fatalf("--tokens alias or default mode wrong: %+v %v", o, err)
	}
}

func TestParseUIFlagsMemoryMode(t *testing.T) {
	o, err := parseUIFlags(nil)
	if err != nil || o.Memory != "auto" {
		t.Fatalf("memory must default to auto: %+v %v", o, err)
	}
	for _, v := range []string{"local", "mcp", "auto"} {
		if o, err := parseUIFlags([]string{"--memory", v}); err != nil || o.Memory != v {
			t.Fatalf("--memory %s: %+v %v", v, o, err)
		}
	}
	if _, err := parseUIFlags([]string{"--memory", "cloud"}); err == nil || !strings.Contains(err.Error(), "--memory must be") {
		t.Fatalf("an unknown --memory must be rejected, got %v", err)
	}
}

func TestMemoryOverrideFollowsEnvironment(t *testing.T) {
	for env, want := range map[string]string{"local": "local", "MCP": "mcp", " Local ": "local", "": "", "cloud": ""} {
		t.Setenv("CULLY_MEMORY", env)
		if got := uiMemoryOverride(); got != want {
			t.Fatalf("CULLY_MEMORY=%q -> %q, want %q", env, got, want)
		}
	}
}

func TestUIFlagsRejectAMissingRepoFolder(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope")
	if _, err := parseUIFlags([]string{"--repo", missing}); err == nil || !strings.Contains(err.Error(), "--repo") {
		t.Fatalf("err = %v", err)
	}
	if _, err := parseUIFlags([]string{"--repo", t.TempDir()}); err != nil {
		t.Fatal(err)
	}
}
