package cully

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The session library: a record of every past Claude session on this machine,
// kept in one file in the user's Cully folder. Facts (time worked, turns, files
// changed, checks run) are counted from the transcript and are free. A title,
// a description and "what to do differently" come from the user's own Claude
// and are only produced when the user turns analysis on. Conversation text is
// never written to the index.

const (
	uiIdleGap               = 10 * time.Minute // a longer break between records is not working time
	uiAnalyzePerHour        = 30
	uiAnalyzeMaxTries       = 3
	uiIndexTick             = 2 * time.Minute
	uiAnalysisMissingSource = "the session transcript is missing"
)

type uiSessionFacts struct {
	Turns     int    `json:"turns"`
	Tools     int    `json:"tools"`
	Edits     int    `json:"edits"`
	Checks    int    `json:"checks"`
	Errors    int    `json:"errors"`
	Files     int    `json:"files"`
	FocusFile string `json:"-"`
	ActiveSec int    `json:"activeSec"`
	// ToolNames counts calls per tool, kept for the eight most used.
	ToolNames map[string]int `json:"toolNames,omitempty"`
	// MCPCalls counts calls per MCP server (all of them, not only the top eight tools).
	MCPCalls map[string]int `json:"mcpCalls,omitempty"`
	// Signs of a session going wrong.
	MaxRepeat     int    `json:"maxRepeat,omitempty"`     // biggest loop count: identical calls in a row, or A,B cycles
	LoopKind      string `json:"loopKind,omitempty"`      // "repeat" or "alternate"; empty in older entries
	LoopLabel     string `json:"loopLabel,omitempty"`     // fingerprint label of the loop behind MaxRepeat
	MaxFailRepeat int    `json:"maxFailRepeat,omitempty"` // most times one identical call failed
	Unverified    bool   `json:"unverified,omitempty"`    // files changed and no test run after the last change
}

// uiFactsVersion is raised when the counting changes, so older entries are counted again.
const uiFactsVersion = 7

// uiAnalysisVersion is raised when the analysis prompt changes, so older summaries are written again.
const uiAnalysisVersion = 3

type uiScanState struct {
	loop       uiLoopWindow
	ids        map[string]string
	fails      map[string]int
	sinceCheck bool
}

// uiDigest is what the model sees about one session. It lives in memory only.
type uiDigest struct {
	First, LatestRequest, Last, PreviousReply string
	Files                                     []string
	Turns                                     []uiDigestTurn // every request, in order, with the agent's closing reply to it
	Tail                                      uiEnding       // how the record ends, for the outcome
}

// uiDigestTurn is one request the owner made and the last thing the agent said before the next request.
type uiDigestTurn struct{ Request, Reply string }

const uiDigestMaxTurns = 40

func (d *uiDigest) request(text string) {
	if !d.noteRequest(text) {
		return // an interruption or a harness echo, not something the owner asked
	}
	text = strings.TrimSpace(uiScrub(text, nil)) // before the line breaks are lost, so .env lines are still lines
	if text == "" {
		return
	}
	if d.First == "" {
		d.First = uiClipWords(text, 1400)
	}
	d.LatestRequest = uiClipWords(text, 1000)
	d.Turns = append(d.Turns, uiDigestTurn{Request: uiClipWords(text, 300)})
}

func (d *uiDigest) reply(text string) {
	d.noteReply(text)
	if text = strings.TrimSpace(uiScrub(text, nil)); text != "" {
		d.PreviousReply, d.Last = d.Last, uiClipWords(text, 1600)
		if n := len(d.Turns); n > 0 {
			d.Turns[n-1].Reply = uiClipWords(text, 240)
		}
	}
}

type uiIndexed struct {
	ID          string    `json:"id"`
	Agent       string    `json:"agent"`
	Cwd         string    `json:"cwd"`
	Name        string    `json:"name"`
	Branch      string    `json:"branch,omitempty"`
	File        string    `json:"file,omitempty"` // the harness's own transcript; not sent to the page
	Origin      string    `json:"origin,omitempty"`
	Started     time.Time `json:"started"`
	Updated     time.Time `json:"updated"`
	Mod         int64     `json:"mod"`
	Title       string    `json:"title,omitempty"`
	Description string    `json:"description,omitempty"`
	Different   string    `json:"different,omitempty"`
	Analyzed    time.Time `json:"analyzed,omitempty"`
	Source      string    `json:"source"` // "facts" or "ai"
	FactsV      int       `json:"factsV"`
	Tries       int       `json:"tries,omitempty"`
	AnalysisV   int       `json:"analysisV,omitempty"`
	// Health, judged by the model when it names the session.
	Completed string          `json:"completed,omitempty"` // yes, partly, no or unclear
	OnTask    string          `json:"onTask,omitempty"`    // yes or drifted
	Drift     string          `json:"drift,omitempty"`
	Task      string          `json:"task,omitempty"`     // the original goal in one plain sentence
	Criteria  []string        `json:"criteria,omitempty"` // how to tell it was done
	Steps     []uiSessionStep `json:"steps,omitempty"`    // the separate jobs the session covered, each with its own story
	EvalAt    time.Time       `json:"evalAt,omitempty"`   // an eval case was made from this session
	Health    int             `json:"health"`             // 0 to 100, worked out when listed
	Signals   []string        `json:"signals,omitempty"`  // plain-language reasons it lost points
	Synced    bool            `json:"synced"`             // saved to the Cully MCP too; reserved for the memory-mode reconcile
	// How it ended, counted from the record (see uiClassifyOutcome) and shown with the facts behind it.
	State      string   `json:"state,omitempty"`      // done, partly, failed, stuck, limit, abandoned, running, empty or unclear
	Confidence string   `json:"confidence,omitempty"` // high, medium or low
	Evidence   []string `json:"evidence,omitempty"`   // the signals that decided State; fixed phrases, never conversation text
	// The worker's bookkeeping.
	AnaKey      string    `json:"anaKey,omitempty"`      // facts key the analysis was made for; a change means analyse again
	EndKey      string    `json:"endKey,omitempty"`      // how the record ends (state and evidence), part of the facts key
	AnaFamily   string    `json:"anaFamily,omitempty"`   // groups resumed and forked copies of one conversation
	AnaState    string    `json:"anaState,omitempty"`    // "", retry, dead or skipped
	AnaErr      string    `json:"anaErr,omitempty"`      // why the last try failed, or why it was skipped
	NextTry     time.Time `json:"nextTry,omitempty"`     // not before this after a failure
	TokensUsed  int       `json:"tokensUsed,omitempty"`  // estimated tokens the analysis cost
	DupOf       string    `json:"dupOf,omitempty"`       // analysis copied from this identical session; no model call
	Provisional bool      `json:"provisional,omitempty"` // made while the session was still in use
	uiSessionFacts
}

type uiIndexFile struct {
	Analyze bool `json:"analyze"`
	// CatchUp lifts the hourly limit and the token budgets for background analysis until the backlog is done.
	CatchUp    bool      `json:"catchUp,omitempty"`
	AutoScout  bool      `json:"autoScout"`
	LastScout  time.Time `json:"lastScout,omitempty"`
	LastDigest time.Time `json:"lastDigest,omitempty"`
	// Estimated tokens spent on analysis today, and the daily cap (0 means the default).
	BudgetDay   string `json:"budgetDay,omitempty"`
	BudgetUsed  int    `json:"budgetUsed,omitempty"`
	DailyTokens int    `json:"dailyTokens,omitempty"`
	// When Cully last looked for repeated work, and how many named sessions it had then.
	LastAgentCheck  time.Time             `json:"lastAgentCheck,omitempty"`
	AgentCheckBased int                   `json:"agentCheckBased,omitempty"`
	LastJobCheck    time.Time             `json:"lastJobCheck,omitempty"`
	JobCheckBased   int                   `json:"jobCheckBased,omitempty"`
	LastRulesCheck  time.Time             `json:"lastRulesCheck,omitempty"`
	RulesBased      int                   `json:"rulesBased,omitempty"`
	Sessions        map[string]*uiIndexed `json:"sessions"`
}

type uiFolderStat struct {
	Cwd       string    `json:"cwd"`
	Name      string    `json:"name"`
	Count     int       `json:"count"`
	ActiveSec int       `json:"activeSec"`
	Last      time.Time `json:"last"`
}

type uiLibrary struct {
	Notice   string         `json:"notice,omitempty"` // set when a request changed nothing, and why
	Sessions []uiIndexed    `json:"sessions"`
	Folders  []uiFolderStat `json:"folders"`
	Totals   struct {
		Sessions  int `json:"sessions"`
		ActiveSec int `json:"activeSec"`
		Analyzed  int `json:"analyzed"`
		Pending   int `json:"pending"`
		Open      int `json:"open"`    // pending only because they are still in use; analysed once idle
		Failed    int `json:"failed"`  // tried and could not be analysed
		Skipped   int `json:"skipped"` // no available transcript or recorded request
	} `json:"totals"`
	Analysis struct {
		On      bool `json:"on"`
		PerHour int  `json:"perHour"`
		Budget  struct {
			Day   string `json:"day"`
			Used  int    `json:"used"`  // estimated tokens today
			Limit int    `json:"limit"` // daily cap
		} `json:"budget"`
		Scout     bool      `json:"scout"`
		LastScout time.Time `json:"lastScout,omitempty"`
	} `json:"analysis"`
}

func (m *uiManager) loadIndexLocked() {
	if m.index != nil {
		return
	}
	m.index = &uiIndexFile{Sessions: map[string]*uiIndexed{}}
	m.idxWritten = map[string]string{}
	db := uiDB()
	var meta uiIndexFile
	if db.get("index", "meta", &meta) {
		meta.Sessions = m.index.Sessions
		m.index = &meta
	}
	for _, raw := range db.all("session") {
		var e uiIndexed
		if json.Unmarshal(raw, &e) == nil && e.ID != "" {
			m.index.Sessions[e.ID] = &e
			m.idxWritten[e.ID] = string(raw)
		}
	}
	for _, e := range m.index.Sessions {
		uiMigrateAnalysis(e)
	}
}

// saveIndexLocked writes the settings and only the sessions that changed since they were last written.
func (m *uiManager) saveIndexLocked() {
	m.libCache.Stale() // the library and the setup tally are built from the index
	m.setupCache.Stale()
	db := uiDB()
	meta := *m.index
	meta.Sessions = nil
	db.put("index", "meta", meta)
	for id, e := range m.index.Sessions {
		b, err := json.Marshal(e)
		if err != nil {
			continue
		}
		if m.idxWritten[id] != string(b) {
			db.put("session", id, e)
			m.idxWritten[id] = string(b)
		}
	}
}

type uiTBlock struct {
	Type      string         `json:"type"`
	Text      string         `json:"text"`
	Name      string         `json:"name"`
	Input     map[string]any `json:"input"`
	IsError   bool           `json:"is_error"`
	ToolUseID string         `json:"tool_use_id"`
	ID        string         `json:"id"`
}

type uiTRec struct {
	Type           string `json:"type"`
	Timestamp      string `json:"timestamp"`
	Sidechain      bool   `json:"isSidechain"`
	Meta           bool   `json:"isMeta"`
	CompactSummary bool   `json:"isCompactSummary"`
	Message        struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// scanTranscript reads a whole transcript once, line by line.
func scanTranscript(path string, withDigest bool, capture ...*uiSessionActivity) (uiSessionFacts, uiDigest, bool) {
	f, err := os.Open(path)
	if err != nil {
		return uiSessionFacts{}, uiDigest{}, false
	}
	defer f.Close()
	var facts uiSessionFacts
	activity := uiActivityCapture(capture)
	var dg uiDigest
	files := map[string]struct{}{}
	st := &uiScanState{ids: map[string]string{}, fails: map[string]int{}}
	var prev time.Time
	r := bufio.NewReaderSize(f, 256<<10)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			var rec uiTRec
			if json.Unmarshal(line, &rec) == nil && !rec.Sidechain {
				if t := uiParseTime(rec.Timestamp); !t.IsZero() {
					if !prev.IsZero() && t.After(prev) && t.Sub(prev) <= uiIdleGap {
						facts.ActiveSec += int(t.Sub(prev).Seconds())
					}
					prev = t
				}
				uiScanRecord(rec, &facts, &dg, files, withDigest, st, activity)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return facts, dg, false
			}
			break
		}
	}
	activity.setFiles(files)
	facts.Files = len(files)
	facts.FocusFile = uiFocusFile(files)
	facts.Unverified = facts.Edits > 0 && st.sinceCheck
	if withDigest {
		for p := range files {
			dg.Files = append(dg.Files, p)
		}
		sort.Strings(dg.Files)
		if len(dg.Files) > 15 {
			dg.Files = dg.Files[:15]
		}
	}
	return facts, dg, true
}

func uiScanRecord(rec uiTRec, facts *uiSessionFacts, dg *uiDigest, files map[string]struct{}, withDigest bool, st *uiScanState, activity *uiSessionActivity) {
	var text string
	var blocks []uiTBlock
	if json.Unmarshal(rec.Message.Content, &text) != nil {
		_ = json.Unmarshal(rec.Message.Content, &blocks)
	}
	switch rec.Type {
	case "user":
		if text != "" && !rec.Meta && !rec.CompactSummary {
			if withDigest {
				dg.request(text)
			}
			if !uiSyntheticPrompt(text) {
				facts.Turns++
			}
			return
		}
		hasText, hasResult := false, false
		var firstText string
		for _, b := range blocks {
			switch b.Type {
			case "text":
				hasText = true
				if firstText == "" {
					firstText = b.Text
				}
			case "tool_result":
				hasResult = true
				dg.noteResult(b.ToolUseID, b.IsError, true)
				activity.result(b.ToolUseID, b.IsError)
				st.loop.result(b.ToolUseID, b.IsError)
				if b.IsError {
					facts.Errors++
					if h, ok := st.ids[b.ToolUseID]; ok {
						st.fails[h]++
						if st.fails[h] > facts.MaxFailRepeat {
							facts.MaxFailRepeat = st.fails[h]
						}
					}
				}
			}
		}
		if hasText && !hasResult && !rec.Meta && !rec.CompactSummary {
			if withDigest {
				dg.request(firstText)
			}
			if !uiSyntheticPrompt(firstText) {
				facts.Turns++
			}
		}
	case "assistant":
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if withDigest {
					dg.reply(b.Text)
				}
			case "tool_use":
				facts.Tools++
				if facts.ToolNames == nil {
					facts.ToolNames = map[string]int{}
				}
				facts.ToolNames[b.Name]++
				facts.noteMCP(uiMCPServerOfTool(b.Name))
				activity.call(b.ID, b.Name, rec.Timestamp, uiPrettyParams(b.Input))
				dg.noteCall(b.ID, uiCallKindClaude(b.Name, b.Input))
				in, _ := json.Marshal(b.Input)
				hash := b.Name + string(in)
				st.loop.note(facts, b.ID, b.Name, string(in))
				if b.ID != "" {
					st.ids[b.ID] = hash
				}
				switch b.Name {
				case "Edit", "Write", "MultiEdit", "NotebookEdit":
					facts.Edits++
					activity.classify("edit")
					st.sinceCheck = true
					if p, ok := b.Input["file_path"].(string); ok {
						files[p] = struct{}{}
					}
				case "Bash":
					if cmd, ok := b.Input["command"].(string); ok && uiCheckCommand.MatchString(cmd) {
						facts.Checks++
						activity.classify("verification")
						st.sinceCheck = false
					}
				}
			}
		}
	}
}

func uiTopTools(in map[string]int, n int) map[string]int {
	if len(in) <= n {
		return in
	}
	type kv struct {
		k string
		v int
	}
	var all []kv
	for k, v := range in {
		all = append(all, kv{k, v})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].v > all[j].v || (all[i].v == all[j].v && all[i].k < all[j].k) })
	out := map[string]int{}
	for _, x := range all[:n] {
		out[x.k] = x.v
	}
	return out
}

func uiSessionFactsOf(path string) (uiSessionFacts, bool) {
	f, _, ok := scanTranscript(path, false)
	return f, ok
}

// indexSessions adds facts for sessions that are new or changed, up to max per call.
func (m *uiManager) indexSessions(max int) {
	done := 0
	for _, agent := range []string{"claude", "codex", "cursor"} {
		for _, f := range uiHistoryFiles(agent) {
			if done >= max {
				return
			}
			if _, changed := m.indexSession(agent, f); changed {
				done++
			}
		}
	}
}

// indexSession refreshes one known transcript. A request for a specific ID
// uses this directly so it also works outside the recent indexing window.
func (m *uiManager) indexSession(agent string, f uiHistFile) (uiIndexed, bool) {
	id := uiSessionIDFromFile(f.path)
	m.idxMu.Lock()
	m.loadIndexLocked()
	cur := m.index.Sessions[id]
	if cur != nil && cur.File == f.path && cur.Mod == f.mod.UnixNano() && cur.FactsV == uiFactsVersion && cur.AnaErr != uiAnalysisMissingSource {
		e := *cur
		m.idxMu.Unlock()
		return e, false
	}
	m.idxMu.Unlock()

	var s uiPastSession
	var ok bool
	switch agent {
	case "claude":
		s, ok = uiClaudeSession(f)
	case "cursor":
		s, ok = uiCursorSession(f)
	default:
		s, ok = uiCodexSession(f)
	}
	if !ok || s.ID != id || uiHidden(s.Cwd, m.cfg.HideSessionsIn) || uiHidden(s.Cwd, []string{uiWorktreesDir()}) {
		return uiIndexed{}, false
	}
	facts, dg, ok := uiScanAgent(agent, f.path, true)
	if !ok {
		return uiIndexed{}, false
	}
	facts.ToolNames = uiTopTools(facts.ToolNames, 8)
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	e := m.index.Sessions[id]
	if e == nil {
		e = &uiIndexed{ID: id, Agent: agent, Source: "facts"}
		m.index.Sessions[id] = e
	} else if e.File == f.path && e.Mod > f.mod.UnixNano() {
		return *e, false
	}
	if e.Mod != f.mod.UnixNano() && e.Source == "ai" {
		e.Synced = false
	}
	e.Agent, e.File = agent, f.path
	e.Cwd, e.Name, e.Branch, e.Started, e.Updated, e.Mod = s.Cwd, filepath.Base(s.Cwd), s.Branch, s.Started, s.Updated, f.mod.UnixNano()
	e.Origin = s.Origin
	if e.AnaErr == uiAnalysisMissingSource {
		e.Tries, e.AnaState, e.AnaErr, e.NextTry = 0, "", "", time.Time{}
	}
	prevCounts, prevEnd := uiCountsKey(*e), e.EndKey
	e.uiSessionFacts, e.FactsV = facts, uiFactsVersion
	// The outcome is counted from the record at no cost; the model only refines it when the facts leave it open.
	oc := uiClassifyOutcome(agent, facts, dg.Tail, -1)
	e.EndKey = uiEndKey(oc)
	if prevEnd == "" && e.Source == "ai" && e.AnaKey == uiKeyOf(prevCounts, "") && uiCountsKey(*e) == prevCounts {
		e.AnaKey = uiFactsKey(*e) // an analysis from before the end key existed is still the same analysis
	}
	if key := uiFactsKey(*e); e.State == "" || e.AnaKey != key || e.Source != "ai" {
		e.State, e.Confidence, e.Evidence = oc.State, oc.Confidence, oc.Evidence
		if e.AnaKey != key {
			e.Tries, e.AnaState, e.AnaErr, e.NextTry = 0, "", "", time.Time{}
		}
	}
	if e.Source != "ai" {
		e.Title = m.cfg.Tokens.redact(redactSecrets(firstNonEmpty(s.Title, uiFactsTitle(e.Name, facts))))
		e.Description = uiFactsDescription(agent, facts)
	}
	m.saveIndexLocked()
	return *e, true
}

func uiFactsTitle(folder string, f uiSessionFacts) string {
	switch {
	case f.Turns == 0 && f.Tools == 0:
		return "Empty session"
	case f.FocusFile != "":
		return "Edits to " + f.FocusFile
	case f.Checks > 0 && f.Edits == 0:
		return "Checks in " + folder
	default:
		return ""
	}
}

func uiFactsDescription(agent string, f uiSessionFacts) string {
	if f.Turns == 0 && f.Tools == 0 {
		return ""
	}
	s := uiHarnessName(agent) + " recorded " + uiItoa(f.Turns) + " requests, " + uiItoa(f.Tools) + " tool calls, and " + uiItoa(f.Checks) + " verification calls."
	if f.Unverified {
		s += " No verification call was recorded after the last edit."
	}
	return s
}

func (m *uiManager) sessionLibrary() uiLibrary {
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	var lib uiLibrary
	lib.Sessions = []uiIndexed{}
	lib.Folders = []uiFolderStat{}
	byDir := map[string]*uiFolderStat{}
	for _, e := range m.index.Sessions {
		if uiHidden(e.Cwd, m.cfg.HideSessionsIn) || uiIsCullyCall(e) {
			continue
		}
		v := uiSessionView(*e)
		lib.Sessions = append(lib.Sessions, v)
		lib.Totals.Sessions++
		lib.Totals.ActiveSec += e.ActiveSec
		switch {
		case e.AnaState == "skipped":
			lib.Totals.Skipped++
		case uiAnalysisCurrent(e):
			lib.Totals.Analyzed++
		case e.AnaState == "dead":
			lib.Totals.Failed++
		case e.Turns > 0:
			lib.Totals.Pending++
			if time.Since(e.Updated) < uiOpenWindow {
				lib.Totals.Open++
			}
		}
		fs := byDir[e.Cwd]
		if fs == nil {
			fs = &uiFolderStat{Cwd: e.Cwd, Name: e.Name}
			byDir[e.Cwd] = fs
		}
		fs.Count++
		fs.ActiveSec += e.ActiveSec
		if e.Updated.After(fs.Last) {
			fs.Last = e.Updated
		}
	}
	sort.Slice(lib.Sessions, func(i, j int) bool { return lib.Sessions[i].Updated.After(lib.Sessions[j].Updated) })
	for _, fs := range byDir {
		lib.Folders = append(lib.Folders, *fs)
	}
	sort.Slice(lib.Folders, func(i, j int) bool { return lib.Folders[i].ActiveSec > lib.Folders[j].ActiveSec })
	lib.Analysis.On, lib.Analysis.PerHour = m.index.Analyze, uiAnalyzePerHour
	lib.Analysis.Budget.Day, lib.Analysis.Budget.Used, lib.Analysis.Budget.Limit = m.index.BudgetDay, m.budgetUsedLocked(), uiDailyTokenLimit(m.index)
	lib.Analysis.Scout, lib.Analysis.LastScout = m.index.AutoScout, m.index.LastScout
	return lib
}

// catchingUp reports whether background analysis is running without its usual limits.
func (m *uiManager) catchingUp() bool {
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	return m.index.Analyze && m.index.CatchUp
}

// setCatchUp lifts or restores the limits on background analysis.
func (m *uiManager) setCatchUp(on bool) {
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	m.index.CatchUp = on
	m.saveIndexLocked()
}

func (m *uiManager) setAnalysis(on bool) {
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	m.index.Analyze = on
	if !on {
		m.index.CatchUp = false
	}
	m.saveIndexLocked()
}

func uiClipWords(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// uiSessionStep is one job inside a session: what was asked, how it ended and what happened.
type uiSessionStep struct {
	Title  string `json:"title"`
	Status string `json:"status"` // done, partly or open
	Story  string `json:"story"`
}

const uiMaxSessionSteps = 8

type uiVerdict struct {
	Completed, OnTask, Drift, Task string
	Criteria                       []string
	Steps                          []uiSessionStep
}

func uiParseVerdict(out string) uiVerdict {
	var v uiVerdict
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "COMPLETED:"):
			switch w := strings.ToLower(strings.Trim(strings.TrimPrefix(line, "COMPLETED:"), " .")); w {
			case "yes", "partly", "no", "unclear":
				v.Completed = w
			}
		case strings.HasPrefix(line, "ON_TASK:"):
			switch w := strings.ToLower(strings.Trim(strings.TrimPrefix(line, "ON_TASK:"), " .")); w {
			case "yes", "drifted":
				v.OnTask = w
			}
		case strings.HasPrefix(line, "DRIFT:"):
			if d := uiClipWords(strings.TrimPrefix(line, "DRIFT:"), 200); !strings.EqualFold(strings.Trim(d, " ."), "none") {
				v.Drift = d
			}
		case strings.HasPrefix(line, "TASK:"):
			v.Task = uiClipWords(strings.TrimPrefix(line, "TASK:"), 240)
		case strings.HasPrefix(line, "ITEM:"):
			parts := strings.SplitN(strings.TrimPrefix(line, "ITEM:"), "|", 3)
			if len(parts) == 3 && len(v.Steps) < uiMaxSessionSteps {
				st := strings.ToLower(strings.Trim(parts[1], " ."))
				if st != "done" && st != "partly" && st != "open" {
					st = "open"
				}
				if t := uiClipWords(parts[0], 90); t != "" {
					v.Steps = append(v.Steps, uiSessionStep{Title: t, Status: st, Story: uiClipWords(parts[2], 320)})
				}
			}
		case strings.HasPrefix(line, "CHECKS:"):
			for _, c := range strings.Split(strings.TrimPrefix(line, "CHECKS:"), ";") {
				if c = uiClipWords(c, 120); c != "" && len(v.Criteria) < 3 {
					v.Criteria = append(v.Criteria, c)
				}
			}
		}
	}
	return v
}

func uiParseAnalysis(out string) (title, summary, different string, ok bool) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "TITLE:"):
			title = uiClipWords(strings.TrimPrefix(line, "TITLE:"), 80)
		case strings.HasPrefix(line, "SUMMARY:"):
			summary = uiClipWords(strings.TrimPrefix(line, "SUMMARY:"), 1100)
		case strings.HasPrefix(line, "DIFFERENTLY:"):
			different = uiClipWords(strings.TrimPrefix(line, "DIFFERENTLY:"), 200)
		}
	}
	return title, summary, different, title != "" && summary != ""
}

// analyzeNext names one session and returns how many it did. It does nothing while analysis is off or
// paused, within the hourly limit or the day's token budget, for sessions that are still in use, for ones
// waiting out a retry delay, or for ones that gave up (dead letter). Sessions the owner is looking at go
// first, then the newest.
func (m *uiManager) analyzeNext() int {
	if m.paused() {
		return 0
	}
	m.idxMu.Lock()
	m.loadIndexLocked()
	if !m.index.Analyze {
		m.idxMu.Unlock()
		return 0
	}
	m.uiReviveGenericFailuresLocked()
	cut := time.Now().Add(-time.Hour)
	recent := m.analyzedAt[:0]
	for _, t := range m.analyzedAt {
		if t.After(cut) {
			recent = append(recent, t)
		}
	}
	m.analyzedAt = recent
	if !m.index.CatchUp && (len(recent) >= uiAnalyzePerHour || m.budgetUsedLocked() >= uiDailyTokenLimit(m.index)) {
		m.idxMu.Unlock()
		return 0
	}
	var pick *uiIndexed
	pickPrio := false
	skippedMissing := false
	for _, e := range m.index.Sessions {
		if !uiNeedsAnalysis(e) || e.AnaState == "dead" || time.Since(e.Updated) < uiOpenWindow || time.Now().Before(e.NextTry) || uiHidden(e.Cwd, m.cfg.HideSessionsIn) || uiIsCullyCall(e) {
			continue
		}
		prio := m.anaPrio[e.ID]
		if pick == nil || (prio && !pickPrio) || (prio == pickPrio && e.Updated.After(pick.Updated)) {
			if e.File != "" {
				if _, err := os.Stat(e.File); errors.Is(err, os.ErrNotExist) {
					e.AnaState, e.AnaErr, e.NextTry = "skipped", uiAnalysisMissingSource, time.Time{}
					delete(m.anaPrio, e.ID)
					skippedMissing = true
					continue
				}
			}
			pick, pickPrio = e, prio
		}
	}
	if skippedMissing {
		m.saveIndexLocked()
	}
	if pick == nil {
		if m.index.CatchUp { // nothing left to catch up on: the limits apply again
			m.index.CatchUp = false
			m.saveIndexLocked()
		}
		m.idxMu.Unlock()
		return 0
	}
	cp := *pick
	m.idxMu.Unlock()
	return m.analyzeSession(cp, false)
}

// prioritize puts a session the owner has opened at the front of the analysis queue.
func (m *uiManager) prioritize(id string) {
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	if m.anaPrio == nil {
		m.anaPrio = map[string]bool{}
	}
	if len(m.anaPrio) > 64 {
		m.anaPrio = map[string]bool{}
	}
	m.anaPrio[id] = true
}

func uiItoa(n int) string { return strconv.Itoa(n) }

// runIndexer keeps the library up to date for as long as the page's server runs.
func (m *uiManager) indexerTick() { m.backgroundTick(2) }

func (m *uiManager) runIndexer(ctx context.Context) {
	tick := m.indexerTick
	go m.probeOnStart()
	tick()
	t := time.NewTicker(uiIndexTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tick()
		}
	}
}

// summarizeOne names a single session on request, whether or not background
// analysis is on. It is what the Resume dialog uses for a session not named yet.
func (m *uiManager) summarizeOne(id string) (uiIndexed, error) { return m.summarizeOneWith(id, false) }

// summarizeOneWith is summarizeOne with a choice: a session that was analysed and has not changed since is not
// sent to the model again (it costs tokens and returns the same answer) unless force is set.
func (m *uiManager) summarizeOneWith(id string, force bool) (uiIndexed, error) {
	cp, err := m.sessionEntry(id)
	if err != nil {
		return uiIndexed{}, err
	}
	if cp.Turns == 0 {
		return cp, errors.New("this session has nothing to summarize yet")
	}
	if !force && cp.Source == "ai" && cp.Title != "" && !uiNeedsAnalysis(&cp) {
		when := "earlier"
		if !cp.Analyzed.IsZero() {
			when = "on " + cp.Analyzed.Local().Format("2 Jan at 15:04")
		}
		return cp, errors.New("this session was already analysed " + when + " and has not changed since, so it is not analysed again")
	}
	if n, why := m.analyzeSessionWhy(cp, true); n == 0 {
		if why == "" {
			why = "the summary could not be made right now; try again in a few minutes"
		}
		return cp, errors.New(why)
	}
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	if saved := m.index.Sessions[id]; saved != nil {
		return uiSessionView(*saved), nil
	}
	return cp, errors.New("the saved session summary is unavailable")
}

// uiHealthOf scores a session from what happened in it. The signals follow
// what coding-agent harnesses watch for (see "Harness Engineering", arXiv
// 2609.00006): the same call repeated, the same call failing again and again,
// and ending without having verified the changes, plus the judged outcome.
func uiHealthOf(e uiIndexed) (int, []string) {
	score := 100
	var why []string
	lose := func(n int, msg string) {
		score -= n
		why = append(why, msg)
	}
	switch e.Completed {
	case "no":
		lose(35, "Did not finish the job")
	case "partly":
		lose(15, "Only partly finished the job")
	}
	if e.OnTask == "drifted" {
		lose(20, "Drifted from the original task")
	}
	switch {
	case e.MaxRepeat >= uiLoopStuck:
		lose(25, uiLoopText(e.uiSessionFacts))
	case e.MaxRepeat >= uiLoopWarn:
		lose(12, uiLoopText(e.uiSessionFacts))
	}
	if e.MaxFailRepeat >= uiLoopFailStuck {
		lose(15, "The same call failed "+uiItoa(e.MaxFailRepeat)+" times")
	}
	if e.Unverified {
		lose(10, "Changed files and never ran tests afterwards")
	}
	if e.Tools >= 10 && e.Errors*3 > e.Tools {
		lose(10, "A third of its tool calls failed")
	}
	if score < 0 {
		score = 0
	}
	return score, why
}

// uiIsCullyCall reports whether a session is one of Cully's own throwaway calls (a server check, a
// limits check, an advisor question), which it runs from the Claude folder. They have one request and
// no tool use, so they say nothing about your work and are left out of the library.
func uiIsCullyCall(e *uiIndexed) bool {
	return e.Agent == "claude" && e.Turns <= 1 && e.Tools == 0 && filepath.Clean(e.Cwd) == filepath.Clean(ConfigDir())
}
