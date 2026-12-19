package cully

import (
	"strings"
	"testing"
	"time"
)

func TestEvalFactsAreCountedFromStoredRunsWithNoModel(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return now.Add(-time.Duration(n) * 24 * time.Hour) }
	cases := []uiQCase{{ID: "a", Title: "a", Checks: []string{"file exists: x"}}, {ID: "b", Title: "b"}, {ID: "c", Title: "c"}, {ID: "d", Title: "d"}}
	out := map[string][]uiQOutcome{
		"a": {{At: day(5), Status: "pass", Commit: "c1"}, {At: day(2), Status: "fail", Commit: "c2"}},
		"b": {{At: day(5), Status: "pass", Commit: "c1"}, {At: day(1), Status: "fail", Commit: "c2"}},
		"c": {{At: day(1), Status: "pass"}},
	}
	q := uiEvalAnalyse(cases, out, nil, now, nil, uiEvalBudgetDefault(), 0)
	f := uiEvalFactsFrom(q, now)
	if f.Regressed != 2 || f.Passing != 1 || f.Failing != 2 || f.Graded != 3 || f.Cases != 4 {
		t.Fatalf("facts = %+v", f)
	}
	want := "2 evals regressed since " + day(2).Local().Weekday().String()
	if len(f.Lines) == 0 || !strings.HasPrefix(f.Lines[0], want) {
		t.Fatalf("lines = %q, want prefix %q", f.Lines, want)
	}
	// Nothing run yet: nothing to say.
	if f := uiEvalFactsFrom(uiEvalAnalyse(cases, nil, nil, now, nil, uiEvalBudgetDefault(), 0), now); len(f.Lines) != 0 {
		t.Fatalf("lines = %q", f.Lines)
	}
}

func TestEvalScheduleIsOffByDefaultAndOnlyStartsWhenDue(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, _, id := uiEvalReady(t)
	if cfg := uiEvalSchedGet(); cfg.Mode != "off" {
		t.Fatalf("default = %+v", cfg)
	}
	if _, ok := m.evalScheduleIfDue(); ok || len(m.evalRunList()) != 0 {
		t.Fatal("an off schedule started a run")
	}
	if p := m.evalSchedulePreview(); !strings.Contains(p.Would, "off") || p.EstTokens != 0 {
		t.Fatalf("preview = %+v", p)
	}
	c, _ := m.evalCase(id)
	c.Observed.Files = nil // the files of the source session are not in this test repository
	uiDB().put("eval", id, c)
	uiDB().put("evalsched", "cfg", uiEvalSchedCfg{Mode: "weekly"})
	if p := m.evalSchedulePreview(); !strings.Contains(p.Would, "Start a suite run of 1 case") {
		t.Fatalf("preview = %+v", p)
	}
	if got := len(m.evalRunList()); got != 0 {
		t.Fatalf("a preview started %d runs", got)
	}
	why, ok := m.evalScheduleIfDue()
	if !ok || !strings.Contains(why, "started 1 case") {
		t.Fatalf("due: %q %v", why, ok)
	}
	uiWaitFor(t, "the scheduled run", func() bool { l := m.evalRunList(); return len(l) == 1 && l[0].Status == "pass" })
	uiWaitFor(t, "the suite to finish", func() bool { var l uiEvalSuiteLast; uiDB().get("evalsuite", "last", &l); return !l.Active })
	if _, ok := m.evalScheduleIfDue(); ok {
		t.Fatal("started again inside the interval")
	}
	// Daily is due again after a day, weekly is not.
	uiDB().put("evalsched", "last", uiEvalSchedLast{At: time.Now().Add(-30 * time.Hour)})
	if due, _ := m.evalScheduleDue(time.Now()); due {
		t.Fatal("weekly was due after 30 hours")
	}
	uiDB().put("evalsched", "cfg", uiEvalSchedCfg{Mode: "daily"})
	if due, _ := m.evalScheduleDue(time.Now()); !due {
		t.Fatal("daily was not due after 30 hours")
	}
}

func TestEvalScheduleEndpointValidates(t *testing.T) {
	srv, _, _ := uiTestServer(t, true)
	if r := uiDo(t, "POST", srv.URL+"/api/evals/schedule", map[string]string{"mode": "every minute"}, uiAuthed); r.StatusCode != 400 {
		t.Fatalf("bad mode: %d", r.StatusCode)
	}
	if r := uiDo(t, "POST", srv.URL+"/api/evals/schedule", map[string]string{"mode": "weekly"}, uiAuthed); r.StatusCode != 200 {
		t.Fatalf("weekly: %d", r.StatusCode)
	}
	var got struct{ Mode string }
	uiReadJSON(t, uiDo(t, "GET", srv.URL+"/api/evals/schedule", nil, uiAuthed), &got)
	if got.Mode != "weekly" {
		t.Fatalf("mode = %q", got.Mode)
	}
}
