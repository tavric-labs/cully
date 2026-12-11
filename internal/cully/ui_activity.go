package cully

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// What is happening inside a task, as far as its harness says. Claude reports subagents (the Agent or Task
// tool), workflows, and background shell jobs, both as tool calls and as task_started, task_progress and
// task_notification lines, and marks every message a subagent produces with the id of the call that started it.
// Codex and Cursor report only the tool calls they have in flight, so for them nothing else is shown and the
// panel says so. The record is built from events the task already received: no model call, no transcript
// text, and titles go through the same redaction as the feed.

const (
	uiActSubagent   = "subagent"
	uiActWorkflow   = "workflow"
	uiActBackground = "background"
	uiActCall       = "call" // a tool call in flight; the only thing Codex and Cursor report

	uiActMaxItems    = 80
	uiActKeepDone    = 20
	uiActTitleMax    = 120
	uiActLastMax     = 80
	uiActShellResult = 400
)

// uiActNote is one fact about inner activity, taken from one parsed harness line.
type uiActNote struct {
	Op        string // start, sub, result, ref, task
	ToolUseID string // the call it belongs to
	ParentID  string // sub: the call that started the subagent
	TaskID    string // task: the harness's own id
	Sub       string // task: started, progress, notification or updated
	Kind      string
	Name      string // subagent type, workflow name, or the tool
	Title     string
	Last      string
	Status    string
	Text      string // result: the start of the result text, used for the shell id and the final status only
	ShellID   string // ref: the background job a later call asks about
	Failed    bool
	Async     bool // the call returns at once and the work goes on
	Kill      bool // ref: the call stops the job
	Tools     int
	Tokens    int
}

type uiActItem struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Name       string    `json:"name,omitempty"`
	Title      string    `json:"title"`
	State      string    `json:"state"` // running, done, failed or stopped
	Started    time.Time `json:"started"`
	Updated    time.Time `json:"updated"`
	ElapsedSec int       `json:"elapsedSec"`
	Tools      int       `json:"tools,omitempty"`
	Tokens     int       `json:"tokens,omitempty"`
	Last       string    `json:"last,omitempty"`

	ended time.Time
	async bool
}

type uiActRef struct {
	shell string
	kill  bool
}

type uiActivityTracker struct {
	mu     sync.Mutex
	items  []*uiActItem
	byUse  map[string]*uiActItem
	byTask map[string]*uiActItem
	shells map[string]*uiActItem
	refs   map[string]uiActRef
	seq    int
}

// uiActivityBrief is what the task list carries: running counts and the latest action.
type uiActivityBrief struct {
	Subagents  int    `json:"subagents,omitempty"`
	Workflows  int    `json:"workflows,omitempty"`
	Background int    `json:"background,omitempty"`
	Calls      int    `json:"calls,omitempty"`
	Latest     string `json:"latest,omitempty"`
	Harness    string `json:"harness,omitempty"`
}

// uiTaskActivity is what the task's Activity panel shows.
type uiTaskActivity struct {
	Harness string          `json:"harness"`
	Label   string          `json:"label"`
	Reports []string        `json:"reports"` // what this harness reports, in plain words
	Note    string          `json:"note,omitempty"`
	Running bool            `json:"running"` // the task itself is still working
	Brief   uiActivityBrief `json:"brief"`
	Items   []uiActItem     `json:"items"`
}

var uiActShellID = regexp.MustCompile(`(?i)\bID:?\s+([A-Za-z0-9_-]{3,40})`)

func uiActClip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

func uiActTerminal(status string) (state string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "complete", "done", "success", "succeeded", "finished":
		return "done", true
	case "failed", "error", "errored":
		return "failed", true
	case "stopped", "killed", "cancelled", "canceled", "aborted":
		return "stopped", true
	}
	return "", false
}

func (t *uiActivityTracker) init() {
	if t.byUse == nil {
		t.byUse, t.byTask, t.shells, t.refs = map[string]*uiActItem{}, map[string]*uiActItem{}, map[string]*uiActItem{}, map[string]uiActRef{}
	}
}

func (t *uiActivityTracker) add(kind, name, title string, now time.Time) *uiActItem {
	t.seq++
	it := &uiActItem{ID: "a" + uiItoa(t.seq), Kind: kind, Name: name, Title: title, State: "running", Started: now, Updated: now}
	t.items = append(t.items, it)
	if len(t.items) > uiActMaxItems {
		for i, old := range t.items { // forget the oldest finished one; a running one is never dropped
			if old.State != "running" {
				t.items = append(t.items[:i], t.items[i+1:]...)
				t.forget(old)
				break
			}
		}
	}
	return it
}

// forget drops every index entry that still points at an item that left the list, so a long task does not keep
// them (and the items) alive.
func (t *uiActivityTracker) forget(it *uiActItem) {
	for id, v := range t.byUse {
		if v == it {
			delete(t.byUse, id)
		}
	}
	for id, v := range t.byTask {
		if v == it {
			delete(t.byTask, id)
		}
	}
	for id, v := range t.shells {
		if v == it {
			delete(t.shells, id)
		}
	}
}

// endAll closes everything still running: the task has ended, and what it started ended with it.
func (t *uiActivityTracker) endAll(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, it := range t.items {
		t.finish(it, "stopped", now)
	}
	for id := range t.refs {
		delete(t.refs, id)
	}
}

func (t *uiActivityTracker) finish(it *uiActItem, state string, now time.Time) {
	if it == nil || it.State != "running" {
		return
	}
	it.State, it.ended, it.Updated = state, now, now
}

// apply folds the notes of one line in. A note about a call the tracker never saw start is ignored, except a
// task line, which can open an item itself.
func (t *uiActivityTracker) apply(notes []uiActNote, now time.Time) {
	if len(notes) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.init()
	for _, n := range notes {
		switch n.Op {
		case "start":
			if n.ToolUseID == "" || t.byUse[n.ToolUseID] != nil {
				continue
			}
			it := t.add(n.Kind, n.Name, n.Title, now)
			it.async = n.Async
			t.byUse[n.ToolUseID] = it
		case "sub":
			if it := t.byUse[n.ParentID]; it != nil && it.State == "running" {
				it.Tools++
				it.Last, it.Updated = n.Last, now
			}
		case "ref":
			if n.ToolUseID != "" {
				t.refs[n.ToolUseID] = uiActRef{shell: n.ShellID, kill: n.Kill}
			}
		case "result":
			t.result(n, now)
		case "task":
			t.task(n, now)
		}
	}
	if len(t.byUse) > 4*uiActMaxItems { // calls that never came back must not pile up
		for id, it := range t.byUse {
			if it.State != "running" {
				delete(t.byUse, id)
			}
		}
		for id, it := range t.byTask {
			if it.State != "running" {
				delete(t.byTask, id)
			}
		}
		for id, it := range t.shells {
			if it.State != "running" {
				delete(t.shells, id)
			}
		}
		for id := range t.refs {
			delete(t.refs, id)
		}
	}
}

func (t *uiActivityTracker) result(n uiActNote, now time.Time) {
	if ref, ok := t.refs[n.ToolUseID]; ok {
		delete(t.refs, n.ToolUseID)
		it := t.shells[ref.shell]
		if it == nil {
			it = t.byTask[ref.shell] // TaskOutput and TaskStop name the harness's task id
		}
		if it == nil {
			return
		}
		switch {
		case ref.kill && !n.Failed:
			t.finish(it, "stopped", now)
		case !ref.kill:
			it.Last, it.Updated = "checked its output", now
			low := strings.ToLower(n.Text)
			if strings.Contains(low, "<status>completed</status>") || strings.Contains(low, "<status>done</status>") {
				t.finish(it, "done", now)
			} else if strings.Contains(low, "<status>failed</status>") || strings.Contains(low, "<status>killed</status>") {
				t.finish(it, "failed", now)
			}
		}
		return
	}
	it := t.byUse[n.ToolUseID]
	if it == nil {
		return
	}
	if n.Failed {
		t.finish(it, "failed", now)
		return
	}
	if it.async {
		if it.Kind == uiActBackground {
			if m := uiActShellID.FindStringSubmatch(n.Text); m != nil {
				t.shells[m[1]] = it
			}
		}
		it.Updated = now // launched; the work goes on and a task line or a later check ends it
		return
	}
	t.finish(it, "done", now)
}

func (t *uiActivityTracker) task(n uiActNote, now time.Time) {
	it := t.byUse[n.ToolUseID]
	if it == nil && n.TaskID != "" {
		it = t.byTask[n.TaskID]
	}
	if it == nil {
		if (n.Sub != "started" && n.Sub != "progress") || n.Kind == "" {
			return // an end for work this task never saw start, or work of a kind the line does not name
		}
		it = t.add(n.Kind, n.Name, n.Title, now)
		if n.ToolUseID != "" {
			t.byUse[n.ToolUseID] = it
		}
	}
	if n.TaskID != "" {
		t.byTask[n.TaskID] = it
	}
	if it.Kind == uiActSubagent && n.Kind != "" && n.Kind != uiActSubagent {
		it.Kind = n.Kind // the task line knows better than the tool name did
	}
	if it.Name == "" {
		it.Name = n.Name
	}
	if n.Title != "" && it.Title == "" {
		it.Title = n.Title
	}
	if n.Tools > it.Tools {
		it.Tools = n.Tools
	}
	if n.Tokens > it.Tokens {
		it.Tokens = n.Tokens
	}
	if n.Last != "" {
		it.Last = n.Last
	}
	it.Updated = now
	if state, ok := uiActTerminal(n.Status); ok {
		if it.State == "running" {
			t.finish(it, state, now)
		} else if state == "failed" && it.State == "done" {
			it.State = "failed" // the closing line is the harness's last word
		}
	}
}

// endCalls closes every call still in flight; a harness that reports only calls says nothing when one is cut off.
func (t *uiActivityTracker) endCalls(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, it := range t.items {
		if it.Kind == uiActCall {
			t.finish(it, "stopped", now)
		}
	}
}

// snapshot copies the items for the panel: running first, then the latest finished ones.
func (t *uiActivityTracker) snapshot(now time.Time, active bool) []uiActItem {
	t.mu.Lock()
	defer t.mu.Unlock()
	run, done := []uiActItem{}, []uiActItem{}
	for _, it := range t.items {
		c := *it
		end := now
		if it.State != "running" && !it.ended.IsZero() {
			end = it.ended
		}
		if it.State == "running" && !active {
			c.State, end = "stopped", it.Updated // the task is over; whatever was still going ended with it
		}
		c.ElapsedSec = int(end.Sub(it.Started).Seconds())
		if c.ElapsedSec < 0 {
			c.ElapsedSec = 0
		}
		if c.State == "running" {
			run = append(run, c)
		} else {
			done = append(done, c)
		}
	}
	sort.SliceStable(run, func(i, j int) bool { return run[i].Started.Before(run[j].Started) })
	sort.SliceStable(done, func(i, j int) bool { return done[i].Updated.After(done[j].Updated) })
	if len(done) > uiActKeepDone {
		done = done[:uiActKeepDone]
	}
	return append(run, done...)
}

// brief counts what is running now and names the latest action. It is nil when nothing is.
func (t *uiActivityTracker) brief(harness string, active bool) *uiActivityBrief {
	if !active {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	b := uiActivityBrief{Harness: harness}
	var latest *uiActItem
	for _, it := range t.items {
		if it.State != "running" {
			continue
		}
		switch it.Kind {
		case uiActSubagent:
			b.Subagents++
		case uiActWorkflow:
			b.Workflows++
		case uiActBackground:
			b.Background++
		default:
			b.Calls++
		}
		if latest == nil || it.Updated.After(latest.Updated) {
			latest = it
		}
	}
	if b.Subagents+b.Workflows+b.Background+b.Calls == 0 {
		return nil
	}
	if latest != nil {
		b.Latest = latest.Last
		if b.Latest == "" {
			b.Latest = latest.Title
		}
		b.Latest = uiActClip(b.Latest, uiActLastMax)
	}
	return &b
}

// uiActHarness describes what a harness reports, for the panel and its honest empty state.
func uiActHarness(id string) (label string, reports []string, note string) {
	switch id {
	case "codex":
		return "Codex", []string{"commands and tool calls in flight"},
			"Codex does not report subagents, workflows or background jobs to Cully, so only the calls it is running now are shown."
	case "cursor":
		return "Cursor", []string{"commands and tool calls in flight"},
			"Cursor does not report subagents, workflows or background jobs to Cully, so only the calls it is running now are shown."
	}
	return "Claude", []string{"subagents", "workflows", "background shell jobs"}, ""
}

func (a *uiAgent) activityHarness() string {
	id := uiHarnessID(a.req.Harness)
	if id == "" {
		id = "claude"
	}
	return id
}

// activityBriefLocked is the count line for the task list. The caller holds a.mu.
func (a *uiAgent) activityBriefLocked() *uiActivityBrief {
	return a.activity.brief(a.activityHarness(), a.state == uiWorking || a.state == uiWaiting || a.state == uiPreparing)
}

func (a *uiAgent) activitySnapshot() uiTaskActivity {
	id := a.activityHarness()
	label, reports, note := uiActHarness(id)
	a.mu.Lock()
	running := a.state == uiWorking || a.state == uiWaiting || a.state == uiPreparing
	a.mu.Unlock()
	out := uiTaskActivity{Harness: id, Label: label, Reports: reports, Note: note, Running: running, Items: a.activity.snapshot(time.Now(), running)}
	if b := a.activity.brief(id, running); b != nil {
		out.Brief = *b
	} else {
		out.Brief = uiActivityBrief{Harness: id}
	}
	return out
}

// activityFromParsed is called for every parsed line. For Claude it records subagents, workflows and background
// jobs; for the other harnesses it records the calls in flight, which is all they report.
func (a *uiAgent) activityFromParsed(p uiParsed) {
	notes := p.Activity
	if a.activityHarness() != "claude" {
		notes = nil
		titles := map[string]string{}
		for _, ev := range p.Events {
			if ev.Kind == "tool" && ev.ID != "" {
				titles[ev.ID] = ev.Text
			}
		}
		for id, u := range p.Uses {
			title := titles[id]
			if title == "" || uiActShellLike(u.Name) {
				title = u.Name // a command line is never copied out; the feed already shows it
			}
			notes = append(notes, uiActNote{Op: "start", ToolUseID: id, Kind: uiActCall, Name: u.Name, Title: title})
		}
		for _, r := range p.Results {
			notes = append(notes, uiActNote{Op: "result", ToolUseID: r.ID, Failed: r.Failed})
		}
		if p.TurnDone {
			a.activity.endCalls(time.Now()) // a call cannot outlive its turn
		}
	}
	for i := range notes {
		n := &notes[i]
		n.Title = a.tokens.redact(uiActClip(n.Title, uiActTitleMax))
		n.Last = a.tokens.redact(uiActClip(n.Last, uiActLastMax))
		n.Name = a.tokens.redact(uiActClip(n.Name, 40))
		if root := a.worktree + "/"; a.worktree != "" {
			n.Title, n.Last = strings.ReplaceAll(n.Title, root, ""), strings.ReplaceAll(n.Last, root, "")
		}
	}
	a.activity.apply(notes, time.Now())
}

func (s *uiServer) agentActivity(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	uiJSON(w, http.StatusOK, a.activitySnapshot())
}

// uiRunningInside is one task with work going on inside it, for the Board and the Background work page.
type uiRunningInside struct {
	TaskID  string          `json:"taskId"`
	Title   string          `json:"title"`
	Harness string          `json:"harness"`
	Label   string          `json:"label"`
	Brief   uiActivityBrief `json:"brief"`
}

func (m *uiManager) runningInside() []uiRunningInside {
	out := []uiRunningInside{}
	m.mu.Lock()
	ids := append([]string(nil), m.order...)
	m.mu.Unlock()
	for i := len(ids) - 1; i >= 0; i-- { // newest first
		a, ok := m.get(ids[i])
		if !ok {
			continue
		}
		a.mu.Lock()
		b, title := a.activityBriefLocked(), a.title
		a.mu.Unlock()
		if b == nil {
			continue
		}
		label, _, _ := uiActHarness(b.Harness)
		out = append(out, uiRunningInside{TaskID: a.id, Title: title, Harness: b.Harness, Label: label, Brief: *b})
	}
	return out
}

// uiActNotesFromLine reads the inner-activity facts out of one decoded Claude stream line.
func uiActNotesFromLine(raw map[string]any, kind string, blocks []any) []uiActNote {
	var notes []uiActNote
	parent, _ := raw["parent_tool_use_id"].(string)
	switch kind {
	case "system":
		sub, _ := raw["subtype"].(string)
		var op string
		switch sub {
		case "task_started":
			op = "started"
		case "task_progress":
			op = "progress"
		case "task_notification":
			op = "notification"
		case "task_updated":
			op = "updated"
		default:
			return nil
		}
		n := uiActNote{Op: "task", Sub: op}
		n.TaskID, _ = raw["task_id"].(string)
		n.ToolUseID, _ = raw["tool_use_id"].(string)
		n.Title, _ = raw["description"].(string)
		n.Status, _ = raw["status"].(string)
		if p, ok := raw["patch"].(map[string]any); ok { // task_updated carries its change as a patch
			if s, ok := p["status"].(string); ok && n.Status == "" {
				n.Status = s
			}
			if s, ok := p["description"].(string); ok && n.Title == "" {
				n.Title = s
			}
		}
		taskType, _ := raw["task_type"].(string)
		switch {
		case strings.Contains(taskType, "workflow"):
			n.Kind = uiActWorkflow
			n.Name, _ = raw["workflow_name"].(string)
		case strings.Contains(taskType, "bash") || strings.Contains(taskType, "shell") || strings.Contains(taskType, "monitor"):
			n.Kind = uiActBackground
		case taskType != "":
			n.Kind = uiActSubagent
		}
		if s, ok := raw["summary"].(string); ok {
			n.Last = s
		}
		if n.Last == "" {
			n.Last, _ = raw["last_tool_name"].(string)
		}
		if u, ok := raw["usage"].(map[string]any); ok {
			n.Tools, n.Tokens = uiNum(u["tool_uses"]), uiNum(u["total_tokens"])
		}
		notes = append(notes, n)
	case "assistant", "user":
		for _, b := range blocks {
			block, _ := b.(map[string]any)
			switch block["type"] {
			case "tool_use":
				name, _ := block["name"].(string)
				id, _ := block["id"].(string)
				input, _ := block["input"].(map[string]any)
				if parent != "" {
					notes = append(notes, uiActNote{Op: "sub", ParentID: parent, Last: uiActToolLine(name, input)})
					continue
				}
				bg, _ := input["run_in_background"].(bool)
				desc, _ := input["description"].(string)
				switch name {
				case "Agent", "Task":
					typ, _ := input["subagent_type"].(string)
					if desc == "" {
						desc, _ = input["prompt"].(string)
					}
					notes = append(notes, uiActNote{Op: "start", ToolUseID: id, Kind: uiActSubagent, Name: typ, Title: desc, Async: bg})
				case "Workflow":
					wf, _ := input["name"].(string)
					if wf == "" {
						wf, _ = input["title"].(string)
					}
					notes = append(notes, uiActNote{Op: "start", ToolUseID: id, Kind: uiActWorkflow, Name: wf, Title: desc, Async: bg})
				case "Bash":
					if bg {
						if desc == "" {
							desc = "background command" // the command itself is never stored
						}
						notes = append(notes, uiActNote{Op: "start", ToolUseID: id, Kind: uiActBackground, Name: "shell", Title: desc, Async: true})
					}
				case "BashOutput", "TaskOutput", "KillShell", "KillBash", "TaskStop":
					shell := ""
					for _, k := range []string{"bash_id", "shell_id", "task_id", "id"} {
						if s, ok := input[k].(string); ok && s != "" {
							shell = s
							break
						}
					}
					notes = append(notes, uiActNote{Op: "ref", ToolUseID: id, ShellID: shell, Kill: name == "KillShell" || name == "KillBash" || name == "TaskStop"})
				}
			case "tool_result":
				id, _ := block["tool_use_id"].(string)
				failed, _ := block["is_error"].(bool)
				text := uiToolResultText(block["content"])
				if len(text) > uiActShellResult {
					text = text[:uiActShellResult]
				}
				notes = append(notes, uiActNote{Op: "result", ToolUseID: id, Failed: failed, Text: text})
			}
		}
	}
	return notes
}

// uiActShellLike reports whether a tool runs a command line.
func uiActShellLike(name string) bool {
	low := strings.ToLower(name)
	for _, k := range []string{"shell", "bash", "exec", "command", "terminal"} {
		if strings.Contains(low, k) {
			return true
		}
	}
	return false
}

// uiActToolLine says in a few words what a subagent just did: the tool and its main argument.
func uiActToolLine(name string, input map[string]any) string {
	for _, k := range []string{"file_path", "pattern", "query", "url", "description", "command"} {
		if s, ok := input[k].(string); ok && s != "" {
			if k == "command" {
				return name // a command is never copied out of the stream
			}
			if k == "url" {
				if i := strings.IndexAny(s, "?#"); i >= 0 {
					s = s[:i] // a query string can carry a credential
				}
			}
			return name + " " + s
		}
	}
	return name
}
