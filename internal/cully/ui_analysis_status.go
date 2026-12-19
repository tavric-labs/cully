package cully

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// uiAnalysisStatus is what the Agents and Background work pages show while they wait for
// recommendations: whether analysis is on, how far it has got and how many sessions it needs.
type uiAnalysisStatus struct {
	On        bool `json:"on"`
	Analyzed  int  `json:"analyzed"`
	Sessions  int  `json:"sessions"`
	Pending   int  `json:"pending"`
	Needed    int  `json:"needed"`
	PerHour   int  `json:"perHour"`
	SetupDone bool `json:"setupDone"`
	Paused    bool `json:"paused"`
	CatchUp   bool `json:"catchUp"`
	// Progress says what the analysis is doing now and how it has gone, for the live panel.
	Progress *uiAnalysisProgress `json:"progress,omitempty"`
}

func (m *uiManager) analysisStatus() uiAnalysisStatus {
	lib := m.sessionLibrary()
	return uiAnalysisStatus{On: lib.Analysis.On, Analyzed: lib.Totals.Analyzed, Sessions: lib.Totals.Sessions, Pending: lib.Totals.Pending,
		Needed: setupMinSessions, PerHour: lib.Analysis.PerHour, SetupDone: SetupDone(), Paused: m.paused(), CatchUp: m.catchingUp(), Progress: m.analysisProgress()}
}

func (s *uiServer) analysisStatusH(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.analysisStatus())
}

// uiAnalysisCounts reads the stored index and counts the sessions with something to analyse: how many are
// analysed and up to date, how many wait, and how many there are in all. It needs no running manager, so a
// second process (the terminal curator) can say how far the first one has got.
func uiAnalysisCounts() (analysed, pending, total int) {
	for _, raw := range uiDB().all("session") {
		var e uiIndexed
		if json.Unmarshal(raw, &e) != nil || e.ID == "" || e.Turns == 0 || e.AnaState == "skipped" {
			continue
		}
		total++
		switch {
		case !uiNeedsAnalysis(&e):
			analysed++
		case e.AnaState != "dead":
			pending++
		}
	}
	return analysed, pending, total
}

// uiAnalysisRunningLine is what a second request to analyse says while analysis is already going.
func uiAnalysisRunningLine(analysed, pending, total int) string {
	if total == 0 {
		return "Session analysis is on. There are no sessions to analyse yet."
	}
	if pending == 0 {
		return fmt.Sprintf("Session analysis is up to date: all %d sessions are analysed. Nothing to redo.", total)
	}
	return fmt.Sprintf("Session analysis is already running: %d of %d sessions analysed, %d waiting. Analysed sessions are not analysed again unless they change.", analysed, total, pending)
}

// uiAnalysisNotice is the answer to a request to turn analysis on or to lift its limits when that is already
// so. It is empty when the request changes something.
func uiAnalysisNotice(onReq, catchReq *bool, wasOn, wasCatch bool, analysed, pending, total int) string {
	if (onReq != nil && *onReq && wasOn && (catchReq == nil || !*catchReq || wasCatch)) ||
		(onReq == nil && catchReq != nil && *catchReq && wasCatch) {
		return uiAnalysisRunningLine(analysed, pending, total)
	}
	return ""
}
