package cully

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/sqlite"
)

// No test here calls a real advisor or model: the embedded service is a real SQLite store on a temporary file, and
// hosted memory is a fake that records the calls.

// uiBackfillSeed seeds analysed sessions that have all been quiet for a while (seed-0 would otherwise be 'now').
func uiBackfillSeed(t *testing.T, m *uiManager, cwd string, n int, task string) {
	t.Helper()
	seedSessions(t, m, cwd, n, task)
	m.idxMu.Lock()
	m.loadIndexLocked()
	m.index.Sessions["seed-0"].Updated = time.Now().Add(-time.Hour)
	m.saveIndexLocked()
	m.idxMu.Unlock()
}

func uiBackfillWait(t *testing.T, m *uiManager) uiBackfillState {
	t.Helper()
	done := make(chan struct{})
	go func() { m.backfillWait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the backfill did not end")
	}
	return m.backfillRT().snapshot()
}

func TestBackfillDryRunCountsAndWritesNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	svc, calls := uiEmbeddedFixture(t)
	uiBackfillSeed(t, m, repo, 5, "Fix the parser")
	p := m.backfillPlan(0)
	if p.Sessions != 5 || p.Create != 5 || p.Update != 0 || p.Unchanged != 0 || p.Cap != uiBackfillDefaultCap || p.Hosted || p.Tokens <= 0 || p.InCap != 5 || len(p.Items) != 5 {
		t.Fatalf("plan = %+v", p)
	}
	if p.Items[0].ID != "seed-0" || p.Items[4].ID != "seed-4" {
		t.Fatalf("not newest first: %s ... %s", p.Items[0].ID, p.Items[4].ID)
	}
	if strings.Contains(p.Items[0].Folder, "/") {
		t.Fatalf("a path leaked into the list: %q", p.Items[0].Folder)
	}
	if calls.Load() != 0 || len(uiCapturedEntries(t, svc)) != 0 || len(uiDB().all("capture")) != 0 {
		t.Fatal("a dry run wrote something")
	}
}

func TestBackfillRunIsIdempotentAndASecondRunWritesNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	svc, calls := uiEmbeddedFixture(t)
	uiBackfillSeed(t, m, repo, 4, "Fix the parser")
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	st := uiBackfillWait(t, m)
	if st.Status != uiBfDone || st.Created != 4 || st.Done != 4 || st.Failed != 0 {
		t.Fatalf("state = %+v", st)
	}
	got := uiCapturedEntries(t, svc)
	if len(got) != 4 || got["session/seed-0"].ID == "" {
		t.Fatalf("entries = %v", got)
	}
	before := calls.Load()
	p := m.backfillPlan(0)
	if p.Unchanged != 4 || p.Create != 0 || p.Update != 0 {
		t.Fatalf("second plan = %+v", p)
	}
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	st = uiBackfillWait(t, m)
	if st.Status != uiBfDone || st.Created != 0 || st.Updated != 0 || st.Unchanged != 4 || calls.Load() != before || len(uiCapturedEntries(t, svc)) != 4 {
		t.Fatalf("second run = %+v, extra calls %d", st, calls.Load()-before)
	}
	// The memory-sync worker no longer sends what backfill saved.
	for _, s := range m.sessionLibrary().Sessions {
		if !s.Synced {
			t.Fatalf("%s was not marked saved", s.ID)
		}
	}
}

func TestBackfillStopsAtTheTokenCapNewestFirstAndResumes(t *testing.T) {
	m, repo, _ := uiIndexManager(t)
	svc, _ := uiEmbeddedFixture(t)
	uiBackfillSeed(t, m, repo, 6, "Fix the parser")
	one := m.backfillPlan(0).Items[0].Tokens
	capTokens := one*2 + one/2 // room for two
	if capTokens < uiBackfillMinCap {
		t.Skip("a record is too small for this cap to be below the minimum")
	}
	p := m.backfillPlan(capTokens)
	if p.InCap != 2 || p.Left != 4 {
		t.Fatalf("plan in cap = %d, left = %d", p.InCap, p.Left)
	}
	if err := m.backfillStart(capTokens); err != nil {
		t.Fatal(err)
	}
	st := uiBackfillWait(t, m)
	if st.Status != uiBfCapped || st.Done != 2 || st.Left != 4 || st.Tokens > capTokens {
		t.Fatalf("capped state = %+v", st)
	}
	got := uiCapturedEntries(t, svc)
	if _, ok := got["session/seed-0"]; !ok || len(got) != 2 {
		t.Fatalf("the newest sessions must go first: %v", keysOf(got))
	}
	if _, ok := got["session/seed-1"]; !ok {
		t.Fatalf("second newest missing: %v", keysOf(got))
	}
	// Resume with a big cap: the rest is written, nothing is written twice.
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	st = uiBackfillWait(t, m)
	if st.Status != uiBfDone || st.Created != 4 || len(uiCapturedEntries(t, svc)) != 6 {
		t.Fatalf("resumed state = %+v", st)
	}
}

func keysOf(m map[string]memory.Entry) []string {
	var k []string
	for key := range m {
		k = append(k, key)
	}
	return k
}

func TestBackfillHonoursThePauseAndFolderOptOut(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	svc, calls := uiEmbeddedFixture(t)
	uiBackfillSeed(t, m, repo, 3, "Fix the parser")
	next, _ := uiCaptureNormalise(uiCaptureSettings{Mode: "on", OptOut: []string{repo}})
	uiDB().put("settings", "capture", next)
	p := m.backfillPlan(0)
	if p.Create != 0 || p.Skipped != 3 || p.Items[0].Reason != "folder is left out" {
		t.Fatalf("opt-out plan = %+v", p)
	}
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	if st := uiBackfillWait(t, m); st.Created != 0 || st.Status != uiBfDone {
		t.Fatalf("opted-out run = %+v", st)
	}
	uiDB().put("settings", "capture", uiCaptureSettings{Mode: "paused", OptOut: []string{}})
	if p := m.backfillPlan(0); !p.Paused || p.Skipped != 3 || p.Items[0].Reason != "capture is paused" {
		t.Fatalf("paused plan = %+v", p)
	}
	if err := m.backfillStart(0); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("a paused backfill started: %v", err)
	}
	if calls.Load() != 0 || len(uiCapturedEntries(t, svc)) != 0 {
		t.Fatal("something was written while paused or opted out")
	}
}

func TestBackfillOnlyUsesStoredAnalysisAndNeverCallsAModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	uiBackfillSeed(t, m, repo, 2, "Fix the parser")
	// A session with no analysis is not touched, and the advisor is never asked.
	m.idxMu.Lock()
	m.loadIndexLocked()
	m.index.Sessions["plain"] = &uiIndexed{ID: "plain", Agent: "claude", Cwd: repo, Name: "x", Updated: time.Now().Add(-time.Hour), Source: "facts"}
	m.saveIndexLocked()
	m.idxMu.Unlock()
	advised := 0
	m.cfg.Advisor = func(string, string, bool, string) (string, error) {
		advised++
		return "", errors.New("no model in tests")
	}
	calls := uiCaptureCullyCalls(t, true)
	p := m.backfillPlan(0)
	if p.Sessions != 2 || !p.Hosted || p.Items[0].Tokens < uiBackfillHostedCall {
		t.Fatalf("plan = %+v", p)
	}
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	st := uiBackfillWait(t, m)
	if st.Status != uiBfDone || st.Created != 2 || advised != 0 {
		t.Fatalf("state = %+v, advisor calls = %d", st, advised)
	}
	for _, c := range *calls {
		if c.tool != "cully_capture" {
			t.Fatalf("unexpected tool %s", c.tool)
		}
	}
	if len(*calls) != 2 {
		t.Fatalf("%d capture calls", len(*calls))
	}
}

func TestBackfillCanBeStoppedAndFailsCleanlyWhenMemoryIsUnreachable(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	uiBackfillSeed(t, m, repo, 4, "Fix the parser")
	savedCall, savedConn := uiCullyToolCall, uiCullyMCPConnected
	uiCullyMCPConnected = func(*uiManager) bool { return true }
	t.Cleanup(func() { uiCullyToolCall, uiCullyMCPConnected = savedCall, savedConn })
	n := 0
	uiCullyToolCall = func(_ *uiManager, _, _, _ string) error {
		n++
		if n == 2 {
			m.backfillStop() // the person presses Stop while the second record is going in
		}
		return nil
	}
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	st := uiBackfillWait(t, m)
	if st.Status != uiBfStopped || st.Done != 2 || st.Left != 2 || !strings.Contains(st.Message, "Stopped") {
		t.Fatalf("stopped state = %+v", st)
	}
	// Resuming does only the rest.
	n = 100
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	if st := uiBackfillWait(t, m); st.Status != uiBfDone || st.Created != 2 {
		t.Fatalf("resume = %+v", st)
	}
	// A server that fails stops the run at the first failure instead of trying every session.
	uiDB().del("capture", uiCaptureLedgerID("session/seed-0"))
	tries := 0
	uiCullyToolCall = func(_ *uiManager, _, _, _ string) error { tries++; return errors.New("server down") }
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	if st := uiBackfillWait(t, m); st.Status != uiBfFailed || st.Failed != 1 || tries != 1 {
		t.Fatalf("failed state = %+v, tries %d", st, tries)
	}
}

func TestBackfillOnlyOneRunAtATimeAndARestartMarksARunInterrupted(t *testing.T) {
	m, repo, _ := uiIndexManager(t)
	uiEmbeddedFixture(t)
	uiBackfillSeed(t, m, repo, 1, "Fix the parser")
	rt := m.backfillRT()
	rt.update(func(s *uiBackfillState) { s.Status = uiBfRunning })
	if err := m.backfillStart(0); !errors.Is(err, errBackfillBusy) {
		t.Fatalf("second start = %v", err)
	}
	// A new process finds the persisted "running" state and says it was interrupted.
	uiBackfillRTs.Delete(m)
	if st := m.backfillRT().snapshot(); st.Status != uiBfStopped || !strings.Contains(st.Message, "restart") {
		t.Fatalf("after restart = %+v", st)
	}
}

func TestBackfillCapIsClamped(t *testing.T) {
	for in, want := range map[int]int{0: 0, -5: 0, 10: uiBackfillMinCap, 123456: 123456, 1 << 40: uiBackfillMaxCap} { // no cap unless one is asked for
		if got := uiBackfillCap(in); got != want {
			t.Fatalf("cap(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestBackfillAPIPreviewsFirstAndNeedsConfirmation(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	svc, _ := uiEmbeddedFixture(t)
	uiBackfillSeed(t, m, repo, 2, "Fix the parser")
	s := &uiServer{m: m}
	post := func(h http.HandlerFunc, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body)))
		return w
	}
	if w := post(s.backfillRunH, `{"cap":500000}`); w.Code != http.StatusBadRequest {
		t.Fatalf("a run without confirmation = %d", w.Code)
	}
	w := post(s.backfillDryRun, `{}`)
	var plan uiBackfillPlan
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &plan) != nil || plan.Create != 2 || len(uiCapturedEntries(t, svc)) != 0 {
		t.Fatalf("dry run = %d %s", w.Code, w.Body)
	}
	if w := post(s.backfillRunH, `{"confirm":true}`); w.Code != http.StatusAccepted {
		t.Fatalf("run = %d %s", w.Code, w.Body)
	}
	uiBackfillWait(t, m)
	g := httptest.NewRecorder()
	s.backfillGet(g, httptest.NewRequest(http.MethodGet, "/api/memory-backfill", nil))
	var got struct {
		State      uiBackfillState `json:"state"`
		DefaultCap int             `json:"defaultCap"`
	}
	_ = json.Unmarshal(g.Body.Bytes(), &got)
	if got.State.Status != uiBfDone || got.State.Created != 2 || got.DefaultCap != uiBackfillDefaultCap || len(uiCapturedEntries(t, svc)) != 2 {
		t.Fatalf("progress = %s", g.Body)
	}
	if w := post(s.backfillStopH, `{}`); w.Code != http.StatusOK {
		t.Fatalf("stop when idle = %d", w.Code)
	}
}

// ---- copy memory between modes

func uiCopyStore(t *testing.T) (memory.Repository, memory.Service) {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, memory.Service{Store: store}
}

func uiCopyEntries(t *testing.T, svc memory.Service) map[string]memory.Entry {
	t.Helper()
	res, err := svc.Execute(context.Background(), uiMemoryOwner(), memory.Request{Operation: "recent", Recent: &memory.RecentInput{Limit: 50}})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]memory.Entry{}
	for _, e := range res.Entries {
		out[e.Key] = e
	}
	return out
}

func uiCopySeed(t *testing.T, svc memory.Service) {
	t.Helper()
	log := func(summary, typ, key, when string) {
		in := memory.LogInput{Summary: summary, Assistant: "claude", EntryType: typ, Key: key, OccurredAt: when}
		if _, err := svc.Execute(context.Background(), uiMemoryOwner(), memory.Request{Operation: "log", Log: &in}); err != nil {
			t.Fatal(err)
		}
	}
	log("Keyed lesson about retries", "decision", "lesson/retries", "2026-01-03T10:00:00Z")
	log("Plain note with no key", "work", "", "2026-01-02T10:00:00Z")
	log("Another plain note", "work", "", "2026-01-01T10:00:00Z")
}

func TestCopyMemoryIsIdempotentGivesKeylessRecordsLegacyKeysAndSkipsTasks(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	srcRepo, srcSvc := uiCopyStore(t)
	dstRepo, dstSvc := uiCopyStore(t)
	uiCopySeed(t, srcSvc)
	run := func(dry bool) uiCopyResult {
		res, err := m.uiCopyMemory(uiLocalSource(srcRepo), uiLocalSink(dstRepo), false, dry, 0, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	dry := run(true)
	if dry.Found != 3 || dry.Legacy != 2 || dry.Unsupp != 0 || dry.Sent != 3 || dry.Created != 0 {
		t.Fatalf("dry run = %+v", dry)
	}
	if got := uiCopyEntries(t, dstSvc); len(got) != 0 {
		t.Fatalf("a dry run wrote %v", keysOf(got))
	}
	res := run(false)
	if res.Created != 3 || res.Legacy != 2 {
		t.Fatalf("copy = %+v", res)
	}
	got := uiCopyEntries(t, dstSvc)
	if len(got) != 3 || got["lesson/retries"].ID == "" {
		t.Fatalf("copied = %v", keysOf(got))
	}
	legacy := 0
	for k := range got {
		if strings.HasPrefix(k, "legacy/") {
			legacy++
		}
	}
	if legacy != 2 {
		t.Fatalf("legacy keys = %d in %v", legacy, keysOf(got))
	}
	again := run(false)
	if again.Created != 0 || again.Unchanged != 3 || len(uiCopyEntries(t, dstSvc)) != 3 {
		t.Fatalf("second copy = %+v", again)
	}
}

func TestCopyMemoryStopsAtTheCapAndNeverOverwritesALockedRecord(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	srcRepo, srcSvc := uiCopyStore(t)
	dstRepo, dstSvc := uiCopyStore(t)
	uiCopySeed(t, srcSvc)
	// A separate source with more records than the minimum cap holds: hosted, each record is about 1,500 tokens.
	capRepo, capSvc := uiCopyStore(t)
	capDst, _ := uiCopyStore(t)
	for i := range 6 {
		in := memory.LogInput{Summary: fmt.Sprintf("Capped note %d", i), Assistant: "claude", EntryType: "work", Key: fmt.Sprintf("cap/%d", i)}
		if _, err := capSvc.Execute(context.Background(), uiMemoryOwner(), memory.Request{Operation: "log", Log: &in}); err != nil {
			t.Fatal(err)
		}
	}
	res, err := m.uiCopyMemory(uiLocalSource(capRepo), uiLocalSink(capDst), true, false, 1, nil, nil)
	if err != nil || !res.Capped || res.Created == 0 || res.Created >= 6 {
		t.Fatalf("capped copy = %+v, %v", res, err)
	}
	// The target already holds a locked record under the same key: it is left alone.
	locked := true
	if _, err := dstSvc.Execute(context.Background(), uiMemoryOwner(), memory.Request{Operation: "log", Log: &memory.LogInput{Summary: "Mine, do not change", Assistant: "claude", EntryType: "decision", Key: "lesson/retries", Locked: &locked}}); err != nil {
		t.Fatal(err)
	}
	res, err = m.uiCopyMemory(uiLocalSource(srcRepo), uiLocalSink(dstRepo), false, false, 0, nil, nil)
	if err != nil || res.Locked != 1 || res.Created != 2 {
		t.Fatalf("copy = %+v, %v", res, err)
	}
	if e := uiCopyEntries(t, dstSvc)["lesson/retries"]; e.Summary != "Mine, do not change" {
		t.Fatalf("a locked record was overwritten: %q", e.Summary)
	}
}

func TestCopyMemoryRefusesRecordsWithSecretsAndCanBeStopped(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	entry := func(id, sum string) memory.Entry {
		return memory.Entry{ID: id, Summary: sum, EntryType: "work", Assistant: "claude", OccurredAt: time.Now()}
	}
	src := func(string, int) ([]memory.Entry, error) {
		return []memory.Entry{entry("a", "token ghp_abcdefghijklmnopqrstuvwxyz0123456789 leaked"), entry("b", "fine"), {ID: "t", Summary: "a task", EntryType: "task", Assistant: "claude", OccurredAt: time.Now()}}, nil
	}
	var sent []memory.CaptureInput
	sink := func(in memory.CaptureInput) (string, error) {
		sent = append(sent, in)
		return memory.CaptureCreated, nil
	}
	res, err := m.uiCopyMemory(src, sink, false, false, 0, nil, nil)
	if err != nil || res.Blocked != 1 || res.Unsupp != 1 || res.Created != 1 || len(sent) != 1 {
		t.Fatalf("res = %+v, sent %d, %v", res, len(sent), err)
	}
	stop := make(chan struct{})
	close(stop)
	if _, err := m.uiCopyMemory(src, sink, false, false, 0, stop, nil); err == nil || err.Error() != "stopped" {
		t.Fatalf("stop = %v", err)
	}
}

func TestCopyMemoryPagesPastARunOfRecordsMadeInTheSameSecond(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	var all []memory.Entry
	for i := 0; i < uiCopyPage+10; i++ { // groups of seven share a second, and one group straddles the end of the first page
		all = append(all, memory.Entry{ID: "e" + uiItoa(i), Summary: "note " + uiItoa(i), EntryType: "work", Assistant: "claude", OccurredAt: at.Add(-time.Duration(i/7) * time.Second)})
	}
	src := func(until string, limit int) ([]memory.Entry, error) {
		var out []memory.Entry
		for _, e := range all {
			if until == "" || e.OccurredAt.Before(mustTime(until)) {
				out = append(out, e)
			}
		}
		if len(out) > limit {
			out = out[:limit]
		}
		return out, nil
	}
	n := 0
	sink := func(memory.CaptureInput) (string, error) { n++; return memory.CaptureCreated, nil }
	res, err := m.uiCopyMemory(src, sink, false, false, 0, nil, nil)
	if err != nil || res.Found != uiCopyPage+10 || n != uiCopyPage+10 {
		t.Fatalf("found %d, sent %d, %v", res.Found, n, err)
	}
}

func mustTime(s string) time.Time { t, _ := time.Parse(time.RFC3339, s); return t }

func TestCopyMemoryNeedsTheServerAndExplicitConfirmation(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	uiEmbeddedFixture(t)
	if err := m.copyStart(uiCopyToMCP, true, 0); err == nil || !strings.Contains(err.Error(), "--mcp-url") {
		t.Fatalf("copy in Local mode = %v", err)
	}
	s := &uiServer{m: m}
	w := httptest.NewRecorder()
	s.copyPost(w, httptest.NewRequest(http.MethodPost, "/api/memory-copy", strings.NewReader(`{"direction":"to-mcp"}`)))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "confirmation") {
		t.Fatalf("copy without confirmation = %d %s", w.Code, w.Body)
	}
}

func TestCopyMemoryJobCopiesLocalMemoryToTheServerAndReportsProgress(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	srcRepo, srcSvc := uiCopyStore(t)
	uiCopySeed(t, srcSvc)
	savedOpen := uiOpenLocalMemory
	uiOpenLocalMemory = func() (memory.Repository, func(), error) { return srcRepo, func() {}, nil }
	t.Cleanup(func() { uiOpenLocalMemory = savedOpen })
	calls := uiCaptureCullyCalls(t, true)
	if err := m.copyStart(uiCopyToMCP, true, 0); err != nil {
		t.Fatal(err)
	}
	m.copyWait()
	if st := m.copyRT().snapshot(); st.Status != uiBfDone || !st.Result.DryRun || st.Result.Sent != 3 || len(*calls) != 0 {
		t.Fatalf("dry run = %+v, %d calls", st, len(*calls))
	}
	if err := m.copyStart(uiCopyToMCP, false, 0); err != nil {
		t.Fatal(err)
	}
	m.copyWait()
	st := m.copyRT().snapshot()
	if st.Status != uiBfDone || st.Result.Sent != 3 || len(*calls) != 3 {
		t.Fatalf("copy = %+v, %d calls", st, len(*calls))
	}
	for _, c := range *calls {
		var in memory.CaptureInput
		if c.tool != "cully_capture" || json.Unmarshal([]byte(c.args), &in) != nil || in.Key == "" {
			t.Fatalf("call %s %s", c.tool, c.args)
		}
	}
}

func TestMemoryBackfillCommandIsADryRunUnlessAskedToRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	uiBackfillSeed(t, m, repo, 3, "Fix the parser")
	var out strings.Builder
	if err := RunMemory(&out, strings.NewReader(""), []string{"backfill"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "would create:  3") || !strings.Contains(out.String(), "dry run") || len(uiDB().all("capture")) != 0 {
		t.Fatalf("dry run output:\n%s", out.String())
	}
	out.Reset()
	if err := RunMemory(&out, strings.NewReader("n\n"), []string{"backfill", "--run"}); err != nil || !strings.Contains(out.String(), "Cancelled") || len(uiDB().all("capture")) != 0 {
		t.Fatalf("declined run: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := RunMemory(&out, strings.NewReader(""), []string{"backfill", "--run", "--yes", "--cap", "999999"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Created 3") || len(uiDB().all("capture")) != 3 {
		t.Fatalf("run output:\n%s", out.String())
	}
	if err := RunMemory(&out, nil, nil); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("no subcommand = %v", err)
	}
	if err := RunMemory(&out, nil, []string{"backfill", "--cap", "x"}); err == nil {
		t.Fatal("a bad --cap was accepted")
	}
}

func TestBackfillSourceFollowsTheBrowserRules(t *testing.T) {
	js, err := uiStaticFS.ReadFile("ui_static/backfill.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", " · ", ".style.cssText", "setAttribute('style'"} {
		if strings.Contains(string(js), banned) {
			t.Fatalf("backfill.js uses %q", banned)
		}
	}
	html, _ := uiStaticFS.ReadFile("ui_static/index.html")
	h := string(html)
	if !strings.Contains(h, `src="/backfill.js"`) || strings.Index(h, "/backfill.js") > strings.Index(h, "/app.js") {
		t.Fatal("backfill.js must load before app.js")
	}
}

// With no cap set, a hosted backfill keeps going until every Claude account is out of budget, then stops with a
// message that says so and can be run again.
func TestHostedBackfillRunsUncappedUntilEveryClaudeAccountIsOutOfBudget(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	uiBackfillSeed(t, m, repo, 6, "Fix the parser")
	m.cfg.Tokens = &uiTokenPool{vals: []string{"test-1", "test-2", "test-3"}}
	savedCall, savedConn := uiCullyToolCall, uiCullyMCPConnected
	uiCullyMCPConnected = func(*uiManager) bool { return true }
	t.Cleanup(func() { uiCullyToolCall, uiCullyMCPConnected = savedCall, savedConn })
	// Hosted mode needs no embedded service.
	calls := uiCaptureCullyCalls(t, true)
	saved := *calls
	_ = saved
	n := 0
	uiCullyToolCall = func(_ *uiManager, _, _, _ string) error {
		n++
		if n == 3 { // all three accounts run out while the third record is being saved
			for i := 1; i <= 3; i++ {
				m.markClaudeQuotaRejected(i, time.Now().Add(time.Hour))
			}
		}
		return nil
	}
	if p := m.backfillPlan(0); p.Cap != 0 || p.InCap != 6 || p.Left != 0 {
		t.Fatalf("with no cap every record is in the run: %+v", p)
	}
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	st := uiBackfillWait(t, m)
	if st.Status != uiBfCapped || st.Done != 3 || st.Left != 3 || !strings.Contains(st.Message, "out of budget") {
		t.Fatalf("state = %+v", st)
	}
	// Once an account is available again the rest goes in, and nothing is saved twice.
	m.limitMu.Lock()
	m.claudeRetryAt = nil
	m.limitMu.Unlock()
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	if st := uiBackfillWait(t, m); st.Status != uiBfDone || st.Created != 3 {
		t.Fatalf("resume = %+v", st)
	}
}

// Running out of budget in the middle of a hosted save looks like an unreachable server; it must not be reported
// as a failure.
func TestHostedBackfillReportsBudgetNotFailureWhenASaveFailsOnTheLastToken(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	uiBackfillSeed(t, m, repo, 3, "Fix the parser")
	m.cfg.Tokens = &uiTokenPool{vals: []string{"test-1"}}
	savedCall, savedConn := uiCullyToolCall, uiCullyMCPConnected
	uiCullyMCPConnected = func(*uiManager) bool { return true }
	t.Cleanup(func() { uiCullyToolCall, uiCullyMCPConnected = savedCall, savedConn })
	uiCaptureCullyCalls(t, true)
	uiCullyToolCall = func(_ *uiManager, _, _, _ string) error {
		m.markClaudeQuotaRejected(1, time.Now().Add(time.Hour))
		return errors.New("claude exited: usage limit reached")
	}
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	st := uiBackfillWait(t, m)
	if st.Status != uiBfCapped || st.Failed != 0 || !strings.Contains(st.Message, "out of budget") {
		t.Fatalf("state = %+v", st)
	}
}

func TestBackfillLeftCountsOnlyWhatIsStillToWrite(t *testing.T) {
	m, repo, _ := uiIndexManager(t)
	uiBackfillSeed(t, m, repo, 6, "Fix the parser")
	m.cfg.Tokens = &uiTokenPool{vals: []string{"test-1", "test-2", "test-3"}}
	savedCall, savedConn := uiCullyToolCall, uiCullyMCPConnected
	uiCullyMCPConnected = func(*uiManager) bool { return true }
	t.Cleanup(func() { uiCullyToolCall, uiCullyMCPConnected = savedCall, savedConn })
	uiCaptureCullyCalls(t, true)
	n := 0
	limit := 3
	uiCullyToolCall = func(_ *uiManager, _, _, _ string) error {
		n++
		if n == limit { // every account runs out while this record is saved
			for i := 1; i <= 3; i++ {
				m.markClaudeQuotaRejected(i, time.Now().Add(time.Hour))
			}
		}
		return nil
	}
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	if st := uiBackfillWait(t, m); st.Done != 3 || st.Left != 3 {
		t.Fatalf("first run = %+v", st)
	}
	m.limitMu.Lock()
	m.claudeRetryAt = nil
	m.limitMu.Unlock()
	// Second run: three sessions are already unchanged, three are to write, two get written, one is left.
	n, limit = 0, 2
	if err := m.backfillStart(0); err != nil {
		t.Fatal(err)
	}
	st := uiBackfillWait(t, m)
	if st.Status != uiBfCapped || st.Total != 3 || st.Done != 2 || st.Left != 1 {
		t.Fatalf("second run left = %d, want 1: %+v", st.Left, st)
	}
}

func TestCopyMemoryKeepsTheStatusOfAClosedRecord(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	srcRepo, srcSvc := uiCopyStore(t)
	dstRepo, dstSvc := uiCopyStore(t)
	in := memory.LogInput{Summary: "Old finished thread", Assistant: "claude", EntryType: "work", Key: "thread/old", Status: "closed"}
	if _, err := srcSvc.Execute(context.Background(), uiMemoryOwner(), memory.Request{Operation: "log", Log: &in}); err != nil {
		t.Fatal(err)
	}
	if got := uiCopyEntries(t, srcSvc)["thread/old"].Status; got != "closed" {
		t.Skipf("source status = %q", got)
	}
	if _, err := m.uiCopyMemory(uiLocalSource(srcRepo), uiLocalSink(dstRepo), false, false, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := uiCopyEntries(t, dstSvc)["thread/old"].Status; got != "closed" {
		t.Fatalf("copied status = %q, want closed", got)
	}
}
