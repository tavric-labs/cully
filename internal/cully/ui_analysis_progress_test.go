package cully

import (
	"strings"
	"testing"
	"time"
)

func TestAnalysisProgressReportsNowHourlyAndWhyItIsIdle(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, _, _ := uiIndexManager(t)
	m.idxMu.Lock()
	m.loadIndexLocked()
	now := time.Now()
	m.index.Analyze = true
	m.index.Sessions["a"] = &uiIndexed{ID: "a", Agent: "claude", Cwd: "/w/proj", Title: "Fix login", Analyzed: now.Add(-20 * time.Minute), Updated: now.Add(-3 * time.Hour), Source: "ai", Completed: "yes", AnalysisV: uiAnalysisVersion}
	m.index.Sessions["b"] = &uiIndexed{ID: "b", Agent: "codex", Cwd: "/w/other", Name: "other", Analyzed: now.Add(-5 * time.Hour), Updated: now.Add(-9 * time.Hour), Source: "ai", Completed: "yes", AnalysisV: uiAnalysisVersion}
	for _, id := range []string{"a", "b"} {
		e := m.index.Sessions[id]
		e.Turns = 3
		e.AnaKey = uiFactsKey(*e)
	}
	m.index.Sessions["c"] = &uiIndexed{ID: "c", Agent: "claude", Cwd: "/w/proj", Name: "queued", Updated: now.Add(-6 * time.Hour)}
	m.index.Sessions["c"].Turns = 3
	m.idxMu.Unlock()

	p := m.analysisProgress()
	if p.State != "waiting" {
		t.Fatalf("state = %q (%s), want waiting with a session left", p.State, p.Reason)
	}
	if len(p.Hourly) != 24 || p.LastHour != 1 {
		t.Fatalf("hourly = %d buckets, last hour = %d, want 24 and 1", len(p.Hourly), p.LastHour)
	}
	total := 0
	for _, h := range p.Hourly {
		total += h.N
	}
	if total != 2 {
		t.Fatalf("hourly counts add up to %d, want 2", total)
	}
	if len(p.Recent) != 2 || p.Recent[0].Title != "Fix login" {
		t.Fatalf("recent = %+v, want the newest first", p.Recent)
	}
	if len(p.ByHarness) != 2 || p.ByHarness[0].Agent != "claude" || p.ByHarness[0].Total != 2 || p.ByHarness[0].Analyzed != 1 {
		t.Fatalf("by harness = %+v", p.ByHarness)
	}
	m.idxMu.Lock()
	// The saved result is now older than the session facts.
	m.index.Sessions["b"].Turns++
	m.idxMu.Unlock()
	status := m.analysisStatus()
	if status.Analyzed != 1 || status.Pending != 2 || status.Progress.Historical != 1 || status.Progress.ByHarness[1].Analyzed != 0 {
		t.Fatalf("a saved result for older facts must not count as current: %+v, %+v", status, status.Progress)
	}

	m.idxMu.Lock()
	m.anaBusy = map[string]bool{"c": true}
	m.idxMu.Unlock()
	if p = m.analysisProgress(); p.State != "running" || len(p.Now) != 1 || p.Now[0].Title != "queued" || p.Now[0].Folder != "proj" {
		t.Fatalf("running = %q now = %+v", p.State, p.Now)
	}

	m.idxMu.Lock()
	m.anaBusy = nil
	m.indexerRole = "follower"
	m.idxMu.Unlock()
	if p = m.analysisProgress(); p.State != "following" {
		t.Fatalf("a follower should say another process runs it, got %q", p.State)
	}

	m.setAnalysis(false)
	if p = m.analysisProgress(); p.State != "off" {
		t.Fatalf("state = %q, want off", p.State)
	}
}

func TestAnalysisProgressSaysWhyItIsBlockedOrLimited(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	m.idxMu.Lock()
	m.loadIndexLocked()
	m.index.Analyze = true
	m.index.Sessions["a"] = &uiIndexed{ID: "a", Agent: "codex", Cwd: "/w/p", Name: "a", Updated: time.Now().Add(-time.Hour),
		AnaState: "retry", AnaErr: "the model call failed: claude advisor failed: agent authentication required"}
	m.index.Sessions["a"].Turns = 3
	m.idxMu.Unlock()
	if p := m.analysisProgress(); p.State != "blocked" || !strings.Contains(p.Reason, "authentication required") {
		t.Fatalf("a signed-out agent should read as blocked with its cause, got %q: %s", p.State, p.Reason)
	}

	m.idxMu.Lock()
	m.index.Sessions["a"].AnaState, m.index.Sessions["a"].AnaErr = "", ""
	m.index.BudgetDay, m.index.BudgetUsed = time.Now().Format("2006-01-02"), uiDailyTokenLimit(m.index)+1
	m.idxMu.Unlock()
	if p := m.analysisProgress(); p.State != "limited" || !strings.Contains(p.Reason, "Today's analysis budget") || strings.Contains(p.Reason, "hour rolls") {
		t.Fatalf("a spent daily budget must say so and not promise an hourly reset, got %q: %s", p.State, p.Reason)
	}
}
