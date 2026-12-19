package cully

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// The daily bars and the totals must describe the same days. The totals used to cover the last days*24 hours,
// which reaches into a calendar day the bars do not show.
func TestImpactTotalsMatchTheDaysShown(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	loc := time.UTC
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	// A moment on the calendar day just before the first bar, but inside the last 14*24 hours.
	old := today.AddDate(0, 0, -14).Add(23*time.Hour + 59*time.Minute)
	if now.Sub(old) >= 14*24*time.Hour {
		t.Skip("too early in the day to place an event inside the old window")
	}
	line, _ := json.Marshal(impactEvent{At: old, Session: "s1", Kind: impactAnalysisSkipped, Tokens: 500})
	if err := os.MkdirAll(cullyDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(impactLedgerFile(), append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	v := uiImpactIn(14, loc)
	var sum int64
	for _, d := range v.Daily {
		sum += d.Saved
	}
	if v.Saved != sum {
		t.Fatalf("total saved %d but the %d days shown add up to %d", v.Saved, len(v.Daily), sum)
	}
}

// A task with no folder must not be captured under the project name ".".
func TestCaptureTaskWithoutAFolderHasNoProject(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	m := &uiManager{}
	in, _, res := m.capturePrepare("", m.taskCaptureInput(uiTaskRecord{ID: "t1", Updated: time.Now()}, "Did a thing", "ok", "", ""))
	if res == uiCapSkipped {
		t.Fatal("skipped")
	}
	if in.Project != "" {
		t.Fatalf("project = %q, want empty", in.Project)
	}
}
