package cully

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ---- running tasks survive a restart ----

func TestTaskRecordKeepsItsSetupAndRedactsIt(t *testing.T) {
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	var rec uiTaskRecord
	m.recordSetup(&rec, uiStartRequest{Loop: true, DoneWhen: "tests pass\nuse tok-aaa1", Holdout: true, Helpers: []string{"Reviewer"}, MaxRounds: 4, Mode: "plan", Harness: "codex", Context: true, Model: "sonnet", MaxCost: 2, MaxTurns: 30})
	b, _ := json.Marshal(rec)
	var back uiTaskRecord
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !back.Loop || !back.Holdout || back.MaxRounds != 4 || back.Mode != "plan" || back.Harness != "codex" || !back.Context || back.Model != "sonnet" || back.MaxCost != 2 || back.MaxTurns != 30 || len(back.Helpers) != 1 {
		t.Fatalf("round trip lost settings: %+v", back)
	}
	if strings.Contains(back.DoneWhen, "tok-aaa1") || !strings.Contains(back.DoneWhen, "tests pass") {
		t.Fatalf("done when was not redacted: %q", back.DoneWhen)
	}
	// A run that sets nothing leaves the stored setup alone.
	m.recordSetup(&back, uiStartRequest{})
	if !back.Loop || back.MaxRounds != 4 {
		t.Fatal("an empty request wiped the stored setup")
	}
	var req uiStartRequest
	uiRestoreSetup(&req, back)
	if !req.Loop || !req.Holdout || req.MaxRounds != 4 || req.Mode != "plan" || !req.Context || len(req.Helpers) != 1 {
		t.Fatalf("restore = %+v", req)
	}
	// What the request says wins.
	req = uiStartRequest{Mode: "edit", Loop: true, MaxRounds: 2}
	uiRestoreSetup(&req, back)
	if req.Mode != "edit" || req.MaxRounds != 2 || req.DoneWhen != "" {
		t.Fatalf("the request was overridden: %+v", req)
	}
}

func TestOldTaskRecordsLoadAndContinueAsBefore(t *testing.T) {
	old := `{"id":"t1","title":"Old","repo":"/r","state":"done","created":"2026-01-01T00:00:00Z","updated":"2026-01-01T00:00:00Z","recipe":"tdd","sessions":[]}`
	var rec uiTaskRecord
	if err := json.Unmarshal([]byte(old), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Loop || rec.DoneWhen != "" || rec.Helpers != nil || rec.Interrupted || rec.Recipe != "tdd" {
		t.Fatalf("old record = %+v", rec)
	}
	var req uiStartRequest
	uiRestoreSetup(&req, rec)
	if req.Loop || req.Mode != "" || req.Context || req.Harness != "" {
		t.Fatalf("an old record invented settings: %+v", req)
	}
}

func TestRestartLeavesRunningTasksInterruptedAndResumable(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "tidy the notes folder, it is a mess", Context: true})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, "waiting")
	a.stop()
	<-a.done
	// The server dies while the task is going: its record still says working, with the setup it had.
	var rec uiTaskRecord
	if !uiDB().get("task", a.id, &rec) {
		t.Fatal("no record")
	}
	rec.State, rec.Stop, rec.Updated = uiWorking, "", time.Now().UTC()
	rec.Loop, rec.DoneWhen, rec.Holdout, rec.MaxRounds, rec.Mode, rec.Last = true, "the notes are tidy", true, 3, "edit", "moving files into folders"
	rec.FileList = []string{"notes/a.md", "notes/b.md"}
	rec.Sessions = []uiTaskSession{{ID: "sess-1", Agent: "claude", Role: "run", Run: a.id, State: uiWorking}}
	uiDB().put("task", a.id, rec)

	m2 := newUIManager(m.cfg)
	hung, queued := m2.recoverAfterRestart()
	if hung != 1 || queued != 0 {
		t.Fatalf("recovered %d interrupted, %d queued", hung, queued)
	}
	list := m2.interruptedList()
	if len(list) != 1 || list[0].ID != a.id {
		t.Fatalf("interrupted = %+v", list)
	}
	got := list[0]
	if !got.Interrupted || got.Phase != "interrupted" || got.PhaseLabel != "Interrupted by a restart" || got.Last != "moving files into folders" || got.Branch == "" || len(got.FileList) != 2 || got.Status != uiLaneAttention {
		t.Fatalf("view = %+v", got)
	}
	tasks := m2.taskList("today")
	if len(tasks) != 1 || !tasks[0].Interrupted || tasks[0].PhaseLabel != "Interrupted by a restart" || !strings.Contains(tasks[0].Why, "Interrupted by a restart") {
		t.Fatalf("task list = %+v", tasks)
	}
	// One click resumes it, in its own worktree, with the setup it had.
	r, err := m2.taskContinue(a.id, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.worktree != rec.Worktree {
		t.Fatalf("resumed in %q, the task worked in %q", r.worktree, rec.Worktree)
	}
	if !r.req.Loop || r.req.DoneWhen != "the notes are tidy" || !r.req.Holdout || r.req.MaxRounds != 3 {
		t.Fatalf("resumed without its setup: %+v", r.req)
	}
	if left := m2.interruptedList(); len(left) != 0 {
		t.Fatalf("a resumed task is still listed as interrupted: %+v", left)
	}
	r.stop()
	<-r.done
}

func TestShuttingDownMarksRunningTasksAsInterruptedByARestart(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "write a long essay about notes"})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitState(t, a, "waiting")
	m.stopAll()
	<-a.done
	uiWaitFor(t, "the record", func() bool {
		var rec uiTaskRecord
		return uiDB().get("task", a.id, &rec) && rec.State == uiStopped && rec.Stop == "restart"
	})
	m2 := newUIManager(m.cfg)
	if hung, _ := m2.recoverAfterRestart(); hung != 1 {
		t.Fatalf("interrupted = %d", hung)
	}
}

func TestClosedTasksAreNotListedAsInterrupted(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	now := time.Now().UTC()
	uiDB().put("task", "a", uiTaskRecord{ID: "a", Title: "A", State: uiWorking, Updated: now, Created: now})
	uiDB().put("task", "b", uiTaskRecord{ID: "b", Title: "B", State: uiWorking, Updated: now, Created: now, Closed: true})
	uiDB().put("task", "c", uiTaskRecord{ID: "c", Title: "C", State: uiDone, Updated: now, Created: now})
	uiDB().put("task", "d", uiTaskRecord{ID: "d", Title: "D", State: uiStopped, Stop: "restart", Updated: now.AddDate(0, 0, -30), Created: now})
	m2 := newUIManager(m.cfg)
	if hung, _ := m2.recoverAfterRestart(); hung != 1 {
		t.Fatalf("interrupted = %d", hung)
	}
	if l := m2.interruptedList(); len(l) != 1 || l[0].ID != "a" {
		t.Fatalf("list = %+v", l)
	}
}

func TestQueueSurvivesARestartInOrder(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	uiSetPaused(true) // nothing starts on its own, so the entries stay queued
	t.Cleanup(func() { uiSetPaused(false) })
	for _, p := range []string{"first task to run", "second task to run", "third task to run"} {
		if _, err := m.enqueue(uiStartRequest{Repo: repo, Prompt: p, Recipe: "tdd", DoneWhen: "tests pass tok-aaa1", MaxRounds: 2}); err != nil {
			t.Fatal(err)
		}
	}
	m.qmu.Lock()
	m.queue[1].req.group, m.queue[1].req.option = "g1", "B"
	m.persistQueueLocked()
	m.qmu.Unlock()
	if err := m.dequeue(m.queueList()[0].ID); err != nil { // a removal is kept too
		t.Fatal(err)
	}
	m2 := newUIManager(m.cfg)
	if _, queued := m2.recoverAfterRestart(); queued != 2 {
		t.Fatalf("restored %d", queued)
	}
	q := m2.queueList()
	if len(q) != 2 || !strings.HasPrefix(q[0].Prompt, "second") || !strings.HasPrefix(q[1].Prompt, "third") || q[0].Group != "g1" || q[0].Option != "B" {
		t.Fatalf("queue = %+v", q)
	}
	m2.qmu.Lock()
	req := m2.queue[0].req
	m2.qmu.Unlock()
	if strings.Contains(req.DoneWhen, "tok-aaa1") || req.MaxRounds != 2 || req.Recipe != "tdd" {
		t.Fatalf("request = %+v", req)
	}
	if info := m2.restoredInfo(); info.Queued != 2 || info.Boot == 0 {
		t.Fatalf("restored info = %+v", info)
	}
}

func TestRestoredInfoAndInterruptedAreServed(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	srv, m, _ := uiTestServer(t, false)
	now := time.Now().UTC()
	uiDB().put("task", "z", uiTaskRecord{ID: "z", Title: "Z", State: uiWorking, Updated: now, Created: now})
	m.recoverAfterRestart()
	var list []uiTaskRecord
	res := uiDo(t, "GET", srv.URL+"/api/interrupted", nil, uiAuthed)
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&list) != nil || len(list) != 1 || list[0].ID != "z" {
		t.Fatalf("interrupted: %d %+v", res.StatusCode, list)
	}
	var info struct {
		Restored uiRestored `json:"restored"`
	}
	res = uiDo(t, "GET", srv.URL+"/api/info", nil, uiAuthed)
	if json.NewDecoder(res.Body).Decode(&info) != nil || info.Restored.Interrupted != 1 || info.Restored.Boot == 0 {
		t.Fatalf("info = %+v", info)
	}
}

// ---- a hung harness ----

func TestSilenceFlagsAQuietWorkingTaskButNotALongToolRun(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return now.Add(-time.Duration(min) * time.Minute) }
	if uiSilence(now, at(4), "", false, 0) != nil {
		t.Fatal("4 minutes of quiet was flagged")
	}
	s := uiSilence(now, at(7), "", false, 0)
	if s == nil || s.Kind != "silent" || s.Label != "No output for 7 min" || s.Count != 7 || s.Detail == "" {
		t.Fatalf("7 minutes = %+v", s)
	}
	// A test suite taking 10 minutes with the Bash tool open is not a hang; 21 minutes is.
	if uiSilence(now, at(10), "Bash", false, 0) != nil || uiSilence(now, at(19), "Bash", false, 0) != nil {
		t.Fatal("a long tool run was flagged")
	}
	if s := uiSilence(now, at(21), "Bash", false, 0); s == nil || s.Label != "No output for 21 min" {
		t.Fatalf("21 minutes on a tool = %+v", s)
	}
	if uiSilence(now, at(12), "", true, 0) != nil { // the loop's own checks count as a long call
		t.Fatal("the loop's checks were flagged at 12 minutes")
	}
	// The setting moves the threshold; a short setting still gives a tool call its 20 minutes.
	if uiSilence(now, at(2), "", false, 3) != nil || uiSilence(now, at(4), "", false, 3) == nil {
		t.Fatal("the setting was ignored")
	}
	if uiSilence(now, at(10), "Bash", false, 3) != nil {
		t.Fatal("a short setting cut a long tool call short")
	}
	if uiSilence(now, time.Time{}, "", false, 0) != nil {
		t.Fatal("no last event was flagged")
	}
}

func TestSilentWorkingTaskShowsAStuckBadgeInItsSnapshot(t *testing.T) {
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	old := uiNow
	uiNow = func() time.Time { return clock }
	t.Cleanup(func() { uiNow = old })
	a := &uiAgent{state: uiWorking, mgr: m, created: clock, uses: map[string]uiToolUse{}, files: map[string]struct{}{}, tokens: &uiTokenPool{}, notify: make(chan struct{})}
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"working on it"}]}}`))
	if v := a.snapshot(); v.Stuck != nil || v.Phase != "working" {
		t.Fatalf("fresh: %+v %q", v.Stuck, v.Phase)
	}
	clock = clock.Add(7 * time.Minute)
	v := a.snapshot()
	if v.Stuck == nil || v.Stuck.Kind != "silent" || v.Phase != "stuck" || v.PhaseLabel != "No output for 7 min" {
		t.Fatalf("7 minutes: %+v %q %q", v.Stuck, v.Phase, v.PhaseLabel)
	}
	if _, why := uiTaskStatus(uiTaskRecord{}, v, true); !strings.Contains(why, "No output for 7 min") {
		t.Fatalf("why = %q", why)
	}
	// Any new event clears it.
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"still here"}]}}`))
	if v := a.snapshot(); v.Stuck != nil {
		t.Fatalf("an event did not clear it: %+v", v.Stuck)
	}
	// A task waiting for you is not hung, and neither is one with a tool open for 10 minutes.
	a.handleLine([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test ./..."}}]}}`))
	clock = clock.Add(10 * time.Minute)
	if v := a.snapshot(); v.Stuck != nil || v.Phase != "tool" {
		t.Fatalf("10 minutes in a tool: %+v %q", v.Stuck, v.Phase)
	}
	clock = clock.Add(11 * time.Minute)
	if v := a.snapshot(); v.Stuck == nil || v.Stuck.Kind != "silent" {
		t.Fatalf("21 minutes in a tool: %+v", v.Stuck)
	}
	a.mu.Lock()
	a.state = uiWaiting
	a.mu.Unlock()
	if v := a.snapshot(); v.Stuck != nil {
		t.Fatal("a task waiting for you was flagged as hung")
	}
}

func TestSilenceSettingIsStoredAndKeptWhenPolicyIsSaved(t *testing.T) {
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	ten := 10
	if err := m.setToolPolicy(uiPolicyInput{SilenceMinutes: &ten}); err != nil {
		t.Fatal(err)
	}
	if m.silenceThreshold() != 10 || m.toolsView().SilenceMinutes != 10 {
		t.Fatal("setting not stored")
	}
	if err := m.setToolPolicy(uiPolicyInput{}); err != nil || m.silenceThreshold() != 10 {
		t.Fatalf("saving the tool policy reset the quiet time: %v %d", err, m.silenceThreshold())
	}
	bad := 9999
	if m.setToolPolicy(uiPolicyInput{SilenceMinutes: &bad}) == nil {
		t.Fatal("an absurd quiet time was accepted")
	}
}

// ---- status codes ----

func TestMessageValidationIs400AndStateConflictIs409(t *testing.T) {
	srv, m, repo := uiTestServer(t, false)
	res := uiDo(t, "POST", srv.URL+"/api/agents", map[string]any{"repo": repo, "prompt": "hello there"}, uiAuthed)
	var v uiAgentView
	_ = json.NewDecoder(res.Body).Decode(&v)
	a, _ := m.get(v.ID)
	uiWaitState(t, a, "waiting")
	post := func(body map[string]any) (int, string) {
		res := uiDo(t, "POST", srv.URL+"/api/agents/"+v.ID+"/message", body, uiAuthed)
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(res.Body).Decode(&e)
		return res.StatusCode, e.Error
	}
	if c, e := post(map[string]any{"text": "   "}); c != http.StatusBadRequest || e != "message is empty" {
		t.Fatalf("empty: %d %q", c, e)
	}
	if c, e := post(map[string]any{"text": strings.Repeat("x", uiMaxPromptRunes+1)}); c != http.StatusBadRequest || e != "message is too long" {
		t.Fatalf("long: %d %q", c, e)
	}
	if c, e := post(map[string]any{"text": "hi", "mode": "shout"}); c != http.StatusBadRequest || e != "mode must be steer or followup" {
		t.Fatalf("mode: %d %q", c, e)
	}
	// Start and queue refuse bad input with 400 too.
	for _, path := range []string{"/api/agents", "/api/queue"} {
		for _, body := range []map[string]any{{"repo": repo, "prompt": ""}, {"repo": repo, "prompt": "x", "mode": "bogus"}, {"repo": repo, "prompt": "x", "recipe": "nope"}} {
			if r := uiDo(t, "POST", srv.URL+path, body, uiAuthed); r.StatusCode != http.StatusBadRequest {
				t.Fatalf("%s %v: %d", path, body, r.StatusCode)
			}
		}
	}
	// A message to a task that has finished is a true state conflict.
	a.stop()
	<-a.done
	if c, e := post(map[string]any{"text": "more"}); c != http.StatusConflict || e != "agent has finished" {
		t.Fatalf("finished: %d %q", c, e)
	}
}

// ---- daily buckets in the user's own time zone ----

func TestUsageAndImpactDaysFollowTheBrowserZone(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-03-09 03:30 UTC is the evening of March 8 in Los Angeles (PDT, after the change on March 8).
	at := time.Date(2026, 3, 9, 3, 30, 0, 0, time.UTC)
	cases := []struct {
		name string
		loc  *time.Location
		want string
	}{
		{"UTC", time.UTC, "2026-03-09"},
		{"Los Angeles", la, "2026-03-08"},
		{"fixed -420", time.FixedZone("x", -420*60), "2026-03-08"},
		{"fixed +540 Tokyo", time.FixedZone("x", 540*60), "2026-03-09"},
		{"fixed +840 Kiritimati", time.FixedZone("x", 840*60), "2026-03-09"},
	}
	for _, c := range cases {
		if got := at.In(c.loc).Format("2006-01-02"); got != c.want {
			t.Fatalf("%s: %s want %s", c.name, got, c.want)
		}
	}
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	// 01:00 UTC today: still yesterday for anyone west of UTC-1.
	y, mo, d := time.Now().UTC().Date()
	now := time.Date(y, mo, d, 1, 0, 0, 0, time.UTC)
	uiDB().logAdd("usage", uiUsageRec{Time: now, TaskID: "t", Title: "T", Repo: "/r", Turns: 1, Fresh: 10, Cached: 100, Output: 5}, 0)
	byUTC := m.usageSummaryIn(3, time.UTC)
	west := time.FixedZone("far-west", -11*60*60)
	byWest := m.usageSummaryIn(3, west)
	if now.In(west).Format("2006-01-02") == now.Format("2006-01-02") {
		t.Fatal("the test needs the two zones to disagree about the day")
	}
	day := func(s uiUsageSummary, loc *time.Location) *uiUsageDay {
		want := now.In(loc).Format("2006-01-02")
		for i := range s.Daily {
			if s.Daily[i].Date == want {
				return &s.Daily[i]
			}
		}
		return nil
	}
	if d := day(byUTC, time.UTC); d == nil || d.Tasks != 1 {
		t.Fatalf("utc bucket: %+v", byUTC.Daily)
	}
	if d := day(byWest, west); d == nil || d.Tasks != 1 {
		t.Fatalf("west bucket: %+v", byWest.Daily)
	}
	if len(byWest.Daily) != 3 || byWest.Daily[2].Date != time.Now().In(west).Format("2006-01-02") {
		t.Fatalf("daily = %+v", byWest.Daily)
	}
	if d := day(byUTC, time.UTC); d.Date == day(byWest, west).Date {
		t.Fatal("both zones put it on the same day")
	}
	// The default without a zone is unchanged.
	if a, b := m.usageSummary(3), byUTC; a.Daily[2].Date != b.Daily[2].Date || a.Tasks != b.Tasks {
		t.Fatal("the default changed")
	}
}

func TestZoneHeaderAndQueryAreParsedAndBadOnesIgnored(t *testing.T) {
	get := func(hdr, q string) *time.Location {
		r, _ := http.NewRequest("GET", "http://x/api/usage"+q, nil)
		if hdr != "" {
			r.Header.Set("X-Cully-TZ", hdr)
		}
		return uiRequestZone(r, time.UTC)
	}
	if l := get("America/Los_Angeles", ""); l.String() != "America/Los_Angeles" {
		t.Fatalf("name: %v", l)
	}
	if _, off := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).In(get("-420", "")).Zone(); off != -420*60 {
		t.Fatalf("offset: %d", off)
	}
	if _, off := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).In(get("", "?days=7&tz=330")).Zone(); off != 330*60 {
		t.Fatalf("query offset: %d", off)
	}
	for _, bad := range []string{"nonsense/zone", "99999", "Local", "../etc/passwd", strings.Repeat("a", 100)} {
		if get(bad, "") != time.UTC {
			t.Fatalf("%q was accepted", bad)
		}
	}
	if get("", "") != time.UTC {
		t.Fatal("no zone must keep the default")
	}
}

func TestDaysAcrossDaylightSavingHaveOneBucketEach(t *testing.T) {
	la, _ := time.LoadLocation("America/Los_Angeles")
	// The 7 days that end on March 10 in Los Angeles include the 23-hour day of March 8.
	end := time.Date(2026, 3, 10, 12, 0, 0, 0, la)
	seen := map[string]bool{}
	for i := 6; i >= 0; i-- {
		seen[end.AddDate(0, 0, -i).Format("2006-01-02")] = true
	}
	if len(seen) != 7 || !seen["2026-03-08"] || !seen["2026-03-04"] {
		t.Fatalf("buckets across the spring change: %v", seen)
	}
	// November's 25-hour day too.
	end = time.Date(2026, 11, 3, 0, 30, 0, 0, la)
	seen = map[string]bool{}
	for i := 6; i >= 0; i-- {
		seen[end.AddDate(0, 0, -i).Format("2006-01-02")] = true
	}
	if len(seen) != 7 {
		t.Fatalf("buckets across the autumn change: %v", seen)
	}
	// Local midnight splits the day: 23:30 PDT and 00:30 PDT are different days though 1 hour apart.
	a := time.Date(2026, 6, 1, 23, 30, 0, 0, la)
	if a.Format("2006-01-02") == a.Add(time.Hour).Format("2006-01-02") {
		t.Fatal("midnight did not split the day")
	}
	// Impact takes the same zone.
	v := uiImpactIn(2, la)
	if len(v.Daily) != 2 || v.Daily[1].Date != time.Now().In(la).Format("2006-01-02") {
		t.Fatalf("impact daily = %+v", v.Daily)
	}
}

// ---- Codex usage limits ----

func TestCodexScannerSeesAUsageLimitErrorEvent(t *testing.T) {
	path := uiWriteCodexLimitRollout(t, []map[string]any{
		{"type": "event_msg", "timestamp": "2026-11-26T10:05:00Z", "payload": map[string]any{"type": "error", "message": "You've hit your usage limit. Upgrade to Pro, or try again in 2 hours 30 minutes."}},
	})
	_, dg, ok := scanCodex(path, true)
	if !ok || !dg.Tail.Limit {
		t.Fatalf("limit not seen: ok=%v tail=%+v", ok, dg.Tail)
	}
	want := time.Date(2026, 11, 26, 12, 35, 0, 0, time.UTC).Unix()
	if dg.Tail.LimitUntil != want {
		t.Fatalf("retry time %d, want %d", dg.Tail.LimitUntil, want)
	}
	o := uiClassifyOutcome("codex", uiSessionFacts{Turns: 1}, dg.Tail, time.Hour)
	if o.State != uiStateLimit || !strings.Contains(strings.Join(o.Evidence, "|"), "limit lifts") {
		t.Fatalf("outcome = %+v", o)
	}
}

func TestCodexScannerSeesAUsedUpWindowAndItsResetTime(t *testing.T) {
	reset := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC).Unix()
	path := uiWriteCodexLimitRollout(t, []map[string]any{
		{"type": "event_msg", "timestamp": "2026-11-26T10:05:00Z", "payload": map[string]any{"type": "token_count", "rate_limits": map[string]any{
			"primary": map[string]any{"used_percent": 100.0, "resets_at": reset}, "secondary": map[string]any{"used_percent": 40.0, "resets_at": reset + 86400}}}},
	})
	_, dg, _ := scanCodex(path, true)
	if !dg.Tail.Limit || dg.Tail.LimitUntil != reset {
		t.Fatalf("tail = %+v", dg.Tail)
	}
	// resets_in_seconds is read relative to the record's time.
	path = uiWriteCodexLimitRollout(t, []map[string]any{
		{"type": "event_msg", "timestamp": "2026-11-26T10:05:00Z", "payload": map[string]any{"type": "token_count", "rate_limits": map[string]any{
			"primary": map[string]any{"used_percent": 100.0, "resets_in_seconds": 3600}}}},
	})
	_, dg, _ = scanCodex(path, true)
	if dg.Tail.LimitUntil != time.Date(2026, 11, 26, 11, 5, 0, 0, time.UTC).Unix() {
		t.Fatalf("relative reset = %d", dg.Tail.LimitUntil)
	}
}

func TestCodexSessionsWithRoomLeftOrOrdinaryErrorsAreNotLimited(t *testing.T) {
	path := uiWriteCodexLimitRollout(t, []map[string]any{
		{"type": "event_msg", "timestamp": "2026-11-26T10:01:00Z", "payload": map[string]any{"type": "error", "message": "sandbox command failed with exit 2"}},
		{"type": "event_msg", "timestamp": "2026-11-26T10:02:00Z", "payload": map[string]any{"type": "token_count", "rate_limits": map[string]any{"primary": map[string]any{"used_percent": 61.0}}}},
	})
	if _, dg, _ := scanCodex(path, true); dg.Tail.Limit {
		t.Fatalf("flagged: %+v", dg.Tail)
	}
	// A window that was full and has since room again lifts the flag.
	path = uiWriteCodexLimitRollout(t, []map[string]any{
		{"type": "event_msg", "timestamp": "2026-11-26T10:01:00Z", "payload": map[string]any{"type": "token_count", "rate_limits": map[string]any{"primary": map[string]any{"used_percent": 100.0}}}},
		{"type": "event_msg", "timestamp": "2026-11-26T10:09:00Z", "payload": map[string]any{"type": "token_count", "rate_limits": map[string]any{"primary": map[string]any{"used_percent": 3.0}}}},
	})
	if _, dg, _ := scanCodex(path, true); dg.Tail.Limit {
		t.Fatalf("a limit that lifted is still flagged: %+v", dg.Tail)
	}
}

func TestLiveCodexUsageLimitErrorReadsAsALimit(t *testing.T) {
	p := map[string]any{"message": "Request refused.", "error": map[string]any{"codexErrorInfo": "usageLimitExceeded"}}
	msg := uiCodexLimitText(p, "Request refused.")
	if hit, _ := uiClassifyLimit(msg, time.Now()); !hit {
		t.Fatalf("not a limit: %q", msg)
	}
	if got := uiCodexLimitText(map[string]any{"message": "boom"}, "boom"); got != "boom" {
		t.Fatalf("an ordinary error changed: %q", got)
	}
}

func uiWriteCodexLimitRollout(t *testing.T, recs []map[string]any) string {
	t.Helper()
	dir := t.TempDir()
	all := []map[string]any{
		{"type": "session_meta", "timestamp": "2026-11-26T10:00:00Z", "payload": map[string]any{"id": "x"}},
		{"type": "response_item", "timestamp": "2026-11-26T10:00:30Z", "payload": map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "fix it"}}}},
	}
	all = append(all, recs...)
	var b strings.Builder
	for _, r := range all {
		l, _ := json.Marshal(r)
		b.Write(l)
		b.WriteByte('\n')
	}
	p := filepath.Join(dir, "rollout.jsonl")
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestContinuingATaskRestoresItsSetupThroughTheStartPath(t *testing.T) {
	m, _, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	_ = m
	uiDB().put("task", "t9", uiTaskRecord{ID: "t9", Title: "T", Recipe: "tdd", Loop: true, DoneWhen: "go test passes", Holdout: true, Helpers: []string{"Reviewer"}, MaxRounds: 5, Mode: "edit"})
	req := uiStartRequest{Prompt: "continue", taskRef: "t9"}
	uiTaskRecipe(&req)
	if req.Recipe != "tdd" || !req.Loop || req.DoneWhen != "go test passes" || !req.Holdout || req.MaxRounds != 5 || len(req.Helpers) != 1 || req.Mode != "edit" {
		t.Fatalf("req = %+v", req)
	}
	// A task without a recipe gets its loop settings back too, and a request with none of its own is not given any.
	uiDB().put("task", "t10", uiTaskRecord{ID: "t10", Title: "T", Loop: true, DoneWhen: "x"})
	req = uiStartRequest{Prompt: "continue", taskRef: "t10"}
	uiTaskRecipe(&req)
	if !req.Loop || req.DoneWhen != "x" {
		t.Fatalf("no recipe: %+v", req)
	}
	req = uiStartRequest{Prompt: "new task"}
	uiTaskRecipe(&req)
	if req.Loop || req.DoneWhen != "" {
		t.Fatalf("a new task got settings: %+v", req)
	}
}
