package cully

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// cullySnapshot bridges analyze → statusline (phase, plan, memos) for ONE
// session. Session/Cwd stamp the file so terminal commands can resolve which
// session they belong to; ctx/cost fields carry the session's own instruments
// so classification never reads another session's context pressure.
type cullySnapshot struct {
	Session            string  `json:"session,omitempty"`
	Cwd                string  `json:"cwd,omitempty"`
	Phase              string  `json:"phase"`
	CostIndex          string  `json:"cost_index"`
	ContextUsedPct     int     `json:"context_used_pct"`
	CtxSize            int64   `json:"ctx_size,omitempty"`
	CtxTokens          int64   `json:"ctx_tokens,omitempty"`
	CostUSD            float64 `json:"cost_usd,omitempty"`
	Model              string  `json:"model,omitempty"`
	TokensOut          int64   `json:"tokens_out,omitempty"`
	LinesAdded         int64   `json:"lines_added,omitempty"`
	LinesRemoved       int64   `json:"lines_removed,omitempty"`
	Rate5hPct          int     `json:"rate_5h_pct"`
	Rate7dPct          int     `json:"rate_7d_pct"`
	Searches           int     `json:"searches"`
	ToolErrors         int     `json:"tool_errors,omitempty"`
	NotFoundErrors     int     `json:"not_found_errors,omitempty"`
	GraphifyGraph      bool    `json:"graphify_graph"`
	ToolTop            string  `json:"tool_top"`
	PlanAnchor         string  `json:"plan_anchor"`
	PlanDeviation      string  `json:"plan_deviation"`
	PendingSuggestions int     `json:"pending_suggestions"`
	AdvisorOK          bool    `json:"advisor_ok"`
	AdvisorAgent       string  `json:"advisor_agent,omitempty"`
	AdvisorHarness     string  `json:"advisor_harness,omitempty"`
	AdvisorAt          string  `json:"advisor_at,omitempty"`
	AdvisorMemory      string  `json:"advisor_memory,omitempty"`
	AdvisorResearch    string  `json:"advisor_research,omitempty"`
	AdvisorPatterns    string  `json:"advisor_patterns,omitempty"`
	AdvisorPrompts     int     `json:"advisor_prompts,omitempty"`
	AdvisorCadence     int     `json:"advisor_cadence,omitempty"`
	AdvisorDiscovery   string  `json:"advisor_discovery,omitempty"`
	AdvisorDiscoveryAt string  `json:"advisor_discovery_at,omitempty"`
	AdvisorFailure     string  `json:"advisor_failure,omitempty"`
	AdvisorDeferred    string  `json:"advisor_deferred,omitempty"`
}

func writeSnapshot(session string, s cullySnapshot) {
	if session == "" {
		return
	}
	s.Session = session
	b, err := json.Marshal(s)
	if err != nil {
		return
	}
	path := sessionSnapshotFile(session)
	// Write to a temp file and rename so concurrent readers never see a
	// truncated snapshot (which would reset advisor state).
	tmp, err := os.CreateTemp(filepath.Dir(path), ".snapshot-*")
	if err != nil {
		logf(session, "snapshot: write failed: %v", err)
		return
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck
	_, writeErr := tmp.Write(b)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		logf(session, "snapshot: write failed: %v", err)
		return
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		logf(session, "snapshot: chmod failed: %v", err)
		return
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		logf(session, "snapshot: rename failed: %v", err)
	}
}

func readSnapshot(session string) cullySnapshot {
	if session == "" {
		return cullySnapshot{CostIndex: costIndex()}
	}
	b, err := os.ReadFile(sessionSnapshotFile(session))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logf(session, "snapshot: read failed, advisor state reset: %v", err)
		}
		return cullySnapshot{CostIndex: costIndex()}
	}
	var s cullySnapshot
	if err := json.Unmarshal(b, &s); err != nil {
		logf(session, "snapshot: corrupt, advisor state reset: %v", err)
		return cullySnapshot{CostIndex: costIndex()}
	}
	if s.CostIndex == "" {
		s.CostIndex = costIndex()
	}
	return s
}

func buildSnapshot(s Signals, prReview, session, cwd string) cullySnapshot {
	phase := detectPhase(s, prReview)
	anchor, deviation := inferPlan(s.RecentPrompts)
	previous := readSnapshot(session)
	return cullySnapshot{
		Session:            session,
		Cwd:                cwd,
		Phase:              string(phase),
		CostIndex:          costIndex(),
		ContextUsedPct:     s.ContextUsedPct,
		CtxSize:            previous.CtxSize,
		CtxTokens:          previous.CtxTokens,
		CostUSD:            previous.CostUSD,
		Model:              previous.Model,
		TokensOut:          previous.TokensOut,
		LinesAdded:         previous.LinesAdded,
		LinesRemoved:       previous.LinesRemoved,
		Rate5hPct:          s.Rate5hPct,
		Rate7dPct:          s.Rate7dPct,
		Searches:           s.Searches,
		ToolErrors:         s.ToolErrors,
		NotFoundErrors:     s.NotFoundErrors,
		GraphifyGraph:      s.GraphifyGraph,
		ToolTop:            topTools(s.ToolHistogram, 3),
		PlanAnchor:         anchor,
		PlanDeviation:      deviation,
		PendingSuggestions: len(readSuggestions(session)),
		AdvisorOK:          previous.AdvisorOK,
		AdvisorAgent:       previous.AdvisorAgent,
		AdvisorHarness:     previous.AdvisorHarness,
		AdvisorAt:          previous.AdvisorAt,
		AdvisorMemory:      previous.AdvisorMemory,
		AdvisorResearch:    previous.AdvisorResearch,
		AdvisorPatterns:    previous.AdvisorPatterns,
		AdvisorPrompts:     previous.AdvisorPrompts,
		AdvisorCadence:     previous.AdvisorCadence,
		AdvisorDiscovery:   previous.AdvisorDiscovery,
		AdvisorDiscoveryAt: previous.AdvisorDiscoveryAt,
		AdvisorFailure:     previous.AdvisorFailure,
		AdvisorDeferred:    previous.AdvisorDeferred,
	}
}

func topTools(h map[string]int, n int) string {
	if len(h) == 0 {
		return "none"
	}
	type kv struct {
		k string
		v int
	}
	ranked := make([]kv, 0, len(h))
	for k, v := range h {
		ranked = append(ranked, kv{k, v})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].v == ranked[j].v {
			return ranked[i].k < ranked[j].k
		}
		return ranked[i].v > ranked[j].v
	})
	if len(ranked) > n {
		ranked = ranked[:n]
	}
	parts := make([]string, len(ranked))
	for i, r := range ranked {
		parts[i] = r.k + ":" + strconv.Itoa(r.v)
	}
	return strings.Join(parts, " ")
}
