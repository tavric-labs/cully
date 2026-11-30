package cully

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The manager side of eval quality: gathering cases and history from the database, the retire and
// restore state, the budget, and the suite runner. Retiring never deletes or edits a case; it writes a
// small record that keeps the case out of runs, and removing the record is the undo.

type uiEvalRetired struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason,omitempty"`
}

func uiEvalRetiredSet() map[string]bool {
	out := map[string]bool{}
	for _, raw := range uiDB().all("evalretire") {
		var r struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(raw, &r)
		if r.ID != "" {
			out[r.ID] = true
		}
	}
	return out
}

func uiEvalBudgetGet() uiEvalBudget {
	b := uiEvalBudgetDefault()
	uiDB().get("evalbudget", "cfg", &b)
	return uiEvalBudgetClean(b)
}

func uiEvalBudgetClean(b uiEvalBudget) uiEvalBudget {
	if b.MaxPerSuite < 0 || b.MaxPerSuite > 100000 {
		b.MaxPerSuite = uiEvalBudgetDefault().MaxPerSuite
	}
	if b.DailyCap < 0 || b.DailyCap > 100000 {
		b.DailyCap = uiEvalBudgetDefault().DailyCap
	}
	if b.SamplePct < 0 || b.SamplePct > 100 {
		b.SamplePct = 20
	}
	if b.DefaultK < 1 {
		b.DefaultK = 1
	}
	if b.DefaultK > uiEvalMaxK {
		b.DefaultK = uiEvalMaxK
	}
	return b
}

// evalSpent is what eval runs cost in the last 24 hours, in list-price dollars.
func (m *uiManager) evalSpent(now time.Time) float64 {
	sum := 0.0
	for _, r := range m.evalRunList() {
		if now.Sub(r.Started) < 24*time.Hour {
			sum += r.Cost
		}
	}
	return sum
}

// evalQuality builds the report from everything stored.
func (m *uiManager) evalQuality(now time.Time) uiEvalQuality {
	var cases []uiQCase
	outcomes := map[string][]uiQOutcome{}
	for _, c := range m.listEvals() {
		cases = append(cases, uiQCase{ID: c.ID, Source: "session", Title: c.Task, Checks: c.Criteria, Folder: c.Folder, Cwd: c.Cwd, Files: c.Observed.Files, Created: c.Created})
	}
	for _, r := range m.evalRunList() {
		outcomes[r.EvalID] = append(outcomes[r.EvalID], uiQOutcome{At: r.Started, Status: r.Status, Commit: r.Commit, Cost: r.Cost, Judged: r.Judged, Batch: r.Batch, Attempt: r.Attempt})
	}
	// Runs still going have no verdict yet.
	for id, rs := range outcomes {
		keep := rs[:0]
		for _, r := range rs {
			if r.Status != "running" && r.Status != "judging" {
				keep = append(keep, r)
			}
		}
		outcomes[id] = keep
	}
	for _, id := range m.identityList() {
		if id.Approved == false && id.Archived {
			continue
		}
		e := m.readAgentEvals(id.ID)
		for _, c := range e.Cases {
			if !c.Approved {
				continue
			}
			cases = append(cases, uiQCase{ID: c.ID, Source: "agent", AgentID: id.ID, Title: id.Name + ": " + c.Task, Checks: c.Checks, Folder: id.Folder, Cwd: id.Folder})
		}
		for _, run := range e.Runs {
			for _, res := range run.Results {
				outcomes[res.CaseID] = append(outcomes[res.CaseID], uiQOutcome{At: res.At, Status: res.Status, Commit: run.Version, Batch: run.ID})
			}
		}
	}
	// "partial" counts as not passing, the same as the judge's own wording.
	q := uiEvalAnalyse(cases, outcomes, uiEvalRetiredSet(), now, nil, uiEvalBudgetGet(), m.evalSpent(now))
	folders := map[string]string{}
	for _, c := range cases {
		folders[c.ID] = c.Cwd
	}
	for i := range q.Cases {
		cq := &q.Cases[i]
		for idx, text := range cq.Checks {
			if _, isExec, err := uiParseCheck(text); isExec && err == nil {
				cq.Executable++
			} else if cq.Source == "session" {
				if sug, ok := uiEvalSuggestCheck(text, folders[cq.ID]); ok {
					cq.Suggest = append(cq.Suggest, uiEvalSuggest{Index: idx, Check: text, Suggested: sug})
				}
			}
		}
	}
	return q
}

func (m *uiManager) evalKnown(id string) bool {
	for _, c := range m.evalQuality(time.Now()).Cases {
		if c.ID == id {
			return true
		}
	}
	return false
}

// evalRetire hides cases from runs. ids must be known cases; nothing is removed.
func (m *uiManager) evalRetire(ids []string, reason string, restore bool) (int, error) {
	if len(ids) == 0 || len(ids) > 200 {
		return 0, errors.New("name between 1 and 200 cases")
	}
	known := map[string]bool{}
	for _, c := range m.evalQuality(time.Now()).Cases {
		known[c.ID] = true
	}
	n := 0
	for _, id := range ids {
		if !known[id] {
			return n, errors.New("no such eval case: " + uiClipWords(id, 40))
		}
	}
	for _, id := range ids {
		if restore {
			uiDB().del("evalretire", id)
		} else {
			uiDB().put("evalretire", id, struct {
				ID string `json:"id"`
				uiEvalRetired
			}{id, uiEvalRetired{At: time.Now().UTC(), Reason: uiClipWords(reason, 200)}})
		}
		n++
	}
	return n, nil
}

// evalWait blocks until a run has a verdict or the timeout passes.
func (m *uiManager) evalWait(runID string) {
	deadline := time.Now().Add(uiEvalRunTimeout + 2*time.Minute)
	for time.Now().Before(deadline) {
		for _, r := range m.evalRunList() {
			if r.ID == runID && r.Status != "running" && r.Status != "judging" {
				return
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
}

var errEvalCap = errors.New("the daily eval cap is reached; raise it in the budget or wait")

// evalRunRepeated starts k runs of one case, one after another, so pass^k can be read. The first run
// starts before this returns; the rest follow in the background and stop if the daily cap is reached.
func (m *uiManager) evalRunRepeated(id string, k int) (uiEvalRun, error) {
	if k < 1 {
		k = 1
	}
	if k > uiEvalMaxK {
		k = uiEvalMaxK
	}
	if b := uiEvalBudgetGet(); b.DailyCap > 0 && m.evalSpent(time.Now()) >= b.DailyCap {
		return uiEvalRun{}, errEvalCap
	}
	batch := ""
	if k > 1 {
		batch = uiNewID()
	}
	run, err := m.runEvalAttempt(id, batch, 1)
	if err != nil || k == 1 {
		return run, err
	}
	m.bg.Add(1)
	go func() {
		defer m.bg.Done()
		m.evalWait(run.ID)
		for i := 2; i <= k; i++ {
			if b := uiEvalBudgetGet(); b.DailyCap > 0 && m.evalSpent(time.Now()) >= b.DailyCap {
				return
			}
			next, err := m.runEvalAttempt(id, batch, i)
			if err != nil {
				return
			}
			m.evalWait(next.ID)
		}
	}()
	return run, nil
}

type uiEvalSuiteLast struct {
	Started time.Time `json:"started"`
	Planned int       `json:"planned"`
	Done    int       `json:"done"`
	Stopped string    `json:"stopped,omitempty"`
	Active  bool      `json:"active"`
}

// evalSuiteRun runs the plan in the background, one case at a time, and stops when the daily cap is hit.
func (m *uiManager) evalSuiteRun(k int) (uiEvalPlan, error) {
	var last uiEvalSuiteLast
	if uiDB().get("evalsuite", "last", &last) && last.Active && time.Since(last.Started) < 6*time.Hour {
		return uiEvalPlan{}, errors.New("a suite run is already going")
	}
	now := time.Now()
	plan := uiEvalMakePlan(m.evalQuality(now), uiEvalBudgetGet(), m.evalSpent(now), k, now)
	if plan.Run == 0 {
		return plan, errors.New("nothing to run: every case is retired, stale, saturated or over budget")
	}
	last = uiEvalSuiteLast{Started: now.UTC(), Planned: plan.Run, Active: true}
	uiDB().put("evalsuite", "last", last)
	m.bg.Add(1)
	go func() {
		defer m.bg.Done()
		for _, it := range plan.Items {
			if it.Action != "run" {
				continue
			}
			if b := uiEvalBudgetGet(); b.DailyCap > 0 && m.evalSpent(time.Now()) >= b.DailyCap {
				last.Stopped = "daily cap reached"
				break
			}
			batch := ""
			if plan.K > 1 {
				batch = uiNewID()
			}
			for i := 1; i <= plan.K; i++ {
				r, err := m.runEvalAttempt(it.ID, batch, i)
				if err != nil {
					last.Stopped = uiClipWords(err.Error(), 120)
					break
				}
				m.evalWait(r.ID)
			}
			last.Done++
			uiDB().put("evalsuite", "last", last)
		}
		last.Active = false
		uiDB().put("evalsuite", "last", last)
	}()
	return plan, nil
}

// ---- HTTP ----

func (s *uiServer) evalQualityGet(w http.ResponseWriter, r *http.Request) {
	q := s.m.evalQuality(time.Now())
	var last uiEvalSuiteLast
	uiDB().get("evalsuite", "last", &last)
	uiJSON(w, http.StatusOK, struct {
		uiEvalQuality
		LastSuite uiEvalSuiteLast `json:"lastSuite"`
	}{q, last})
}

func (s *uiServer) evalPlanGet(w http.ResponseWriter, r *http.Request) {
	k, _ := strconv.Atoi(r.URL.Query().Get("k"))
	now := time.Now()
	uiJSON(w, http.StatusOK, uiEvalMakePlan(s.m.evalQuality(now), uiEvalBudgetGet(), s.m.evalSpent(now), k, now))
}

func (s *uiServer) evalSuiteStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		K int `json:"k"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	plan, err := s.m.evalSuiteRun(body.K)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusAccepted, plan)
}

func (s *uiServer) evalBudgetSet(w http.ResponseWriter, r *http.Request) {
	b := uiEvalBudgetGet()
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&b); err != nil {
		uiError(w, http.StatusBadRequest, "invalid budget")
		return
	}
	if b.MaxPerSuite < 0 || b.DailyCap < 0 || b.SamplePct < 0 || b.SamplePct > 100 || b.DefaultK < 1 || b.DefaultK > uiEvalMaxK {
		uiError(w, http.StatusBadRequest, "caps cannot be negative, the sample is 0 to 100 percent and repeats are 1 to "+strconv.Itoa(uiEvalMaxK))
		return
	}
	uiDB().put("evalbudget", "cfg", b)
	uiJSON(w, http.StatusOK, b)
}

func (s *uiServer) evalRetirePost(restore bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			IDs    []string `json:"ids"`
			Reason string   `json:"reason"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
			uiError(w, http.StatusBadRequest, "invalid request")
			return
		}
		n, err := s.m.evalRetire(body.IDs, strings.TrimSpace(body.Reason), restore)
		if err != nil {
			uiError(w, http.StatusBadRequest, err.Error())
			return
		}
		uiJSON(w, http.StatusOK, map[string]int{"changed": n})
	}
}
