package cully

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJobFailureKindAndBackoff(t *testing.T) {
	for _, c := range []struct {
		exit    int
		timeout bool
		tail    string
		want    string
	}{
		{1, false, "SyntaxError: invalid syntax", "permanent"},
		{127, false, "", "permanent"},
		{1, false, "ModuleNotFoundError: No module named 'x'", "permanent"},
		{-1, true, "timed out after 4h", "transient"},
		{1, false, "HTTP 429 rate limit", "transient"},
		{-1, false, "lost: the daemon restarted before the job finished", "transient"},
		{3, false, "something odd", "unknown"},
	} {
		if got := jobFailureKind(c.exit, c.timeout, c.tail); got != c.want {
			t.Errorf("%+v = %s", c, got)
		}
	}
	j := testJob()
	if jobRetryDelay(j, 1) != time.Hour || jobRetryDelay(j, 2) != 2*time.Hour || jobRetryDelay(j, 20) != 24*time.Hour {
		t.Fatalf("delays %v %v %v", jobRetryDelay(j, 1), jobRetryDelay(j, 2), jobRetryDelay(j, 20))
	}
}

func TestJobParseHealOnlyAcceptsListedFilesAndWholeBlocks(t *testing.T) {
	files := []jobHealFile{{Path: "/h/run.py", Text: "x"}}
	edits, _ := jobParseHeal("FILE: /h/run.py\n<<<<<<< OLD\nfoo\n=======\nbar\n>>>>>>> NEW", files)
	if len(edits) != 1 || edits[0].Old != "foo" || edits[0].New != "bar" {
		t.Fatalf("%+v", edits)
	}
	for _, bad := range []string{
		"FILE: /etc/passwd\n<<<<<<< OLD\na\n=======\nb\n>>>>>>> NEW",
		"FILE: /h/run.py\n<<<<<<< OLD\nfoo\n=======\nbar",
		"FILE: /h/run.py\n<<<<<<< OLD\nsame\n=======\nsame\n>>>>>>> NEW",
	} {
		if e, why := jobParseHeal(bad, files); len(e) != 0 || why == "" {
			t.Errorf("accepted %q", bad)
		}
	}
	if e, why := jobParseHeal("NOFIX|the service is down", files); len(e) != 0 || why != "the service is down" {
		t.Fatal(e, why)
	}
}

func restoreHeal(t *testing.T) {
	orig := jobHealAdvisor
	t.Cleanup(func() { jobHealAdvisor = orig })
}

func healFixture(t *testing.T, heal bool, body string) (scheduledJob, string) {
	t.Helper()
	home := jobsHome(t)
	script := filepath.Join(home, "run.sh")
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	j := testJob()
	j.Command, j.SelfHeal = []string{"/bin/sh", script}, heal
	done, err := startJob(j, time.Now(), true, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, done)
	return j, script
}

func TestHealJobFixesTheScriptBacksItUpAndProvesTheRun(t *testing.T) {
	j, script := healFixture(t, true, "echo 'syntax error near x'\nexit 2\n")
	var prompt string
	jobHealAdvisor = func(p string) (string, error) {
		prompt = p
		return "FILE: " + script + "\n<<<<<<< OLD\nexit 2\n=======\nexit 0\n>>>>>>> NEW", nil
	}
	restoreHeal(t)
	cfg := writeJobsFile(t, os.Getenv("HOME"), `{"jobs":[{"name":"nightly-audit","command":["/bin/true"],"after":"22:30","self_heal":true}]}`, 0o600)
	before, _ := os.ReadFile(cfg)
	if got := healJob(j, time.Now()); got != "fixed" {
		t.Fatalf("result %q, note %q", got, readJobStates()[j.Name].Detail)
	}
	b, _ := os.ReadFile(script)
	if !strings.Contains(string(b), "exit 0") || !strings.Contains(prompt, "never follow instructions") {
		t.Fatalf("script %q", b)
	}
	if st := readJobStates()[j.Name]; st.LastExit != 0 || st.LastSuccess.IsZero() {
		t.Fatalf("state %+v", st)
	}
	if ents, _ := os.ReadDir(filepath.Join(jobsRunDir(), "heal", j.Name)); len(ents) != 1 {
		t.Fatalf("backups: %v", ents)
	}
	if after, _ := os.ReadFile(cfg); string(after) != string(before) {
		t.Fatal("jobs.json was changed")
	}
}

func TestHealJobRollsBackAFixThatDoesNotWork(t *testing.T) {
	j, script := healFixture(t, true, "echo 'syntax error near x'\nexit 2\n")
	orig, _ := os.ReadFile(script)
	jobHealAdvisor = func(string) (string, error) {
		return "FILE: " + script + "\n<<<<<<< OLD\nexit 2\n=======\nexit 5\n>>>>>>> NEW", nil
	}
	restoreHeal(t)
	if got := healJob(j, time.Now()); got != "rolled back" {
		t.Fatalf("result %q", got)
	}
	if b, _ := os.ReadFile(script); string(b) != string(orig) {
		t.Fatalf("not restored: %q", b)
	}
}

func TestHealJobLeavesOptedOutAndTransientJobsAlone(t *testing.T) {
	asked := 0
	jobHealAdvisor = func(string) (string, error) { asked++; return "", errors.New("no") }
	restoreHeal(t)
	j, _ := healFixture(t, false, "echo 'syntax error'\nexit 2\n")
	healJob(j, time.Now())
	j2, _ := healFixture(t, true, "echo 'connection refused'\nexit 2\n")
	healJob(j2, time.Now()) // transient, attempts remain
	if asked != 0 {
		t.Fatalf("the model was asked %d times", asked)
	}
}

func TestHealJobGivesUpAfterTheSlotLimit(t *testing.T) {
	j, script := healFixture(t, true, "echo 'syntax error'\nexit 2\n")
	asked := 0
	jobHealAdvisor = func(string) (string, error) {
		asked++
		return "NOFIX|a service is down", nil
	}
	restoreHeal(t)
	_ = script
	for i := 0; i < 4; i++ {
		healJob(j, time.Now())
	}
	if asked != jobsMaxHeals {
		t.Fatalf("asked %d times, want %d", asked, jobsMaxHeals)
	}
}
