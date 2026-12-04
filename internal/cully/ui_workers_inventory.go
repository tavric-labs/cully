package cully

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Every known background activity, registered with the worker framework (ui_workers.go), the adapters that run
// the page's periodic tick through it, and the daemon-side workers that are shown here. A test keeps this list
// honest: a new periodic loop (a time.NewTicker in a goroutine) must be registered here or named in the
// allow-list in ui_workers_test.go.

// workerScoutSearchTokens is the estimated cost of one scout web search. The search runs in the agent's own
// process, so its real token use is not returned to Cully; the page shows this as an estimate.
const workerScoutSearchTokens = 12000

var (
	workerRegs   sync.Map // *uiManager -> *workerRegistry
	workerDaemon struct {
		sync.Once
		reg *workerRegistry
	}
)

// workers returns this manager's registry, creating and filling it the first time.
func (m *uiManager) workers() *workerRegistry {
	if r, ok := workerRegs.Load(m); ok {
		return r.(*workerRegistry)
	}
	r := newWorkerRegistry(workerDBStore{}, uiPaused)
	registerDaemonWorkers(r)
	m.registerPageWorkers(r)
	actual, _ := workerRegs.LoadOrStore(m, r)
	return actual.(*workerRegistry)
}

// daemonWorkers is the registry the daemon uses: the same store, only the daemon-side workers.
func daemonWorkers() *workerRegistry {
	workerDaemon.Do(func() {
		workerDaemon.reg = newWorkerRegistry(workerDBStore{}, uiPaused)
		registerDaemonWorkers(workerDaemon.reg)
	})
	return workerDaemon.reg
}

// adviseWorker is the one way a background worker asks the model: cache, then budget, then the call, charged to id.
func (m *uiManager) adviseWorker(id, cwd string, research bool, prompt string) (string, error) {
	return m.workers().Advise(id, prompt, func() (string, error) {
		return m.cfg.Advisor(m.advisorHarness(research), cwd, research, prompt)
	})
}

const workerAllHarnesses = "Reads Claude, Codex and Cursor sessions alike. Cursor does not record token counts or tool errors in its history, so its sessions have fewer measured signals."

func registerDaemonWorkers(r *workerRegistry) {
	r.Register(workerSpec{ID: "daemon-advisor", Label: "Live session advisor", Process: "daemon", Class: workerPaid,
		Does:      "While you work in a Cully terminal, reads a short reduced summary of the session and offers a nudge when it sees waste or risk.",
		Why:       "A repeated failing call or an untested change is cheapest to catch while it is happening.",
		Schedule:  "Whenever a live session's signals change, at most 6 requests an hour for each session",
		Budget:    400000,
		Typical:   3000,
		Harnesses: "Works for Claude, Codex and Cursor sessions run inside the Cully terminal; sessions started elsewhere have no signals to read.",
		Inv: workerInv{Trigger: "A live session's hook writes a job file; the daemon takes the newest per session", Reads: "The reduced signals file (counts and short labels, no transcript)",
			Sends: "About 450 tokens of signals plus the instructions, to the coding agent in use", Writes: "The advice shown in the terminal and the Advisor panel; a small per-session budget file",
			Fails: "Falls back to rule-based suggestions without a model", Pause: "Pause new work or Pause background analysis; the daemon stops taking jobs and drops ones older than 30 minutes"},
		Live: daemonLive("advisor", func() string {
			n := 0
			if es, err := os.ReadDir(jobDir()); err == nil {
				for _, e := range es {
					if strings.HasSuffix(e.Name(), ".job") {
						n++
					}
				}
			}
			if n > 0 {
				return fmt.Sprintf("%d waiting", n)
			}
			return ""
		})})
	r.Register(workerSpec{ID: "daemon-acquisition", Label: "Rate-limit refresh", Process: "daemon", Class: workerFree,
		Does: "Every few seconds copies your account's 5-hour and 7-day usage into each live session's snapshot.", Why: "The status line and the advisor need current limits without each asking for them.",
		Schedule: "Every 3 seconds while the daemon runs", Every: 0, Harnesses: "Rate limits come from Claude only; Codex and Cursor do not expose them to Cully.",
		Inv: workerInv{Trigger: "A 3 second ticker in the daemon", Reads: "The usage state file and the live sessions' snapshot files", Sends: "Nothing", Writes: "The snapshot files, only when they changed",
			Fails: "Skips a tick", Pause: "Not pausable; it only copies numbers"},
		Live: daemonLive("", nil)})
	r.Register(workerSpec{ID: "daemon-jobs", Label: "Scheduled jobs", Process: "daemon", Class: workerFree, Every: 0,
		Does: "Starts your own commands at the time you set (the Scheduled jobs section of Background work lists them) and keeps their last output.", Why: "Chores such as running the tests overnight, with no model and no tokens.",
		Schedule: "Checked every 5 minutes; each job has its own time", Harnesses: "Not tied to an agent; jobs are plain commands.",
		Inv: workerInv{Trigger: "A 5 minute ticker in the daemon", Reads: "jobs.json and the job state file", Sends: "Nothing to a model", Writes: "A log file for each job (rotated at a size limit) and a run history of the last runs",
			Fails: "Retries up to the job's attempts, then waits for the next slot", Pause: "Not pausable here: Pause new work stops it, and each job has its own Pause in the Scheduled jobs section of Background work"},
		Live: jobsLive})
	r.Register(workerSpec{ID: "daemon-self-eval", Label: "Cully self-check", Process: "daemon", Class: workerFree, Every: 24 * time.Hour,
		Does: "Re-runs Cully's own checks (setup, hooks, memory) and lists what failed as improvement proposals.", Why: "So a broken hook or a missing registration shows up instead of silently costing you.",
		Schedule: "At most once a day (CULLY_EVAL_INTERVAL changes it, or off)", Harnesses: "Checks the Claude, Codex and Cursor integrations that are installed.",
		Inv: workerInv{Trigger: "A 10 minute ticker in the daemon, due once the interval has passed", Reads: "Cully's own configuration and the agents' settings files", Sends: "Nothing to a model; a plan is only written after you approve a proposal",
			Writes: "The eval history (bounded) and the improvement proposals", Fails: "Logs the reason and tries again at the next tick", Pause: "Pause background analysis"},
		Live: func() workerLive {
			l := workerLive{}
			if h := readEvalHistory(1); len(h) > 0 {
				l.LastRun = h[0].At
				l.LastResult = "ok"
				l.Detail = fmt.Sprintf("%d failing check(s)", h[0].Failed)
			}
			return l
		}})
}

// daemonLive builds the Live function of a daemon worker: running when the daemon is, with a small detail.
func daemonLive(_ string, detail func() string) func() workerLive {
	return func() workerLive {
		l := workerLive{Status: workerStatusIdle}
		if !isDaemonRunning() {
			l.LastResult, l.Detail = "not running", "The Cully daemon is not running; start it from Setup"
			return l
		}
		if detail != nil {
			l.Detail = detail()
		}
		if info, err := os.Stat(daemonLogFile()); err == nil {
			l.LastRun = info.ModTime()
		}
		l.LastResult = "ok"
		return l
	}
}

func jobsLive() workerLive {
	l := workerLive{Status: workerStatusIdle}
	failing, total := 0, 0
	for _, st := range readJobStates() {
		total++
		if st.LastEnd.After(l.LastRun) {
			l.LastRun = st.LastEnd
		}
		if st.LastExit != 0 && !st.LastEnd.IsZero() {
			failing++
		}
	}
	switch {
	case !isDaemonRunning() && total > 0:
		l.LastResult, l.Detail = "not running", "The Cully daemon is not running, so jobs will not start"
	case total == 0:
		l.LastResult, l.Detail = "no jobs", "No scheduled jobs are set up"
	case failing > 0:
		l.LastResult, l.Detail = "failed", fmt.Sprintf("%d of %d jobs failed last time", failing, total)
	default:
		l.LastResult, l.Detail = "ok", fmt.Sprintf("%d jobs", total)
	}
	return l
}

type workerIdxView struct {
	Analyze, AutoScout                               bool
	LastScout, LastDigest, LastAgent, LastJob, LastR time.Time
	AgentBased, JobBased, RulesBased                 int
}

func (m *uiManager) workerIdx() workerIdxView {
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	x := m.index
	return workerIdxView{Analyze: x.Analyze, AutoScout: x.AutoScout, LastScout: x.LastScout, LastDigest: x.LastDigest,
		LastAgent: x.LastAgentCheck, LastJob: x.LastJobCheck, LastR: x.LastRulesCheck,
		AgentBased: x.AgentCheckBased, JobBased: x.JobCheckBased, RulesBased: x.RulesBased}
}

// workerPendingAnalysis counts sessions the analysis would take next, by the same rule it uses.
func (m *uiManager) workerPendingAnalysis() int {
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	n := 0
	for _, e := range m.index.Sessions {
		if uiNeedsAnalysis(e) && time.Since(e.Updated) >= uiOpenWindow && !uiHidden(e.Cwd, m.cfg.HideSessionsIn) && !uiIsCullyCall(e) {
			n++
		}
	}
	return n
}

func workerAgo(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "moments ago"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

func noModel(would string) workerPreview { return workerPreview{Would: would} }

func (m *uiManager) registerPageWorkers(r *workerRegistry) {
	named := func() (int, bool) {
		lib := m.sessionLibrary()
		return lib.Totals.Analyzed, lib.Analysis.On
	}
	// dueCheck builds the preview of a worker that runs when analysis is on, enough sessions are named, and enough
	// time and new sessions have passed. It mirrors the *IfDue function it describes.
	dueCheck := func(min int, every time.Duration, newNeeded int, last func(workerIdxView) (time.Time, int), tokens int64, bytes int64, what string) func() workerPreview {
		return func() workerPreview {
			n, on := named()
			if !on {
				return noModel("Do nothing: session analysis is off, and this reads the analysed sessions.")
			}
			if n < min {
				return noModel(fmt.Sprintf("Do nothing: it needs %d named sessions and there are %d.", min, n))
			}
			at, based := last(m.workerIdx())
			if !at.IsZero() && time.Since(at) < every {
				return noModel(fmt.Sprintf("Do nothing: it last looked %s and looks again after %s.", workerAgo(at), every))
			}
			if !at.IsZero() && newNeeded > 0 && n < based+newNeeded {
				return noModel(fmt.Sprintf("Do nothing: only %d sessions have been named since it last looked; it waits for %d.", n-based, newNeeded))
			}
			return workerPreview{Would: what, Items: n, InBytes: bytes, EstTokens: tokens}
		}
	}

	r.Register(workerSpec{ID: "session-index", Label: "Session library", Process: "page", Class: workerFree, Every: uiIndexTick,
		Does: "Finds new and changed sessions in the Claude, Codex and Cursor history folders and counts what happened in each.", Why: "Everything else (health, savings, suggestions) is built from this one scan, so no worker re-reads your transcripts.",
		Schedule: "Every 2 minutes while Cully is open or the curator runs", Harnesses: workerAllHarnesses,
		Inv: workerInv{Trigger: "The browser server's two-minute refresh", Reads: "Session history files, only the ones that changed", Sends: "Nothing", Writes: "The session index in the Cully database (counts and short labels, never conversation text)",
			Fails: "Skips a file it cannot read and tries again next tick", Pause: "Not pausable; it only reads and counts"},
		Preview: func() workerPreview {
			n := len(m.sessionLibrary().Sessions)
			return workerPreview{Would: fmt.Sprintf("Scan the history folders for changes among the %d sessions it knows. Nothing is sent anywhere.", n), Items: n}
		}})
	r.Register(workerSpec{ID: "session-analysis", Label: "Naming and judging sessions", Process: "page", Class: workerPaid, Every: 0, Exempt: m.catchingUp,
		Does: "Asks the model to title each finished session and say whether it did the job, a couple of sessions at a time.", Why: "Plain titles and an honest outcome are what make the library, health and suggestions useful.",
		Schedule: "Up to 30 sessions an hour, once a session has been quiet for 15 minutes", Typical: 2500, Harnesses: workerAllHarnesses,
		Native: func() (int64, int64) {
			m.idxMu.Lock()
			defer m.idxMu.Unlock()
			m.loadIndexLocked()
			return int64(m.budgetUsedLocked()), int64(uiDailyTokenLimit(m.index))
		},
		Inv: workerInv{Trigger: "The 2 minute tick, two sessions per tick", Reads: "One session's reduced digest: first request, last replies, files changed, counts", Sends: "That digest with secrets redacted, about 2,500 tokens", Writes: "Title, summary and outcome in the session index",
			Fails: "A session is tried up to 3 times, then left with its measured facts only", Pause: "Turn analysis off on the Sessions page, Pause new work, or Pause background analysis"},
		Preview: func() workerPreview {
			if _, on := named(); !on {
				return noModel("Do nothing: session analysis is off.")
			}
			p := m.workerPendingAnalysis()
			if p == 0 {
				return noModel("Do nothing: every quiet session already has its title and outcome.")
			}
			n := p
			if n > 2 {
				n = 2
			}
			return workerPreview{Would: fmt.Sprintf("Analyse %d of the %d sessions waiting, newest first.", n, p), Items: p, InBytes: int64(n) * 10000, EstTokens: int64(n) * 2500}
		},
		Run: func(rc *workerRun) {
			total := 0
			for i := 0; i < 2; i++ {
				n := m.analyzeNext()
				total += n
				if n == 0 {
					break
				}
			}
			if total > 0 {
				rc.Did(itoaPlural(total, "session") + " analysed")
			} else {
				rc.Detail("Nothing was waiting")
			}
		}})
	r.Register(workerSpec{ID: "hook-advisor", Label: "Hook advisor", Process: "page", Class: workerCheap, Every: uiHookAdviceEvery, Budget: 40000, Typical: 1500, Version: "1",
		Does: "Reads counts and recurring problems for each busy project and suggests hooks: a check when the agent finishes, a formatter after each edit, a guard against risky commands, or a note of how to check at session start.", Why: "A step you keep doing by hand, or a mistake that keeps coming back, is what a hook does for you every time.",
		Schedule: "At most once every 6 hours, while session analysis is on", Harnesses: workerAllHarnesses,
		Inv: workerInv{Trigger: "The 2 minute tick, when 6 hours have passed", Reads: "Per project: counts of sessions, edits and shell use, the detected formatter and check, and the problems sessions were marked down for", Sends: "Those lines, redacted, about 1,500 tokens", Writes: "The latest hook advice (one record, replaced). It changes no settings: you accept each hook on the Advisor page",
			Fails: "Tries again at the next tick; code-found hook suggestions still appear", Pause: "Pause new work or Pause background analysis"},
		Preview: func() workerPreview {
			if a := m.hookAdviceGet(); !a.At.IsZero() && time.Since(a.At) < uiHookAdviceEvery {
				return noModel("Do nothing: it last ran " + workerAgo(a.At) + ".")
			}
			return workerPreview{Would: "Send up to 6 project lines to the model and keep up to 8 hook suggestions.", Items: 6, InBytes: 4000, EstTokens: 1500}
		},
		Run: func(rc *workerRun) { m.hookAdviceIfDue() }})
	r.Register(workerSpec{ID: "coach", Label: "Coach", Process: "page", Class: workerCheap, Every: uiCoachEvery, Budget: 60000, Typical: 3000, Version: "1",
		Does: "Looks across your analysed sessions for patterns (the same task again and again, tests skipped, drift) and suggests up to six changes.", Why: "One person's habits only show up across many sessions, never in one.",
		Schedule: "At most once an hour, and only when new sessions have been named", Harnesses: workerAllHarnesses,
		Inv: workerInv{Trigger: "The 2 minute tick, when the hour has passed and the named count changed", Reads: "Up to 25 one-line session summaries and the eval pass count", Sends: "Those lines, redacted, about 3,000 tokens", Writes: "The latest coach suggestions (one record, replaced)",
			Fails: "Tries again at the next tick, then backs off", Pause: "Pause new work or Pause background analysis"},
		Preview: func() workerPreview {
			n, on := named()
			if !on {
				return noModel("Do nothing: session analysis is off.")
			}
			if n < uiCoachMin {
				return noModel(fmt.Sprintf("Do nothing: it needs %d named sessions and there are %d.", uiCoachMin, n))
			}
			c := m.coachGet()
			if !c.At.IsZero() && (time.Since(c.At) < uiCoachEvery || n == c.Based) {
				return noModel("Do nothing: it last ran " + workerAgo(c.At) + " and no new sessions have been named since.")
			}
			return workerPreview{Would: "Send up to 25 session lines to the model and keep up to 6 suggestions.", Items: n, InBytes: 7000, EstTokens: 3000}
		},
		Run: func(rc *workerRun) {
			c, err := m.coachRun()
			if err != nil {
				rc.Fail(err)
				return
			}
			rc.Did(itoaPlural(len(c.Items), "suggestion"))
		}})
	r.Register(workerSpec{ID: "scout", Label: "Scout", Process: "page", Class: workerPaid, Every: uiAutoScoutEvery, Budget: 150000, Typical: workerScoutSearchTokens + 2000, CacheTTL: 12 * time.Hour, Version: "1",
		Does: "While you are working, picks one useful web search from what your sessions keep running into, runs it, and files the findings in History.", Why: "Keeps you current on the tools and errors you actually meet, without you stopping to search.",
		Schedule: "At most once an hour, only while a session changed in the last 90 minutes, and only if you switched it on", Harnesses: workerAllHarnesses + " The search itself runs through Claude.",
		Inv: workerInv{Trigger: "The 2 minute tick, when the hour has passed and you are active", Reads: "Up to 25 one-line session summaries from the last week", Sends: "A short topic request (about 2,000 tokens), then a web search of about 12,000 tokens (an estimate). The search sees general technical terms only: never a folder, path, link, person or ticket",
			Writes: "The scout's findings in History (500 kept)", Fails: "The hour is spent either way, so a failing advisor is not asked every tick", Pause: "Turn the scout off on the Scout page, Pause new work, or Pause background analysis"},
		Preview: func() workerPreview {
			x := m.workerIdx()
			if !x.AutoScout {
				return noModel("Do nothing: the hourly scout is off. Switch it on from the Scout page.")
			}
			if !x.LastScout.IsZero() && time.Since(x.LastScout) < uiAutoScoutEvery {
				return noModel("Do nothing: it last ran " + workerAgo(x.LastScout) + ".")
			}
			lib := m.sessionLibrary()
			active := false
			for _, s := range lib.Sessions {
				if time.Since(s.Updated) < uiAutoScoutActive {
					active = true
					break
				}
			}
			if !active {
				return noModel("Do nothing new: nothing was worked on lately, so it would only merge earlier findings (see the digest).")
			}
			return workerPreview{Would: "Ask the model for one search topic, then run that web search.", Items: 25, InBytes: 7000, EstTokens: workerScoutSearchTokens + 2000}
		},
		Run: func(rc *workerRun) {
			if m.paused() {
				rc.Detail("New work is paused")
				return
			}
			m.idxMu.Lock()
			m.loadIndexLocked()
			m.index.LastScout = time.Time{}
			m.saveIndexLocked()
			m.idxMu.Unlock()
			if n := m.scoutIfDue(); n > 0 {
				rc.Charge(workerScoutSearchTokens * int64(n))
				rc.Did(itoaPlural(n, "search") + " started")
			} else {
				rc.Detail("No search was started (it needs the scout switched on, a few named sessions and recent activity)")
			}
		}})
	r.Register(workerSpec{ID: "scout-digest", Label: "Scout digest", Process: "page", Class: workerCheap, Every: uiDigestEvery, Budget: 20000, Typical: 3000, Version: "1",
		Does: "When you have been away, merges the scout's recent findings into at most three suggestions and drops repeats.", Why: "Several findings are easier to act on as three clear suggestions.",
		Schedule: "At most every 12 hours, only when you are not active, and only with at least 2 new findings", Harnesses: "Reads the scout's own findings, not sessions.",
		Inv: workerInv{Trigger: "Inside the scout tick, when nothing was worked on lately", Reads: "Up to 12 scout findings since the last digest", Sends: "Those findings, redacted, about 3,000 tokens", Writes: "One digest entry in History",
			Fails: "The 12 hours are spent either way", Pause: "Pause new work or Pause background analysis"}})
	r.Register(workerSpec{ID: "scheduled-agents", Label: "Scheduled agents", Process: "page", Class: workerPaid, Every: 0,
		Does: "Starts one of your own approved agents when its schedule says it is due, then lets it run like any task.", Why: "These are agents you set up to do recurring work; this is only the clock that starts them.",
		Schedule: "Checked every 2 minutes; each agent has its own schedule", Harnesses: "Runs the agent in the harness chosen for it (Claude, Codex or Cursor).",
		Inv: workerInv{Trigger: "The 2 minute tick, one agent per tick", Reads: "Your agents' schedules", Sends: "A whole agent session, so its tokens are not metered here (see Savings)", Writes: "The agent's run history and notes",
			Fails: "Shown on the agent's own card", Pause: "Pause new work, or Pause on the agent's own card"},
		Preview: func() workerPreview {
			due := 0
			for _, id := range m.identityList() {
				d, _ := uiScheduleInterval(id.Schedule)
				if id.Approved && id.Enabled && !id.Archived && d > 0 && (id.LastRun.IsZero() || time.Since(id.LastRun) >= d) && !id.busy() {
					due++
				}
			}
			if due == 0 {
				return noModel("Do nothing: no scheduled agent is due.")
			}
			return workerPreview{Would: fmt.Sprintf("Start one of the %d scheduled agents that are due. It runs as a full agent session.", due), Items: due}
		}})
	r.Register(workerSpec{ID: "agent-proposals", Exempt: m.catchingUp, Label: "Agent proposals", Process: "page", Class: workerCheap, NoCache: true, Every: uiAgentCheckEvery, Budget: 80000, Typical: 14000, Version: "1",
		Does: "Finds work you have asked agents to do again and again and drafts an agent that could do it.", Why: "Repetition is the clearest sign that a task deserves its own agent.",
		Schedule: "At most every 12 hours, and only after 5 more sessions have been named", Harnesses: workerAllHarnesses,
		Inv: workerInv{Trigger: "The 2 minute tick, when 12 hours and 5 new sessions have passed", Reads: "Counted repeats from the session library, plus the jobs the advisor names from short session lines (checked in code against the sessions it cites)", Sends: "Up to three short looks at your recent sessions (about 4,000 tokens each), then the strongest repeat with a few examples and the calls it really ran", Writes: "At most a few proposals waiting for your approval",
			Fails: "Tries again at the next tick, then backs off", Pause: "Pause new work or Pause background analysis"},
		Preview: dueCheck(uiCoachMin, uiAgentCheckEvery, uiAgentCheckNew, func(x workerIdxView) (time.Time, int) { return x.LastAgent, x.AgentBased }, 3000, 6000, "Look for repeated work and, if there is a clear pattern, ask the model to draft an agent for it."),
		Run: func(rc *workerRun) {
			n, err := m.agentSuggestRun()
			if err != nil {
				rc.Fail(err)
				return
			}
			rc.Did(itoaPlural(n, "proposal"))
		}})
	r.Register(workerSpec{ID: "job-proposals", Exempt: m.catchingUp, Label: "Background job proposals", Process: "page", Class: workerCheap, Every: uiJobCheckEvery, Budget: 40000, Typical: 3000, Version: "1",
		Does: "Finds chores you keep doing by hand (running the tests, say) and proposes a scheduled job that runs the fixed command with no model.", Why: "A chore that repeats should cost nothing: a job is a plain command at a set time.",
		Schedule: "At most every 3 days, and only after 10 more sessions have been named", Harnesses: workerAllHarnesses,
		Inv: workerInv{Trigger: "The 2 minute tick, when 72 hours and 10 new sessions have passed", Reads: "Counted repeats from the library and your existing jobs", Sends: "The strongest repeat and the job names, about 3,000 tokens", Writes: "At most a waiting proposal; nothing runs until you approve it",
			Fails: "Tries again at the next tick, then backs off", Pause: "Pause new work or Pause background analysis"},
		Preview: dueCheck(uiCoachMin, uiJobCheckEvery, uiJobCheckNewSess, func(x workerIdxView) (time.Time, int) { return x.LastJob, x.JobBased }, 3000, 5000, "Look for a repeated chore and, if there is a clear one, ask the model to propose a job for it."),
		Run: func(rc *workerRun) {
			n, err := m.jobSuggestRun()
			if err != nil {
				rc.Fail(err)
				return
			}
			rc.Did(itoaPlural(n, "proposal"))
		}})
	r.Register(workerSpec{ID: "rules-draft", Label: "dev-workflow watcher", Process: "page", Class: workerCheap, Every: uiRulesEvery, Budget: 40000, Typical: 5000, Version: "1",
		Does: "Keeps your dev-workflow skill, a replica of your own dev rules (what you work on and how, your build, test, release and review habits, conventions, the rules you follow, and the repos, hosts, services, MCP servers and tools you have access to, by name and purpose only), so any AI reading it knows how you work. It watches your sessions and the lasting preferences the goal reader notices, and drafts an update to the whole skill, changing only what that evidence supports and showing exactly what would change, including any rule it removes. Goal changes you type into a task come from the same watching: each one is shown as an updated goal for you to accept or keep.", Why: "Every agent should know how you work, and the rules drift as you do.",
		Schedule: "At most once a day, after 5 more sessions have been named; sooner (not within 6 hours of the last look) when 2 new preference hints are waiting", Harnesses: "Rewrites your whole shared dev-workflow skill (which every harness reads) only after you approve, with a one-time backup and a refusal if the file changed meanwhile. Does nothing without that skill.",
		Inv: workerInv{Trigger: "The 2 minute tick, when 24 hours and 5 new sessions have passed, or 2 unused preference hints are waiting", Reads: "The whole current skill file, the unused preference hints, folder and tool counts, and up to 25 session lines", Sends: "Those, redacted, about 5,000 tokens or more for a long skill", Writes: "One draft waiting for approval; nothing is written to your dev-workflow skill until you approve",
			Fails: "Tries again at the next tick, then backs off. A draft that fails the checks (name, secrets, size, shrinking over a quarter, an unlisted never or approval rule removed) is dropped with the reason shown; so is one that is the same as, or nearly the same as, one you turned down", Pause: "Pause new work or Pause background analysis"},
		Preview: dueCheck(uiRulesMinNamed, uiRulesEvery, uiRulesNewSession, func(x workerIdxView) (time.Time, int) { return x.LastR, x.RulesBased }, 5000, 12000, "Ask the model to update your dev-workflow skill from your recent sessions and preference hints and show the difference."),
		Run: func(rc *workerRun) {
			added, err := m.rulesPropose()
			if err != nil {
				rc.Fail(err)
				return
			}
			if added {
				rc.Did("a new draft is waiting")
			} else {
				rc.Did("no change needed")
			}
		}})
	r.Register(workerSpec{ID: "agent-evals", Label: "Agent evals refresh", Process: "page", Class: workerCheap, Every: uiAgentEvalsRefreshEvery, Budget: 40000, Typical: 6000, Version: "1",
		Does: "Checks the evals of each of your named agents. When an agent has none, changed since its cases were written, or failed every attempt of a case, it proposes new cases, and flags cases that may no longer fit.", Why: "An eval only protects an agent while it matches what the agent does now.",
		Schedule: "At most every 6 hours, and only when session analysis is on", Harnesses: workerAllHarnesses,
		Inv: workerInv{Trigger: "The 2 minute tick, when 6 hours have passed", Reads: "Each approved agent's role, instructions, tools, eval cases and last run result", Sends: "For an agent that needs it, its role, instructions and tool names, redacted, about 3,000 tokens; nothing for an agent whose evals are current", Writes: "Proposed cases (never approved), flags on cases that may be outdated (never removed), and one Advisor item per agent",
			Fails: "Tries again at the next refresh. It never runs an eval and never approves or deletes a case", Pause: "Pause new work or Pause background analysis"},
		Preview: func() workerPreview {
			if _, on := named(); !on {
				return noModel("Do nothing: session analysis is off.")
			}
			if t, err := time.Parse(time.RFC3339, uiDB().metaGet("agentevals_refresh")); err == nil && time.Since(t) < uiAgentEvalsRefreshEvery {
				return noModel("Do nothing: it last ran " + workerAgo(t) + ".")
			}
			return workerPreview{Would: "Check each agent's evals in code, and ask the model for new cases only for agents that need them.", Items: 1, InBytes: 4000, EstTokens: 3000}
		},
		Run: func(rc *workerRun) {
			p, f, ran := m.agentEvalsRefresh()
			switch {
			case !ran:
				rc.Detail("Nothing to do yet (paused, analysis off, or checked in the last 6 hours)")
			default:
				rc.Did(itoaPlural(p, "case") + " proposed, " + itoaPlural(f, "case") + " flagged")
			}
		}})
	r.Register(workerSpec{ID: "eval-schedule", Label: "Scheduled eval suite", Process: "page", Class: workerPaid, Every: 7 * 24 * time.Hour,
		Does: "When you turn it on, runs your eval suite once a week (or daily): each case gets a fresh agent session and a judge, saturated cases only sampled.", Why: "A regression is cheapest to find when something checks for it, not when you remember to.",
		Schedule: "Off by default. Weekly or daily once you choose it on the Evals page, within the eval budget", Harnesses: "Each case runs on the harness its session came from, and a different installed harness judges it when there is one.",
		Inv: workerInv{Trigger: "The 2 minute tick, when the chosen interval has passed since the last scheduled start", Reads: "Your eval cases, past results and the eval budget", Sends: "Whole agent sessions and a short judge call per case; tokens are not metered here, the eval budget (per run, per day) caps the dollars", Writes: "Eval runs on the Evals page, and the time of the last start",
			Fails: "A suite with nothing to run is not retried until the next interval", Pause: "Pause new work, Pause background analysis, or set the schedule to off"},
		Preview: m.evalSchedulePreview,
		Run: func(rc *workerRun) {
			if m.paused() {
				rc.Detail("New work is paused")
				return
			}
			uiDB().del("evalsched", "last") // a forced run ignores the interval
			if why, ok := m.evalScheduleIfDue(); ok {
				rc.Did(why)
			} else {
				rc.Detail("Nothing started. " + why)
			}
		}})
	r.Register(workerSpec{ID: "mcp-sync", Label: "Sync with your other machines", Process: "page", Class: workerPaid, Every: uiSyncAutoEvery, Budget: 120000, Typical: 33000, Version: "1",
		Does: "Saves reduced session and task records, agent definitions, and rules to your Cully MCP.", Why: "You can find and continue work on the other machines connected to your Cully memory.",
		Schedule: "Every 30 minutes after you opt in, up to three calls in MCP mode", Harnesses: workerAllHarnesses,
		Inv: workerInv{Trigger: "The periodic tick after opt-in and the sync interval", Reads: "Saved session and task summaries, agent definitions, and rules",
			Sends: "Reduced records through the configured Cully MCP", Writes: "A watermark for each saved record",
			Fails: "Unsaved records can be retried", Pause: "Pause this worker, background analysis, or new work"}})
	r.Register(workerSpec{ID: "memory-sync", Label: "Save to Cully memory", Process: "page", Class: workerFree, Every: uiAgentSyncEvery,
		Does: "Saves your agents and the summaries of finished tasks and sessions to Cully memory so they can be found by meaning later, from any machine.", Why: "Past work is only useful if it can be found.",
		Schedule: "At most every 10 minutes, a few items at a time, each saved once", Harnesses: "Saves summaries of Claude, Codex and Cursor sessions; it never sends transcripts.",
		Inv: workerInv{Trigger: "The 2 minute tick, at most every 10 minutes", Reads: "Analysed summaries not yet saved", Sends: "A short summary per item to the Cully MCP, not to a model; nothing when it is not connected", Writes: "Notes in Cully memory, and a saved mark in the index",
			Fails: "Items stay unsaved and are tried again", Pause: "Not pausable; it only copies finished summaries"}})
	r.Register(workerSpec{ID: "request-summaries", Label: "Request summaries", Process: "page", Class: workerCheap, Budget: 20000, Typical: 600, Version: "1",
		Does: "Writes a short label for each message you sent a task, so the task rail lists what you asked instead of what you typed.", Why: "A long prompt is hard to scan in a list.",
		Schedule: "When you open a task that has messages without a label, one call for up to 12 of them", Harnesses: workerAllHarnesses,
		Inv: workerInv{Trigger: "Opening a task's rail", Reads: "The messages you sent that task, with secrets removed", Sends: "Those messages, about 600 tokens", Writes: "A label for each message; nothing else",
			Fails: "After two failed tries a plain trimmed first clause is shown instead", Pause: "Pause new work or Pause background analysis"}})
	r.Register(workerSpec{ID: "task-titles", Label: "Task titles", Process: "page", Class: workerFree,
		Does: "Replaces a weak task name with the title of its analysed session.", Why: "A task called \"fix\" is no use a month later.", Schedule: "Every 2 minutes, in code only", Harnesses: workerAllHarnesses,
		Inv: workerInv{Trigger: "The 2 minute tick", Reads: "Task names and session titles", Sends: "Nothing", Writes: "A task's title when a better one exists", Fails: "Skips", Pause: "Not pausable; it is a few comparisons"}})
	r.Register(workerSpec{ID: "harness-probe", Label: "Connected servers check", Process: "page", Class: workerFree, Every: 12 * time.Hour,
		Does: "Asks Claude which MCP servers are connected and their tool names, once when the page starts if that is not already known.", Why: "The Harness page needs to show what your agents can reach.",
		Schedule: "Once at start, and only if what is known is more than 12 hours old", Harnesses: "Claude only; Codex and Cursor do not report their servers to Cully this way.",
		Inv: workerInv{Trigger: "Page start", Reads: "The output of the Claude command that lists servers", Sends: "Nothing to a model", Writes: "A cache of server and tool names", Fails: "Shows the servers as unknown", Pause: "Not pausable; it runs once"}})
}

// identityRunStamp is the newest start among scheduled agents, to tell whether a tick started one.
func (m *uiManager) identityRunStamp() time.Time {
	var t time.Time
	for _, id := range m.identityList() {
		if id.LastRun.After(t) {
			t = id.LastRun
		}
	}
	return t
}

// backgroundTick is the page's periodic work, run through the registry. It is what indexerTick and the
// curator both call, so the order and the work are exactly what they were; the registry only adds single-flight,
// pause, budget, backoff and records. rounds is how many analysis rounds to try (2 for the page, 20 for the curator).
func (m *uiManager) backgroundTick(rounds int) (analysed int) {
	reg := m.workers()
	do := func(id string, fn func(*workerRun)) { reg.Do(id, workerOpt{}, fn) }
	do("session-index", func(rc *workerRun) {
		before := m.workerKnownSessions()
		m.indexSessions(200)
		if d := m.workerKnownSessions() - before; d > 0 {
			rc.Did(itoaPlural(d, "new session") + " found")
		}
	})
	do("session-analysis", func(rc *workerRun) {
		if m.catchingUp() {
			rounds *= 5
		}
		for i := 0; i < rounds; i++ {
			n := m.analyzeNext()
			if n == 0 {
				break
			}
			analysed += n
		}
		if analysed > 0 {
			rc.Did(itoaPlural(analysed, "session") + " analysed")
		}
	})
	do("coach", func(rc *workerRun) { m.coachIfDue() })
	do("hook-advisor", func(rc *workerRun) { m.hookAdviceIfDue() })
	do("scout", func(rc *workerRun) {
		if n := m.scoutIfDue(); n > 0 {
			rc.Charge(workerScoutSearchTokens * int64(n))
			rc.Did(itoaPlural(n, "search") + " started")
		}
	})
	do("scheduled-agents", func(rc *workerRun) {
		before := m.identityRunStamp()
		m.identitiesDue()
		if m.identityRunStamp().After(before) {
			rc.Did("started a scheduled agent")
		}
	})
	do("agent-proposals", func(rc *workerRun) { m.agentSuggestIfDue(); m.agentImproveIfDue() })
	do("job-proposals", func(rc *workerRun) { m.jobSuggestIfDue() })
	do("rules-draft", func(rc *workerRun) { m.rulesIfDue() })
	do("agent-evals", func(rc *workerRun) {
		if p, f, ran := m.agentEvalsRefresh(); ran && p+f > 0 {
			rc.Did(itoaPlural(p, "case") + " proposed, " + itoaPlural(f, "case") + " flagged")
		}
	})
	do("eval-schedule", func(rc *workerRun) {
		if why, ok := m.evalScheduleIfDue(); ok {
			rc.Did(why)
		}
	})
	do("mcp-sync", func(rc *workerRun) {
		result, ran := m.mcpSyncIfDue()
		if !ran {
			return
		}
		if result.Calls > 0 {
			rc.Charge(11000 * int64(result.Calls))
		}
		if result.Sent > 0 {
			rc.Did("saved " + itoaPlural(result.Sent, "record") + " to Cully memory")
		}
		if result.Error != "" {
			rc.Fail(fmt.Errorf("Cully MCP sync did not finish"))
		}
	})
	do("memory-sync", func(rc *workerRun) {
		m.syncMu.Lock()
		a, t := m.syncAt, m.taskSyncAt
		m.syncMu.Unlock()
		m.syncAgentsIfDue()
		m.syncTasksIfDue()
		m.syncMu.Lock()
		ran := !m.syncAt.Equal(a) || !m.taskSyncAt.Equal(t)
		m.syncMu.Unlock()
		if ran {
			rc.Did("checked for items to save")
		}
	})
	do("task-titles", func(rc *workerRun) {
		if n := m.retitleTasks(); n > 0 {
			rc.Did(itoaPlural(n, "title") + " improved")
		}
	})
	return analysed
}

func (m *uiManager) workerKnownSessions() int {
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	return len(m.index.Sessions)
}

// probeOnStart runs the connected-servers check once through the registry.
func (m *uiManager) probeOnStart() {
	m.workers().Do("harness-probe", workerOpt{}, func(rc *workerRun) {
		if n := m.initKnown(); n != nil && time.Since(n.Seen) < 12*time.Hour && m.lastMCPSeen() > 0 {
			return
		}
		m.probeIfDue()
		rc.Did("checked the connected servers")
	})
}

// Charge lets a worker's own function add tokens it spent outside the model wrapper.
func (w *workerRun) Charge(tokens int64) { w.reg.Charge(w.id, tokens) }

var workerBlockedCache struct {
	sync.Mutex
	at     map[string]time.Time
	reason map[string]string
}

// workerBlocked is what the daemon asks before starting model work of its own. The answer is reused for a few
// seconds, because the advisor loop asks every 400 ms and the answer lives in the database.
func workerBlocked(id string) string {
	id = uiStorePath() + "|" + id // another Cully folder (a test) is another answer
	c := &workerBlockedCache
	c.Lock()
	defer c.Unlock()
	if c.at == nil {
		c.at, c.reason = map[string]time.Time{}, map[string]string{}
	}
	if t, ok := c.at[id]; ok && time.Since(t) < 5*time.Second {
		return c.reason[id]
	}
	why := daemonWorkers().Blocked(id[strings.LastIndex(id, "|")+1:])
	c.at[id], c.reason[id] = time.Now(), why
	return why
}

// workerChargeDaemon adds an estimate for work the daemon did (bytes sent and received, four a token).
func workerChargeDaemon(id string, bytes int) {
	if bytes > 0 {
		daemonWorkers().Charge(id, int64(bytes)/4)
	}
}

// dropStaleAdvisorJobs removes queued advisor refreshes older than max. While background work is paused or
// over budget they would otherwise all run, on old signals, the moment it resumes.
func dropStaleAdvisorJobs(max time.Duration) {
	entries, err := os.ReadDir(jobDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".job") {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > max {
			_ = os.Remove(filepath.Join(jobDir(), e.Name()))
		}
	}
}
