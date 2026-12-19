package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestApplyFlagsAfterNumber(t *testing.T) {
	n, yes, dry, cwd, err := parseApply([]string{"2", "--dry-run", "--yes", "--cwd", "/tmp/my project"})
	if err != nil || n != 2 || !yes || !dry || cwd != "/tmp/my project" {
		t.Fatalf("parsed: %d %v %v %q %v", n, yes, dry, cwd, err)
	}
	for _, args := range [][]string{nil, {"0"}, {"x"}, {"1", "extra"}, {"1", "--unknown"}} {
		if _, _, _, _, err := parseApply(args); err == nil {
			t.Fatalf("accepted invalid arguments: %v", args)
		}
	}
}

func TestRemovedCommands(t *testing.T) {
	for _, name := range []string{"agent", "memory", "list", "systems", "plan", "checklist", "debrief", "daemon", "worker", "analyze", "cleanup"} {
		if err := run([]string{name}); err == nil {
			t.Fatalf("old public command %s still exists", name)
		}
	}
}

func TestSetupMCPOptionsFailBeforeChangingAgentSetup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	for _, args := range [][]string{
		{"--agent", "codex", "--mcp-url", "not-a-url"},
		{"--mcp-url", "not-a-url", "--agent", "codex"},
	} {
		if err := runSetup(args); err == nil {
			t.Fatalf("accepted invalid setup options: %v", args)
		}
		if _, err := os.Stat(filepath.Join(dir, "config.toml")); !os.IsNotExist(err) {
			t.Fatalf("modified agent config for invalid options: %v", err)
		}
	}
}

func TestSetupExplicitModes(t *testing.T) {
	for _, test := range []struct {
		args     []string
		target   string
		oauth    bool
		endpoint string
	}{
		{args: []string{"--all"}},
		{args: []string{"--agent", "codex", "--all"}, target: "codex"},
		{args: []string{"--agent", "all", "--all"}, target: "all"},
		{args: []string{"--agent", "codex", "--mcp-url", "https://mcp.example.com/mcp", "--oauth"}, target: "codex", endpoint: "https://mcp.example.com/mcp", oauth: true},
		{args: []string{"--agent=claude", "--all", "--oauth"}, target: "claude", oauth: true},
	} {
		options, err := parseSetup(test.args)
		if err != nil || options.target != test.target || options.oauth != test.oauth || options.endpoint != test.endpoint {
			t.Fatalf("parseSetup(%v) = %+v, %v", test.args, options, err)
		}
	}
	for _, args := range [][]string{
		nil, {"codex"}, {"--agent", "codex"}, {"--all", "--mcp-url", "https://example.com/mcp"}, {"--agent"}, {"--agent", ""}, {"--agent", "other"},
		{"codex", "--agent", "claude"}, {"--agent", "codex", "cursor"},
		{"--mcp-url", ""}, {"--mcp-url"},
	} {
		if _, err := parseSetup(args); err == nil {
			t.Fatalf("accepted invalid setup args: %v", args)
		}
	}
}

func TestMCPAddRequiresDeploymentURL(t *testing.T) {
	if err := run([]string{"mcp", "add", "--agent", "codex"}); err == nil {
		t.Fatal("mcp add accepted a missing deployment URL")
	}
}

func TestTerminalOnlySetupOptions(t *testing.T) {
	options, err := parseSetup([]string{"--terminal-only", "--skip-terminal-test"})
	if err != nil || !options.terminalOnly || !options.skipTerminalTest {
		t.Fatalf("%+v %v", options, err)
	}
	for _, args := range [][]string{{"--terminal-only", "--all"}, {"--terminal-only", "--mcp-url", "https://example.com/mcp"}, {"--terminal-only", "--agent", "codex"}, {"--terminal-only", "--oauth"}} {
		if _, err := parseSetup(args); err == nil {
			t.Fatalf("accepted mixed terminal/stack setup: %v", args)
		}
	}
}

func TestParseRunFlags(t *testing.T) {
	for _, c := range []struct {
		args    []string
		sidebar bool
		ui      bool
		rest    []string
	}{
		{nil, false, false, nil},
		{[]string{"codex"}, false, false, []string{"codex"}},
		{[]string{"--sidebar", "codex"}, true, false, []string{"codex"}},
		{[]string{"--sidebar", "--sidebar", "codex", "--sidebar"}, true, false, []string{"codex", "--sidebar"}},
		{[]string{"codex", "--sidebar"}, false, false, []string{"codex", "--sidebar"}},
		{[]string{"--ui", "claude"}, false, true, []string{"claude"}},
		{[]string{"--ui", "--sidebar", "claude"}, true, true, []string{"claude"}},
		{[]string{"--sidebar", "--ui", "cursor", "--ui"}, true, true, []string{"cursor", "--ui"}},
		{[]string{"claude", "--ui"}, false, false, []string{"claude", "--ui"}},
	} {
		sidebar, ui, rest := parseRunFlags(c.args)
		if sidebar != c.sidebar || ui != c.ui || len(rest) != len(c.rest) {
			t.Fatalf("parseRunFlags(%v) = %v,%v,%v", c.args, sidebar, ui, rest)
		}
		for i := range rest {
			if rest[i] != c.rest[i] {
				t.Fatalf("parseRunFlags(%v) = %v,%v,%v", c.args, sidebar, ui, rest)
			}
		}
	}
}

func TestParseRunOptionsAccountFlags(t *testing.T) {
	o, rest, err := parseRunOptions([]string{"--mode", "subscription", "--token-file=/x/tokens.env", "--account", "2", "--ui", "claude", "--account", "9"})
	if err != nil {
		t.Fatal(err)
	}
	if o.account.Mode != "subscription" || o.account.TokenFile != "/x/tokens.env" || o.account.Account != 2 || !o.ui || o.sidebar {
		t.Fatalf("options = %+v", o)
	}
	if len(rest) != 3 || rest[0] != "claude" || rest[1] != "--account" || rest[2] != "9" {
		t.Fatalf("flags after the agent name must pass through: %v", rest)
	}
	for _, bad := range [][]string{{"--account"}, {"--account", "x", "claude"}, {"--account=0", "claude"}, {"--mode"}} {
		if _, _, err := parseRunOptions(bad); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

func TestHelpFlagIsNotAnError(t *testing.T) {
	for _, err := range []error{flag.ErrHelp, fmt.Errorf("setup: %w", flag.ErrHelp)} {
		if code, show := exitStatus(err); code != 0 || show {
			t.Fatalf("exitStatus(%v) = %d, %v; want 0, false", err, code, show)
		}
	}
	if code, show := exitStatus(errors.New("boom")); code != 1 || !show {
		t.Fatalf("plain error: %d %v", code, show)
	}
	_, _, _, _, err := parseApply([]string{"--help"})
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("apply --help = %v; want flag.ErrHelp", err)
	}
	_, _, _, _, err = parseApply([]string{"1", "-h"})
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("apply 1 -h = %v; want flag.ErrHelp", err)
	}
}

func TestStatusRejectsFlagsAsDirectory(t *testing.T) {
	if err := run([]string{"status", "--help"}); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("status --help = %v; want flag.ErrHelp", err)
	}
	if err := run([]string{"status", "--bogus"}); err == nil || errors.Is(err, flag.ErrHelp) {
		t.Fatalf("status --bogus = %v; want an unknown-flag error", err)
	}
}

func TestSetupWithABadAnswersFileFailsBeforeWritingIntegrations(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CULLY_STATE_DIR", filepath.Join(home, "state"))
	err := runSetup([]string{"--local", "--agent", "claude", "--answers", filepath.Join(home, "missing.json")})
	if err == nil {
		t.Fatal("a missing answers file was accepted")
	}
	if _, statErr := os.Stat(filepath.Join(home, ".claude")); statErr == nil {
		t.Fatal("integrations were written before the answers file was checked")
	}
}
