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

// readUITokenFile reads the subscription tokens and the API key, if any, from the env-style file.
func readUITokenFile(path string) (*uiTokenPool, string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return &uiTokenPool{}, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	type entry struct {
		n   int
		val string
	}
	var entries []entry
	apiKey := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.Trim(strings.TrimSpace(val), `'"`)
		if key == "ANTHROPIC_API_KEY" {
			apiKey = val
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
		return nil, "", err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].n < entries[j].n })
	pool := &uiTokenPool{}
	for _, e := range entries {
		pool.vals = append(pool.vals, e.val)
	}
	return pool, apiKey, nil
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

// applyUIAuthMode decides how the Claude agents sign in and returns the subscription pool to use. The two kinds of
// secret sit in the token file under different names, so they cannot be confused:
//
//	# Subscription tokens (--mode subscription), made with `claude setup-token`:
//	CLAUDE_CODE_OAUTH_TOKEN_1=...
//	# API key (--mode api), billed per token, from console.anthropic.com:
//	ANTHROPIC_API_KEY=...
//
// A chosen mode uses only its own secret and removes the other kinds from this process's environment, so a stray
// key cannot override the choice. auto keeps the earlier behaviour: subscription tokens if the file has them,
// otherwise the file's API key, otherwise whatever this machine already has.
func applyUIAuthMode(mode, path string) (*uiTokenPool, error) {
	pool, apiKey, err := readUITokenFile(path)
	if err != nil {
		return nil, fmt.Errorf("read token file: %w", err)
	}
	clear := func(names ...string) {
		for _, n := range names {
			os.Unsetenv(n)
		}
	}
	switch mode {
	case "subscription":
		if pool.count() == 0 {
			return nil, fmt.Errorf("--mode subscription needs CLAUDE_CODE_OAUTH_TOKEN_1=... in %s (make one with `claude setup-token`)", path)
		}
		clear("ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN")
	case "api":
		if apiKey == "" {
			apiKey = os.Getenv("ANTHROPIC_API_KEY")
		}
		if apiKey == "" {
			return nil, fmt.Errorf("--mode api needs ANTHROPIC_API_KEY=... in %s or in the environment", path)
		}
		clear("ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN")
		os.Setenv("ANTHROPIC_API_KEY", apiKey)
		pool = &uiTokenPool{}
	case "login":
		clear("ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN")
		pool = &uiTokenPool{}
	default:
		if pool.count() == 0 && apiKey != "" && os.Getenv("ANTHROPIC_API_KEY") == "" {
			os.Setenv("ANTHROPIC_API_KEY", apiKey)
		}
	}
	return pool, nil
}
