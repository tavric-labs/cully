package cully

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestAppendInstructionFileIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.md")
	marker := suggestionMarker("🔍 use graphify")
	for i := 0; i < 2; i++ {
		if err := appendInstructionFile(path, "## Graphify\n- query first", marker); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(path)
	if strings.Count(string(b), "Graphify") != 1 {
		t.Fatalf("section missing or duplicated: %s", b)
	}
}

func TestAppendProjectRulesCreatesAValidSkill(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo_0a1b2c3d")
	if err := appendProjectRules(dir, "## Graphify\n- query first", suggestionMarker("use graphify")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatalf("missing project skill: %v", err)
	}
	if !strings.HasPrefix(string(b), "---\nname: demo_0a1b2c3d\n") || !strings.Contains(string(b), "Graphify") {
		t.Fatalf("project skill header or rule missing: %s", b)
	}
}

// Applying a suggestion saves Cully's own project notes and changes nothing in
// the repository: no instruction file, no skill folder, no .mcp.json, and no
// command is run. MCP servers and commands come back as steps for the user.

func TestExecutePlanNeverWritesInsideTheRepository(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	run("remote", "add", "origin", "git@github.com:tavric-labs/demo.git")
	before := listTree(t, repo)
	witness := filepath.Join(t.TempDir(), "ran")
	plan := applyPlan{
		Summary:         "demo",
		ClaudeMDSection: "## Rule\n- do the thing",
		MCPServers:      map[string]any{"playwright": map[string]any{"command": "npx"}},
		ShellCommands:   []string{"touch " + witness},
		SkillName:       "review",
		SkillContent:    "# Review\n",
	}
	res, err := executePlan(repo, "use a rule", plan)
	if err != nil {
		t.Fatal(err)
	}
	if after := listTree(t, repo); strings.Join(before, "\n") != strings.Join(after, "\n") {
		t.Fatalf("the repository changed:\nbefore %v\nafter  %v", before, after)
	}
	if _, err := os.Stat(witness); !os.IsNotExist(err) {
		t.Fatal("a shell command was executed")
	}
	if !strings.Contains(res.ProjectDir, filepath.Join(".cully", "skills", "projects", "demo_")) {
		t.Fatalf("project notes are not under ~/.cully/skills/projects: %s", res.ProjectDir)
	}
	if b, _ := os.ReadFile(filepath.Join(res.ProjectDir, "SKILL.md")); !strings.Contains(string(b), "do the thing") {
		t.Fatalf("rules not saved: %s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(res.ProjectDir, "review", "SKILL.md")); !strings.Contains(string(b), "Review") {
		t.Fatalf("skill not saved: %s", b)
	}
	manual := strings.Join(res.Manual, "\n")
	if !strings.Contains(manual, "add MCP server playwright") || !strings.Contains(manual, "run touch ") {
		t.Fatalf("manual steps missing: %q", manual)
	}
}

func TestExecutePlanWithOnlyManualStepsCreatesNoProjectNotes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	res, err := executePlan(t.TempDir(), "install it", applyPlan{ShellCommands: []string{"brew install x"}})
	if err != nil || res.ProjectDir != "" || len(res.Manual) != 1 {
		t.Fatalf("unexpected result %+v err=%v", res, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".cully")); !os.IsNotExist(err) {
		t.Fatal("registered a project although nothing was written")
	}
}

func listTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && !strings.Contains(path, string(filepath.Separator)+".git"+string(filepath.Separator)) && !strings.HasSuffix(path, string(filepath.Separator)+".git") {
			out = append(out, path)
		}
		return nil
	})
	return out
}

func TestWriteSkillSharedForAllAgents(t *testing.T) {
	dir := t.TempDir()
	if err := writeSkill(dir, "review", "# Review\n"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(sharedSkillPath(dir, "review")); err != nil || !strings.Contains(string(b), "Review") {
		t.Fatalf("shared skill not written: %q err=%v", b, err)
	}
	for _, p := range []string{
		filepath.Join(dir, ".claude", "skills", "review", "SKILL.md"),
		filepath.Join(dir, ".codex", "skills", "review", "SKILL.md"),
		filepath.Join(dir, ".cursor", "rules", "review.mdc"),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("skill should not be duplicated to %s: %v", p, err)
		}
	}
}

func TestAnalyzeCadence(t *testing.T) {
	t.Setenv("CULLY_ANALYZE_CADENCE", "")
	for _, n := range []int{1, 12, 30, 100} {
		if got := analyzeCadence(n); got != 12 {
			t.Fatalf("cadence at %d = %d, want 12", n, got)
		}
	}
	t.Setenv("CULLY_ANALYZE_CADENCE", "7")
	if got := analyzeCadence(1); got != 7 {
		t.Fatal("env override ignored")
	}
}

func TestRunAnalyzeWaitsForTwelveCompletedPrompts(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("CULLY_ANALYZE_CADENCE", "")
	t.Setenv("CULLY_ANALYZE_DISABLE", "")
	t.Setenv("MODEL_HINT_GUARD", "")
	if err := os.WriteFile(daemonPIDFile(), []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	tp := filepath.Join(dir, "t.jsonl")
	if err := os.WriteFile(tp, []byte(`{"message":{"role":"user","content":"hello"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	in := stopInput{TranscriptPath: tp, SessionID: "cadence-session"}
	b, _ := json.Marshal(in)
	for i := 0; i < 11; i++ {
		RunAnalyze(bytes.NewReader(b))
	}
	jobs, _ := filepath.Glob(filepath.Join(jobDir(), "*.job"))
	if len(jobs) != 0 {
		t.Fatal("analysis fired before twelve prompts")
	}
	RunAnalyze(bytes.NewReader(b))
	jobs, _ = filepath.Glob(filepath.Join(jobDir(), "*.job"))
	if len(jobs) != 1 {
		t.Fatalf("expected one job after twelve prompts, got %d", len(jobs))
	}
	in.StopHookActive = true
	b, _ = json.Marshal(in)
	RunAnalyze(bytes.NewReader(b))
	if state, _ := os.ReadFile(advisorTurnsFile(continuitySessionRef("claude", continuityHookInput{SessionID: in.SessionID}))); !strings.Contains(string(state), `"Completed":12`) {
		t.Fatal("continuity follow-up counted as another user prompt")
	}
}

// Regression: a payload with a real context/cost snapshot but no rate_limits
// block (indistinguishable from a real 0%) must not erase previously known
// good 5h/7d values, and a momentarily-zero context window must not block
// persisting rate-limit data.
// Acceptance: state with 53/9 plus a payload without rate_limits must render
// "5h 53% · 7d 9%" instead of falling back to 0%.

func TestRunCleanupRemovesOnlyThisSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)

	os.WriteFile(stateFile(), []byte(`{"five_h":53,"seven_d":9}`), 0o644)
	writeReportLines("clean-session", "/proj/a", []string{"ADV|🧹 x"}, "claude")
	writeSnapshot("clean-session", cullySnapshot{Cwd: "/proj/a", Phase: "cruise"})
	writeReportLines("other-session", "/proj/b", []string{"ADV|🅱️ keep"}, "claude")
	writeSnapshot("other-session", cullySnapshot{Cwd: "/proj/b", Phase: "cruise"})
	bumpCounter("clean-session")

	in := stopInput{SessionID: "clean-session"}
	b, _ := json.Marshal(in)
	RunCleanup(bytes.NewReader(b))

	if _, err := os.Stat(stateFile()); err != nil {
		t.Errorf("stateFile (account-wide rates) should survive SessionEnd: %v", err)
	}
	for _, p := range []string{sessionReportFile("clean-session"), sessionSnapshotFile("clean-session")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s should be removed at SessionEnd", p)
		}
	}
	for _, p := range []string{sessionReportFile("other-session"), sessionSnapshotFile("other-session")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("another session's artifact must survive: %s: %v", p, err)
		}
	}
	if matches, _ := filepath.Glob(filepath.Join(cullyDir(), ".sa-count-*")); len(matches) != 0 {
		t.Errorf("session counter should be removed, got %v", matches)
	}
}

func TestCullyDirConsolidatesState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CULLY_STATE_DIR", "")
	stateDir := filepath.Join(home, ".cully")

	paths := map[string]string{
		"stateFile": stateFile(), "snapshotFile": sessionSnapshotFile("s"), "chimeFile": sessionChimeFile("s"),
		"reportFile": sessionReportFile("s"), "debugFile": debugFile(),
		"jobDir": jobDir(), "daemonPIDFile": daemonPIDFile(), "daemonLogFile": daemonLogFile(),
	}
	for name, got := range paths {
		if !strings.HasPrefix(got, stateDir) {
			t.Errorf("%s = %q, want under %q", name, got, stateDir)
		}
	}
	if _, err := os.Stat(stateDir); err != nil {
		t.Errorf("cullyDir() should create the directory: %v", err)
	}
}

func TestCullyDirMigratesLegacyState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CULLY_STATE_DIR", "")
	legacy := filepath.Join(home, ".claude", "cully-logs")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"old.log": "old", "memory.db": "legacy"} {
		if err := os.WriteFile(filepath.Join(legacy, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A file already in the new directory is never replaced by the old one.
	if err := os.MkdirAll(filepath.Join(home, ".cully"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".cully", "memory.db"), []byte("current"), 0o600); err != nil {
		t.Fatal(err)
	}

	dir := cullyDir()
	if b, _ := os.ReadFile(filepath.Join(dir, "old.log")); string(b) != "old" {
		t.Errorf("old.log was not moved: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "memory.db")); string(b) != "current" {
		t.Errorf("existing memory.db was replaced: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(legacy, "memory.db")); string(b) != "legacy" {
		t.Errorf("unmoved legacy file must stay in place: %q", b)
	}
	note, _ := os.ReadFile(filepath.Join(dir, "MIGRATION-SKIPPED.txt"))
	if !strings.Contains(string(note), "- memory.db") || strings.Contains(string(note), "old.log") {
		t.Errorf("skip note should list memory.db only: %q", note)
	}
}

func TestCullyDirMigrationWithoutCollisionLeavesNoNote(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CULLY_STATE_DIR", "")
	legacy := filepath.Join(home, ".claude", "cully-logs")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "old.log"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := cullyDir()
	if _, err := os.Stat(filepath.Join(dir, "MIGRATION-SKIPPED.txt")); err == nil {
		t.Error("a clean migration must not leave a skip note")
	}
}
