package cully

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A registry on a fake clock and an in-memory store, so none of these tests wait or touch the database.
type workerClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *workerClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *workerClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func testRegistry(spec workerSpec) (*workerRegistry, *workerClock, *bool) {
	clk := &workerClock{t: time.Date(2026, 11, 30, 9, 0, 0, 0, time.Local)}
	paused := false
	r := newWorkerRegistry(&workerMemStore{}, func() bool { return paused })
	r.now = clk.now
	r.rnd = func() float64 { return 0.5 } // no jitter: 0.8 + 0.4*0.5 = 1.0
	r.Register(spec)
	return r, clk, &paused
}

func TestWorkerSingleFlight(t *testing.T) {
	r, _, _ := testRegistry(workerSpec{ID: "w", Label: "W"})
	var inner workerRunRec
	rec := r.Do("w", workerOpt{}, func(rc *workerRun) {
		inner = r.Do("w", workerOpt{}, func(*workerRun) { t.Error("a worker ran inside itself") })
		rc.Did("x")
	})
	if inner.Result != "busy" || rec.Result != "ok" {
		t.Fatalf("inner=%+v outer=%+v", inner, rec)
	}
	if r.Do("w", workerOpt{}, func(rc *workerRun) { rc.Did("again") }).Result != "ok" {
		t.Fatal("the worker stayed busy after it finished")
	}
}

func TestWorkerNothingDueDoesNotCountAsARun(t *testing.T) {
	r, clk, _ := testRegistry(workerSpec{ID: "w", Label: "W"})
	r.Do("w", workerOpt{}, func(*workerRun) {})
	clk.add(time.Minute)
	ov := r.Overview()
	w := ov.Workers[0]
	if w.LastRun != nil || w.LastCheck == nil || w.Runs != 0 || len(ov.Runs) != 0 {
		t.Fatalf("a check that did nothing was recorded as a run: %+v / %d records", w, len(ov.Runs))
	}
}

func TestWorkerCheckWithAFailureNoteIsNotReportedAsNothingDue(t *testing.T) {
	r, clk, _ := testRegistry(workerSpec{ID: "w", Label: "W"})
	r.Do("w", workerOpt{}, func(rc *workerRun) { rc.Detail("2 tries failed and will be retried: model call failed") })
	clk.add(time.Minute)
	w := r.Overview().Workers[0]
	if w.LastResult != "retrying" || !strings.Contains(w.LastDetail, "model call failed") || w.Runs != 0 {
		t.Fatalf("failure note was dropped: %+v", w)
	}
	r.Do("w", workerOpt{}, func(*workerRun) {}) // a later quiet check clears the note
	if w := r.Overview().Workers[0]; w.LastResult != "" || w.LastDetail != "" {
		t.Fatalf("the note stayed after a quiet check: %+v", w)
	}
}

func TestWorkerBackoffThenDeadLetterThenResume(t *testing.T) {
	r, clk, _ := testRegistry(workerSpec{ID: "w", Label: "W"})
	fail := func(rc *workerRun) { rc.Fail(errors.New("advisor unreachable")) }
	wants := []time.Duration{10 * time.Minute, 20 * time.Minute, 40 * time.Minute, 80 * time.Minute}
	for i, wait := range wants {
		if got := r.Do("w", workerOpt{}, fail).Result; got != "failed" {
			t.Fatalf("run %d = %q", i, got)
		}
		if got := r.Do("w", workerOpt{}, fail).Result; got != "backoff" {
			t.Fatalf("a retry before the delay ran: %q", got)
		}
		clk.add(wait - time.Second)
		if r.Do("w", workerOpt{}, fail).Result != "backoff" {
			t.Fatalf("delay %v was not honoured", wait)
		}
		clk.add(time.Second)
	}
	if r.Do("w", workerOpt{}, fail).Result != "failed" { // the fifth failure
		t.Fatal("fifth run should fail")
	}
	w := r.Overview().Workers[0]
	if w.DeadLetter == "" || w.Status != workerStatusFailed || !strings.Contains(w.DeadLetter, "advisor unreachable") {
		t.Fatalf("not dead-lettered: %+v", w)
	}
	clk.add(workerReviveAfter - time.Hour) // a dead worker stays dead until its cool-off has passed
	if got := r.Do("w", workerOpt{}, fail).Result; got != "dead" {
		t.Fatalf("a dead worker ran by itself: %q", got)
	}
	if err := r.SetPaused("w", false); err != nil {
		t.Fatal(err)
	}
	if got := r.Do("w", workerOpt{}, func(rc *workerRun) { rc.Did("ok") }).Result; got != "ok" {
		t.Fatalf("resume did not give a fresh start: %q", got)
	}
	if w := r.Overview().Workers[0]; w.DeadLetter != "" || w.Fails != 0 {
		t.Fatalf("still marked after success: %+v", w)
	}
}

func TestWorkerBackoffJitterStaysWithinTwentyPercent(t *testing.T) {
	r, _, _ := testRegistry(workerSpec{ID: "w"})
	for _, v := range []float64{0, 0.25, 0.999} {
		r.rnd = func() float64 { return v }
		d := r.backoff(1)
		if d < 8*time.Minute || d > 12*time.Minute {
			t.Fatalf("jitter %v gave %v", v, d)
		}
	}
	r.rnd = func() float64 { return 0.5 }
	if d := r.backoff(30); d != workerBackoffMax {
		t.Fatalf("backoff not capped: %v", d)
	}
}

func TestWorkerForcedRunIgnoresPauseAndBackoffButNotBudget(t *testing.T) {
	r, _, paused := testRegistry(workerSpec{ID: "w", Budget: 100})
	*paused = true
	if got := r.Do("w", workerOpt{}, func(rc *workerRun) { rc.Did("x") }).Result; got != "paused" {
		t.Fatalf("paused worker ran: %q", got)
	}
	if got := r.Do("w", workerOpt{Force: true}, func(rc *workerRun) { rc.Did("x") }).Result; got != "ok" {
		t.Fatalf("forced run refused: %q", got)
	}
	r.Charge("w", 100)
	if got := r.Do("w", workerOpt{Force: true}, func(rc *workerRun) { rc.Did("x") }).Result; got != "budget" {
		t.Fatalf("forced run got past the budget: %q", got)
	}
}

func TestWorkerPauseLevels(t *testing.T) {
	r, _, paused := testRegistry(workerSpec{ID: "w"})
	if r.PauseReason("w") != "" {
		t.Fatal("paused from the start")
	}
	_ = r.SetPaused("w", true)
	if r.PauseReason("w") != "Paused" {
		t.Fatal(r.PauseReason("w"))
	}
	_ = r.SetPaused("w", false)
	r.SetBackgroundPaused(true)
	if !strings.Contains(r.PauseReason("w"), "Background analysis") {
		t.Fatal(r.PauseReason("w"))
	}
	r.SetBackgroundPaused(false)
	*paused = true
	if !strings.Contains(r.PauseReason("w"), "New work is paused") {
		t.Fatal(r.PauseReason("w"))
	}
	ov := r.Overview()
	if !ov.Paused || ov.Workers[0].Status != workerStatusPaused {
		t.Fatalf("%+v", ov)
	}
}

func TestWorkerBudgetStopsAndResumesTomorrow(t *testing.T) {
	r, clk, _ := testRegistry(workerSpec{ID: "w", Budget: 1000})
	prompt := strings.Repeat("a", 1200) // 300 tokens in; with the output a call is about 400, and one is reserved at 900
	calls := 0
	ask := func(p string) (string, error) {
		return r.Advise("w", p, func() (string, error) { calls++; return strings.Repeat("b", 400), nil })
	}
	var errs []error
	r.Do("w", workerOpt{}, func(rc *workerRun) {
		for i := 0; i < 4; i++ {
			_, err := ask(fmt.Sprintf("%s%d", prompt, i))
			errs = append(errs, err)
		}
	})
	if calls != 1 || !errors.Is(errs[1], errWorkerBudget) {
		t.Fatalf("calls=%d errs=%v", calls, errs)
	}
	if w := r.Overview().Workers[0]; w.TokensToday != 400 {
		t.Fatalf("%+v", w)
	}
	// The registry now refuses to start the worker at all.
	r.Charge("w", 600)
	if w := r.Overview().Workers[0]; w.Status != workerStatusBudget || !strings.Contains(w.StatusNote, "resumes tomorrow") || w.NextRun == nil {
		t.Fatalf("%+v", w)
	}
	if got := r.Do("w", workerOpt{}, func(rc *workerRun) { t.Error("ran over budget") }).Result; got != "budget" {
		t.Fatalf("%q", got)
	}
	clk.add(24 * time.Hour)
	if got := r.Do("w", workerOpt{}, func(rc *workerRun) { rc.Did("x") }).Result; got != "ok" {
		t.Fatalf("did not resume the next day: %q", got)
	}
}

func TestWorkerGlobalBudgetCoversEveryMeteredWorkerButNotFreeOnes(t *testing.T) {
	r, _, _ := testRegistry(workerSpec{ID: "a", Budget: 10000})
	r.Register(workerSpec{ID: "b", Budget: 10000})
	r.Register(workerSpec{ID: "free"})
	if err := r.SetBudget("", 1000); err != nil {
		t.Fatal(err)
	}
	r.Charge("a", 600)
	r.Charge("b", 600)
	if got := r.Do("b", workerOpt{}, func(rc *workerRun) { t.Error("ran over the global budget") }).Result; got != "budget" {
		t.Fatalf("%q", got)
	}
	if got := r.Do("free", workerOpt{}, func(rc *workerRun) { rc.Did("x") }).Result; got != "ok" {
		t.Fatalf("an unmetered worker was stopped by the budget: %q", got)
	}
	ov := r.Overview()
	if !ov.Budget.Reached || ov.Budget.UsedToday != 1200 || ov.Budget.GlobalDaily != 1000 {
		t.Fatalf("%+v", ov.Budget)
	}
	if err := r.SetBudget("", -2); err == nil {
		t.Fatal("accepted a nonsense budget")
	}
	_ = r.SetBudget("", -1)
	if r.Overview().Budget.Reached {
		t.Fatal("no limit still reached")
	}
}

func TestWorkerNativeBudgetIsShownAndCounted(t *testing.T) {
	r, _, _ := testRegistry(workerSpec{ID: "n", Native: func() (int64, int64) { return 90, 100 }})
	w := r.Overview().Workers[0]
	if !w.Metered || w.TokensToday != 90 || w.Budget != 100 {
		t.Fatalf("%+v", w)
	}
	if r.Overview().Budget.UsedToday != 90 {
		t.Fatal("the global total left out the worker's own budget")
	}
}

func TestWorkerCacheSavesIdenticalInputsAndForgetsOnTTLAndVersion(t *testing.T) {
	r, clk, _ := testRegistry(workerSpec{ID: "w", CacheTTL: time.Hour, Version: "1"})
	calls := 0
	ask := func(p string) string {
		out, err := r.Advise("w", p, func() (string, error) { calls++; return "answer " + p, nil })
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if ask("same") != "answer same" || ask("same") != "answer same" || calls != 1 {
		t.Fatalf("identical input called the model %d times", calls)
	}
	ask("different")
	if calls != 2 {
		t.Fatal("a different input was served from the cache")
	}
	ov := r.Overview()
	if ov.Budget.CacheHitsToday != 1 || ov.Budget.SavedToday <= 0 {
		t.Fatalf("cache saving not recorded: %+v", ov.Budget)
	}
	clk.add(61 * time.Minute)
	ask("same")
	if calls != 3 {
		t.Fatal("an expired answer was served")
	}
	r.Register(workerSpec{ID: "w", CacheTTL: time.Hour, Version: "2"})
	ask("same")
	if calls != 4 {
		t.Fatal("a new version still used the old answer")
	}
}

func TestWorkerCacheDoesNotKeepFailuresAndIsBounded(t *testing.T) {
	r, _, _ := testRegistry(workerSpec{ID: "w"})
	n := 0
	for i := 0; i < 3; i++ {
		_, _ = r.Advise("w", "p", func() (string, error) { n++; return "", errors.New("down") })
	}
	if n != 3 {
		t.Fatalf("a failure was cached (%d calls)", n)
	}
	for i := 0; i < workerCacheKeep*2; i++ {
		_, _ = r.Advise("w", fmt.Sprint("p", i), func() (string, error) { return "x", nil })
	}
	var c map[string]workerCacheEntry
	r.st.Get("cache", &c)
	if len(c) > workerCacheKeep {
		t.Fatalf("cache grew to %d", len(c))
	}
}

func TestWorkerAdviseFailureMakesTheRunFailAndSuccessDoesNot(t *testing.T) {
	r, _, _ := testRegistry(workerSpec{ID: "w"})
	rec := r.Do("w", workerOpt{}, func(rc *workerRun) {
		_, _ = r.Advise("w", "p", func() (string, error) { return "", errors.New("no network") })
	})
	if rec.Result != "failed" || rec.Calls != 1 || rec.InBytes != 1 {
		t.Fatalf("%+v", rec)
	}
	clk := r.now
	_ = clk
	rec = r.Do("w", workerOpt{Force: true}, func(rc *workerRun) {
		_, _ = r.Advise("w", "q", func() (string, error) { return "fine", nil })
	})
	if rec.Result != "ok" || rec.Tokens == 0 || rec.OutBytes != 4 {
		t.Fatalf("%+v", rec)
	}
}

func TestWorkerPanicIsAFailureNotACrash(t *testing.T) {
	r, _, _ := testRegistry(workerSpec{ID: "w"})
	rec := r.Do("w", workerOpt{}, func(*workerRun) { panic("boom") })
	if rec.Result != "failed" || !strings.Contains(rec.Err, "boom") {
		t.Fatalf("%+v", rec)
	}
	if r.Overview().Workers[0].Status == workerStatusRunning {
		t.Fatal("a panicked run stayed running")
	}
}

func TestWorkerRunLogIsBoundedAndGateChangesAreLoggedOnce(t *testing.T) {
	r, clk, paused := testRegistry(workerSpec{ID: "w"})
	for i := 0; i < workerRunLogKeep+50; i++ {
		r.Do("w", workerOpt{}, func(rc *workerRun) { rc.Did("x") })
		clk.add(time.Second)
	}
	if n := len(r.st.LogAll()); n != workerRunLogKeep {
		t.Fatalf("log has %d records", n)
	}
	*paused = true
	for i := 0; i < 20; i++ {
		r.Do("w", workerOpt{}, func(*workerRun) {})
	}
	paused2 := 0
	for _, rec := range r.readRuns() {
		if rec.Result == "paused" {
			paused2++
		}
	}
	if paused2 != 1 {
		t.Fatalf("a pause was logged %d times", paused2)
	}
}

// The budget is never exceeded however many goroutines ask at once. Run with -race.
func TestWorkerBudgetNeverExceededUnderConcurrency(t *testing.T) {
	const limit = 5000
	r, _, _ := testRegistry(workerSpec{ID: "w", Budget: limit})
	var made int64
	r.Do("w", workerOpt{}, func(rc *workerRun) {
		var wg sync.WaitGroup
		for i := 0; i < 60; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				_, err := r.Advise("w", fmt.Sprintf("%d-%s", i, strings.Repeat("z", 800)), func() (string, error) {
					atomic.AddInt64(&made, 1)
					time.Sleep(time.Millisecond)
					return strings.Repeat("y", 400), nil
				})
				if err != nil && !errors.Is(err, errWorkerBudget) {
					t.Error(err)
				}
			}(i)
		}
		wg.Wait()
	})
	w := r.Overview().Workers[0]
	if w.TokensToday > limit {
		t.Fatalf("spent %d of %d", w.TokensToday, limit)
	}
	if made == 0 || made >= 60 {
		t.Fatalf("%d calls were made; the budget should have stopped some but not all", made)
	}
}

func TestWorkerConcurrentChargesAreAllCounted(t *testing.T) {
	r, _, _ := testRegistry(workerSpec{ID: "w"})
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); r.Charge("w", 10) }()
	}
	wg.Wait()
	if got := r.Overview().Workers[0].TokensToday; got != 500 {
		t.Fatalf("counted %d of 500", got)
	}
}

func TestWorkerPreviewIsFreeAndReportsBlocks(t *testing.T) {
	called := 0
	r, _, paused := testRegistry(workerSpec{ID: "w", Budget: 100, Preview: func() workerPreview { called++; return workerPreview{Would: "ask", EstTokens: 50} }})
	p, err := r.PreviewOf("w")
	if err != nil || p.Would != "ask" || p.Blocked != "" || called != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	r.Charge("w", 80)
	if p, _ = r.PreviewOf("w"); !strings.Contains(p.Blocked, "resumes tomorrow") {
		t.Fatalf("%+v", p)
	}
	*paused = true
	if p, _ = r.PreviewOf("w"); !strings.Contains(p.Blocked, "paused") {
		t.Fatalf("%+v", p)
	}
	if r.Overview().Workers[0].TokensToday != 80 {
		t.Fatal("a dry run cost tokens")
	}
	if _, err := r.PreviewOf("nope"); err == nil {
		t.Fatal("previewed a worker that does not exist")
	}
}

func TestWorkerStateSurvivesANewRegistryOnTheSameStore(t *testing.T) {
	st := &workerMemStore{}
	r1 := newWorkerRegistry(st, nil)
	r1.Register(workerSpec{ID: "w"})
	r1.Do("w", workerOpt{}, func(rc *workerRun) { rc.Did("x") })
	_ = r1.SetPaused("w", true)
	r2 := newWorkerRegistry(st, nil)
	r2.Register(workerSpec{ID: "w"})
	w := r2.Overview().Workers[0]
	if w.LastRun == nil || !w.Paused {
		t.Fatalf("%+v", w)
	}
}

// ---- the inventory ----

var workerWantIDs = []string{"agent-proposals", "coach", "daemon-acquisition", "daemon-advisor", "daemon-jobs", "daemon-self-eval", "eval-schedule", "harness-probe",
	"job-heal", "job-proposals", "mcp-sync", "memory-sync", "request-summaries", "rules-draft", "scheduled-agents", "scout", "scout-digest", "session-analysis", "session-index", "task-titles"}

func TestInventoryRegistersEveryKnownBackgroundActivityWithItsDescription(t *testing.T) {
	m, _, _ := uiIndexManager(t)
	reg := m.workers()
	got := reg.sortedIDs()
	if strings.Join(got, ",") != strings.Join(workerWantIDs, ",") {
		t.Fatalf("registered %v\nwant %v", got, workerWantIDs)
	}
	for _, sp := range reg.Specs() {
		if sp.Label == "" || sp.Does == "" || sp.Why == "" || sp.Schedule == "" || sp.Harnesses == "" && sp.Process == "daemon" && sp.Class == workerPaid {
			t.Errorf("%s is missing its plain description: %+v", sp.ID, sp)
		}
		if sp.Inv.Trigger == "" || sp.Inv.Reads == "" || sp.Inv.Sends == "" || sp.Inv.Writes == "" || sp.Inv.Fails == "" || sp.Inv.Pause == "" {
			t.Errorf("%s has an incomplete inventory row: %+v", sp.ID, sp.Inv)
		}
		if sp.Class != workerFree && sp.Class != workerCheap && sp.Class != workerPaid {
			t.Errorf("%s has class %q", sp.ID, sp.Class)
		}
		if sp.Class != workerFree && sp.Budget == 0 && sp.Native == nil && sp.ID != "scheduled-agents" && sp.ID != "eval-schedule" {
			t.Errorf("%s spends tokens but has no budget", sp.ID)
		}
		if sp.Process != "page" && sp.Process != "daemon" {
			t.Errorf("%s has process %q", sp.ID, sp.Process)
		}
		if sp.Does != "" && !strings.HasSuffix(strings.TrimSpace(sp.Does), ".") {
			t.Errorf("%s: the one-sentence description should end in a full stop: %q", sp.ID, sp.Does)
		}
	}
	// Every default budget is at or under the worst case the old schedule allowed, so nothing new is spent.
	for _, sp := range reg.Specs() {
		if sp.Budget > workerGlobalDailyDefault {
			t.Errorf("%s default budget %d is over the global default", sp.ID, sp.Budget)
		}
	}
}

// A periodic loop in a goroutine must be registered. This lists every time.NewTicker in non-test code with the
// worker (or the reason) that covers it. A new ticker fails the test until it is registered in
// ui_workers_inventory.go and named here.
var workerTickerAllowList = map[string]struct {
	n   int
	why string
}{
	"curator.go":          {1, "session-index (the page follows the curator's writes; reads only)"},
	"daemon.go":           {2, "daemon-acquisition and daemon-advisor"},
	"jobs.go":             {1, "daemon-jobs"},
	"selfimprove.go":      {1, "daemon-self-eval"},
	"ui_sessindex.go":     {1, "the page tick that drives every page worker through backgroundTick"},
	"memory_cmd.go":       {1, "progress line of a backfill you started in the terminal (foreground, not background work)"},
	"pane.go":             {1, "terminal frame redraw (interactive, not background work)"},
	"ui_cursor_runner.go": {1, "polls a running Cursor task (a task you started, not background work)"},
	"relay_client.go":     {1, "mirrors this machine's task list to the relay you passed with --relay (an opt-in flag; no model calls, and the commands it runs are ones you sent from the app)"},
}

func TestEveryPeriodicLoopIsRegisteredOrExplained(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	re := regexp.MustCompile(`time\.(NewTicker|Tick)\(`)
	seen := map[string]int{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(re.FindAll(b, -1)); n > 0 {
			seen[f] = n
		}
	}
	for f, n := range seen {
		allowed, ok := workerTickerAllowList[f]
		if !ok || allowed.n != n {
			t.Errorf("%s has %d periodic loop(s) (time.NewTicker) that are not in the worker inventory. Register the worker in ui_workers_inventory.go (see docs/background-work.md) and list it in workerTickerAllowList", f, n)
		}
	}
	for f := range workerTickerAllowList {
		if seen[f] == 0 {
			t.Errorf("%s is in the allow-list but has no ticker any more; remove it", f)
		}
	}
}

// ---- the page's tick, through the registry ----

func TestBackgroundTickKeepsTheWorkAndRecordsEachWorker(t *testing.T) {
	m, _ := uiRulesFixture(t)
	reg := m.workers()
	m.backgroundTick(2)
	ov := reg.Overview()
	by := map[string]workerView{}
	for _, w := range ov.Workers {
		by[w.ID] = w
	}
	for _, id := range []string{"session-index", "coach", "rules-draft", "memory-sync", "task-titles"} {
		if by[id].LastCheck == nil && by[id].LastRun == nil {
			t.Errorf("%s did not report in", id)
		}
	}
	// The rules draft went through the registry: it was charged and logged.
	if by["rules-draft"].TokensToday == 0 || by["rules-draft"].LastResult != "ok" {
		t.Fatalf("rules-draft = %+v", by["rules-draft"])
	}
	if v := m.rulesView(); v.Proposal == nil {
		t.Fatal("the rules draft was lost: behaviour changed")
	}
}

func TestIdenticalCoachInputCostsNothingTheSecondTime(t *testing.T) {
	m, _ := uiRulesFixture(t)
	var coachCalls int32
	inner := m.cfg.Advisor
	m.cfg.Advisor = func(a, cwd string, research bool, prompt string) (string, error) {
		if strings.HasPrefix(prompt, uiCoachPrompt) {
			atomic.AddInt32(&coachCalls, 1)
			return "nonsense the coach cannot read", nil // no suggestions: the coach stays due on the next tick
		}
		return inner(a, cwd, research, prompt)
	}
	m.cfg.AdvisorIsolated = func(a, cwd, prompt string) (string, error) { return m.cfg.Advisor(a, cwd, false, prompt) }
	m.backgroundTick(2)
	m.backgroundTick(2)
	m.backgroundTick(2) // a run that found nothing is not retried on the next ticks
	_, _ = m.coachRun() // the same input again, by hand: answered from the cache
	if coachCalls != 1 {
		t.Fatalf("the model was asked the same question %d times", coachCalls)
	}
	if m.workers().Overview().Budget.CacheHitsToday < 1 {
		t.Fatal("the saving was not recorded")
	}
}

func TestPausedBackgroundWorkStartsNothingThroughTheTick(t *testing.T) {
	m, _ := uiRulesFixture(t)
	m.workers().SetBackgroundPaused(true)
	asked := 0
	m.cfg.Advisor = func(string, string, bool, string) (string, error) { asked++; return "x", nil }
	m.backgroundTick(2)
	if asked != 0 {
		t.Fatalf("%d model calls while paused", asked)
	}
}

func TestDaemonAdvisorTakesNoJobsWhilePausedAndDropsOldOnes(t *testing.T) {
	root := journalTestEnv(t)
	if err := enqueueAdvisorJob("s.signals", "s", root); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(jobDir(), "old.job")
	_ = os.WriteFile(old, []byte(`{"session":"o","signals_path":"x","cwd":"`+root+`"}`), 0o600)
	past := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(old, past, past)
	daemonWorkers().SetBackgroundPaused(true)
	t.Cleanup(func() {
		daemonWorkers().SetBackgroundPaused(false)
		workerBlockedCache.Lock()
		workerBlockedCache.at = nil
		workerBlockedCache.Unlock()
	})
	workerBlockedCache.Lock()
	workerBlockedCache.at = nil
	workerBlockedCache.Unlock()
	var started int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runAdvisorQueue(ctx, time.Millisecond, func(context.Context, string, string, string) { atomic.AddInt32(&started, 1) })
	}()
	// The stale job is dropped by a queue pass, so its removal proves a pass ran while paused.
	uiWaitFor(t, "a queue pass to drop the stale job", func() bool { _, err := os.Stat(old); return err != nil })
	cancel()
	awaitQueueStop(t, done)
	if atomic.LoadInt32(&started) != 0 {
		t.Fatal("the daemon advisor ran while background work was paused")
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("a stale queued job was kept")
	}
	if jobs, _ := filepath.Glob(filepath.Join(jobDir(), "*.job")); len(jobs) != 1 {
		t.Fatalf("a fresh job should wait for resume: %v", jobs)
	}
}

// ---- the overlap and rules findings ----

func TestACoachRemarkThatAnAgentSuggestionAlreadyMakesIsFoldedAway(t *testing.T) {
	list := []uiSuggestion{
		{Kind: "agent", Title: "Agent: test runner", Why: "You ran the go test suite by hand after every change in the api folder", Detail: "Runs go test for the api folder after each change"},
		{Kind: "coach", Title: "Run the go test suite after every change in the api folder", Why: "You ran the go test suite by hand after every change", Detail: "Set up something that runs go test for the api folder"},
		{Kind: "coach", Title: "Write commit messages that say why", Why: "Several commits have no explanation", Detail: "Add a line about why"},
	}
	got := dropRepeatedAcrossProducers(list)
	if len(got) != 2 || got[0].Kind != "agent" || got[1].Title != "Write commit messages that say why" {
		t.Fatalf("%+v", got)
	}
	if o := suggestionOverlaps(list); len(o) != 1 || o[0].AKind != "agent" {
		t.Fatalf("overlaps = %+v", o)
	}
}

func TestRulesOverlapsFindRepeatsAndPossibleContradictions(t *testing.T) {
	text := `---
name: x
---
# How I work
- Run the full test suite before saying a task is done.
- Always run the full test suite before you say a task is done.
- Never run the full test suite before you say the task is done on a weekend.
- Prefer small commits with a message that explains why.
- Projects: the API service and the dashboard.
`
	got := rulesOverlaps(text)
	kinds := map[string]bool{}
	for _, o := range got {
		kinds[o.Kind] = true
	}
	if !kinds["repeat"] {
		t.Fatalf("a repeated rule was not found: %+v", got)
	}
	if len(rulesOverlaps("- Prefer small commits with a message that explains why.\n- Keep the dashboard colours in the theme file only.\n")) != 0 {
		t.Fatal("two different rules were flagged")
	}
}

func TestADismissedRulesDraftThatIsNearlyTheSameIsNotShownAgain(t *testing.T) {
	a := strings.Repeat("- Run the tests before saying done and keep commits small.\n", 12)
	if !uiRulesNearlySame(a, a+"- Tidy.\n") || uiRulesNearlySame(a, "- Something entirely different about deployments and rollbacks.\n") {
		t.Fatal("near-duplicate check is wrong")
	}
}

// ---- the API ----

func TestWorkersAPIShapeAndControls(t *testing.T) {
	srv, m, _ := uiTestServer(t, true)
	get := func(path string, v any) int {
		res := uiDo(t, "GET", srv.URL+path, nil, uiAuthed)
		if v != nil {
			_ = json.NewDecoder(res.Body).Decode(v)
		}
		return res.StatusCode
	}
	post := func(method, path string, body any, v any) int {
		res := uiDo(t, method, srv.URL+path, body, uiAuthed)
		if v != nil {
			_ = json.NewDecoder(res.Body).Decode(v)
		}
		return res.StatusCode
	}
	if uiDo(t, "GET", srv.URL+"/api/workers", nil, nil).StatusCode != 401 {
		t.Fatal("the workers API answered without a token")
	}
	var ov workerOverview
	if get("/api/workers", &ov) != 200 || len(ov.Workers) != len(workerWantIDs) || ov.Budget.GlobalDaily != workerGlobalDailyDefault || !ov.Budget.GlobalIsDefault {
		t.Fatalf("overview = %+v", ov)
	}
	for _, w := range ov.Workers {
		if w.Label == "" || w.Does == "" || w.Class == "" || w.Status == "" || w.Inv.Trigger == "" {
			t.Fatalf("worker view incomplete: %+v", w)
		}
	}
	if post("POST", "/api/workers/coach/pause", nil, &ov) != 200 {
		t.Fatal("pause")
	}
	for _, w := range ov.Workers {
		if w.ID == "coach" && (!w.Paused || w.Status != workerStatusPaused) {
			t.Fatalf("%+v", w)
		}
	}
	if post("POST", "/api/workers/coach/resume", nil, &ov) != 200 || post("POST", "/api/workers/nope/pause", nil, nil) != 404 {
		t.Fatal("resume or unknown")
	}
	var pv workerPreview
	if get("/api/workers/coach/preview", &pv) != 200 || pv.Would == "" {
		t.Fatalf("preview = %+v", pv)
	}
	if get("/api/workers/nope/preview", nil) != 404 {
		t.Fatal("preview of unknown")
	}
	if post("POST", "/api/workers/pause", map[string]any{"paused": true}, &ov) != 200 || !ov.BackgroundPaused || ov.Paused {
		t.Fatalf("background pause must not touch the header switch: %+v", ov)
	}
	post("POST", "/api/workers/pause", map[string]any{"paused": false}, &ov)
	if post("PUT", "/api/workers/budget", map[string]any{"id": "coach", "tokens": 1234}, &ov) != 200 {
		t.Fatal("budget")
	}
	for _, w := range ov.Workers {
		if w.ID == "coach" && w.Budget != 1234 {
			t.Fatalf("%+v", w)
		}
	}
	if post("PUT", "/api/workers/budget", map[string]any{"id": "coach", "tokens": -9}, nil) != 400 || post("PUT", "/api/workers/budget", map[string]any{"id": "x", "tokens": 5}, nil) != 400 {
		t.Fatal("bad budget accepted")
	}
	if post("PUT", "/api/workers/budget", map[string]any{"tokens": 4321}, &ov) != 200 || ov.Budget.GlobalDaily != 4321 || ov.Budget.GlobalIsDefault {
		t.Fatalf("%+v", ov.Budget)
	}
	// A worker with no run of its own is refused; one with a run starts in the background.
	if post("POST", "/api/workers/memory-sync/run", nil, nil) != 400 {
		t.Fatal("run of a worker that has no run")
	}
	if post("POST", "/api/workers/nope/run", nil, nil) != 404 {
		t.Fatal("run of unknown")
	}
	uiSetPaused(true)
	var asked map[string]any
	if post("POST", "/api/workers/coach/run", nil, &asked) != 409 || asked["paused"] != true {
		t.Fatalf("a manual run while new work is paused should ask first: %+v", asked)
	}
	uiSetPaused(false)
	if post("POST", "/api/workers/coach/run", nil, nil) != 202 {
		t.Fatal("run")
	}
	m.bg.Wait()
	var audit workerAudit
	if get("/api/workers/audit", &audit) != 200 || audit.Overlaps == nil || audit.Rules == nil {
		t.Fatalf("audit = %+v", audit)
	}
}

// A clock that moved back more than an hour leaves every cached entry "in the future". The cache trim must still
// make room instead of spinning forever with the registry lock held.
func TestWorkerCachePutSurvivesEntriesFromTheFuture(t *testing.T) {
	r, clk, _ := testRegistry(workerSpec{ID: "w"})
	c := map[string]workerCacheEntry{}
	for i := 0; i < workerCacheKeep; i++ {
		c[fmt.Sprint("k", i)] = workerCacheEntry{At: clk.now().Add(48 * time.Hour), Out: "x", Toks: 1}
	}
	r.st.Put("cache", c)
	done := make(chan struct{})
	go func() {
		r.cachePut(r.byID["w"], "new", "answer", 5)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("cachePut did not return: trim loop spins on future-dated entries")
	}
	var got map[string]workerCacheEntry
	r.st.Get("cache", &got)
	if len(got) > workerCacheKeep {
		t.Fatalf("cache grew to %d", len(got))
	}
	if _, _, ok := r.cacheGet(r.byID["w"], "new"); !ok {
		t.Fatal("the new answer was not cached")
	}
}

// A manual run of a worker that is out of budget is refused with 409 even while background analysis is paused;
// the pause reason must not hide the budget one.
func TestWorkerRunRefusedOverBudgetEvenWhenBackgroundPaused(t *testing.T) {
	srv, m, _ := uiTestServer(t, true)
	reg := m.workers()
	if err := reg.SetBudget("coach", 10); err != nil {
		t.Fatal(err)
	}
	reg.Charge("coach", 50)
	reg.SetBackgroundPaused(true)
	res := uiDo(t, "POST", srv.URL+"/api/workers/coach/run", nil, uiAuthed)
	m.bg.Wait()
	if res.StatusCode != 409 {
		t.Fatalf("run over budget while paused = %d, want 409", res.StatusCode)
	}
}

func TestDeadLetteredWorkerIsTriedAgainOnItsOwnAndWaitsLongerEachTime(t *testing.T) {
	r, clk, _ := testRegistry(workerSpec{ID: "w", Label: "W"})
	fail := func(rc *workerRun) { rc.errs++; rc.lastErr = "model down" }
	for i := 0; i < workerFailLimit; i++ {
		clk.add(workerBackoffMax + time.Minute) // past each backoff
		r.Do("w", workerOpt{}, fail)
	}
	if rec := r.Do("w", workerOpt{}, func(rc *workerRun) { t.Error("ran while dead") }); rec.Result != "dead" {
		t.Fatalf("not dead: %+v", rec)
	}
	clk.add(workerReviveAfter - time.Hour)
	if rec := r.Do("w", workerOpt{}, func(*workerRun) { t.Error("ran before the cool-off") }); rec.Result != "dead" {
		t.Fatalf("revived early: %+v", rec)
	}
	clk.add(2 * time.Hour)
	if rec := r.Do("w", workerOpt{}, fail); rec.Result != "failed" { // the second try is made, and fails
		t.Fatalf("no second try: %+v", rec)
	}
	clk.add(workerReviveAfter + time.Hour) // the wait has doubled, so a day is not enough
	if rec := r.Do("w", workerOpt{}, func(*workerRun) { t.Error("ran before the doubled wait") }); rec.Result != "dead" {
		t.Fatalf("%+v", rec)
	}
	clk.add(workerReviveAfter)
	if rec := r.Do("w", workerOpt{}, func(rc *workerRun) { rc.Did("fine again") }); rec.Result != "ok" {
		t.Fatalf("did not recover: %+v", rec)
	}
	if w := r.Overview().Workers[0]; w.DeadLetter != "" || w.Fails != 0 {
		t.Fatalf("still dead after a good run: %+v", w)
	}
}
