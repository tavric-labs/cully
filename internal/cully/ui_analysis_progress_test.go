package cully

import (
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
	m.index.Sessions["a"] = &uiIndexed{ID: "a", Agent: "claude", Cwd: "/w/proj", Title: "Fix login", Analyzed: now.Add(-20 * time.Minute), Updated: now.Add(-3 * time.Hour)}
	m.index.Sessions["b"] = &uiIndexed{ID: "b", Agent: "codex", Cwd: "/w/other", Name: "other", Analyzed: now.Add(-5 * time.Hour), Updated: now.Add(-9 * time.Hour)}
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
