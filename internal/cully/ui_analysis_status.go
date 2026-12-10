package cully

import "net/http"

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
