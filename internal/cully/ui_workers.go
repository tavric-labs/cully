package cully

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"
)

// The worker framework: one registry for everything Cully does in the background.
//
// A worker has an id, a plain label, a schedule, a cost class, and a state that is kept in the database so the
// page, the curator and a restart all see the same thing. The registry adds, around whatever a worker already
// does: single-flight (a worker never overlaps itself), pause (per worker, background-only, and the header's
// "Pause new work"), a daily token budget per worker and for everything together (a hard stop, resuming
// tomorrow), exponential backoff with jitter and a dead-letter state after repeated failures, a content-hash
// result cache so an identical question to the model costs nothing, and a bounded structured run log.
//
// Adopting it takes three calls (see docs/background-work.md):
//
//	reg := m.workers()                                   // the registry
//	reg.Register(workerSpec{ID: "my-worker", ...})       // once, at start
//	reg.Do("my-worker", workerOpt{}, func(rc *workerRun) { ...; rc.Did("3 items") })
//
// and every model call inside goes through m.adviseWorker("my-worker", cwd, research, prompt), which charges the
// budget, consults the cache, and refuses with errWorkerBudget when the budget is spent.
//
// Tokens are estimates (four bytes a token over what was sent and received). The model's own count is not
// returned to Cully, so nothing here is a bill.

const (
	workerFree  = "free"  // no model: reads files, counts, copies
	workerCheap = "cheap" // at most a short model call a day or so
	workerPaid  = "paid"  // model calls on a short schedule, or whole agent sessions

	workerStatusIdle    = "idle"
	workerStatusRunning = "running"
	workerStatusPaused  = "paused"
	workerStatusFailed  = "failed"
	workerStatusBudget  = "skipped-budget"

	workerFailLimit   = 5                // failed runs in a row before a worker is dead-lettered
	workerBackoffBase = 10 * time.Minute // first retry delay; doubles each failure
	workerBackoffMax  = 6 * time.Hour
	workerRunLogKeep  = 300 // run log records kept
	// A dead-lettered worker is tried once more after this long (doubling each time it dies again, up to a week), so a
	// problem that has since cleared (a model that was down, a changed setting) heals without anyone pressing Resume.
	workerReviveAfter = 24 * time.Hour
	workerReviveMax   = 7 * 24 * time.Hour
	workerCacheKeep   = 80 // cached answers kept
	workerCacheMaxOut = 24 << 10
	workerUsageDays   = 14
	workerOutputGuess = 600 // tokens a typical answer adds when reserving budget before a call

	// DefaultWorkerGlobalDaily is the daily estimated-token ceiling for every worker together. Normal use stays
	// well under it; it exists so a runaway loop cannot spend without limit.
	workerGlobalDailyDefault = 600000
)

var (
	errWorkerBudget = errors.New("Budget reached, resumes tomorrow")
	errWorkerBusy   = errors.New("this worker is already running")
)

// workerInv is the inventory row: what a worker reads, sends to a model, writes, how it fails, how it is paused.
type workerInv struct {
	Trigger string `json:"trigger"`
	Reads   string `json:"reads"`
	Sends   string `json:"sends"`
	Writes  string `json:"writes"`
	Fails   string `json:"fails"`
	Pause   string `json:"pause"`
}

type workerPreview struct {
	Would     string `json:"would"`     // one plain sentence: what a run would do right now
	Items     int    `json:"items"`     // things it would look at
	InBytes   int64  `json:"inBytes"`   // roughly how much it would send to a model
	EstTokens int64  `json:"estTokens"` // estimated tokens that run would cost
	Blocked   string `json:"blocked,omitempty"`
	Cached    bool   `json:"cached,omitempty"`
}

// workerLive is what a worker that runs in another process (the daemon) reports about itself.
type workerLive struct {
	Status     string
	LastRun    time.Time
	LastResult string
	Detail     string
}

type workerSpec struct {
	ID       string
	Label    string
	Does     string // one plain sentence
	Why      string // why it exists
	Schedule string // plain words
	Class    string
	Process  string // "page" or "daemon"
	// Every is the usual gap between runs, used to show a next run. Zero means it runs when something changes.
	Every time.Duration
	// Budget is the default daily token budget; zero means this worker is not metered by the registry.
	Budget int64
	// Typical is the usual estimated tokens of one run, shown in a dry run.
	Typical  int64
	CacheTTL time.Duration
	// NoCache turns the result cache off for a worker whose own code already decides when asking again is worth it.
	NoCache   bool
	Version   string // bump to forget cached answers when the prompt's meaning changes
	Harnesses string // which agents it can read, and what it cannot
	Inv       workerInv
	// Preview says what a run would do now, at no cost. Run does one forced run now; it reports through rc.
	Preview func() workerPreview
	Run     func(rc *workerRun)
	// Native reports usage and limit for a worker whose own code already keeps a budget (so it is shown, not doubled).
	Native func() (used, limit int64)
	// Live reports state for a worker in another process.
	Live func() workerLive
	// Manual marks a worker that has no schedule of its own (it runs when you ask); it still shows and is metered.
	Manual bool
	// Exempt, when it returns true, lets the worker run past its budget (the owner asked it to finish a catch-up).
	Exempt func() bool
}

type workerState struct {
	LastRun     time.Time `json:"lastRun,omitempty"`   // when it last did real work or failed trying
	LastCheck   time.Time `json:"lastCheck,omitempty"` // when it last looked and found nothing due
	LastResult  string    `json:"lastResult,omitempty"`
	LastDetail  string    `json:"lastDetail,omitempty"`
	LastErr     string    `json:"lastErr,omitempty"`
	LastGate    string    `json:"lastGate,omitempty"` // the last reason a run was refused, to log each change once
	Fails       int       `json:"fails,omitempty"`
	NextAttempt time.Time `json:"nextAttempt,omitempty"`
	Dead        string    `json:"dead,omitempty"` // the dead-letter reason; empty while the worker is live
	DeadAt      time.Time `json:"deadAt,omitempty"`
	Revives     int       `json:"revives,omitempty"` // automatic second tries that ended in another dead letter
	Runs        int64     `json:"runs,omitempty"`
}

type workerUse struct {
	Tokens    int64 `json:"tokens"`
	Calls     int   `json:"calls"`
	CacheHits int   `json:"cacheHits"`
	Saved     int64 `json:"saved"` // tokens a cached answer avoided
}

type workerSettings struct {
	GlobalDaily      int64            `json:"globalDaily"` // 0 means the default; -1 means no limit
	Daily            map[string]int64 `json:"daily,omitempty"`
	PausedBackground bool             `json:"pausedBackground,omitempty"`
	Paused           map[string]bool  `json:"paused,omitempty"`
}

type workerRunRec struct {
	Worker    string    `json:"worker"`
	Start     time.Time `json:"start"`
	DurMS     int64     `json:"durMs"`
	Result    string    `json:"result"` // ok, failed, paused, budget, backoff, dead, busy
	Detail    string    `json:"detail,omitempty"`
	Calls     int       `json:"calls"`
	CacheHits int       `json:"cacheHits"`
	InBytes   int64     `json:"inBytes"`
	OutBytes  int64     `json:"outBytes"`
	Tokens    int64     `json:"tokens"`
	Forced    bool      `json:"forced,omitempty"`
	Err       string    `json:"err,omitempty"`
	Boot      string    `json:"boot,omitempty"` // the server run that made this record; matches the server log
}

type workerCacheEntry struct {
	At   time.Time `json:"at"`
	Out  string    `json:"out"`
	Toks int64     `json:"toks"`
}

// workerStore is the small storage the registry needs. The page uses the database; tests use memory.
type workerStore interface {
	Get(name string, v any) bool
	Put(name string, v any)
	LogAdd(v any, keep int)
	LogAll() []json.RawMessage
}

type workerDBStore struct{}

func (workerDBStore) Get(name string, v any) bool { return uiDB().get("workers", name, v) }
func (workerDBStore) Put(name string, v any)      { uiDB().put("workers", name, v) }
func (workerDBStore) LogAdd(v any, keep int)      { uiDB().logAdd("workerruns", v, keep) }
func (workerDBStore) LogAll() []json.RawMessage   { return uiDB().logAll("workerruns") }

type workerMemStore struct {
	mu   sync.Mutex
	docs map[string]string
	log  []json.RawMessage
}

func (s *workerMemStore) Get(name string, v any) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.docs[name]
	return ok && json.Unmarshal([]byte(b), v) == nil
}
func (s *workerMemStore) Put(name string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.docs == nil {
		s.docs = map[string]string{}
	}
	s.docs[name] = string(b)
}
func (s *workerMemStore) LogAdd(v any, keep int) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, b)
	if keep > 0 && len(s.log) > keep {
		s.log = s.log[len(s.log)-keep:]
	}
}
func (s *workerMemStore) LogAll() []json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]json.RawMessage(nil), s.log...)
}

// workerRun is the handle a worker's function receives to say what it did.
type workerRun struct {
	reg      *workerRegistry
	id       string
	forced   bool
	did      bool
	detail   string
	calls    int
	okCalls  int
	hits     int
	errs     int
	lastErr  string
	inBytes  int64
	outBytes int64
	tokens   int64
}

// Did records that the worker did real work, with a short plain detail ("3 sessions named").
func (w *workerRun) Did(detail string) { w.did, w.detail = true, detail }

// Detail adds a note without claiming work.
func (w *workerRun) Detail(detail string) { w.detail = detail }

// Fail records a failure the worker met itself (a call that is not a model call).
func (w *workerRun) Fail(err error) {
	if err != nil {
		w.errs++
		w.lastErr = err.Error()
	}
}

type workerOpt struct {
	// Force is a run the user asked for: it ignores a pause, a backoff and a dead letter, never the budget.
	Force bool
}

type workerRegistry struct {
	mu       sync.Mutex
	now      func() time.Time
	rnd      func() float64
	st       workerStore
	pausedFn func() bool // the header's "Pause new work"
	specs    []*workerSpec
	byID     map[string]*workerSpec
	state    map[string]*workerState
	inflight map[string]*workerRun
	reserved map[string]int64
}

func newWorkerRegistry(st workerStore, pausedFn func() bool) *workerRegistry {
	r := &workerRegistry{now: time.Now, rnd: rand.Float64, st: st, pausedFn: pausedFn,
		byID: map[string]*workerSpec{}, state: map[string]*workerState{}, inflight: map[string]*workerRun{}, reserved: map[string]int64{}}
	return r
}

// Register adds a worker. Registering the same id again replaces its description and keeps its state.
func (r *workerRegistry) Register(s workerSpec) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s.Version == "" {
		s.Version = "1"
	}
	if s.CacheTTL <= 0 {
		s.CacheTTL = 6 * time.Hour
	}
	if old, ok := r.byID[s.ID]; ok {
		*old = s
		return
	}
	sp := s
	r.specs = append(r.specs, &sp)
	r.byID[s.ID] = &sp
}

// Specs lists the registered workers in registration order.
func (r *workerRegistry) Specs() []workerSpec {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]workerSpec, len(r.specs))
	for i, s := range r.specs {
		out[i] = *s
	}
	return out
}

func (r *workerRegistry) Has(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.byID[id]
	return ok
}

func workerDay(t time.Time) string { return t.Format("2006-01-02") }

// ---- settings and budget ----

func (r *workerRegistry) settings() workerSettings {
	var s workerSettings
	r.st.Get("cfg", &s)
	return s
}

func (r *workerRegistry) saveSettings(s workerSettings) { r.st.Put("cfg", s) }

// Settings returns the stored settings.
func (r *workerRegistry) Settings() workerSettings { return r.settings() }

// SetBudget sets the daily budget for one worker (id) or for everything together (id ""). Zero on a worker
// means its default; -1 means no limit.
func (r *workerRegistry) SetBudget(id string, tokens int64) error {
	if tokens < -1 || tokens > 100_000_000 {
		return errors.New("a budget is a number of tokens a day, or -1 for no limit")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if id != "" {
		if _, ok := r.byID[id]; !ok {
			return errors.New("no such worker")
		}
	}
	s := r.settings()
	if id == "" {
		s.GlobalDaily = tokens
	} else {
		if s.Daily == nil {
			s.Daily = map[string]int64{}
		}
		if tokens == 0 {
			delete(s.Daily, id)
		} else {
			s.Daily[id] = tokens
		}
	}
	r.saveSettings(s)
	return nil
}

// limitFor is the effective daily limit of a worker: 0 means not metered, -1 no limit.
func (r *workerRegistry) limitFor(sp *workerSpec, s workerSettings) int64 {
	if v, ok := s.Daily[sp.ID]; ok && v != 0 {
		return v
	}
	return sp.Budget
}

func (r *workerRegistry) globalLimit(s workerSettings) int64 {
	switch {
	case s.GlobalDaily < 0:
		return -1
	case s.GlobalDaily == 0:
		return workerGlobalDailyDefault
	}
	return s.GlobalDaily
}

type workerUsageDoc map[string]map[string]workerUse // day -> worker -> use

func (r *workerRegistry) usage() workerUsageDoc {
	u := workerUsageDoc{}
	r.st.Get("usage", &u)
	return u
}

func (r *workerRegistry) saveUsage(u workerUsageDoc) {
	cut := workerDay(r.now().AddDate(0, 0, -workerUsageDays))
	for d := range u {
		if d < cut {
			delete(u, d)
		}
	}
	r.st.Put("usage", u)
}

// nativeUsed is what workers with their own budget have spent today, so the global total counts it too.
func (r *workerRegistry) nativeUsed() int64 {
	var n int64
	for _, sp := range r.specs {
		if sp.Native != nil {
			u, _ := sp.Native()
			n += u
		}
	}
	return n
}

func (r *workerRegistry) usedToday(id string, u workerUsageDoc) int64 {
	day := u[workerDay(r.now())]
	if id != "" {
		return day[id].Tokens
	}
	var n int64
	for _, v := range day {
		n += v.Tokens
	}
	return n
}

// workerOver reports whether spending extra more tokens on top of used would pass limit. With extra zero it asks
// whether the limit is already reached. A limit of zero or less is no limit.
func workerOver(used, extra, limit int64) bool {
	if limit <= 0 {
		return false
	}
	if extra == 0 {
		return used >= limit
	}
	return used+extra > limit
}

// metered reports whether the budget applies to a worker at all.
func (r *workerRegistry) metered(sp *workerSpec, s workerSettings) bool {
	return sp.Native != nil || r.limitFor(sp, s) != 0
}

// budgetBlockedLocked says why a worker may not spend now: "" when it may. extra is tokens about to be spent.
func (r *workerRegistry) budgetBlockedLocked(sp *workerSpec, extra int64) string {
	s := r.settings()
	if !r.metered(sp, s) || (sp.Exempt != nil && sp.Exempt()) {
		return ""
	}
	u := r.usage()
	own := r.usedToday(sp.ID, u) + r.reserved[sp.ID]
	if sp.Native != nil {
		n, _ := sp.Native()
		own += n
	}
	if workerOver(own, extra, r.limitFor(sp, s)) {
		return errWorkerBudget.Error()
	}
	var res int64
	for _, v := range r.reserved {
		res += v
	}
	if workerOver(r.usedToday("", u)+r.nativeUsed()+res, extra, r.globalLimit(s)) {
		return errWorkerBudget.Error()
	}
	return ""
}

// ---- pause ----

// PauseReason says why a worker is paused: "" when it is not.
func (r *workerRegistry) PauseReason(id string) string {
	if r.pausedFn != nil && r.pausedFn() {
		return "New work is paused (the header switch)"
	}
	s := r.settings()
	if s.PausedBackground {
		return "Background analysis is paused"
	}
	if s.Paused[id] {
		return "Paused"
	}
	return ""
}

// SetPaused pauses or resumes one worker.
func (r *workerRegistry) SetPaused(id string, on bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byID[id]; !ok {
		return errors.New("no such worker")
	}
	s := r.settings()
	if s.Paused == nil {
		s.Paused = map[string]bool{}
	}
	if on {
		s.Paused[id] = true
	} else {
		delete(s.Paused, id)
		// Resuming also clears a dead letter, so a worker that gave up gets a fresh start.
		if st := r.stateLocked(id); st.Dead != "" || st.Fails > 0 {
			st.Dead, st.DeadAt, st.Revives, st.Fails, st.NextAttempt, st.LastGate = "", time.Time{}, 0, 0, time.Time{}, ""
			r.persistStateLocked()
		}
	}
	r.saveSettings(s)
	return nil
}

// SetBackgroundPaused pauses or resumes every background worker (the tasks queue is not touched).
func (r *workerRegistry) SetBackgroundPaused(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.settings()
	s.PausedBackground = on
	r.saveSettings(s)
}

// ---- state ----

func (r *workerRegistry) stateLocked(id string) *workerState {
	if len(r.state) == 0 {
		var m map[string]*workerState
		if r.st.Get("state", &m) && m != nil {
			r.state = m
		}
	}
	st := r.state[id]
	if st == nil {
		st = &workerState{}
		r.state[id] = st
	}
	return st
}

// reloadLocked takes the stored state again, so a page that is not the indexer shows what the indexer wrote.
func (r *workerRegistry) reloadLocked() {
	var m map[string]*workerState
	if r.st.Get("state", &m) && m != nil {
		r.state = m
	}
}

func (r *workerRegistry) persistStateLocked() { r.st.Put("state", r.state) }

func (r *workerRegistry) backoff(fails int) time.Duration {
	d := workerBackoffBase
	for i := 1; i < fails && d < workerBackoffMax; i++ {
		d *= 2
	}
	if d > workerBackoffMax {
		d = workerBackoffMax
	}
	// Jitter of up to 20% either way, so workers that failed together do not retry together.
	j := 0.8 + 0.4*r.rnd()
	return time.Duration(float64(d) * j)
}

// ---- running ----

// Do runs fn as the worker id, once at a time, if nothing blocks it. It always returns a record; Result says
// what happened. A run that did no work ("nothing due") only updates the last-checked time.
func (r *workerRegistry) Do(id string, opt workerOpt, fn func(*workerRun)) workerRunRec {
	r.mu.Lock()
	sp, ok := r.byID[id]
	now := r.now()
	rec := workerRunRec{Worker: id, Start: now, Forced: opt.Force, Boot: uiBoot}
	if !ok {
		r.mu.Unlock()
		rec.Result, rec.Detail = "unknown", "no such worker"
		return rec
	}
	if _, busy := r.inflight[id]; busy {
		r.mu.Unlock()
		rec.Result, rec.Detail = "busy", errWorkerBusy.Error()
		return rec
	}
	r.reloadLocked()
	st := r.stateLocked(id)
	gate := ""
	halfOpen := st.Dead != "" && workerReviveDue(st, now)
	switch {
	case !opt.Force && r.PauseReason(id) != "":
		gate, rec.Detail = "paused", r.PauseReason(id)
	case !opt.Force && st.Dead != "" && !halfOpen:
		gate, rec.Detail = "dead", st.Dead
	case !opt.Force && !st.NextAttempt.IsZero() && now.Before(st.NextAttempt):
		gate, rec.Detail = "backoff", "Retrying after "+st.NextAttempt.Local().Format("15:04")
	}
	if gate == "" {
		if why := r.budgetBlockedLocked(sp, 0); why != "" {
			gate, rec.Detail = "budget", why
		}
	}
	if gate != "" {
		rec.Result = gate
		if st.LastGate != gate {
			st.LastGate = gate
			r.persistStateLocked()
			r.st.LogAdd(rec, workerRunLogKeep)
		}
		r.mu.Unlock()
		return rec
	}
	rc := &workerRun{reg: r, id: id, forced: opt.Force}
	r.inflight[id] = rc
	r.mu.Unlock()

	panicked := ""
	func() {
		defer func() {
			if p := recover(); p != nil {
				panicked = fmt.Sprint(p)
			}
		}()
		fn(rc)
	}()

	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.inflight, id)
	r.reloadLocked()
	st = r.stateLocked(id)
	end := r.now()
	rec.DurMS = end.Sub(now).Milliseconds()
	rec.Calls, rec.CacheHits, rec.InBytes, rec.OutBytes, rec.Tokens = rc.calls, rc.hits, rc.inBytes, rc.outBytes, rc.tokens
	if panicked != "" {
		rc.errs++
		rc.lastErr = "stopped unexpectedly: " + panicked
	}
	worked := rc.did || rc.okCalls > 0 || rc.hits > 0
	switch {
	case rc.errs > 0 && !worked:
		rec.Result, rec.Err = "failed", clipWorkerText(rc.lastErr, 200)
		rec.Detail = rec.Err
		st.Fails++
		st.LastRun, st.LastResult, st.LastDetail, st.LastErr, st.LastGate = end, "failed", rec.Err, rec.Err, ""
		st.NextAttempt = end.Add(r.backoff(st.Fails))
		if st.Fails >= workerFailLimit {
			if st.Dead != "" {
				st.Revives++ // the automatic second try failed too: wait longer before the next one
			}
			st.Dead = fmt.Sprintf("%d failed runs in a row; the last said: %s. It is tried again on its own after %s, or Resume it now.", st.Fails, rec.Err, workerReviveWait(st.Revives).Round(time.Hour))
			st.DeadAt = end
		}
	case worked:
		rec.Result, rec.Detail = "ok", clipWorkerText(rc.detail, 200)
		st.Fails, st.NextAttempt, st.Dead, st.LastErr, st.LastGate = 0, time.Time{}, "", "", ""
		st.DeadAt, st.Revives = time.Time{}, 0
		st.LastRun, st.LastResult, st.LastDetail = end, "ok", rec.Detail
		st.Runs++
	default:
		rec.Result, rec.Detail = "nothing-due", clipWorkerText(rc.detail, 200)
		st.LastCheck = end
		st.LastGate = ""
		// A note on a check that did no work (a failed try that will be retried) must not read as "nothing due".
		if rec.Detail != "" {
			if st.LastResult != "retrying" || st.LastDetail != rec.Detail {
				log.Printf("worker %s: %s", id, rec.Detail)
			}
			st.LastResult, st.LastDetail = "retrying", rec.Detail
		} else if st.LastResult == "retrying" {
			st.LastResult, st.LastDetail = "", ""
		}
		r.persistStateLocked()
		return rec
	}
	r.persistStateLocked()
	r.st.LogAdd(rec, workerRunLogKeep)
	return rec
}

// workerReviveWait is how long a dead-lettered worker waits before its automatic second try.
func workerReviveWait(revives int) time.Duration {
	d := workerReviveAfter
	for i := 0; i < revives && d < workerReviveMax; i++ {
		d *= 2
	}
	if d > workerReviveMax {
		d = workerReviveMax
	}
	return d
}

func workerReviveDue(st *workerState, now time.Time) bool {
	return !st.DeadAt.IsZero() && now.Sub(st.DeadAt) >= workerReviveWait(st.Revives)
}

func clipWorkerText(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n-1] + "..."
	}
	return s
}

// Reserve takes room in the budget before a model call. It returns a function that settles the real tokens
// afterwards (and releases the reservation). Only runs the registry started on its own are refused when the
// budget is spent; a call you asked for by hand is always charged and never refused.
func (r *workerRegistry) Reserve(id string, est int64) (settle func(actual int64), err error) {
	r.mu.Lock()
	sp, ok := r.byID[id]
	rc := r.inflight[id]
	if ok && rc != nil { // a run the registry started; a call made by hand is charged, never refused
		if why := r.budgetBlockedLocked(sp, est); why != "" {
			r.mu.Unlock()
			return nil, errWorkerBudget
		}
	}
	r.reserved[id] += est
	r.mu.Unlock()
	var once sync.Once
	return func(actual int64) {
		once.Do(func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.reserved[id] -= est
			if r.reserved[id] <= 0 {
				delete(r.reserved, id)
			}
			r.chargeLocked(id, actual, 1, 0, 0)
		})
	}, nil
}

func (r *workerRegistry) chargeLocked(id string, tokens int64, calls, hits int, saved int64) {
	u := r.usage()
	day := workerDay(r.now())
	if u[day] == nil {
		u[day] = map[string]workerUse{}
	}
	v := u[day][id]
	v.Tokens += tokens
	v.Calls += calls
	v.CacheHits += hits
	v.Saved += saved
	u[day][id] = v
	r.saveUsage(u)
}

// Charge records estimated tokens a worker spent outside the model wrapper (a web search, say).
func (r *workerRegistry) Charge(id string, tokens int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.chargeLocked(id, tokens, 0, 0, 0)
	if rc := r.inflight[id]; rc != nil {
		rc.tokens += tokens
	}
}

// Note records a model call that a worker made outside Advise: the call, what was sent and received, and
// whether it failed. It reserves nothing and applies no limit, so a worker with its own budget rules keeps
// them; the run record and the daily usage show the call instead of zero.
func (r *workerRegistry) Note(id string, tokens, inBytes, outBytes int64, cerr error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.chargeLocked(id, tokens, 1, 0, 0)
	if rc := r.inflight[id]; rc != nil {
		rc.calls++
		rc.inBytes += inBytes
		rc.outBytes += outBytes
		rc.tokens += tokens
		if cerr != nil {
			rc.errs++
			rc.lastErr = cerr.Error()
		} else {
			rc.okCalls++
		}
	}
}

// ---- the result cache ----

func workerCacheKey(worker, version, input string) string {
	h := sha256.Sum256([]byte(worker + "\x00" + version + "\x00" + input))
	return hex.EncodeToString(h[:16])
}

func (r *workerRegistry) cacheGet(sp *workerSpec, input string) (string, int64, bool) {
	var c map[string]workerCacheEntry
	if !r.st.Get("cache", &c) {
		return "", 0, false
	}
	e, ok := c[workerCacheKey(sp.ID, sp.Version, input)]
	if !ok || r.now().Sub(e.At) > sp.CacheTTL || r.now().Before(e.At) {
		return "", 0, false
	}
	return e.Out, e.Toks, true
}

func (r *workerRegistry) cachePut(sp *workerSpec, input, out string, toks int64) {
	if len(out) > workerCacheMaxOut || strings.TrimSpace(out) == "" {
		return
	}
	var c map[string]workerCacheEntry
	if !r.st.Get("cache", &c) || c == nil {
		c = map[string]workerCacheEntry{}
	}
	now := r.now()
	for k, e := range c {
		// An entry from the future (the clock moved back) can never be served, so it goes too.
		if now.Sub(e.At) > 24*time.Hour || e.At.After(now) {
			delete(c, k)
		}
	}
	for len(c) >= workerCacheKeep {
		oldest, found := "", false
		var at time.Time
		for k, e := range c {
			if !found || e.At.Before(at) {
				oldest, at, found = k, e.At, true
			}
		}
		delete(c, oldest)
	}
	c[workerCacheKey(sp.ID, sp.Version, input)] = workerCacheEntry{At: now, Out: out, Toks: toks}
	r.st.Put("cache", c)
}

// Advise runs one model call for a worker: cache first (an identical input costs zero), then the budget, then
// the call; it charges what was sent and received. call is the real model call. A worker that is not
// registered is called straight through.
func (r *workerRegistry) Advise(id, prompt string, call func() (string, error)) (string, error) {
	r.mu.Lock()
	sp, ok := r.byID[id]
	r.mu.Unlock()
	if !ok {
		return call()
	}
	if out, toks, hit := r.cacheGet(sp, prompt); hit && !sp.NoCache {
		r.mu.Lock()
		r.chargeLocked(id, 0, 0, 1, toks)
		if rc := r.inflight[id]; rc != nil {
			rc.hits++
		}
		r.mu.Unlock()
		return out, nil
	}
	est := int64(len(prompt))/4 + workerOutputGuess
	settle, err := r.Reserve(id, est)
	if err != nil {
		return "", err
	}
	out, cerr := call()
	actual := int64(len(prompt)) / 4
	if cerr == nil {
		actual += int64(len(out)) / 4
	}
	settle(actual)
	r.mu.Lock()
	if rc := r.inflight[id]; rc != nil {
		rc.calls++
		rc.inBytes += int64(len(prompt))
		rc.outBytes += int64(len(out))
		rc.tokens += actual
		if cerr != nil {
			rc.errs++
			rc.lastErr = cerr.Error()
		} else {
			rc.okCalls++
		}
	}
	r.mu.Unlock()
	if cerr == nil && !sp.NoCache {
		r.mu.Lock()
		r.cachePut(sp, prompt, out, actual)
		r.mu.Unlock()
	}
	return out, cerr
}

// ---- views ----

type workerView struct {
	ID          string         `json:"id"`
	Label       string         `json:"label"`
	Does        string         `json:"does"`
	Why         string         `json:"why"`
	Schedule    string         `json:"schedule"`
	Class       string         `json:"class"`
	Process     string         `json:"process"`
	Harnesses   string         `json:"harnesses,omitempty"`
	Status      string         `json:"status"`
	StatusNote  string         `json:"statusNote,omitempty"`
	Paused      bool           `json:"paused"`
	Pausable    bool           `json:"pausable"`
	OwnPaused   bool           `json:"ownPaused"`
	PauseNote   string         `json:"pauseNote,omitempty"`
	LastRun     *time.Time     `json:"lastRun,omitempty"`
	LastCheck   *time.Time     `json:"lastCheck,omitempty"`
	LastResult  string         `json:"lastResult,omitempty"`
	LastDetail  string         `json:"lastDetail,omitempty"`
	NextRun     *time.Time     `json:"nextRun,omitempty"`
	NextNote    string         `json:"nextNote,omitempty"`
	Fails       int            `json:"fails,omitempty"`
	DeadLetter  string         `json:"deadLetter,omitempty"`
	Metered     bool           `json:"metered"`
	TokensToday int64          `json:"tokensToday"`
	TokensWeek  int64          `json:"tokensWeek"`
	Budget      int64          `json:"budget"` // daily limit; 0 not metered, -1 no limit
	BudgetNote  string         `json:"budgetNote,omitempty"`
	CacheHits   int            `json:"cacheHits"`
	Saved       int64          `json:"saved"`
	CanRun      bool           `json:"canRun"`
	CanPreview  bool           `json:"canPreview"`
	Inv         workerInv      `json:"inventory"`
	Runs        int64          `json:"runs"`
	Recent      []workerRunRec `json:"recent,omitempty"`
}

type workerBudgetView struct {
	Day             string    `json:"day"`
	UsedToday       int64     `json:"usedToday"`
	UsedWeek        int64     `json:"usedWeek"`
	GlobalDaily     int64     `json:"globalDaily"` // -1 means no limit
	GlobalIsDefault bool      `json:"globalIsDefault"`
	Reached         bool      `json:"reached"`
	ResetsAt        time.Time `json:"resetsAt"`
	SavedToday      int64     `json:"savedToday"`
	CacheHitsToday  int       `json:"cacheHitsToday"`
	Estimate        bool      `json:"estimate"`
}

type workerOverview struct {
	DefaultHarness   string           `json:"defaultHarness,omitempty"`
	Paused           bool             `json:"paused"`           // the header's Pause new work
	BackgroundPaused bool             `json:"backgroundPaused"` // background analysis only
	Budget           workerBudgetView `json:"budget"`
	Workers          []workerView     `json:"workers"`
	Runs             []workerRunRec   `json:"runs"`
}

// Overview is everything the Background work page shows.
func (r *workerRegistry) Overview() workerOverview {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reloadLocked()
	now := r.now()
	s := r.settings()
	u := r.usage()
	day := workerDay(now)
	out := workerOverview{Paused: r.pausedFn != nil && r.pausedFn(), BackgroundPaused: s.PausedBackground}
	allRuns := r.readRuns()
	for _, sp := range r.specs {
		st := r.stateLocked(sp.ID)
		v := workerView{ID: sp.ID, Label: sp.Label, Does: sp.Does, Why: sp.Why, Schedule: sp.Schedule, Class: sp.Class, Process: sp.Process,
			Harnesses: sp.Harnesses, Fails: st.Fails, DeadLetter: st.Dead, Inv: sp.Inv, Runs: st.Runs,
			CanRun: sp.Run != nil, CanPreview: sp.Preview != nil, Pausable: !strings.HasPrefix(sp.Inv.Pause, "Not pausable"), OwnPaused: s.Paused[sp.ID], LastResult: st.LastResult, LastDetail: st.LastDetail}
		if !st.LastRun.IsZero() {
			t := st.LastRun
			v.LastRun = &t
		}
		if !st.LastCheck.IsZero() {
			t := st.LastCheck
			v.LastCheck = &t
		}
		live := workerLive{}
		if sp.Live != nil {
			live = sp.Live()
			if !live.LastRun.IsZero() {
				t := live.LastRun
				v.LastRun = &t
			}
			if live.LastResult != "" {
				v.LastResult, v.LastDetail = live.LastResult, live.Detail
			}
		}
		week := int64(0)
		for i := 0; i < 7; i++ {
			week += u[workerDay(now.AddDate(0, 0, -i))][sp.ID].Tokens
		}
		today := u[day][sp.ID]
		v.TokensToday, v.TokensWeek, v.CacheHits, v.Saved = today.Tokens, week, today.CacheHits, today.Saved
		lim := r.limitFor(sp, s)
		v.Budget = lim
		if sp.Native != nil {
			used, nl := sp.Native()
			v.TokensToday += used
			v.Metered = true
			if _, ok := s.Daily[sp.ID]; !ok {
				v.Budget = nl
			}
			v.BudgetNote = "Kept by the analysis itself"
		} else if lim != 0 {
			v.Metered = true
		}
		pr := r.PauseReason(sp.ID)
		v.Paused, v.PauseNote = pr != "", pr
		over := v.Metered && v.Budget > 0 && v.TokensToday >= v.Budget
		switch {
		case r.inflight[sp.ID] != nil:
			v.Status = workerStatusRunning
		case pr != "":
			v.Status = workerStatusPaused
		case st.Dead != "":
			v.Status, v.StatusNote = workerStatusFailed, st.Dead
		case st.Fails > 0 && now.Before(st.NextAttempt):
			v.Status, v.StatusNote = workerStatusFailed, "Failed "+itoaPlural(st.Fails, "time")+" in a row; trying again at "+st.NextAttempt.Local().Format("15:04")
		case over:
			v.Status, v.StatusNote = workerStatusBudget, errWorkerBudget.Error()
		case sp.Live != nil && live.Status != "":
			v.Status = live.Status
		default:
			v.Status = workerStatusIdle
		}
		if v.Status == workerStatusRunning || v.Status == workerStatusIdle || v.Status == workerStatusFailed || v.Status == workerStatusBudget {
			v.NextRun, v.NextNote = r.nextRun(sp, st, over, now)
		}
		for i := len(allRuns) - 1; i >= 0 && len(v.Recent) < 5; i-- {
			if allRuns[i].Worker == sp.ID {
				v.Recent = append(v.Recent, allRuns[i])
			}
		}
		out.Workers = append(out.Workers, v)
	}
	out.Budget = r.budgetView(s, u, now)
	for i := len(allRuns) - 1; i >= 0 && len(out.Runs) < 40; i-- {
		out.Runs = append(out.Runs, allRuns[i])
	}
	return out
}

func itoaPlural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func (r *workerRegistry) nextRun(sp *workerSpec, st *workerState, over bool, now time.Time) (*time.Time, string) {
	if over {
		t := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
		return &t, "Resumes when the day's budget resets"
	}
	if sp.Every <= 0 {
		return nil, "When something changes"
	}
	base := st.LastRun
	if base.IsZero() {
		return nil, "Checked every few minutes; runs when due"
	}
	t := base.Add(sp.Every)
	if st.NextAttempt.After(t) {
		t = st.NextAttempt
	}
	if t.Before(now) {
		return nil, "Due at the next check"
	}
	return &t, ""
}

func (r *workerRegistry) budgetView(s workerSettings, u workerUsageDoc, now time.Time) workerBudgetView {
	day := workerDay(now)
	b := workerBudgetView{Day: day, GlobalDaily: r.globalLimit(s), GlobalIsDefault: s.GlobalDaily == 0, Estimate: true,
		ResetsAt: time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())}
	b.UsedToday = r.usedToday("", u) + r.nativeUsed()
	for _, v := range u[day] {
		b.SavedToday += v.Saved
		b.CacheHitsToday += v.CacheHits
	}
	for i := 0; i < 7; i++ {
		for _, v := range u[workerDay(now.AddDate(0, 0, -i))] {
			b.UsedWeek += v.Tokens
		}
	}
	b.UsedWeek += r.nativeUsed()
	b.Reached = b.GlobalDaily > 0 && b.UsedToday >= b.GlobalDaily
	return b
}

func (r *workerRegistry) readRuns() []workerRunRec {
	var out []workerRunRec
	for _, raw := range r.st.LogAll() {
		var rec workerRunRec
		if json.Unmarshal(raw, &rec) == nil && rec.Worker != "" {
			out = append(out, rec)
		}
	}
	return out
}

// PreviewOf is the dry run: what the worker would do now, and whether anything blocks it. It spends nothing.
func (r *workerRegistry) PreviewOf(id string) (workerPreview, error) {
	r.mu.Lock()
	sp, ok := r.byID[id]
	r.mu.Unlock()
	if !ok {
		return workerPreview{}, errors.New("no such worker")
	}
	if sp.Preview == nil {
		return workerPreview{Would: "This worker has no dry run; it does not send anything to a model."}, nil
	}
	p := sp.Preview()
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case r.PauseReason(id) != "":
		p.Blocked = r.PauseReason(id) + ", so it would not run"
	case r.stateLocked(id).Dead != "":
		p.Blocked = "It stopped after repeated failures, so it would not run until resumed"
	default:
		if why := r.budgetBlockedLocked(sp, p.EstTokens); why != "" && p.EstTokens > 0 {
			p.Blocked = why
		}
	}
	return p, nil
}

// RunNow starts one real run in the background of the caller and returns at once. The worker's own function
// decides what a run does; the registry applies single-flight, the budget and the records.
func (r *workerRegistry) RunNow(id string) (workerRunRec, error) {
	r.mu.Lock()
	sp, ok := r.byID[id]
	r.mu.Unlock()
	if !ok {
		return workerRunRec{}, errors.New("no such worker")
	}
	if sp.Run == nil {
		return workerRunRec{}, errors.New("this worker has no run of its own; it runs when something changes")
	}
	rec := r.Do(id, workerOpt{Force: true}, func(rc *workerRun) {
		sp.Run(rc)
	})
	return rec, nil
}

// Blocked says why the registry would refuse an automatic run of id right now: "" when nothing blocks it. It
// is what a loop in another process (the daemon) asks before it starts work of its own.
func (r *workerRegistry) Blocked(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	sp, ok := r.byID[id]
	if !ok {
		return ""
	}
	if why := r.PauseReason(id); why != "" {
		return why
	}
	return r.budgetBlockedLocked(sp, 0)
}

// BudgetBlocked says whether only the budget stops id now, whatever its pause state. A run the user asks for
// ignores a pause but never the budget.
func (r *workerRegistry) BudgetBlocked(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	sp, ok := r.byID[id]
	if !ok {
		return ""
	}
	return r.budgetBlockedLocked(sp, 0)
}

// sortedIDs is a helper for stable output in tests and documents.
func (r *workerRegistry) sortedIDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]string, 0, len(r.specs))
	for _, s := range r.specs {
		ids = append(ids, s.ID)
	}
	sort.Strings(ids)
	return ids
}
