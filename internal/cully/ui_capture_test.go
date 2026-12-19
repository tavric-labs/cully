package cully

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/sqlite"
	mcpt "github.com/mcp-runtime/cully/internal/transport/mcp"
)

// uiEmbeddedFixture starts a real embedded memory service on a temporary memory.db, wired in the way the UI does it,
// and counts the calls that reach it.
func uiEmbeddedFixture(t *testing.T) (svc memory.Service, calls *atomic.Int32) {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc = memory.Service{Store: store}
	call, closeCall, err := mcpt.LocalCaller(context.Background(), svc, "tester", "test")
	if err != nil {
		t.Fatal(err)
	}
	calls = &atomic.Int32{}
	setEmbeddedMemory(func(ctx context.Context, tool, args string) error {
		calls.Add(1)
		return call(ctx, tool, args)
	})
	t.Cleanup(func() { setEmbeddedMemory(nil); closeCall(); _ = store.Close() })
	return svc, calls
}

func uiCapturedEntries(t *testing.T, svc memory.Service) map[string]memory.Entry {
	t.Helper()
	res, err := svc.Execute(context.Background(), "tester", memory.Request{Operation: "recent", Recent: &memory.RecentInput{Limit: 50}})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]memory.Entry{}
	for _, e := range res.Entries {
		out[e.Key] = e
	}
	return out
}

func uiTestIndexed(id, cwd string) uiIndexed {
	return uiIndexed{ID: id, Agent: "claude", Cwd: cwd, Name: filepath.Base(cwd), Title: "Fix the login bug", Description: "Fixed login and logout.", Task: "Fix login",
		Completed: "partly", State: "partly", Different: "Write a regression test first", Signals: []string{"Only partly finished the job"}, Source: "ai", Updated: time.Now().Add(-time.Hour)}
}

const uiTestCaptureSess = "33333333-3333-4333-8333-333333333333"

func TestCaptureIsIdempotentAndAnUnchangedSourceWritesNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	svc, calls := uiEmbeddedFixture(t)
	s := uiTestIndexed(uiTestCaptureSess, repo)
	if got := m.captureSession(s); got != uiCapSaved {
		t.Fatalf("first capture = %s", got)
	}
	e := uiCapturedEntries(t, svc)["session/"+uiTestCaptureSess]
	if e.ID == "" || e.Kind != "note" || e.Area != "sessions" || e.Project != filepath.Base(repo) || e.Learning == nil || !strings.Contains(*e.Learning, "regression test") || e.Issue == nil {
		t.Fatalf("entry = %+v", e)
	}
	before := calls.Load()
	for i := 0; i < 3; i++ {
		if got := m.captureSession(s); got != uiCapUnchanged {
			t.Fatalf("repeat %d = %s", i, got)
		}
	}
	if calls.Load() != before {
		t.Fatalf("an unchanged source reached memory %d times", calls.Load()-before)
	}
	// A real change updates the same record rather than adding another.
	s.Different = "Run the whole suite before pushing"
	if got := m.captureSession(s); got != uiCapSaved {
		t.Fatalf("changed capture = %s", got)
	}
	all := uiCapturedEntries(t, svc)
	if len(all) != 1 || all["session/"+uiTestCaptureSess].Learning == nil || !strings.Contains(*all["session/"+uiTestCaptureSess].Learning, "whole suite") {
		t.Fatalf("entries = %+v", all)
	}
	// Even with an empty ledger (another cully.db), memory itself skips an unchanged fingerprint.
	uiDB().del("capture", uiCaptureLedgerID("session/"+uiTestCaptureSess))
	if got := m.captureSession(s); got != uiCapSaved || len(uiCapturedEntries(t, svc)) != 1 {
		t.Fatalf("re-capture after a lost ledger = %s", got)
	}
}

func TestPausedOrOptedOutFoldersWriteNothingFromAnyWriter(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	svc, calls := uiEmbeddedFixture(t)
	uiDB().put("agent", "ag1", uiIdentity{ID: "ag1", Name: "Reviewer", Role: "Reviews diffs.", Scope: "project", Folder: repo, Approved: true, Created: time.Now()})
	task := uiSettledTask("t1", uiTaskSession{ID: uiTestCaptureSess, Agent: "claude", Role: "run"})
	task.Repo = repo
	uiDB().put("task", task.ID, task)
	writers := func() {
		m.captureSession(uiTestIndexed(uiTestCaptureSess, repo))
		m.captureAgents()
		sum, out, next := m.taskSummary(task)
		m.captureTask(task, sum, out, next, "")
		m.syncTasks()
	}

	// Opted-out folder.
	next, msg := uiCaptureNormalise(uiCaptureSettings{Mode: "on", OptOut: []string{repo}})
	if msg != "" {
		t.Fatal(msg)
	}
	uiDB().put("settings", "capture", next)
	writers()
	if calls.Load() != 0 || len(uiCapturedEntries(t, svc)) != 0 {
		t.Fatalf("an opted-out folder was captured: %d calls", calls.Load())
	}
	// A subfolder of an opted-out folder is opted out too.
	if uiCaptureAllowed(filepath.Join(repo, "sub", "dir")) {
		t.Fatal("a subfolder of an opted-out folder was allowed")
	}
	// Paused: nothing anywhere.
	uiDB().put("settings", "capture", uiCaptureSettings{Mode: "paused"})
	writers()
	if calls.Load() != 0 || len(uiCapturedEntries(t, svc)) != 0 {
		t.Fatalf("paused capture wrote: %d calls", calls.Load())
	}
	// Back on, the same writers record everything, by key.
	uiDB().put("settings", "capture", uiCaptureSettings{Mode: "on"})
	writers()
	got := uiCapturedEntries(t, svc)
	for _, k := range []string{"session/" + uiTestCaptureSess, "agent/ag1", "task/t1"} {
		if got[k].ID == "" {
			t.Errorf("missing %s in %v", k, got)
		}
	}
}

func TestCaptureIsOnByDefault(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	uiIndexManager(t)
	if s := uiCaptureSettingsGet(); s.Mode != "on" || len(s.OptOut) != 0 || !uiCaptureAllowed("/any/folder") {
		t.Fatalf("default = %+v", s)
	}
}

func TestCaptureRedactsBeforeItLeavesTheWorker(t *testing.T) {
	m, repo, _ := uiIndexManager(t) // tok-aaa1 is one of the manager's tokens
	svc, _ := uiEmbeddedFixture(t)
	s := uiTestIndexed(uiTestCaptureSess, repo)
	s.Title = "Fix login with tok-aaa1"
	s.Description = "Set password=hunter2hunter2-now in the env."
	s.Different = "Never paste ghp_abcdefghijklmnopqrstuvwxyz0123 anywhere"
	if got := m.captureSession(s); got != uiCapSaved {
		t.Fatalf("capture = %s", got)
	}
	e := uiCapturedEntries(t, svc)["session/"+uiTestCaptureSess]
	b, _ := json.Marshal(e)
	for _, bad := range []string{"tok-aaa1", "hunter2hunter2", "ghp_abcdefghij"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("stored record holds %q: %s", bad, b)
		}
	}
	if strings.Contains(string(b), repo) {
		t.Errorf("stored record holds the folder path: %s", b)
	}
}

func TestCaptureNeverOverwritesALockedRecord(t *testing.T) {
	m, repo, _ := uiIndexManager(t)
	svc, _ := uiEmbeddedFixture(t)
	key := "session/" + uiTestCaptureSess
	if _, err := svc.Execute(context.Background(), "tester", memory.Request{Operation: "capture", Capture: &memory.CaptureInput{LogInput: memory.LogInput{
		Summary: "Hand-written note that must stay", Assistant: "claude", Key: key, Locked: func() *bool { v := true; return &v }()}}}); err != nil {
		t.Fatal(err)
	}
	if got := m.captureSession(uiTestIndexed(uiTestCaptureSess, repo)); got != uiCapSaved {
		t.Fatalf("capture = %s", got) // memory answers locked; the worker has nothing to retry
	}
	e := uiCapturedEntries(t, svc)[key]
	if e.Summary != "Hand-written note that must stay" || !e.Locked {
		t.Fatalf("a locked record was overwritten: %+v", e)
	}
}

func TestAFailedCaptureNeverFailsTheWorker(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	uiCaptureCullyCalls(t, true)
	uiCullyToolCall = func(_ *uiManager, _, _, _ string) error { return errors.New("tool cully_capture not found") }
	uiDB().put("agent", "ag1", uiIdentity{ID: "ag1", Name: "Reviewer", Role: "Reviews diffs.", Scope: "project", Approved: true, Created: time.Now()})
	task := uiSettledTask("t1", uiTaskSession{ID: uiTestCaptureSess, Agent: "claude", Role: "run"})
	task.Repo = repo
	uiDB().put("task", task.ID, task)
	var tasks, agents int
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("capture panicked into the worker: %v", r)
			}
		}()
		agents = m.captureAgents()
		tasks = m.syncTasks()
	}()
	if agents != 0 || tasks != 0 {
		t.Fatalf("saved %d agents, %d tasks with a server that cannot capture", agents, tasks)
	}
	// An embedded service that errors is the same: logged, retried later, nothing thrown.
	setEmbeddedMemory(func(context.Context, string, string) error { return errors.New("disk full") })
	t.Cleanup(func() { setEmbeddedMemory(nil) })
	if got := m.captureSession(uiTestIndexed(uiTestCaptureSess, repo)); got != uiCapFailed {
		t.Fatalf("embedded failure = %s", got)
	}
	if uiDB().get("capture", uiCaptureLedgerID("session/"+uiTestCaptureSess), &uiCaptureLedger{}) {
		t.Fatal("a failed capture was marked as captured")
	}
}

func TestAServerOlderThanTheSchemaKeepsTheEarlierNoteAndIsNotAskedAgainForAnHour(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	calls := uiCaptureCullyCalls(t, true)
	uiCullyToolCall = func(_ *uiManager, _, tool, args string) error {
		*calls = append(*calls, uiToolCallLog{tool, args})
		if tool == "cully_capture" {
			return errors.New("unknown tool")
		}
		return nil
	}
	t.Cleanup(func() { uiCaptureMu.Lock(); delete(uiCaptureOffTil, uiStorePath()); uiCaptureMu.Unlock() })
	for _, id := range []string{"t1", "t2"} {
		task := uiSettledTask(id, uiTaskSession{ID: uiTestCaptureSess, Agent: "claude", Role: "run"})
		task.Repo = repo
		uiDB().put("task", task.ID, task)
	}
	if n := m.syncTasks(); n != 2 {
		t.Fatalf("saved %d with the earlier note", n)
	}
	var capture, logs int
	for _, c := range *calls {
		switch c.tool {
		case "cully_capture":
			capture++
		case "cully_log":
			logs++
		}
	}
	if capture != 1 || logs != 2 {
		t.Fatalf("capture asked %d times (want 1), %d earlier notes (want 2)", capture, logs)
	}
}

func TestAgentCaptureFollowsCreateUpdateAndArchive(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	svc, calls := uiEmbeddedFixture(t)
	id := uiIdentity{ID: "ag1", Name: "Reviewer", Role: "Reviews diffs.", Instructions: "SECRETINSTRUCTION do the thing", Scope: "project", Folder: repo, Approved: true, Created: time.Now()}
	uiDB().put("agent", id.ID, id)
	if m.captureAgents() != 1 {
		t.Fatal("a new agent was not captured")
	}
	e := uiCapturedEntries(t, svc)["agent/ag1"]
	b, _ := json.Marshal(e)
	if e.Status != "active" || e.Kind != "reference" || !strings.Contains(e.Summary, "Reviewer") || !strings.Contains(e.Summary, filepath.Base(repo)) || strings.Contains(string(b), "SECRETINSTRUCTION") || strings.Contains(string(b), repo) {
		t.Fatalf("agent entry = %s", b)
	}
	n := calls.Load()
	if m.captureAgents() != 0 || calls.Load() != n {
		t.Fatal("an unchanged agent was sent again")
	}
	id.Role = "Reviews diffs and tests."
	uiDB().put("agent", id.ID, id)
	m.identities = nil
	if m.captureAgents() != 1 || uiCapturedEntries(t, svc)["agent/ag1"].Summary == e.Summary {
		t.Fatal("an updated agent did not update its record")
	}
	id.Archived = true
	uiDB().put("agent", id.ID, id)
	m.identities = nil
	m.captureAgents()
	all := uiCapturedEntries(t, svc)
	if len(all) != 1 || !strings.Contains(all["agent/ag1"].Summary, "Archived") {
		t.Fatalf("an archived agent is kept and marked archived, not duplicated or deleted: %+v", all)
	}
	// A draft that is not approved is not part of the user's agents yet.
	uiDB().put("agent", "draft", uiIdentity{ID: "draft", Name: "Draft", Role: "x", Created: time.Now()})
	m.identities = nil
	if m.captureAgents() != 0 {
		t.Fatal("a draft was captured")
	}
}

func TestCaptureSettingEndpoint(t *testing.T) {
	m, repo, _ := uiIndexManager(t)
	s := &uiServer{m: m}
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.capturePost(w, httptest.NewRequest(http.MethodPost, "/api/memory-capture", strings.NewReader(body)))
		return w
	}
	if w := post(`{"mode":"sometimes"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("bad mode = %d", w.Code)
	}
	if w := post(`{"mode":"on","optOut":["relative/path"]}`); w.Code != http.StatusBadRequest {
		t.Fatalf("relative folder = %d", w.Code)
	}
	if w := post(`{"mode":"paused","optOut":["` + repo + `"]}`); w.Code != http.StatusOK {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	w := httptest.NewRecorder()
	s.captureGet(w, httptest.NewRequest(http.MethodGet, "/api/memory-capture", nil))
	var got struct {
		Settings uiCaptureSettings `json:"settings"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if got.Settings.Mode != "paused" || len(got.Settings.OptOut) != 1 {
		t.Fatalf("settings = %s", w.Body)
	}
}

func TestAgentCaptureIsBoundedPerPass(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	svc, _ := uiEmbeddedFixture(t)
	total := uiCaptureLocalBatch + 5
	for i := 0; i < total; i++ {
		id := "ag" + uiItoa(i)
		uiDB().put("agent", id, uiIdentity{ID: id, Name: "Agent " + id, Role: "Does job " + id + ".", Scope: "project", Folder: repo, Approved: true, Created: time.Now()})
	}
	m.identities = nil
	if n := m.captureAgents(); n != uiCaptureLocalBatch {
		t.Fatalf("first pass sent %d, want the batch size %d", n, uiCaptureLocalBatch)
	}
	if n := m.captureAgents(); n != 5 {
		t.Fatalf("second pass sent %d, want the remaining 5", n)
	}
	if got := len(uiCapturedEntries(t, svc)); got != total {
		t.Fatalf("%d agent records, want %d", got, total)
	}
}
