package cully

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTailEntriesBounded(t *testing.T) {
	dir := t.TempDir()
	tp := filepath.Join(dir, "t.jsonl")
	var b strings.Builder
	for i := 0; i < 5; i++ {
		b.WriteString(`{"message":{"role":"user","content":"prompt ` + string(rune('0'+i)) + `"}}` + "\n")
	}
	if err := os.WriteFile(tp, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	got := tailEntries(tp, 2)
	if len(got) != 2 {
		t.Fatalf("want 2 entries, got %d", len(got))
	}
	var s string
	if err := json.Unmarshal(got[0].Message.Content, &s); err != nil || s != "prompt 3" {
		t.Fatalf("first tail entry=%q err=%v", s, err)
	}
	if err := json.Unmarshal(got[1].Message.Content, &s); err != nil || s != "prompt 4" {
		t.Fatalf("second tail entry=%q err=%v", s, err)
	}
}

func TestGatherSignalsAndCadence(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("CODEX_HOME", filepath.Join(dir, "codex-home"))
	t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(dir, "cursor-home"))

	// build a transcript: 5 grep Bash uses, same file read 3x, a user prompt.
	var b strings.Builder
	for i := 0; i < 5; i++ {
		b.WriteString(`{"message":{"role":"assistant","model":"claude-opus-4-8","usage":{"input_tokens":1000,"cache_read_input_tokens":410000},"content":[{"type":"tool_use","name":"Bash","input":{"command":"grep -rn x ."}}]}}` + "\n")
	}
	for i := 0; i < 3; i++ {
		b.WriteString(`{"message":{"role":"assistant","content":[{"type":"tool_use","name":"Read","input":{"file_path":"/r/big.go"}}]}}` + "\n")
	}
	b.WriteString(`{"message":{"role":"user","content":"rename this field"}}` + "\n")
	tp := filepath.Join(dir, "t.jsonl")
	os.WriteFile(tp, []byte(b.String()), 0o644)
	os.WriteFile(filepath.Join(dir, ".mcp.json"), []byte(`{"mcpServers":{"github":{},"context7":{}}}`), 0o644)
	os.MkdirAll(filepath.Join(dir, ".claude", "agents", "reviewer"), 0o755)
	os.MkdirAll(filepath.Join(dir, ".claude", "skills", "superclaude", ".claude-plugin"), 0o755)
	os.WriteFile(filepath.Join(dir, ".claude", "skills", "superclaude", ".claude-plugin", "plugin.json"), []byte(`{"name":"superclaude"}`), 0o644)

	in := stopInput{TranscriptPath: tp, Cwd: dir, SessionID: "s"}
	sig := gatherSignals(in, 30)
	for _, want := range []string{
		"searches=5", "files_reread_3x+=1", "graphify_graph=no", "model=claude-opus-4-8",
		"Bash:5", "Read:3", "available_agents: reviewer", "available_mcp_servers: context7 github",
		"available_plugins: superclaude", "rename this field",
	} {
		if !strings.Contains(sig, want) {
			t.Errorf("signals missing %q:\n%s", want, sig)
		}
	}

	b.WriteString(`{"message":{"role":"user","content":"api_key=abc123 password:secret"}}` + "\n")
	os.WriteFile(tp, []byte(b.String()), 0o644)
	sig = gatherSignals(in, 31)
	if strings.Contains(sig, "abc123") || strings.Contains(sig, "password:secret") {
		t.Fatalf("secret was not redacted:\n%s", sig)
	}

	t.Setenv("CULLY_ANALYZE_PROMPTS", "0")
	sig = gatherSignals(in, 32)
	if strings.Contains(sig, "rename this field") {
		t.Fatalf("prompts should be omitted when disabled:\n%s", sig)
	}

	// cadence: counter is independent state per session id.
	if got := bumpCounter("c1"); got != 1 {
		t.Errorf("first bump=%d want 1", got)
	}
	if got := bumpCounter("c1"); got != 2 {
		t.Errorf("second bump=%d want 2", got)
	}
	if _, err := os.Stat(filepath.Join(cullyDir(), ".sa-count-c1")); !os.IsNotExist(err) {
		t.Fatalf("raw session id should not be used as filename")
	}
	if matches, _ := filepath.Glob(filepath.Join(cullyDir(), ".sa-count-*")); len(matches) != 1 {
		t.Fatalf("want one hashed counter file, got %v", matches)
	}
}

func TestBuildScoutPrompt(t *testing.T) {
	sig := "turns=9\nrepo_lang=Go  graphify_graph=yes  repo_source_files=?\n" +
		"available_skills: graphify verify\navailable_mcp_servers: github context7\n"
	got := buildScoutPrompt(toolGap{
		Need:     "browser automation",
		Evidence: "curl used for UI checks",
		Query:    "Playwright MCP",
	}, sig)
	for _, want := range []string{
		"CAPABILITY GAP: browser automation",
		"SESSION EVIDENCE: curl used for UI checks",
		"SUGGESTED SEARCH QUERY: Playwright MCP",
		"PROJECT STACK: Go",
		"github context7 graphify verify",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("scout prompt missing %q", want)
		}
	}
}

func TestReadSuggestionsBoundedAndStale(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)

	// six lines stored -> capped at 4 for the bar.
	many := []string{"ADV|1️⃣ a", "ADV|2️⃣ b", "ADV|3️⃣ c", "ADV|4️⃣ d", "ADV|5️⃣ e", "ADV|6️⃣ f"}
	if err := writeReportLines("sess-a", "/proj/a", many, "claude"); err != nil {
		t.Fatal(err)
	}
	got := readSuggestions("sess-a")
	if len(got) != 4 {
		t.Fatalf("line cap: got %d lines want 4: %v", len(got), got)
	}
	if readSuggestions("other-session") != nil {
		t.Fatalf("another session must not see sess-a's report")
	}
	if readSuggestions("") != nil {
		t.Fatalf("empty session must read nothing")
	}

	stale := time.Now().Add(-hintMaxAge - time.Minute)
	if err := os.Chtimes(sessionReportFile("sess-a"), stale, stale); err != nil {
		t.Fatal(err)
	}
	if got := readSuggestions("sess-a"); got != nil {
		t.Fatalf("stale suggestions should be ignored, got %v", got)
	}
}

// Regression: suggestions from one session must never surface in another —
// previously a single global .session-report meant the daemon's last-processed
// session leaked its advice into every other session's status bar and apply.

func TestSuggestionSessionIsolation(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)

	if err := writeSuggestionReport("sess-a", "/proj/a", []classifiedSuggestion{
		{Level: AlertCaut, Text: "🔄 mTLS scenario loop — use /loop"},
	}, "claude"); err != nil {
		t.Fatal(err)
	}
	if err := writeSuggestionReport("sess-b", "/proj/b", []classifiedSuggestion{
		{Level: AlertAdv, Text: "🔍 use graphify query"},
	}, "claude"); err != nil {
		t.Fatal(err)
	}

	a, b := readSuggestions("sess-a"), readSuggestions("sess-b")
	if len(a) != 1 || !strings.Contains(a[0], "mTLS") {
		t.Fatalf("sess-a report wrong: %v", a)
	}
	if len(b) != 1 || strings.Contains(b[0], "mTLS") {
		t.Fatalf("sess-b leaked sess-a's suggestion: %v", b)
	}

	// snapshots are isolated the same way.
	writeSnapshot("sess-a", cullySnapshot{Cwd: "/proj/a", Phase: "emergency", ContextUsedPct: 95})
	writeSnapshot("sess-b", cullySnapshot{Cwd: "/proj/b", Phase: "cruise", ContextUsedPct: 10})
	if got := readSnapshot("sess-b"); got.Phase != "cruise" || got.ContextUsedPct != 10 {
		t.Fatalf("sess-b snapshot polluted: %+v", got)
	}
}

// Fault acquisition: failed tool_results are counted, attributed to their
// originating tool via tool_use id, and classified into the not-found family.

func TestCollectSignalsToolErrors(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)

	var b strings.Builder
	// Read that fails not-found, twice; a Bash failure that is not not-found.
	b.WriteString(`{"message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/x/missing.go"}}]}}` + "\n")
	b.WriteString(`{"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"File does not exist."}]}}` + "\n")
	b.WriteString(`{"message":{"role":"assistant","content":[{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"/x/gone.go"}}]}}` + "\n")
	b.WriteString(`{"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t2","is_error":true,"content":[{"type":"text","text":"no such file or directory"}]}]}}` + "\n")
	b.WriteString(`{"message":{"role":"assistant","content":[{"type":"tool_use","id":"t3","name":"Bash","input":{"command":"make test"}}]}}` + "\n")
	b.WriteString(`{"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t3","is_error":true,"content":"exit status 2: FAIL mtls_scenario"}]}}` + "\n")
	// a successful result must not count.
	b.WriteString(`{"message":{"role":"assistant","content":[{"type":"tool_use","id":"t4","name":"Bash","input":{"command":"ls"}}]}}` + "\n")
	b.WriteString(`{"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t4","content":"ok"}]}}` + "\n")
	tp := filepath.Join(dir, "t.jsonl")
	os.WriteFile(tp, []byte(b.String()), 0o644)

	got := collectSignals(stopInput{TranscriptPath: tp, Cwd: dir, SessionID: "s"}, 5)
	if got.ToolErrors != 3 || got.NotFoundErrors != 2 {
		t.Fatalf("faults: errors=%d notFound=%d want 3/2", got.ToolErrors, got.NotFoundErrors)
	}
	if !strings.Contains(got.ErrorTop, "Read:2") {
		t.Fatalf("error_top should attribute to Read: %q", got.ErrorTop)
	}
	if sig := formatSignals(got); !strings.Contains(sig, "tool_errors=3  not_found_errors=2") {
		t.Fatalf("signals missing fault line:\n%s", sig)
	}
}

func TestMergeSuggestionsDedup(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)

	run1 := []classifiedSuggestion{
		{Level: AlertCaut, Text: "🔄 repeated mTLS runs — use /loop to batch them"},
		{Level: AlertWarn, Text: "⚠️ Context at 91% — run /compact now"}, // note: not applyable
	}
	stored := mergeSuggestions("s", "/proj/a", run1, "claude")
	if len(stored) != 2 || countApplyable(stored) != 1 {
		t.Fatalf("run1 stored=%d applyable=%d want 2/1", len(stored), countApplyable(stored))
	}

	// run 2: same /loop lever rephrased + a fresh graphify lever + the warn again.
	run2 := []classifiedSuggestion{
		{Level: AlertCaut, Text: "🔁 batch the repeated mTLS scenario with /loop"},
		{Level: AlertAdv, Text: "🔍 use graphify query for architecture questions"},
		{Level: AlertWarn, Text: "⚠️ Context at 93% — run /compact now"},
	}
	stored = mergeSuggestions("s", "/proj/a", run2, "claude")
	joined := strings.Join(rawTexts(stored), "\n")
	if strings.Count(joined, "/loop") != 1 {
		t.Fatalf("duplicate /loop lever must be muted:\n%s", joined)
	}
	if !strings.Contains(joined, "graphify") {
		t.Fatalf("fresh lever missing:\n%s", joined)
	}
	if strings.Count(joined, "/compact") != 1 || !strings.Contains(joined, "93%") {
		t.Fatalf("instrument warn should regenerate fresh, once:\n%s", joined)
	}

	// run 3: only the duplicate again -> standing fixes survive, no new dup.
	stored = mergeSuggestions("s", "/proj/a", []classifiedSuggestion{
		{Level: AlertCaut, Text: "🔄 use /loop for the mTLS scenario loop"},
	}, "claude")
	joined = strings.Join(rawTexts(stored), "\n")
	if strings.Count(joined, "/loop") != 1 || !strings.Contains(joined, "graphify") {
		t.Fatalf("run3 merge wrong:\n%s", joined)
	}
}

func rawTexts(cs []classifiedSuggestion) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Text
	}
	return out
}

// SessionEnd records the session's final instruments in the black-box history,
// and debrief reports a 7-day baseline from it.

func TestHistoryBaseline(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)

	writeSnapshot("h1", cullySnapshot{Cwd: "/p", CostUSD: 3.5, ContextUsedPct: 40, ToolErrors: 6, NotFoundErrors: 2})
	appendHistory("h1")
	writeSnapshot("h2", cullySnapshot{Cwd: "/p", CostUSD: 1.5, ContextUsedPct: 20, ToolErrors: 4})
	appendHistory("h2")
	appendHistory("never-analyzed") // no snapshot -> not recorded

	n, cost, avgCtx, faults := baseline7d()
	if n != 2 || cost != 5.0 || avgCtx != 30 || faults != 10 {
		t.Fatalf("baseline: n=%d cost=%.2f avgCtx=%d faults=%d want 2/$5.00/30/10", n, cost, avgCtx, faults)
	}

	var out strings.Builder
	writeSessionSummary(&out, "h1")
	if !strings.Contains(out.String(), "baseline 7d: 2 sessions · $5.00 · avg ctx 30% · 10 faults") {
		t.Fatalf("debrief missing baseline:\n%s", out.String())
	}
}

func TestResolveSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)

	// explicit override wins.
	t.Setenv("CULLY_SESSION", "forced")
	if got := resolveSession("/proj/a"); got != "forced" {
		t.Fatalf("CULLY_SESSION override ignored: %q", got)
	}
	t.Setenv("CULLY_SESSION", "")

	// two live sessions in different projects -> cwd picks the right one, and a
	// third project gets NOTHING rather than someone else's session.
	if err := writeReportLines("sess-a", "/proj/a", []string{"ADV|🅰️ a"}, "claude"); err != nil {
		t.Fatal(err)
	}
	if err := writeReportLines("sess-b", "/proj/b", []string{"ADV|🅱️ b"}, "claude"); err != nil {
		t.Fatal(err)
	}
	if got := resolveSession("/proj/a"); got != "sess-a" {
		t.Fatalf("resolveSession(/proj/a)=%q want sess-a", got)
	}
	if got := resolveSession("/proj/b"); got != "sess-b" {
		t.Fatalf("resolveSession(/proj/b)=%q want sess-b", got)
	}
	if got := resolveSession("/proj/c"); got != "" {
		t.Fatalf("ambiguous cwd must resolve to no session, got %q", got)
	}

	// a single live session is unambiguous from anywhere.
	if err := os.Remove(sessionReportFile("sess-b")); err != nil {
		t.Fatal(err)
	}
	if got := resolveSession("/proj/c"); got != "sess-a" {
		t.Fatalf("single live session should resolve from any cwd, got %q", got)
	}
}

// Regression: a suggestion citing 5h-budget pressure was classified as an
// applyable standing fix (it mentioned "subagents"), so it kept showing at
// "97%" long after the 5-hour window reset to 3%. Budget/rate pressure must
// (a) never be a standing fix and (b) be dropped when gauges contradict it.

func TestStaleBudgetSuggestionExpires(t *testing.T) {
	line := "WARN|⚠️ 5-hour budget at 97% — you've spent $170.06 and are near the limit; switch to Haiku for subagents or delegation now, or focus on wrapping up before you hit the ceiling."

	// (a) not applyable — it is an instrument warning, regenerated each run.
	if isApplyable(classifySuggestion(line, cullySnapshot{}, cullyState{})) {
		t.Fatal("budget-pressure line must not be a standing applyable fix")
	}

	// (b) window reset: 5h now 3% -> the stored line is dropped at read time.
	fresh := cullySnapshot{Rate5hPct: 3, Rate7dPct: 32, ContextUsedPct: 51}
	got := parseSuggestionStore([]string{line}, 0, fresh, cullyState{})
	if len(got) != 0 {
		t.Fatalf("stale 97%% claim should be dropped at 5h=3%%: %v", got)
	}

	// still under pressure -> the line stays.
	hot := cullySnapshot{Rate5hPct: 96, Rate7dPct: 40}
	if got := parseSuggestionStore([]string{line}, 0, hot, cullyState{}); len(got) != 1 {
		t.Fatalf("valid pressure warn must survive: %v", got)
	}

	// context claims expire the same way; low-percent lines never do.
	ctxLine := "WARN|⚠️ Context at 92% — run /compact now"
	if got := parseSuggestionStore([]string{ctxLine}, 0, cullySnapshot{ContextUsedPct: 12}, cullyState{}); len(got) != 0 {
		t.Fatalf("stale ctx claim should be dropped: %v", got)
	}
	benign := "ADV|🔍 502 source files with no graphify graph built; 181 searches logged (up 20%)"
	if got := parseSuggestionStore([]string{benign}, 0, fresh, cullyState{}); len(got) != 1 {
		t.Fatalf("non-pressure line must survive: %v", got)
	}
}

// The expiry rule is disagreement with live gauges, not an absolute threshold:
// "rate climbing to 73% in 5h" must vanish after the window resets to 3%, stay
// while the gauge is near 73%, and notes without any claim age out on TTL.

func TestMidPressureClaimAndNoteTTL(t *testing.T) {
	climb := "CAUT|📈 Rate climbing to 73% in 5h — 15 searches + 26 Bash calls; if the next 2h shows similar velocity, switch to Sonnet to stretch the budget."

	// gauge agrees (within tolerance) -> stays.
	if got := parseSuggestionStore([]string{climb}, 0, cullySnapshot{Rate5hPct: 68}, cullyState{}); len(got) != 1 {
		t.Fatalf("agreeing 73%% claim must survive at 5h=68%%: %v", got)
	}
	// window reset -> dropped, even though 73 < the old 75 threshold.
	if got := parseSuggestionStore([]string{climb}, 0, cullySnapshot{Rate5hPct: 3}, cullyState{}); len(got) != 0 {
		t.Fatalf("73%% claim must be dropped at 5h=3%%: %v", got)
	}
	// pressure ROSE well past the claim -> also dropped (advisor will rewarn).
	if got := parseSuggestionStore([]string{climb}, 0, cullySnapshot{Rate5hPct: 97}, cullyState{}); len(got) != 0 {
		t.Fatalf("under-warning 73%% claim must be dropped at 5h=97%%: %v", got)
	}

	// claim-free note: fresh -> shown; older than noteMaxAge -> aged out, while
	// a standing applyable fix of the same age survives.
	note := "CAUT|🔍 Bash dominates with 438 calls; consider /debug for the failing scenario"
	fix := "ADV|🔌 Audit Playwright MCP for the UI checks — https://github.com/microsoft/playwright-mcp"
	snap := cullySnapshot{Rate5hPct: 40}
	if got := parseSuggestionStore([]string{note, fix}, time.Minute, snap, cullyState{}); len(got) != 2 {
		t.Fatalf("fresh note+fix: got %v", got)
	}
	got := parseSuggestionStore([]string{note, fix}, noteMaxAge+time.Minute, snap, cullyState{})
	if len(got) != 1 || !strings.Contains(got[0].Text, "Playwright") {
		t.Fatalf("aged store must keep only the standing fix: %v", got)
	}
}

func TestAlertClassification(t *testing.T) {
	t.Parallel()
	snap := cullySnapshot{ContextUsedPct: 92}
	c := classifySuggestion("📦 consider compact", snap, cullyState{})
	if c.Level != AlertWarn {
		t.Fatalf("want WARN at 92%% ctx, got %s", c.Level)
	}
	if lvl, body, ok := parseSeverityPrefix("CAUT|🔍 use graphify"); !ok || lvl != AlertCaut || body == "" {
		t.Fatalf("parse prefix failed")
	}
}

func TestDetectPhase(t *testing.T) {
	t.Parallel()
	if got := detectPhase(Signals{ContextUsedPct: 95}, ""); got != PhaseEmergency {
		t.Fatalf("want emergency, got %s", got)
	}
	if got := detectPhase(Signals{Turns: 3}, ""); got != PhasePreflight {
		t.Fatalf("want preflight, got %s", got)
	}
}

func TestRuleBasedSuggestions(t *testing.T) {
	sig := "context_used_pct=92  rate_5h_pct=10  searches=2"
	got := ruleBasedSuggestions(sig)
	if len(got) == 0 || got[0].Level != AlertWarn {
		t.Fatalf("want warn suggestion, got %+v", got)
	}
}

func TestEnqueueAdvisorJob(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	sigPath := filepath.Join(dir, "s.signals")
	os.WriteFile(sigPath, []byte("turns=1"), 0o644)
	if err := enqueueAdvisorJob(sigPath, "sess", "/proj/x"); err != nil {
		t.Fatal(err)
	}
	jobs, _ := filepath.Glob(filepath.Join(jobDir(), "*.job"))
	if len(jobs) != 1 {
		t.Fatalf("want 1 job, got %d", len(jobs))
	}
	b, _ := os.ReadFile(jobs[0])
	var j advisorJob
	if json.Unmarshal(b, &j) != nil || j.Cwd != "/proj/x" {
		t.Fatalf("job must carry cwd for report stamping: %s", b)
	}
}

func TestAdvisorLinesWithPrefix(t *testing.T) {
	out := "WARN|⚠️ Context high — compact\nplain line\nMEMO|✅ efficient\n"
	got := advisorLines(out, 3)
	if len(got) != 2 {
		t.Fatalf("want 2 advisor lines, got %v", got)
	}
}

func TestRemoveSuggestion(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if err := writeReportLines("s", "/proj/a", []string{"🔍 one", "💰 two", "🔄 three"}, "claude"); err != nil {
		t.Fatal(err)
	}

	if err := removeSuggestion("s", 2); err != nil {
		t.Fatal(err)
	}
	got := readSuggestions("s")
	if len(got) != 2 || got[0] != "🔍 one" || got[1] != "🔄 three" {
		t.Fatalf("after remove: %v", got)
	}
	// the rewritten report must keep its session/cwd stamp for resolveSession.
	if st, ok := readSessionStamp(sessionReportFile("s")); !ok || st.Cwd != "/proj/a" || st.Session != "s" {
		t.Fatalf("stamp lost on rewrite: %+v ok=%v", st, ok)
	}
}
