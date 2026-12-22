package cully

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var uiTokenKey = regexp.MustCompile(`^CLAUDE_CODE_OAUTH_TOKEN_(\d+)$`)

// uiTokenPool hands out Claude OAuth tokens round-robin. Values stay inside
// this type and the child environment of an agent; callers outside the process
// only ever see a 1-based index.
type uiTokenPool struct {
	mu   sync.Mutex
	vals []string
	next int
}

// loadUITokens reads CLAUDE_CODE_OAUTH_TOKEN_<N> entries from an env-style
// file. A missing file yields an empty pool, so agents fall back to the
// ambient Claude login.
func loadUITokens(path string) (*uiTokenPool, error) {
	pool, _, err := readUITokenFile(path)
	return pool, err
}

type uiAPIKeys struct {
	anthropic string
	openAI    string
}

var uiTokenWarned sync.Map

// uiWarnTokenFileOnce tells the operator, once per file, that other local users can read the token file.
func uiWarnTokenFileOnce(path string, mode os.FileMode) {
	if _, dup := uiTokenWarned.LoadOrStore(path, true); dup {
		return
	}
	fmt.Fprintf(os.Stderr, "cully: %s is readable by other users (mode %04o); run chmod 600 on it\n", path, mode)
}

// readUITokenFile reads the subscription tokens and provider API keys from the env-style file.
func readUITokenFile(path string) (*uiTokenPool, uiAPIKeys, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return &uiTokenPool{}, uiAPIKeys{}, nil
	}
	if err != nil {
		return nil, uiAPIKeys{}, err
	}
	defer f.Close()
	if fi, serr := f.Stat(); serr == nil && fi.Mode().Perm()&0o077 != 0 {
		uiWarnTokenFileOnce(path, fi.Mode().Perm())
	}
	type entry struct {
		n   int
		val string
	}
	var entries []entry
	var keys uiAPIKeys
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "export "); ok {
			line = strings.TrimSpace(rest)
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.Trim(strings.TrimSpace(val), `'"`)
		switch key {
		case "ANTHROPIC_API_KEY":
			keys.anthropic = val
			continue
		case "OPENAI_API_KEY":
			keys.openAI = val
			continue
		}
		m := uiTokenKey.FindStringSubmatch(key)
		if m == nil {
			continue
		}
		if val == "" {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		entries = append(entries, entry{n, val})
	}
	if err := sc.Err(); err != nil {
		return nil, uiAPIKeys{}, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].n < entries[j].n })
	pool := &uiTokenPool{}
	for _, e := range entries {
		pool.vals = append(pool.vals, e.val)
	}
	return pool, keys, nil
}

func (p *uiTokenPool) count() int {
	if p == nil {
		return 0
	}
	return len(p.vals)
}

// take returns the next token and its 1-based index; (0, "") when empty.
func (p *uiTokenPool) take() (int, string) {
	return p.takeUnless(nil)
}

// takeUnless advances the round-robin cursor past the next eligible token.
func (p *uiTokenPool) takeUnless(blocked func(int) bool) (int, string) {
	if p.count() == 0 {
		return 0, ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for offset := range p.vals {
		i := (p.next + offset) % len(p.vals)
		if blocked == nil || !blocked(i+1) {
			p.next = (i + 1) % len(p.vals)
			return i + 1, p.vals[i]
		}
	}
	return 0, ""
}

// at returns the token with the given 1-based index, or "".
func (p *uiTokenPool) at(i int) string {
	if p == nil || i < 1 || i > len(p.vals) {
		return ""
	}
	return p.vals[i-1]
}

// redact removes every token value from s.
func (p *uiTokenPool) redact(s string) string {
	if p.count() == 0 {
		return s
	}
	for _, v := range p.vals {
		s = strings.ReplaceAll(s, v, "[redacted]")
	}
	return s
}

// Redact before parsing so the display length cap cannot expose a fragment.
func (p *uiTokenPool) redactLine(line []byte) []byte {
	if p == nil {
		return line
	}
	for _, v := range p.vals {
		if token := []byte(v); bytes.Contains(line, token) {
			line = bytes.ReplaceAll(line, token, []byte("[redacted]"))
		}
	}
	return line
}

// applyUIAuthMode selects Claude credentials and loads the Codex API key independently.
// The Codex key stays in the manager and is sent to Codex over its private stdin.
func applyUIAuthMode(mode, path string) (*uiTokenPool, string, error) {
	pool, keys, err := readUITokenFile(path)
	if err != nil {
		if mode != "login" { // login mode uses no token file
			return nil, "", fmt.Errorf("read token file: %w", err)
		}
		pool, keys = &uiTokenPool{}, uiAPIKeys{}
	}
	openAIKey := strings.TrimSpace(keys.openAI)
	if openAIKey == "" {
		openAIKey = strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	}
	clear := func(names ...string) {
		for _, n := range names {
			os.Unsetenv(n)
		}
	}
	switch mode {
	case "subscription":
		if pool.count() == 0 {
			return nil, "", fmt.Errorf("--mode subscription needs CLAUDE_CODE_OAUTH_TOKEN_1=... in %s (make one with `claude setup-token`)", path)
		}
		clear("ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN")
	case "api":
		apiKey := strings.TrimSpace(keys.anthropic)
		if apiKey == "" {
			apiKey = strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
		}
		if apiKey == "" && openAIKey == "" {
			return nil, "", fmt.Errorf("--mode api needs ANTHROPIC_API_KEY or OPENAI_API_KEY in %s or in the environment", path)
		}
		clear("ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN")
		if apiKey != "" {
			os.Setenv("ANTHROPIC_API_KEY", apiKey)
		}
		pool = &uiTokenPool{}
	case "login":
		clear("ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN")
		pool = &uiTokenPool{}
	default:
		if pool.count() == 0 && keys.anthropic != "" && os.Getenv("ANTHROPIC_API_KEY") == "" {
			os.Setenv("ANTHROPIC_API_KEY", keys.anthropic)
		}
	}
	clear("OPENAI_API_KEY")
	return pool, openAIKey, nil
}
