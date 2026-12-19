package cully

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const accountTokens = "CLAUDE_CODE_OAUTH_TOKEN_1=tok-one-aaa\nCLAUDE_CODE_OAUTH_TOKEN_2=tok-two-bbb\nCLAUDE_CODE_OAUTH_TOKEN_3=tok-three-ccc\n"

func accountEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CULLY_UI_TOKENS_FILE", "")
	for _, k := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "OPENAI_API_KEY"} {
		t.Setenv(k, "")
	}
}

func TestRunAccountZeroValueChangesNothing(t *testing.T) {
	accountEnv(t)
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "from-login")
	var out bytes.Buffer
	if err := ApplyRunAccount("claude", RunAccount{}, &out); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") != "from-login" || out.Len() != 0 {
		t.Fatalf("env changed or output written: %q", out.String())
	}
}

func TestRunAccountPicksNumberedTokenWithoutPrintingIt(t *testing.T) {
	accountEnv(t)
	path := writeTokenFile(t, accountTokens)
	var out bytes.Buffer
	if err := ApplyRunAccount("claude", RunAccount{TokenFile: path, Account: 2}, &out); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("CLAUDE_CODE_OAUTH_TOKEN"); got != "tok-two-bbb" {
		t.Fatalf("token = %q, want the second", got)
	}
	if !strings.Contains(out.String(), "account 2 of 3") || strings.Contains(out.String(), "tok-") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestRunAccountRotatesAcrossRuns(t *testing.T) {
	accountEnv(t)
	path := writeTokenFile(t, accountTokens)
	var got []string
	for range 4 {
		if err := ApplyRunAccount("claude", RunAccount{Mode: "subscription", TokenFile: path}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		got = append(got, os.Getenv("CLAUDE_CODE_OAUTH_TOKEN"))
	}
	want := []string{"tok-one-aaa", "tok-two-bbb", "tok-three-ccc", "tok-one-aaa"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("run %d used %q, want %q", i+1, got[i], want[i])
		}
	}
}

func TestRunAccountSkipsStaleAmbientCredentials(t *testing.T) {
	accountEnv(t)
	t.Setenv("ANTHROPIC_API_KEY", "ambient-key")
	path := writeTokenFile(t, accountTokens)
	if err := ApplyRunAccount("claude", RunAccount{TokenFile: path, Account: 1}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") != "tok-one-aaa" {
		t.Fatal("subscription mode must replace an ambient API key")
	}
}

func TestRunAccountAPIAndLoginModes(t *testing.T) {
	accountEnv(t)
	path := writeTokenFile(t, "ANTHROPIC_API_KEY=key-from-file\n"+accountTokens)
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "old-token")
	if err := ApplyRunAccount("claude", RunAccount{Mode: "api", TokenFile: path}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("ANTHROPIC_API_KEY") != "key-from-file" || os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") != "" {
		t.Fatal("api mode must use the file's API key and drop the token")
	}
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "old-token")
	if err := ApplyRunAccount("claude", RunAccount{Mode: "login", TokenFile: path}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") != "" {
		t.Fatal("login mode must clear every credential variable")
	}
}

func TestRunAccountRefusals(t *testing.T) {
	accountEnv(t)
	path := writeTokenFile(t, accountTokens)
	empty := writeTokenFile(t, "# none\n")
	for name, c := range map[string]struct {
		agent string
		a     RunAccount
	}{
		"other agent":    {"codex", RunAccount{TokenFile: path}},
		"bad mode":       {"claude", RunAccount{Mode: "oauth"}},
		"out of range":   {"claude", RunAccount{TokenFile: path, Account: 4}},
		"no tokens":      {"claude", RunAccount{TokenFile: empty}},
		"account in api": {"claude", RunAccount{Mode: "api", TokenFile: path, Account: 1}},
		"negative":       {"claude", RunAccount{TokenFile: path, Account: -1}},
	} {
		if err := ApplyRunAccount(c.agent, c.a, &bytes.Buffer{}); err == nil {
			t.Errorf("%s: no error", name)
		} else if strings.Contains(err.Error(), "tok-") {
			t.Errorf("%s: error leaks a token: %v", name, err)
		}
	}
}

func TestRunAccountWarnsOnLooseTokenFile(t *testing.T) {
	accountEnv(t)
	path := writeTokenFile(t, accountTokens)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := ApplyRunAccount("claude", RunAccount{TokenFile: path, Account: 1}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "chmod 600") || strings.Contains(out.String(), "tok-") {
		t.Fatalf("output = %q", out.String())
	}
	_ = filepath.Base(path)
}

func TestRunAccountCorruptRotationStateStillPicksToken(t *testing.T) {
	accountEnv(t)
	path := writeTokenFile(t, accountTokens)
	home, _ := os.UserHomeDir()
	if err := os.MkdirAll(filepath.Join(home, ".cully"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"-5", "-1", "99"} {
		if err := os.WriteFile(filepath.Join(home, ".cully", "run-account"), []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		os.Unsetenv("CLAUDE_CODE_OAUTH_TOKEN")
		var out bytes.Buffer
		if err := ApplyRunAccount("claude", RunAccount{TokenFile: path}, &out); err != nil {
			t.Fatalf("state %q: %v", bad, err)
		}
		if os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") == "" {
			t.Fatalf("state %q: empty token exported; output %q", bad, out.String())
		}
	}
}

func TestRunAccountTokenFileAcceptsExportPrefix(t *testing.T) {
	accountEnv(t)
	path := writeTokenFile(t, "export CLAUDE_CODE_OAUTH_TOKEN_1=tok-one-aaa\n")
	var out bytes.Buffer
	if err := ApplyRunAccount("claude", RunAccount{TokenFile: path}, &out); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("CLAUDE_CODE_OAUTH_TOKEN"); got != "tok-one-aaa" {
		t.Fatalf("token = %q", got)
	}
}

func TestRunAccountLoginModeIgnoresUnreadableTokenFile(t *testing.T) {
	accountEnv(t)
	dir := t.TempDir() // a directory where a file is expected
	var out bytes.Buffer
	if err := ApplyRunAccount("claude", RunAccount{Mode: "login", TokenFile: dir}, &out); err != nil {
		t.Fatalf("login mode needs no token file: %v", err)
	}
}
