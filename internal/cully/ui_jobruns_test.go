package cully

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestJobRunLinesPicksOneRunAndRedacts(t *testing.T) {
	jobsHome(t)
	if err := os.MkdirAll(jobsRunDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	a := time.Date(2026, 12, 19, 22, 0, 0, 0, time.UTC)
	b := a.Add(time.Hour)
	log := "--- " + a.Format(time.RFC3339) + " start x\nfirst run line\n--- " + a.Add(time.Minute).Format(time.RFC3339) + " end exit=0\n" +
		"--- " + b.Format(time.RFC3339) + " start x\nsecond run line\npassword=hunter2hunter2\nCULLY_RESULT {\"n\":1}\n--- " + b.Add(time.Minute).Format(time.RFC3339) + " end exit=0\n"
	if err := os.WriteFile(jobLogFile("j"), []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	lines, trunc, found := jobRunLines("j", b)
	got := strings.Join(lines, "\n")
	if !found || trunc || !strings.Contains(got, "second run line") || strings.Contains(got, "first run line") {
		t.Fatalf("lines = %q found=%v trunc=%v", got, found, trunc)
	}
	if strings.Contains(got, "hunter2") || strings.Contains(got, "CULLY_RESULT") || strings.Contains(got, "---") {
		t.Fatalf("secret, result line or marker leaked: %q", got)
	}
	if _, _, found := jobRunLines("j", a.Add(5*time.Hour)); found {
		t.Fatal("found a run that is not in the log")
	}
	// A run whose log was rotated to .1 is still found.
	if err := os.Rename(jobLogFile("j"), jobLogFile("j")+".1"); err != nil {
		t.Fatal(err)
	}
	if _, _, found := jobRunLines("j", a); !found {
		t.Fatal("a run in the rotated log was not found")
	}
}

func TestJobRunSummarySentences(t *testing.T) {
	for _, c := range []struct {
		it   uiJobRunItem
		want string
	}{
		{uiJobRunItem{Trigger: "scheduled", Status: "ok", Seconds: 200}, "Started by the schedule; it finished in 3 minutes."},
		{uiJobRunItem{Trigger: "manual", Status: "failed", Exit: 1, Seconds: 5}, "Started by you; it failed with exit code 1 in under a minute."},
		{uiJobRunItem{Trigger: "scheduled", Status: "timeout", Seconds: 7200}, "stopped for running too long"},
		{uiJobRunItem{Trigger: "scheduled", Status: "failed", Exit: -1}, "did not finish"},
	} {
		if got := jobRunSummary(c.it); !strings.Contains(got, c.want) {
			t.Errorf("summary %q lacks %q", got, c.want)
		}
	}
}

func TestJobRunPagesAPI(t *testing.T) {
	srv, _, _ := uiTestServer(t, false)
	home := jobsHome(t)
	writeJobsFile(t, home, `{"jobs":[{"name":"rep","command":["/bin/sh","-c","echo did-the-thing; echo 'CULLY_RESULT {\"merged\":2}'"],"schedule":"every 15m"}]}`, 0o600)
	now := time.Now()
	checkScheduledJobs(now)
	checkScheduledJobs(now.Add(16 * time.Minute))
	waitFor(t, func() bool { return len(jobHistory("rep")) == 1 })

	var list []uiJobRunItem
	res := uiDo(t, "GET", srv.URL+"/api/jobs/rep/runs", nil, uiAuthed)
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&list) != nil || len(list) != 1 || list[0].Status != "ok" || list[0].Trigger != "scheduled" || string(list[0].Result) != `{"merged":2}` {
		t.Fatalf("list: %d %+v", res.StatusCode, list)
	}
	var d uiJobRunDetail
	res = uiDo(t, "GET", srv.URL+"/api/jobs/rep/runs/"+list[0].ID, nil, uiAuthed)
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&d) != nil || !d.LogKept || strings.Join(d.Lines, "\n") != "did-the-thing" {
		t.Fatalf("detail: %d %+v", res.StatusCode, d)
	}
	if r := uiDo(t, "GET", srv.URL+"/api/jobs/rep/runs/123", nil, uiAuthed); r.StatusCode != 404 {
		t.Fatalf("unknown run: %d", r.StatusCode)
	}
	if r := uiDo(t, "GET", srv.URL+"/api/jobs/nope/runs", nil, uiAuthed); r.StatusCode != 404 {
		t.Fatalf("unknown job: %d", r.StatusCode)
	}
	if r := uiDo(t, "GET", srv.URL+"/api/jobs/rep/runs", nil, nil); r.StatusCode != 401 {
		t.Fatalf("unauthenticated: %d", r.StatusCode)
	}
}
