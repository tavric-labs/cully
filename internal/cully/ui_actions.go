package cully

import (
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Things you can do from the terminal that the page can do too: set up an
// agent, start the advisor, connect the Cully MCP, run a job, run a scout.
// Each calls the same code the terminal command calls. The functions are
// variables so tests never start real processes or change real settings.

var uiStartAdvisor = StartDaemonDetached

var uiAddMCP = func(agent, endpoint string) error { return AddMCP(io.Discard, agent, endpoint, true) }

var uiStartJob = func(name string) error {
	jobs, err := loadJobs(jobsConfigFile())
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if j.Name != name {
			continue
		}
		done, err := startJob(j, jobsNow(), true, io.Discard)
		if err != nil {
			return err
		}
		go func() { <-done }() // the job's own record keeps the result
		return nil
	}
	return errors.New("no such job")
}

// uiEnableAgent sets up an agent's session tracking and Cully skill, the same
// steps `cully setup --agent X` takes without an MCP. Other settings stay as
// they are.
func uiEnableAgent(agent string) (string, error) {
	if !uiKnownAgent(agent) {
		return "", errors.New("unknown agent")
	}
	if err := installAgents("", false, agent); err != nil {
		return "", err
	}
	return AGENTNAME(agent) + " is set up. Restart any open " + AGENTNAME(agent) + " sessions so they pick it up.", nil
}

// AGENTNAME is the display name used in messages.
func AGENTNAME(agent string) string {
	switch agent {
	case "claude":
		return "Claude"
	case "codex":
		return "Codex"
	case "cursor":
		return "Cursor"
	}
	return agent
}

// ---- jobs ----

type uiJobRunView struct {
	ID      string    `json:"id"`
	Start   time.Time `json:"start"`
	Seconds int       `json:"seconds"`
	Status  string    `json:"status"` // ok, failed or timeout
	Tail    string    `json:"tail,omitempty"`
	Result  string    `json:"result,omitempty"` // the run's CULLY_RESULT object, as JSON text
	Manual  bool      `json:"manual,omitempty"`
}

type uiJobView struct {
	Name     string         `json:"name"`
	After    string         `json:"after"`
	Program  string         `json:"program"` // the program only; arguments can hold secrets
	Folder   string         `json:"folder,omitempty"`
	Running  bool           `json:"running"`
	Schedule string         `json:"schedule"` // as set: "", daily, weekdays, hourly, every 2h or in 30m
	When     string         `json:"when"`     // the schedule in words
	MaxRuns  int            `json:"maxRuns,omitempty"`
	Runs     int            `json:"runs"`
	Paused   bool           `json:"paused"`
	State    string         `json:"state"` // running, paused, scheduled or done
	Next     time.Time      `json:"next,omitzero"`
	Streak   int            `json:"streak"`  // failed runs in a row, newest first
	History  []uiJobRunView `json:"history"` // the last 20 runs, newest first
}

func uiJobWhen(j scheduledJob) string {
	switch kind, _ := jobScheduleKind(j); kind {
	case jobOnce:
		return "once, " + j.Schedule
	case jobInterval:
		return j.Schedule
	case jobWeekdays:
		return "every weekday after " + j.After
	}
	return "every day after " + j.After
}

func uiJobs() []uiJobView {
	jobs, err := loadJobs(jobsConfigFile())
	out := []uiJobView{}
	if err != nil {
		return out
	}
	states := readJobStates()
	now := jobsNow()
	for _, j := range jobs {
		v := uiJobView{Name: j.Name, After: j.After, Schedule: j.Schedule, When: uiJobWhen(j), MaxRuns: j.MaxRuns, History: []uiJobRunView{}}
		if len(j.Command) > 0 {
			v.Program = filepath.Base(j.Command[0])
		} else if j.Agent != nil {
			v.Program = "agent task, read-only"
			v.Folder = filepath.Base(j.Agent.Folder)
		}
		if f := uiJobFolderArg(j.Command); f != "" && f != "." {
			v.Folder = filepath.Base(f)
		}
		st := states[j.Name]
		if st == nil {
			st = &jobState{}
		}
		if st.PID > 0 {
			v.Running = processAlive(st.PID)
		}
		v.Paused, v.Runs = st.Paused, st.Runs
		runs := jobHistory(j.Name)
		v.Streak = jobFailureStreak(runs)
		for _, r := range runs {
			v.History = append(v.History, uiJobRunView{ID: jobRunID(r), Start: r.Start, Seconds: int(r.End.Sub(r.Start).Seconds()), Status: r.Status, Tail: r.Tail, Result: r.Result, Manual: r.Manual})
		}
		v.Next = jobNext(j, *st, now)
		switch due, why := jobDue(j, *st, now); {
		case v.Running:
			v.State = "running"
		case st.Paused:
			v.State = "paused"
		case !due && (why == "finished" || why == "run limit reached"):
			v.State = "done"
		default:
			v.State = "scheduled"
		}
		out = append(out, v)
	}
	return out
}

// ---- standalone scouts ----

const (
	uiScoutQueryMax = 500
	uiScoutRunsMax  = 2  // running at once
	uiScoutKeep     = 10 // runs kept in memory
)

type uiScoutRunView struct {
	ID      string    `json:"id"`
	Query   string    `json:"query"`
	Status  string    `json:"status"` // running, ok or failed
	Detail  string    `json:"detail,omitempty"`
	Log     []string  `json:"log"`
	Output  string    `json:"output,omitempty"`
	Started time.Time `json:"started"`
}

type uiScoutRuns struct {
	mu   sync.Mutex
	runs []*uiScoutRunView
}

func (m *uiManager) scoutRuns() []uiScoutRunView {
	m.scout.mu.Lock()
	defer m.scout.mu.Unlock()
	out := make([]uiScoutRunView, 0, len(m.scout.runs))
	for i := len(m.scout.runs) - 1; i >= 0; i-- {
		r := *m.scout.runs[i]
		r.Log = append([]string{}, r.Log...)
		out = append(out, r)
	}
	return out
}

// startScout researches a question on the web without starting an agent. The
// findings can be copied or used in a new task.
func (m *uiManager) startScout(query string) (uiScoutRunView, error) {
	return m.startScoutFrom(query, "Started from the page")
}

// startScoutFrom starts a standalone scout; source says who asked, for the history.
func (m *uiManager) startScoutFrom(query, source string) (uiScoutRunView, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return uiScoutRunView{}, errors.New("say what the scout should look into")
	}
	if len([]rune(query)) > uiScoutQueryMax {
		return uiScoutRunView{}, errors.New("that question is too long")
	}
	m.scout.mu.Lock()
	running := 0
	for _, r := range m.scout.runs {
		if r.Status == "running" {
			running++
		}
	}
	if running >= uiScoutRunsMax {
		m.scout.mu.Unlock()
		return uiScoutRunView{}, errors.New("Two scouts are already running. Wait for one to finish.")
	}
	run := &uiScoutRunView{ID: uiNewID(), Query: query, Status: "running", Log: []string{}, Started: time.Now().UTC()}
	m.scout.runs = append(m.scout.runs, run)
	if len(m.scout.runs) > uiScoutKeep {
		m.scout.runs = m.scout.runs[len(m.scout.runs)-uiScoutKeep:]
	}
	view := *run
	m.scout.mu.Unlock()

	cwd := ""
	if repos := m.repoList(); len(repos) > 0 {
		cwd = repos[0].Path
	}
	if cwd == "" {
		cwd = filepath.Dir(jobsConfigFile())
	}
	prompt := "Scout the web for current best practice and known pitfalls on the topic below. Use at most 5 searches. Reply with at most 10 short lines, each with a source URL.\n\nTopic: " + query
	go func() {
		var text string
		var err error
		progress := func(line string) {
			m.scout.mu.Lock()
			if len(run.Log) < uiStageLogMax {
				run.Log = append(run.Log, uiClip(line, 300))
			}
			m.scout.mu.Unlock()
		}
		if m.cfg.ScoutStream != nil && m.advisorHarness(true) == "claude" {
			ctx, cancel := contextWithScoutBudget()
			defer cancel()
			text, err = m.cfg.ScoutStream(ctx, cwd, prompt, progress)
		} else {
			text, err = m.cfg.Advisor(m.advisorHarness(true), cwd, true, prompt)
		}
		m.scout.mu.Lock()
		defer m.scout.mu.Unlock()
		if err == nil && uiClaudeLoginError.MatchString(strings.TrimSpace(text)) {
			// Claude prints "Not logged in" as its answer and exits cleanly; that is not a finding.
			run.Status, run.Detail = "failed", "Claude Code needs sign-in. Run claude auth login where Cully runs Claude, then run the scout again."
			return
		}
		if err == nil && uiClaudeQuota.MatchString(strings.TrimSpace(text)) {
			run.Status, run.Detail = "failed", "Claude is at its usage limit, so the scout could not search. Try again after the limit resets."
			return
		}
		if err != nil || strings.TrimSpace(text) == "" {
			run.Status, run.Detail = "failed", "The scout could not finish. Try again in a few minutes."
			if err != nil {
				run.Detail = "The scout could not finish: " + uiClip(err.Error(), 200) + " Try again in a few minutes."
			}
			return
		}
		run.Status, run.Output = "ok", text
		m.recordResearch(uiResearchRec{Kind: "scout", Source: source, Repo: cwd, Query: query, Text: text})
	}()
	return view, nil
}
