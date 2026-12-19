package cully

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// RunAccount selects the Claude credentials for one `cully run claude`, with
// the same modes and token file as the browser UI. The zero value changes
// nothing: the agent keeps the login it already has.
type RunAccount struct {
	Mode      string // "", subscription, api or login
	TokenFile string // env-style file; empty means the UI's default file
	Account   int    // 1-based entry in the token file; 0 means the next one in turn
}

// Requested reports whether any account flag was given.
func (a RunAccount) Requested() bool {
	return a.Mode != "" || a.TokenFile != "" || a.Account != 0
}

// ApplyRunAccount sets the credential environment for the agent that Cully is
// about to start. It never prints a token: messages name the account by number
// only. Only Claude Code takes these flags.
func ApplyRunAccount(agent string, a RunAccount, stderr io.Writer) error {
	if !a.Requested() {
		return nil
	}
	if agent != "claude" {
		return fmt.Errorf("--mode, --token-file and --account apply to claude only, not %s", agent)
	}
	mode := a.Mode
	if mode == "" {
		mode = "subscription"
	}
	switch mode {
	case "subscription", "api", "login":
	default:
		return fmt.Errorf("--mode %q is not one of subscription, api, login", a.Mode)
	}
	if a.Account < 0 {
		return fmt.Errorf("--account must be 1 or more")
	}
	if a.Account != 0 && mode != "subscription" {
		return fmt.Errorf("--account needs --mode subscription")
	}
	path := a.TokenFile
	if path == "" {
		path = defaultUITokensFile()
	}
	pool, _, err := applyUIAuthMode(mode, path)
	if err != nil {
		return err
	}
	if mode != "login" {
		warnLooseTokenFile(path, stderr)
	}
	switch mode {
	case "subscription":
		idx := a.Account
		if idx == 0 {
			idx = nextRunAccount(pool.count())
		}
		if idx > pool.count() {
			return fmt.Errorf("--account %d: %s has %d subscription token(s)", idx, path, pool.count())
		}
		os.Setenv("CLAUDE_CODE_OAUTH_TOKEN", pool.at(idx))
		fmt.Fprintf(stderr, "Cully: Claude subscription account %d of %d\n", idx, pool.count())
	case "api":
		fmt.Fprintln(stderr, "Cully: Claude with ANTHROPIC_API_KEY")
	case "login":
		fmt.Fprintln(stderr, "Cully: Claude with its own login")
	}
	return nil
}

// warnLooseTokenFile tells the user when other accounts can read the file.
func warnLooseTokenFile(path string, stderr io.Writer) {
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 {
		fmt.Fprintf(stderr, "Cully: %s can be read by other users; run chmod 600 on it\n", path)
	}
}

// nextRunAccount returns the 1-based account after the one the last terminal
// run used, and remembers it in ~/.cully/run-account. It falls back to 1 when
// the state cannot be read or written, so a run is never blocked by it.
func nextRunAccount(n int) int {
	if n <= 1 {
		return 1
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return 1
	}
	file := filepath.Join(home, ".cully", "run-account")
	last, _ := strconv.Atoi(readSmallFile(file))
	if last < 0 {
		last = 0 // a damaged state file must not yield an index below 1
	}
	next := last%n + 1
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err == nil {
		_ = os.WriteFile(file, []byte(strconv.Itoa(next)), 0o600)
	}
	return next
}

func readSmallFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
