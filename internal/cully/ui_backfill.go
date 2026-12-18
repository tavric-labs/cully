package cully

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Memory backfill. Automatic capture only sees sessions as they are analysed from now on; backfill brings the
// sessions that were analysed before capture existed into memory, so an existing user does not start empty.
// It reuses the analysis already stored in cully.db (a session with no analysis is never analysed here, so no
// new model call is made to read it), goes through the same capture path as the worker (redaction, the pause
// and per-folder opt-out, keyed upsert, unchanged-fingerprint skip), newest work first, and, unless the user sets a token cap, keeps going until every Claude account is out of budget.
// A dry run lists what a run would do and writes nothing. A run can be stopped, and running it again carries on
// where it stopped, because everything already captured is skipped as unchanged.

const (
	uiBackfillDefaultCap = 0    // no limit: a run goes on until memory is complete or every Claude account is out of budget
	uiBackfillMinCap     = 5000 // above one hosted record (about 1,500 plus its text), so a run always makes progress
	uiBackfillMaxCap     = 50000000
	// A hosted capture is one short headless model call; the arguments are only part of what it costs. The embedded
	// service makes no model call, so a local capture counts its text alone.
	uiBackfillHostedCall = 1500
	uiBackfillListMax    = 200 // sessions named in a dry run; the counts cover all of them
	uiBackfillLastKey    = "backfill_last"
)

// Backfill actions for one session.
const (
	uiBfCreate    = "create"    // no record yet
	uiBfUpdate    = "update"    // a record exists and the analysis changed
	uiBfUnchanged = "unchanged" // the record is already up to date
	uiBfSkip      = "skip"      // left out: paused, folder opted out, or nothing to record
)

type uiBackfillItem struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Agent   string    `json:"agent"`
	Folder  string    `json:"folder"` // the folder's name only
	Updated time.Time `json:"updated"`
	Action  string    `json:"action"`
	Tokens  int       `json:"tokens"`
	Reason  string    `json:"reason,omitempty"`
}

type uiBackfillPlan struct {
	Hosted    bool             `json:"hosted"`
	Paused    bool             `json:"paused"`
	Cap       int              `json:"cap"`
	Sessions  int              `json:"sessions"` // analysed sessions found
	Create    int              `json:"create"`
	Update    int              `json:"update"`
	Unchanged int              `json:"unchanged"`
	Skipped   int              `json:"skipped"`
	Tokens    int              `json:"tokens"`    // estimated for everything that would be written
	InCap     int              `json:"inCap"`     // how many of those fit in the cap
	TokensCap int              `json:"tokensCap"` // estimated for those that fit
	Left      int              `json:"left"`      // how many would wait for another run
	Items     []uiBackfillItem `json:"items"`
	Truncated bool             `json:"truncated,omitempty"`
	Note      string           `json:"note,omitempty"`
}

func uiFolderName(cwd string) string {
	if cwd == "" {
		return ""
	}
	return filepath.Base(cwd)
}

// uiBackfillCap returns the token cap for a run; 0 means no cap.
func uiBackfillCap(n int) int {
	if n <= 0 {
		return 0
	}
	if n < uiBackfillMinCap {
		return uiBackfillMinCap
	}
	if n > uiBackfillMaxCap {
		return uiBackfillMaxCap
	}
	return n
}

// uiBackfillEligible says whether a session has finished analysis that capture can record. It is the test the
// memory-sync worker uses, minus the "not yet saved" mark: backfill checks every session against the capture
// ledger instead, so a changed old analysis is noticed.
func uiBackfillEligible(s uiIndexed) bool {
	return s.Source == "ai" && s.Completed != "" && uiAgentSessionRE.MatchString(s.ID) && time.Since(s.Updated) > uiTaskSettle
}

func uiBackfillTokens(argsJSON string, hosted bool) int {
	n := (len(argsJSON) + 3) / 4
	if hosted {
		n += uiBackfillHostedCall
	}
	return n
}

// backfillSessions are the analysed sessions, newest first, so recent work is captured before old work.
func (m *uiManager) backfillSessions() []uiIndexed {
	var all []uiIndexed
	for _, s := range m.sessionLibrary().Sessions {
		if uiBackfillEligible(s) {
			all = append(all, s)
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Updated.After(all[j].Updated) })
	return all
}

// backfillPlan works out, without writing anything, what a run would do.
func (m *uiManager) backfillPlan(capTokens int) uiBackfillPlan {
	capTokens = uiBackfillCap(capTokens)
	hosted := embeddedMemory() == nil
	p := uiBackfillPlan{Hosted: hosted, Paused: uiCaptureSettingsGet().Mode == uiCapturePaused, Cap: capTokens, Items: []uiBackfillItem{}}
	all := m.backfillSessions()
	p.Sessions = len(all)
	spent, full := 0, false
	for _, s := range all {
		it := uiBackfillItem{ID: s.ID, Title: m.cleanOut(firstNonEmpty(firstNonEmpty(s.Title, s.Task), s.ID), 100), Agent: s.Agent, Folder: uiFolderName(s.Cwd), Updated: s.Updated}
		in, id, res := m.capturePrepare(s.Cwd, m.sessionCapture(s))
		switch res {
		case uiCapSkipped:
			it.Action = uiBfSkip
			switch {
			case p.Paused:
				it.Reason = "capture is paused"
			case !uiCaptureAllowed(s.Cwd):
				it.Reason = "folder is left out"
			default:
				it.Reason = "nothing to record"
			}
			p.Skipped++
		case uiCapUnchanged:
			it.Action = uiBfUnchanged
			p.Unchanged++
		default:
			var led uiCaptureLedger
			if uiDB().get("capture", id, &led) {
				it.Action = uiBfUpdate
				p.Update++
			} else {
				it.Action = uiBfCreate
				p.Create++
			}
			args, _ := json.Marshal(in)
			it.Tokens = uiBackfillTokens(string(args), hosted)
			p.Tokens += it.Tokens
			if !full && (capTokens == 0 || spent+it.Tokens <= capTokens) {
				spent += it.Tokens
				p.InCap++
			} else {
				full = true
				p.Left++
			}
		}
		if len(p.Items) < uiBackfillListMax {
			p.Items = append(p.Items, it)
		} else {
			p.Truncated = true
		}
	}
	p.TokensCap = spent
	switch {
	case p.Paused:
		p.Note = "Capture is paused, so a run would write nothing. Resume it in Setup, Your mode, Memory capture."
	case !hosted:
		p.Note = "Memory is embedded on this computer: no model call is made, and the token figure counts the text written."
	default:
		p.Note = "Each record is one short model call through your connected Cully server; the token figure is an estimate."
	}
	return p
}

// ---- the job

const (
	uiBfIdle    = "idle"
	uiBfRunning = "running"
	uiBfDone    = "done"    // everything eligible is captured
	uiBfCapped  = "capped"  // the token cap was reached; run again to continue
	uiBfStopped = "stopped" // stopped by the person, or interrupted by a restart
	uiBfFailed  = "failed"  // memory could not be reached
)

type uiBackfillState struct {
	Status    string    `json:"status"`
	Cap       int       `json:"cap"`
	Total     int       `json:"total"` // records this run set out to write
	Done      int       `json:"done"`
	Created   int       `json:"created"`
	Updated   int       `json:"updated"`
	Unchanged int       `json:"unchanged"`
	Skipped   int       `json:"skipped"`
	Failed    int       `json:"failed"`
	Tokens    int       `json:"tokens"` // estimated, so far
	Left      int       `json:"left"`   // still to do when it ended
	Current   string    `json:"current,omitempty"`
	Message   string    `json:"message,omitempty"`
	Started   time.Time `json:"started,omitzero"`
	Finished  time.Time `json:"finished,omitzero"`
	Hosted    bool      `json:"hosted"`
}

type uiBackfillRT struct {
	mu    sync.Mutex
	st    uiBackfillState
	stop  chan struct{}
	ended chan struct{}
}

var uiBackfillRTs sync.Map // *uiManager -> *uiBackfillRT

func (m *uiManager) backfillRT() *uiBackfillRT {
	if v, ok := uiBackfillRTs.Load(m); ok {
		return v.(*uiBackfillRT)
	}
	rt := &uiBackfillRT{st: uiBackfillState{Status: uiBfIdle}}
	var last uiBackfillState
	if uiDB().get("settings", uiBackfillLastKey, &last) {
		if last.Status == uiBfRunning { // the process ended while it ran
			last.Status, last.Message = uiBfStopped, "Interrupted by a restart. Run it again to carry on."
		}
		rt.st = last
	}
	v, _ := uiBackfillRTs.LoadOrStore(m, rt)
	return v.(*uiBackfillRT)
}

func (rt *uiBackfillRT) snapshot() uiBackfillState {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.st
}

func (rt *uiBackfillRT) update(f func(*uiBackfillState)) {
	rt.mu.Lock()
	f(&rt.st)
	st := rt.st
	rt.mu.Unlock()
	uiDB().put("settings", uiBackfillLastKey, st)
}

var errBackfillBusy = errors.New("a backfill is already running")

// backfillStart begins a run in the background. It returns at once; progress is read from the state.
func (m *uiManager) backfillStart(capTokens int) error {
	capTokens = uiBackfillCap(capTokens)
	rt := m.backfillRT()
	rt.mu.Lock()
	if rt.st.Status == uiBfRunning {
		rt.mu.Unlock()
		return errBackfillBusy
	}
	rt.mu.Unlock()
	if uiCaptureSettingsGet().Mode == uiCapturePaused {
		return errors.New("capture is paused; resume it in Setup, Your mode, Memory capture before a backfill")
	}
	if !uiCullyMCPConnected(m) {
		return errors.New("memory is not connected, so nothing can be saved")
	}
	rt.mu.Lock()
	if rt.st.Status == uiBfRunning {
		rt.mu.Unlock()
		return errBackfillBusy
	}
	rt.st = uiBackfillState{Status: uiBfRunning, Cap: capTokens, Started: time.Now().UTC(), Hosted: embeddedMemory() == nil}
	rt.stop, rt.ended = make(chan struct{}), make(chan struct{})
	stop, ended := rt.stop, rt.ended
	rt.mu.Unlock()
	rt.update(func(*uiBackfillState) {})
	go func() {
		defer close(ended)
		m.backfillRun(rt, capTokens, stop)
	}()
	return nil
}

// backfillStop asks a running backfill to stop after the record it is on. It reports whether one was running.
func (m *uiManager) backfillStop() bool {
	rt := m.backfillRT()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.st.Status != uiBfRunning || rt.stop == nil {
		return false
	}
	select {
	case <-rt.stop:
	default:
		close(rt.stop)
	}
	return true
}

// backfillWait blocks until the current run has ended; for the command line and tests.
func (m *uiManager) backfillWait() {
	rt := m.backfillRT()
	rt.mu.Lock()
	ended := rt.ended
	rt.mu.Unlock()
	if ended != nil {
		<-ended
	}
}

func (m *uiManager) backfillRun(rt *uiBackfillRT, capTokens int, stop <-chan struct{}) {
	end := func(status, msg string) {
		rt.update(func(s *uiBackfillState) {
			s.Status, s.Message, s.Finished, s.Current = status, msg, time.Now().UTC(), ""
			s.Left = max(s.Total-s.Done, 0) // Unchanged and Skipped were never part of Total
			if status == uiBfDone {
				s.Left = 0
			}
		})
	}
	defer func() {
		if r := recover(); r != nil {
			end(uiBfFailed, "The backfill stopped on an internal error. Run it again to carry on.")
		}
	}()
	plan := m.backfillPlan(capTokens)
	rt.update(func(s *uiBackfillState) {
		s.Total = plan.Create + plan.Update
		s.Unchanged = plan.Unchanged
		s.Skipped = plan.Skipped
	})
	hosted := embeddedMemory() == nil
	for _, sess := range m.backfillSessions() {
		select {
		case <-stop:
			end(uiBfStopped, "Stopped. Run it again to carry on; what is saved stays saved.")
			return
		default:
		}
		in, id, res := m.capturePrepare(sess.Cwd, m.sessionCapture(sess))
		if res != "" { // unchanged or left out; both were counted by the plan
			continue
		}
		args, _ := json.Marshal(in)
		cost := uiBackfillTokens(string(args), hosted)
		if hosted {
			if until, out := m.harnessExhaustion("claude", time.Now()); out {
				end(uiBfCapped, uiBackfillOutOfBudget(until))
				return
			}
		}
		if capTokens > 0 && rt.snapshot().Tokens+cost > capTokens {
			end(uiBfCapped, fmt.Sprintf("Reached the %s token cap. Run it again to continue with the rest.", uiBackfillK(capTokens)))
			return
		}
		var had uiCaptureLedger
		existed := uiDB().get("capture", id, &had)
		title := m.cleanOut(firstNonEmpty(firstNonEmpty(sess.Title, sess.Task), sess.ID), 80)
		rt.update(func(s *uiBackfillState) { s.Current = title })
		switch m.captureSession(sess) {
		case uiCapSaved:
			m.markSessionSynced(sess.ID)
			rt.update(func(s *uiBackfillState) {
				s.Done++
				s.Tokens += cost
				if existed {
					s.Updated++
				} else {
					s.Created++
				}
			})
		case uiCapUnchanged, uiCapSkipped:
		default: // memory cannot be reached: stop instead of trying every session
			if hosted {
				// A hosted save is a short Claude call, so running out of budget looks like an unreachable server.
				if until, out := m.harnessExhaustion("claude", time.Now()); out {
					end(uiBfCapped, uiBackfillOutOfBudget(until))
					return
				}
			}
			rt.update(func(s *uiBackfillState) { s.Failed++ })
			end(uiBfFailed, "Memory could not be reached. What was saved stays saved; run it again to carry on.")
			return
		}
	}
	end(uiBfDone, "Done. Every analysed session is now in memory.")
}

// uiBackfillOutOfBudget is the message when every Claude account has used its budget for now.
func uiBackfillOutOfBudget(until time.Time) string {
	msg := "Every Claude account is out of budget for now."
	if !until.IsZero() {
		msg += " The first one comes back at " + until.Local().Format("15:04 on 2 Jan") + "."
	}
	return msg + " What was saved stays saved; run it again after that to continue."
}

func uiBackfillK(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprint(n)
}

// markSessionSynced notes that a session is in memory, so the memory-sync worker does not send it again.
func (m *uiManager) markSessionSynced(id string) {
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	if e := m.index.Sessions[id]; e != nil {
		e.Synced = true
		m.saveIndexLocked()
	}
}
