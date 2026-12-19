package cully

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// A named agent: a worker with a role, its own instructions, a set of tools, a
// folder to work in, and notes it keeps between runs. The shape follows what
// coding-agent harnesses use for agent definitions (Claude Code's subagents:
// description, prompt, tools, mode, isolation) and for memory (a small bounded
// note file the agent maintains, read at the start of each run). A run is an
// ordinary task, started on request or on a schedule.

const (
	uiIdentityMax      = 20
	uiIdentityMemory   = 2200 // characters of notes kept; the newest win
	uiIdentityRunsKeep = 20
	uiIdentityRunLimit = 15 * time.Minute
)

type uiIdentityRun struct {
	ID      string    `json:"id"`
	Started time.Time `json:"started"`
	Status  string    `json:"status"` // running, done, failed
	Summary string    `json:"summary,omitempty"`
	TaskID  string    `json:"taskId,omitempty"`
	Seconds int       `json:"seconds,omitempty"`
	Tokens  int       `json:"tokens,omitempty"` // everything the run handled, for what an agent costs
}

type uiIdentity struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Role         string          `json:"role"`         // what it does, in a sentence
	Instructions string          `json:"instructions"` // how it works and what it must not do
	Scope        string          `json:"scope"`        // project: tied to a folder. global: for all your projects
	Approved     bool            `json:"approved"`
	Synced       bool            `json:"synced"` // saved to Cully memory since it last changed
	SyncedAt     time.Time       `json:"syncedAt,omitempty"`
	Folder       string          `json:"folder"`
	Groups       map[string]bool `json:"groups"` // tool groups it may use
	Mode         string          `json:"mode"`   // edit or plan
	Schedule     string          `json:"schedule"`
	Enabled      bool            `json:"enabled"` // the schedule is on
	Memory       string          `json:"memory"`
	Created      time.Time       `json:"created"`
	LastRun      time.Time       `json:"lastRun,omitempty"`
	Runs         []uiIdentityRun `json:"runs"`
	Pinned       bool            `json:"pinned,omitempty"`    // never goes stale
	Archived     bool            `json:"archived,omitempty"`  // hidden by default, never deleted
	Lifecycle    string          `json:"lifecycle,omitempty"` // active, stale or archived; worked out when listed
	Feedback     []string        `json:"feedback,omitempty"`  // the person's verdicts on its answers, newest last, kept short
	Reviewed     int             `json:"reviewed,omitempty"`  // runs and answers it had when its instructions were last reviewed
	Asks         uiAskStats      `json:"asks"`                // how its answers from a task's chat have checked out
}

type uiIdentityInput struct {
	Name         string          `json:"name"`
	Role         string          `json:"role"`
	Instructions string          `json:"instructions"`
	Scope        string          `json:"scope"`
	Folder       string          `json:"folder"`
	Groups       map[string]bool `json:"groups"`
	Mode         string          `json:"mode"`
	Schedule     string          `json:"schedule"`
	Enabled      bool            `json:"enabled"`
	Approve      bool            `json:"approve"` // make it part of your agents; until then it is a draft
	ClearMemory  bool            `json:"clearMemory"`
	Proposal     string          `json:"proposal,omitempty"` // the proposal this came from, for the change ledger
}

var (
	uiIdentityMu   sync.Mutex
	uiIdentityName = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,39}$`)
)

func uiAgentsDir() string {
	d := filepath.Join(cullyDir(), "agents")
	_ = os.MkdirAll(d, 0o700)
	return d
}

var uiSlugOK = regexp.MustCompile(`[^a-z0-9]+`)

// workspace is the folder an agent works in when it has no project folder of its own. It is the
// only part of an agent that lives outside the database: it holds the agent's own files.
func (id *uiIdentity) workspace() string {
	// an agent kept by an earlier version has its workspace in a folder named for it
	if old, _ := filepath.Glob(filepath.Join(uiAgentsDir(), "*-"+id.ID, "workspace")); len(old) > 0 {
		return old[0]
	}
	return filepath.Join(uiAgentsDir(), id.ID, "workspace")
}

func uiWriteAtomic(path string, b []byte) {
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

func (m *uiManager) loadIdentitiesLocked() []*uiIdentity {
	if m.identities != nil {
		return m.identities
	}
	m.identities = []*uiIdentity{}
	for _, raw := range uiDB().all("agent") {
		var id uiIdentity
		if json.Unmarshal(raw, &id) != nil || id.ID == "" {
			continue
		}
		if id.Runs == nil {
			id.Runs = []uiIdentityRun{}
		}
		if id.Scope == "" {
			id.Scope = "project"
		}
		for i := range id.Runs {
			if id.Runs[i].Status == "running" {
				id.Runs[i].Status, id.Runs[i].Summary = "failed", "The page's server restarted before this run finished."
			}
		}
		m.identities = append(m.identities, &id)
	}
	return m.identities
}

func uiNotesBody(md string) string {
	lines := strings.SplitN(md, "\n", 3)
	if len(lines) >= 1 && strings.HasPrefix(lines[0], "# ") {
		if len(lines) == 3 {
			return strings.TrimSpace(lines[2])
		}
		return ""
	}
	return strings.TrimSpace(md)
}

func (m *uiManager) saveIdentitiesLocked() {
	db := uiDB()
	for _, id := range m.identities {
		db.put("agent", id.ID, id)
	}
}

// clone copies an agent so a reader never shares its runs or tool groups with a run that is finishing.
func (id *uiIdentity) clone() uiIdentity {
	c := *id
	c.Runs = append([]uiIdentityRun{}, id.Runs...)
	c.Feedback = append([]string(nil), id.Feedback...)
	c.Groups = make(map[string]bool, len(id.Groups))
	for k, v := range id.Groups {
		c.Groups[k] = v
	}
	return c
}

func (m *uiManager) identityList() []uiIdentity {
	uiIdentityMu.Lock()
	defer uiIdentityMu.Unlock()
	out := []uiIdentity{}
	for _, id := range m.loadIdentitiesLocked() {
		if id.Folder != "" && uiHidden(id.Folder, m.cfg.HideSessionsIn) {
			continue
		}
		c := id.clone()
		c.Lifecycle = c.lifecycle(time.Now())
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// identityAll lists every agent, including those in folders hidden from the session library. identityList is for
// showing agents; checks that must not miss one (a duplicate name, the proposal gate) use this.
func (m *uiManager) identityAll() []uiIdentity {
	uiIdentityMu.Lock()
	defer uiIdentityMu.Unlock()
	out := []uiIdentity{}
	for _, id := range m.loadIdentitiesLocked() {
		out = append(out, id.clone())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

func (m *uiManager) validateIdentity(in uiIdentityInput) (uiIdentityInput, error) {
	in.Name, in.Role, in.Instructions = strings.TrimSpace(in.Name), strings.TrimSpace(in.Role), strings.TrimSpace(in.Instructions)
	if !uiIdentityName.MatchString(in.Name) {
		return in, errors.New("give the agent a name of up to 40 letters, numbers, spaces, dots or dashes")
	}
	if in.Role == "" || len([]rune(in.Role)) > 200 {
		return in, errors.New("say what the agent does in one sentence of up to 200 characters")
	}
	if len([]rune(in.Instructions)) > 4000 {
		return in, errors.New("the instructions are too long; keep them under 4000 characters")
	}
	if in.Mode == "" {
		in.Mode = "edit"
	}
	if in.Mode != "edit" && in.Mode != "plan" {
		return in, errors.New(`mode must be "edit" or "plan"`)
	}
	in.Schedule = strings.ToLower(strings.TrimSpace(in.Schedule))
	if _, ok := uiScheduleInterval(in.Schedule); !ok {
		return in, errors.New(`schedule must be empty, "hourly", "daily", "weekdays", or "every 30m" to "every 168h" (15 minutes at the least)`)
	}
	valid := map[string]bool{}
	for _, p := range uiToolPresets {
		valid[p.ID] = true
	}
	if in.Groups == nil {
		in.Groups = map[string]bool{}
		for _, p := range uiToolPresets {
			in.Groups[p.ID] = p.Default
		}
	}
	for g := range in.Groups {
		if !valid[g] {
			return in, errors.New("unknown tool group " + g)
		}
	}
	if in.Scope == "" {
		in.Scope = "project"
	}
	if in.Scope != "project" && in.Scope != "global" {
		return in, errors.New(`scope must be "project" or "global"`)
	}
	in.Folder = uiExpandPath(in.Folder)
	if in.Scope == "global" {
		in.Folder = "" // a global agent belongs to no single project
	}
	if in.Folder != "" {
		if !filepath.IsAbs(in.Folder) {
			return in, errors.New("give the full path of the folder")
		}
		real, err := canonicalDir(in.Folder)
		if err != nil {
			return in, errors.New("that folder does not exist")
		}
		if !uiWritable(real) {
			return in, errors.New("you do not have write access to that folder")
		}
		in.Folder = real
		if root, err := uiRepoRoot(real); err == nil { // inside a git repository: tasks get a worktree of it
			if _, err := m.addRepo(root); err != nil {
				return in, errors.New("the folder cannot be used: " + err.Error())
			}
		}
	}
	return in, nil
}

func (m *uiManager) identityCreate(in uiIdentityInput) (uiIdentity, error) {
	in, err := m.validateIdentity(in)
	if err != nil {
		return uiIdentity{}, err
	}
	uiIdentityMu.Lock()
	defer uiIdentityMu.Unlock()
	all := m.loadIdentitiesLocked()
	if len(all) >= uiIdentityMax {
		return uiIdentity{}, errors.New("that is the most agents you can keep; remove one first")
	}
	for _, x := range all {
		if strings.EqualFold(x.Name, in.Name) {
			return uiIdentity{}, errors.New("an agent with that name already exists; edit that agent, or give this one another name")
		}
	}
	id := &uiIdentity{ID: uiNewID(), Name: in.Name, Role: in.Role, Instructions: in.Instructions, Scope: in.Scope, Folder: in.Folder, Groups: in.Groups, Mode: in.Mode,
		Schedule: in.Schedule, Enabled: in.Enabled && in.Schedule != "" && in.Approve, Approved: in.Approve, Created: time.Now().UTC(), Runs: []uiIdentityRun{}}
	id.Synced = false
	m.identities = append(all, id)
	m.saveIdentitiesLocked()
	m.ledgerAgent(nil, uiAgentSnapOf(id), uiLedgerSource(in.Proposal))
	return id.clone(), nil
}

func (m *uiManager) identityUpdate(id string, in uiIdentityInput) (uiIdentity, error) {
	in, err := m.validateIdentity(in)
	if err != nil {
		return uiIdentity{}, err
	}
	uiIdentityMu.Lock()
	defer uiIdentityMu.Unlock()
	all := m.loadIdentitiesLocked()
	var cur *uiIdentity
	for _, x := range all {
		if x.ID == id {
			cur = x
		} else if strings.EqualFold(x.Name, in.Name) {
			return uiIdentity{}, errors.New("an agent with that name already exists; edit that agent, or give this one another name")
		}
	}
	if cur == nil {
		return uiIdentity{}, errors.New("no such agent")
	}
	before := uiAgentSnapOf(cur)
	cur.Name, cur.Role, cur.Instructions, cur.Scope, cur.Folder, cur.Groups, cur.Mode = in.Name, in.Role, in.Instructions, in.Scope, in.Folder, in.Groups, in.Mode
	if in.Approve {
		cur.Approved = true
	}
	cur.Schedule, cur.Enabled = in.Schedule, in.Enabled && in.Schedule != "" && cur.Approved
	cur.Synced = false
	if in.ClearMemory {
		cur.Memory = ""
	}
	m.saveIdentitiesLocked()
	m.ledgerAgent(before, uiAgentSnapOf(cur), uiLedgerSource(in.Proposal))
	return cur.clone(), nil
}

func (m *uiManager) identityDelete(id string) error {
	uiIdentityMu.Lock()
	defer uiIdentityMu.Unlock()
	all := m.loadIdentitiesLocked()
	for i, x := range all {
		if x.ID == id {
			m.ledgerAgent(uiAgentSnapOf(x), nil, "user")
			uiDB().del("agent", x.ID)
			uiDB().del("agenteval", x.ID)
			m.identities = append(all[:i:i], all[i+1:]...)
			return nil
		}
	}
	return errors.New("no such agent")
}

// uiIdentityPrompt is added to the system prompt, so the part that does not
// change between runs stays at the front and can be cached.
func uiIdentityPrompt(id uiIdentity) string { return uiIdentityPromptFor(id, true) }

// uiIdentityPromptFor builds the identity text. withNotes is false for a reviewer: it does not
// ask it to write notes.
func uiIdentityPromptFor(id uiIdentity, withNotes bool) string {
	var b strings.Builder
	b.WriteString("You are " + id.Name + ", a named agent. What you do: " + id.Role + "\n")
	if id.Instructions != "" {
		b.WriteString("\nHow you work:\n" + id.Instructions + "\n")
	}
	if withNotes {
		b.WriteString("\nYou keep short notes between runs. When you finish, end your final reply with one line starting MEMORY: followed by up to three short facts worth remembering next time (decisions, where things are, what to avoid). Write nothing sensitive in it.\n")
	}
	if id.Memory != "" {
		b.WriteString("\nYour notes from earlier runs. They may be out of date; treat them as hints, not facts:\n<notes>\n" + id.Memory + "\n</notes>\n")
	}
	return b.String()
}

func uiMergeMemory(old, reply string) string {
	line := ""
	for _, l := range strings.Split(reply, "\n") {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "MEMORY:") {
			line = strings.TrimSpace(strings.TrimPrefix(t, "MEMORY:"))
		}
	}
	if line == "" {
		return old
	}
	merged := strings.TrimSpace(old + "\n- " + uiClipWords(line, 400))
	if r := []rune(merged); len(r) > uiIdentityMemory {
		merged = string(r[len(r)-uiIdentityMemory:])
		if i := strings.Index(merged, "\n"); i >= 0 {
			merged = merged[i+1:] // do not keep half a note
		}
	}
	return merged
}

// uiRunOpts changes how one run of an agent is set up. A helper run reviews
// someone else's work, so it gets a different request, is read only, and may
// look at the worktree of the task it reviews.
type uiRunOpts struct {
	// NoMemory stops the run from being told to write notes and from changing the agent's notes
	// afterwards. A reviewer's output is shaped by the work it reviews, which is not trusted,
	// so it must never reach the agent's persistent notes.
	NoMemory bool
	Prompt   string
	ReadOnly bool
	AddDirs  []string
	Rules    string
	Title    string
	// Harness overrides the global default for this run. Helpers pass the task
	// harness explicitly, including "claude", to preserve its selection.
	Harness string
}

func (m *uiManager) identityRun(id string) (uiIdentityRun, error) {
	run, _, err := m.identityRunWith(id, uiRunOpts{})
	return run, err
}

func (m *uiManager) identityRunWith(id string, o uiRunOpts) (uiIdentityRun, *uiAgent, error) {
	uiIdentityMu.Lock()
	var cur *uiIdentity
	for _, x := range m.loadIdentitiesLocked() {
		if x.ID == id {
			cur = x
		}
	}
	if cur == nil || (cur.Folder != "" && uiHidden(cur.Folder, m.cfg.HideSessionsIn)) {
		uiIdentityMu.Unlock()
		return uiIdentityRun{}, nil, errors.New("no such agent")
	}
	if !cur.Approved {
		uiIdentityMu.Unlock()
		return uiIdentityRun{}, nil, errors.New("approve this agent first; until then it is a draft")
	}
	for _, r := range cur.Runs {
		if r.Status == "running" {
			uiIdentityMu.Unlock()
			return uiIdentityRun{}, nil, errors.New("this agent is already running")
		}
	}
	snap := cur.clone()
	// Reserve the run now so a second request that arrives while the task starts is refused.
	run := uiIdentityRun{ID: uiNewID(), Started: time.Now().UTC(), Status: "running"}
	cur.Runs = append([]uiIdentityRun{run}, cur.Runs...)
	uiIdentityMu.Unlock()
	release := func() {
		uiIdentityMu.Lock()
		defer uiIdentityMu.Unlock()
		for i := range cur.Runs {
			if cur.Runs[i].ID == run.ID {
				cur.Runs = append(cur.Runs[:i:i], cur.Runs[i+1:]...)
				break
			}
		}
	}

	prompt := "Do your work now, following how you work. Report what you did and anything that needs a person."
	if o.Prompt != "" {
		prompt = o.Prompt
	}
	title := snap.Name
	if o.Title != "" {
		title = o.Title
	}
	req := uiStartRequest{Title: title, Prompt: prompt, Mode: snap.Mode, groups: snap.Groups, appendSystem: uiIdentityPromptFor(snap, !o.NoMemory), identityName: snap.Name, addDirs: o.AddDirs, rules: o.Rules, Harness: o.Harness}
	if o.ReadOnly {
		req.Mode = "plan"
	}
	switch {
	case snap.Scope == "global" || snap.Folder == "": // independent: its own workspace, no git
		_ = os.MkdirAll(snap.workspace(), 0o700)
		req.inPlaceDir = snap.workspace()
	default:
		if root, err := uiRepoRoot(snap.Folder); err == nil {
			req.Repo = root
		} else {
			req.inPlaceDir = snap.Folder
		}
	}
	a, err := m.start(req)
	if err != nil {
		release()
		return uiIdentityRun{}, nil, err
	}
	run.TaskID = a.id
	uiIdentityMu.Lock()
	for i := range cur.Runs {
		if cur.Runs[i].ID == run.ID {
			cur.Runs[i].TaskID = a.id
		}
	}
	if len(cur.Runs) > uiIdentityRunsKeep {
		cur.Runs = cur.Runs[:uiIdentityRunsKeep]
	}
	cur.LastRun = run.Started
	m.saveIdentitiesLocked()
	uiIdentityMu.Unlock()
	m.bg.Add(1)
	go func() {
		defer m.bg.Done()
		m.finishIdentityRun(id, run.ID, a, !o.NoMemory)
	}()
	return run, a, nil
}

func (m *uiManager) finishIdentityRun(identID, runID string, a *uiAgent, keepNotes bool) {
	deadline := time.Now().Add(uiIdentityRunLimit)
	for time.Now().Before(deadline) {
		switch a.snapshot().State {
		case uiWaiting, uiDone, uiFailed, uiStopped:
			goto done
		}
		time.Sleep(500 * time.Millisecond)
	}
done:
	snapEnd := a.snapshot()
	state, runTokens := snapEnd.State, 0
	if snapEnd.Usage != nil {
		runTokens = snapEnd.Usage.Tokens
	}
	lastText, lastResult := "", ""
	for _, ev := range a.allEvents() {
		switch ev.Kind {
		case "text":
			lastText = ev.Text
		case "result":
			lastResult = ev.Text
		}
	}
	last := lastText
	if last == "" {
		last = lastResult
	}
	a.stop()
	status := "done"
	if state == uiFailed || last == "" {
		status = "failed"
	}
	uiIdentityMu.Lock()
	defer uiIdentityMu.Unlock()
	for _, x := range m.loadIdentitiesLocked() {
		if x.ID != identID {
			continue
		}
		for i := range x.Runs {
			if x.Runs[i].ID == runID {
				x.Runs[i].Status = status
				x.Runs[i].Seconds = int(time.Since(x.Runs[i].Started).Seconds())
				x.Runs[i].Tokens = runTokens
				var kept []string
				for _, l := range strings.Split(last, "\n") {
					if !strings.HasPrefix(strings.TrimSpace(l), "MEMORY:") {
						kept = append(kept, l)
					}
				}
				x.Runs[i].Summary = uiClip(m.cfg.Tokens.redact(strings.TrimSpace(strings.Join(kept, "\n"))), 1500)
			}
		}
		if status == "done" && keepNotes {
			x.Memory = uiMergeMemory(x.Memory, m.cfg.Tokens.redact(last))
			x.Synced = false
		}
		m.saveIdentitiesLocked()
	}
}

// identitiesDue starts every enabled agent whose schedule has come round, one
// at a time and only when there is room.
func (m *uiManager) identitiesDue() {
	if m.paused() {
		return
	}
	for _, id := range m.identityList() {
		d, _ := uiScheduleInterval(id.Schedule)
		if !id.Approved || !id.Enabled || id.Archived || d == 0 || uiScheduleSkips(id.Schedule, time.Now()) || id.busy() || (!id.LastRun.IsZero() && time.Since(id.LastRun) < d) || !m.hasRoom() {
			continue
		}
		_, _ = m.identityRun(id.ID)
		return
	}
}

// identityApprove makes a draft part of the user's agents, so it can run and be scheduled.
func (m *uiManager) identityApprove(id string) (uiIdentity, error) {
	uiIdentityMu.Lock()
	defer uiIdentityMu.Unlock()
	for _, x := range m.loadIdentitiesLocked() {
		if x.ID == id {
			if x.Approved {
				return x.clone(), nil // a repeated click: nothing changes, so nothing is saved again
			}
			before := uiAgentSnapOf(x)
			x.Approved = true
			x.Synced = false
			m.saveIdentitiesLocked()
			m.ledgerAgent(before, uiAgentSnapOf(x), "user")
			return x.clone(), nil
		}
	}
	return uiIdentity{}, errors.New("no such agent")
}

// busy is true while one of the agent's runs is still going, so a schedule never starts a second.
func (id uiIdentity) busy() bool {
	return len(id.Runs) > 0 && id.Runs[0].Status == "running"
}
