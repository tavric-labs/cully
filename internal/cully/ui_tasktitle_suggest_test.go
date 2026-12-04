package cully

import (
	"strings"
	"testing"
	"time"
)

func seedAnalysed(m *uiManager, id, title, desc string) {
	seedSession(m, id, "claude", "/p/x", title, time.Hour, 600)
	m.idxMu.Lock()
	m.index.Sessions[id].Title, m.index.Sessions[id].Description = title, desc
	m.idxMu.Unlock()
}

func TestRetitleOffersABetterNameInsteadOfReplacingOne(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	seedAnalysed(m, "s-1", "Route Databricks OAuth discovery through the gateway", "Edited the gateway proxy and its tests.")
	uiDB().put("task", "t-1", uiTaskRecord{ID: "t-1", Title: "Fix the login redirect bug", Sessions: []uiTaskSession{{ID: "s-1"}}})
	uiDB().put("task", "t-2", uiTaskRecord{ID: "t-2", Title: "Continue: s-1", Sessions: []uiTaskSession{{ID: "s-1"}}})
	m.retitleTasks()
	var kept, weak uiTaskRecord
	uiDB().get("task", "t-1", &kept)
	uiDB().get("task", "t-2", &weak)
	if kept.Title != "Fix the login redirect bug" || kept.Suggest == nil || kept.Suggest.State != "new" || !strings.Contains(kept.Suggest.Title, "Databricks") {
		t.Fatalf("a chosen name was changed or no offer was made: %+v", kept)
	}
	if weak.Title != "Route Databricks OAuth discovery through the gateway" || weak.Suggest != nil {
		t.Fatalf("a weak name was not replaced at once: %+v", weak)
	}
	m.retitleTasks() // the same session is not offered twice
	uiDB().get("task", "t-1", &kept)
	a := &uiAgent{id: "t-1", title: "Fix the login redirect bug"}
	m.agents = map[string]*uiAgent{"t-1": a}
	if err := m.decideTitle(a, false); err != nil {
		t.Fatal(err)
	}
	m.retitleTasks()
	uiDB().get("task", "t-1", &kept)
	if kept.Suggest.State != "dismissed" || kept.Title != "Fix the login redirect bug" {
		t.Fatalf("a dismissed offer came back: %+v", kept.Suggest)
	}
	seedAnalysed(m, "s-2", "Verify the K3s cutover handoff", "Reviewed the migration runbook.")
	uiDB().put("task", "t-1", uiTaskRecord{ID: "t-1", Title: "Fix the login redirect bug", Sessions: []uiTaskSession{{ID: "s-1"}, {ID: "s-2"}}, Suggest: kept.Suggest})
	m.retitleTasks()
	uiDB().get("task", "t-1", &kept)
	if kept.Suggest.State != "new" || kept.Suggest.Session != "s-2" {
		t.Fatalf("a new analysed session did not bring a new offer: %+v", kept.Suggest)
	}
	if err := m.decideTitle(a, true); err != nil {
		t.Fatal(err)
	}
	uiDB().get("task", "t-1", &kept)
	if kept.Title != "Verify the K3s cutover handoff" || kept.Summary == "" || a.title != kept.Title {
		t.Fatalf("accepting did not rename: %+v live=%q", kept, a.title)
	}
}

func TestContinuingASessionKeepsItsTaskAndName(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	uiDB().put("task", "t-9", uiTaskRecord{ID: "t-9", Title: "Ship the gateway cutover", Sessions: []uiTaskSession{{ID: "old-session"}}})
	rec, ok := m.taskOfSession("old-session")
	if !ok || rec.Title != "Ship the gateway cutover" {
		t.Fatalf("task not found for its session: %+v %v", rec, ok)
	}
	if _, ok := m.taskOfSession("unknown"); ok {
		t.Fatal("a session of no task matched")
	}
	if m.taskLive("t-9") {
		t.Fatal("a task nobody runs was live")
	}
}
