package cully

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGlobalHarnessDefaultPropagatesAndKeepsExplicitOverrides(t *testing.T) {
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	m.cfg.CodexBin, m.cfg.CursorBin = "/fake/codex", "/fake/cursor"
	uiOnlyInstalled(t, "claude", "codex", "cursor")
	m.launchAgents = []string{"claude"}
	for _, h := range []string{"codex", "cursor", "claude"} {
		if err := saveDefaultHarness(defaultHarnessConfig{Harness: h}); err != nil {
			t.Fatal(err)
		}
		// These callers read the store afresh, including an already-running manager.
		if m.advisorHarness(false) != h || m.advisorHarness(true) != h || plannerAgent() != h || backgroundHarness("claude") != h || uiEvalAdvisorHarness() != h {
			t.Fatalf("%s did not propagate across AI callers", h)
		}
		for _, override := range []string{"", "claude", "codex", "cursor"} {
			req := uiStartRequest{Harness: override}
			if err := m.prepareHarness(&req); err != nil {
				t.Fatal(err)
			}
			want := override
			if want == "" {
				want = h
			}
			if got := uiHarnessID(req.Harness); got != want {
				t.Fatalf("default %s, override %q: got %s, want %s", h, override, got, want)
			}
		}
	}
	// An explicit default is not silently replaced if its executable disappears.
	uiOnlyInstalled(t, "claude")
	if err := saveDefaultHarness(defaultHarnessConfig{Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	if got := m.advisorHarness(true); got != "codex" {
		t.Fatalf("silently replaced unavailable selection: %s", got)
	}
	uiCloseStores()
	if defaultHarness() != "codex" {
		t.Fatal("default did not survive reopening the database")
	}
	if err := saveDefaultHarness(defaultHarnessConfig{}); err != nil {
		t.Fatal(err)
	}
	if backgroundHarness("cursor") != "cursor" {
		t.Fatal("auto must preserve terminal origin")
	}
}

func TestDefaultHarnessAPIValidatesAndPersists(t *testing.T) {
	srv, m, _ := uiTestServer(t, false)
	m.cfg.CodexBin = "/fake/codex"
	t.Setenv("PATH", t.TempDir())
	uiOnlyInstalled(t, "claude", "codex")
	auth := func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+uiTestToken)
		req.Header.Set("X-Cully-UI", "1")
	}
	for _, tc := range []struct {
		h      string
		status int
	}{{"codex", 200}, {"bogus", 400}, {"cursor", 400}, {"", 200}, {"claude", 200}} {
		res := uiDo(t, "POST", srv.URL+"/api/harness/default", defaultHarnessConfig{Harness: tc.h}, auth)
		if res.StatusCode != tc.status {
			t.Fatalf("%q: got %d, want %d", tc.h, res.StatusCode, tc.status)
		}
	}
	res := uiDo(t, "GET", srv.URL+"/api/harness/default", nil, auth)
	var got struct{ Harness, Effective string }
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.Harness != "claude" || got.Effective != "claude" {
		t.Fatalf("%+v", got)
	}
	res = uiDo(t, "POST", srv.URL+"/api/harness/default", defaultHarnessConfig{Harness: "codex"}, nil)
	if res.StatusCode == 200 {
		t.Fatal("unauthenticated default change accepted")
	}
	// The endpoint must not claim success when persistence fails.
	if _, err := uiLocalDB().db.Exec(`CREATE TRIGGER refuse_harness BEFORE UPDATE ON docs WHEN NEW.ns='settings' AND NEW.id='harness' BEGIN SELECT RAISE(FAIL, 'readonly'); END`); err != nil {
		t.Fatal(err)
	}
	res = uiDo(t, "POST", srv.URL+"/api/harness/default", defaultHarnessConfig{Harness: "codex"}, auth)
	if res.StatusCode != 500 || defaultHarness() != "claude" {
		t.Fatalf("failed persistence returned %d or changed choice", res.StatusCode)
	}
}

func TestDefaultHarnessRejectsInvalidJSON(t *testing.T) {
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	s := &uiServer{m: m}
	for _, body := range []string{"not json", `{"harness":3}`} {
		w := httptest.NewRecorder()
		s.defaultHarnessSet(w, httptest.NewRequest("POST", "/api/harness/default", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatalf("%q: %d", body, w.Code)
		}
	}
}

func TestGlobalBackgroundExecutorPreservesOriginatingHarnessOwnership(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	root := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", root)
	t.Setenv("CODEX_HOME", root)
	t.Setenv("PATH", root)
	t.Cleanup(uiCloseStores)
	if err := os.WriteFile(filepath.Join(root, "codex"), []byte("#!/bin/sh\n/bin/cat >/dev/null\nprintf 'SOURCE|MEMORY|checked\\nSOURCE|PATTERNS|skipped\\nCAUT|🔍 Check the failing test.\\n'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := saveDefaultHarness(defaultHarnessConfig{Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	session := "default-executor-origin"
	if err := registerPane(session, root, "claude"); err != nil {
		t.Fatal(err)
	}
	path := sessionSignalsFile(session)
	if err := os.WriteFile(path, []byte("agent=claude\nperiodic_discovery=off\n"), 0600); err != nil {
		t.Fatal(err)
	}
	RunWorker(path, session, root)
	snap := readSnapshot(session)
	if !snap.AdvisorOK || snap.AdvisorAgent != "claude" || snap.AdvisorHarness != "codex" {
		t.Fatalf("executor or report ownership wrong: %+v", snap)
	}
	if !strings.Contains(strings.Join(readSuggestions(session), "\n"), "Check the failing test") {
		t.Fatal("no report for originating session")
	}
}

func TestChangingDefaultInvalidatesWorkerModelCache(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	var calls []string
	m.cfg.Advisor = func(h, cwd string, research bool, prompt string) (string, error) {
		calls = append(calls, h)
		return "answer", nil
	}
	for _, h := range []string{"codex", "codex", "cursor", "cursor"} {
		if err := saveDefaultHarness(defaultHarnessConfig{Harness: h}); err != nil {
			t.Fatal(err)
		}
		if _, err := m.adviseWorker("coach", ConfigDir(), false, "same bounded question"); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(calls, ",") != "codex,cursor" {
		t.Fatalf("wrong executor/cache reuse: %v", calls)
	}
}

func TestTaskResumesKeepTheirHarnessAfterDefaultChange(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	m.cfg.CodexBin = "/fake/codex"
	if err := saveDefaultHarness(defaultHarnessConfig{Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	req := uiStartRequest{resumeID: "legacy-claude-session"}
	if err := m.prepareHarness(&req); err != nil {
		t.Fatal(err)
	}
	if uiHarnessID(req.Harness) != "claude" {
		t.Fatal("legacy Claude resume switched harness")
	}
	req = uiStartRequest{Harness: "claude"}
	if err := m.prepareHarness(&req); err != nil {
		t.Fatal(err)
	}
	// A prepared/running task is already bound; saving another default cannot mutate it.
	if err := saveDefaultHarness(defaultHarnessConfig{Harness: "cursor"}); err != nil {
		t.Fatal(err)
	}
	if uiHarnessID(req.Harness) != "claude" {
		t.Fatal("running task selection changed")
	}
}

func TestBackgroundCursorUsesDetectedAlternateExecutable(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	executable := filepath.Join(root, "agent")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	name, args, err := advisorCommand("cursor", false)
	if err != nil || name != executable || !strings.Contains(strings.Join(args, " "), "--mode ask") {
		t.Fatalf("detected Cursor cannot run: %s %v %v", name, args, err)
	}
}

func TestSubscriptionTokenFileDefaultsTasksToClaudeUntilChosen(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	m.cfg.CodexBin = "/fake/codex"
	uiOnlyInstalled(t, "claude", "codex")
	m.launchAgents = []string{"codex"}
	if got := m.defaultTaskHarness(); got != "claude" {
		t.Fatalf("token file should default tasks to claude, got %q", got)
	}
	if err := saveDefaultHarness(defaultHarnessConfig{Harness: "codex"}); err != nil {
		t.Fatal(err)
	}
	if got := m.defaultTaskHarness(); got != "codex" {
		t.Fatalf("an explicit default must win over the token file, got %q", got)
	}
}
