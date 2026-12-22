package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func plain(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\033' {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func TestFmtTokens(t *testing.T) {
	t.Parallel()
	cases := map[int64]string{0: "0", 999: "999", 1500: "1k", 156000: "156k", 1000000: "1.0M", 1250000: "1.2M"}
	for in, want := range cases {
		if got := fmtTokens(in); got != want {
			t.Errorf("fmtTokens(%d)=%q want %q", in, got, want)
		}
	}
}

func TestGauge(t *testing.T) {
	t.Parallel()
	if got := gauge(0); got != strings.Repeat("░", 10) {
		t.Errorf("gauge(0)=%q", got)
	}
	if got := gauge(100); got != strings.Repeat("█", 10) {
		t.Errorf("gauge(100)=%q", got)
	}
	if got := gauge(150); got != strings.Repeat("█", 10) {
		t.Errorf("gauge over 100 should clamp: %q", got)
	}
	if got := gauge(50); got != strings.Repeat("█", 5)+strings.Repeat("░", 5) {
		t.Errorf("gauge(50)=%q", got)
	}
	// eighth-block partial: 25%% -> 2 full + a half cell + 7 empty.
	if got := gauge(25); got != "██▌░░░░░░░" {
		t.Errorf("gauge(25)=%q want sub-cell partial", got)
	}
}

func TestEmojiLines(t *testing.T) {
	t.Parallel()
	in := "Here are tips:\n🎯 **Switch model** now\n\n📖 Stop re-reading\nplain prose line\n🔍 use graph\n💰 more"
	got := emojiLines(in, 3)
	if len(got) != 3 {
		t.Fatalf("want 3 lines got %d: %v", len(got), got)
	}
	if strings.Contains(got[0], "**") {
		t.Errorf("markdown not stripped: %q", got[0])
	}
	if got[0] != "🎯 Switch model now" || got[2] != "🔍 use graph" {
		t.Errorf("unexpected: %v", got)
	}
	for _, l := range got {
		if strings.HasPrefix(l, "plain") || strings.HasPrefix(l, "Here") {
			t.Errorf("prose leaked: %q", l)
		}
	}
}

// Regression: past 200k tokens on a large (1M) window must NOT fire /compact —
// exceeds_200k_tokens is true there but the window is only ~21% full.

func TestIsApplyable(t *testing.T) {
	t.Parallel()
	if isApplyable(classifiedSuggestion{Level: AlertMemo, Text: "✅ session looks efficient."}) {
		t.Fatal("memo should not be applyable")
	}
	if !isApplyable(classifiedSuggestion{Level: AlertAdv, Text: "🔌 Audit Playwright MCP for screenshots"}) {
		t.Fatal("MCP tip should be applyable")
	}
	if isApplyable(classifiedSuggestion{Level: AlertWarn, Text: "⚠️ Context critical — run /compact"}) {
		t.Fatal("/compact warn should not be applyable")
	}
}

func TestGraphETA(t *testing.T) {
	t.Parallel()
	cases := []struct {
		n    int
		want string
	}{{100, "~1-2"}, {500, "~2-4"}, {2000, "~4-8"}, {5000, "~8-15"}, {9000, "15+"}}
	for _, c := range cases {
		if got := graphETA(c.n); !strings.Contains(got, c.want) {
			t.Errorf("graphETA(%d)=%q want contains %q", c.n, got, c.want)
		}
	}
}

func TestCountSourceFiles(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"a.go", "b.go", "c.ts", "d.txt", "README.md"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644)
	}
	os.MkdirAll(filepath.Join(dir, "node_modules"), 0o755)
	os.WriteFile(filepath.Join(dir, "node_modules", "skip.go"), []byte("x"), 0o644)
	if got := countSourceFiles(dir); got != 3 {
		t.Errorf("countSourceFiles=%d want 3 (.go,.go,.ts; node_modules skipped)", got)
	}
}

func TestQuoteShellPath(t *testing.T) {
	t.Parallel()
	got := quote("/Users/o'connor/Claude Tools/cully")
	want := "'/Users/o'\\''connor/Claude Tools/cully'"
	if got != want {
		t.Fatalf("quote=%q want %q", got, want)
	}
}

func TestCodexManagedStatusLineMigration(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(dir, "codex-home"))
	path := codexConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	legacyBlock := codexStatusMarkerStart + "\nstatus_line = [\"current-dir\"]\n" + codexStatusMarkerEnd

	if err := os.WriteFile(path, []byte("[tui]\n"+legacyBlock+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installCodex(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("managed-only native footer should be removed on setup: %v", err)
	}

	existing := "model = \"gpt-5\"\n\n[tui]\nnotifications = true\n" + legacyBlock + "\n\n[history]\npersistence = \"save-all\"\n"
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installCodex(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), codexStatusMarkerStart) || strings.Contains(string(b), "status_line =") || !strings.Contains(string(b), "notifications = true") || !strings.Contains(string(b), "[history]") {
		t.Fatalf("legacy footer removal damaged user config: %s", b)
	}
}

func TestMultiAgentDiscovery(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(home, ".cursor"))

	for _, p := range []string{
		filepath.Join(dir, ".claude", "agents", "reviewer"),
		filepath.Join(dir, ".codex", "agents", "planner"),
		filepath.Join(dir, ".agents", "legacy"),
		filepath.Join(dir, ".claude", "skills", "ship"),
		filepath.Join(dir, ".codex", "skills", "audit"),
		filepath.Dir(sharedSkillPath(dir, "cully")),
	} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".cursor", "mcp.json"), []byte(`{"mcpServers":{"browser":{}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := listAgents(dir, ""); !strings.Contains(got, "planner") || !strings.Contains(got, "reviewer") || !strings.Contains(got, "legacy") {
		t.Fatalf("multi-agent discovery missed agents: %q", got)
	}
	if got := listSkills(dir, ""); !strings.Contains(got, "audit") || !strings.Contains(got, "ship") {
		t.Fatalf("multi-agent discovery missed skills: %q", got)
	}
	if got := listMCPServers(dir, ""); !strings.Contains(got, "browser") {
		t.Fatalf("Cursor MCP discovery missed server: %q", got)
	}
	if got := listCodingAgents(dir); !strings.Contains(got, "claude:ready") || !strings.Contains(got, "codex:ready") || !strings.Contains(got, "cursor:ready") {
		t.Fatalf("coding agent summary wrong: %q", got)
	}
}

// The status line writes the authoritative context window; the analyzer should
// prefer it over inferring from the model name.

func TestExtractToolGap(t *testing.T) {
	t.Parallel()
	// structured form: capability || evidence || query.
	out := "🎯 switch model\nTOOLGAP: browser automation || prompts ask for UI checks, curl used 12x || Playwright MCP Claude Code\n"
	g, ok := extractToolGap(out)
	if !ok || g.Need != "browser automation" || !strings.Contains(g.Evidence, "curl used 12x") ||
		g.Query != "Playwright MCP Claude Code" {
		t.Errorf("structured gap parse: ok=%v %+v", ok, g)
	}
	// legacy single-phrase form still parses, with a derived query.
	g, ok = extractToolGap("TOOLGAP: browser automation and screenshots")
	if !ok || g.Need != "browser automation and screenshots" || !strings.Contains(g.Query, "browser automation") {
		t.Errorf("legacy gap parse: ok=%v %+v", ok, g)
	}
	if _, ok := extractToolGap("🎯 all good\n✅ efficient"); ok {
		t.Error("no gap line should parse as a gap")
	}
}

// The scout prompt is targeted with the session's own analysis: gap evidence,
// stack, and already-installed integrations it must not re-suggest.

func TestScanSourceLang(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, f := range []string{"a.go", "b.go", "c.ts", "d.md"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644)
	}
	n, lang := scanSource(dir)
	if n != 3 || lang != "Go" {
		t.Fatalf("scanSource=%d,%q want 3,Go", n, lang)
	}
}

func TestLeverKey(t *testing.T) {
	t.Parallel()
	// same lever, different phrasing -> same key.
	a := leverKey("ADV|💰 Delegate log scanning to an Explore subagent (Haiku)")
	b := leverKey("🔍 Use the Explore subagent on Haiku for broad log reads")
	if a != b {
		t.Fatalf("rephrased same-lever suggestions must key equal: %q vs %q", a, b)
	}
	// different MCP integrations -> different keys.
	if leverKey("🔌 Audit Playwright MCP for screenshots") == leverKey("🔌 Audit Sentry MCP for error logs") {
		t.Fatal("playwright and sentry MCP suggestions must not collide")
	}
	// no known lever -> falls back to normalized text.
	if leverKey("✨ do something unusual") == leverKey("✨ do another thing entirely") {
		t.Fatal("distinct no-lever texts must not collide")
	}
}

// The advisor must not nag: a lever already suggested this session is muted on
// later runs, standing fixes persist until applied, and instrument notes are
// regenerated fresh each run.

func TestProcessAlive(t *testing.T) {
	if !processAlive(os.Getpid()) {
		t.Fatal("current process should be alive")
	}
	if processAlive(999999999) {
		t.Fatal("fake pid should not be alive")
	}
}

func TestParseApplyPlan(t *testing.T) {
	t.Parallel()
	out := `Here is the plan:
{"summary":"use graphify","claude_md_section":"## Graphify\n- run graphify query","mcp_servers":{},"shell_commands":[]}`
	plan, err := parseApplyPlan(out)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Summary != "use graphify" || !strings.Contains(plan.ClaudeMDSection, "Graphify") {
		t.Fatalf("unexpected plan: %+v", plan)
	}
}
