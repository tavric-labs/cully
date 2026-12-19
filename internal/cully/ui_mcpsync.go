package cully

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Sync through the Cully MCP, push side. A person who works on several machines keeps one Cully memory
// (the MCP, Postgres and Mem0). This machine sends what it has that the memory lacks, and the pull side
// (ui_mcpsync_pull.go) brings back what other machines sent. Only records travel: titles, one-sentence
// summaries, harness, folder name, repo remote, branch, task, times and counts. Never a transcript, a file,
// an absolute path or a secret. See docs/superpowers/specs/2026-11-27-mcp-sync-design.md.
//
// The MCP has no list-by-machine tool and cully_log is not idempotent, so sessions go in batches of
// about a dozen per cully_log call (entry_type decision, a marker on the first line) and a local
// watermark records what the store already has. Each call is a headless model call that costs tokens,
// so a run has a hard cap on calls and can be resumed.

const (
	uiSyncMarker      = "cullysyncv1"
	uiSyncBatchChars  = 6500 // the server accepts 8000 characters per text; JSON escaping needs room
	uiSyncBatchMax    = 12
	uiSyncManualCalls = 10
	uiSyncAutoCalls   = 3
	uiSyncAutoEvery   = 30 * time.Minute
	uiSyncRulesMax    = 7000
	uiSyncOutNS       = "mcpsync_out" // the watermark: one doc per ref, holding a fingerprint of what the store has
)

type uiSyncRT struct {
	run      sync.Mutex // one sync at a time
	mu       sync.Mutex
	lastAuto time.Time
	connAt   time.Time
	conn     bool
	busy     string // push or pull while a page-started run is going
	last     *uiSyncResult
	lastKind string
}

var uiSyncRTs sync.Map // *uiManager -> *uiSyncRT

func (m *uiManager) syncRT() *uiSyncRT {
	v, _ := uiSyncRTs.LoadOrStore(m, &uiSyncRT{})
	return v.(*uiSyncRT)
}

// ---- machine identity

var uiMachineNameRE = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,39}$`)

// uiMachine returns this machine's stable id and its friendly name. The id is random, made once and kept
// in the database in the Cully folder; the hostname is only the default name and can be edited.
func uiMachine() (id, name string) {
	db := uiDB()
	id = db.metaGet("machine_id")
	if id == "" {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		id = hex.EncodeToString(b)
		db.metaSet("machine_id", id)
	}
	name = db.metaGet("machine_name")
	if name == "" {
		host, _ := os.Hostname()
		host = strings.TrimSpace(strings.SplitN(host, ".", 2)[0])
		if !uiMachineNameRE.MatchString(host) {
			host = "this-machine-" + id[:4]
		}
		name = host
	}
	return id, name
}

func uiSetMachineName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !uiMachineNameRE.MatchString(name) {
		return "", errors.New("give the machine a name of up to 40 letters, numbers, spaces, dots or dashes")
	}
	uiMachine() // make sure the id exists
	uiDB().metaSet("machine_name", name)
	return name, nil
}

// ---- mode and connection

// syncMode is "mcp" when the user chose MCP mode or the Cully MCP is connected, otherwise "local".
// In local mode nothing in this file sends or reads anything.
func (m *uiManager) syncMode() string {
	switch uiMemoryOverride() {
	case "local":
		return "local"
	case "mcp":
		return "mcp"
	}
	if embeddedMemory() != nil { // self mode: sync saves go to the embedded service, still gated by the person's consent
		return "mcp"
	}
	if m.useLocalRecall() {
		return "local"
	}
	return "mcp"
}

// syncConnected is the cached connection check used for the page's state; a run checks for itself.
func (m *uiManager) syncConnected() bool {
	if m.syncMode() != "mcp" {
		return false
	}
	rt := m.syncRT()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if time.Since(rt.connAt) > 30*time.Second {
		rt.conn, rt.connAt = uiCullyMCPConnected(m), time.Now()
	}
	return rt.conn
}

func (m *uiManager) syncCwd() string {
	if repos := m.repoList(); len(repos) > 0 {
		return repos[0].Path
	}
	return ConfigDir()
}

// ---- cleaning: what may leave

var (
	uiSyncPathRE = regexp.MustCompile(`(^|[\s("'=])(~?(?:/[\w.@+~-]+){2,}/?|[A-Za-z]:\\(?:[\w.@+~ -]+\\)*[\w.@+~-]*)`)
	uiSyncCtrlRE = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]`)
)

// uiSyncScrubPaths turns an absolute path inside free text into its last segment.
func uiSyncScrubPaths(s string) string {
	return uiSyncPathRE.ReplaceAllStringFunc(s, func(x string) string {
		sub := uiSyncPathRE.FindStringSubmatch(x)
		p := strings.ReplaceAll(sub[2], `\`, "/")
		return sub[1] + filepath.Base(strings.TrimRight(p, "/"))
	})
}

// outText cleans one short field: paths scrubbed, token values and credentials removed, shortened to n.
func (m *uiManager) outText(s string, n int) string {
	s = uiSyncCtrlRE.ReplaceAllString(s, "")
	if home, _ := os.UserHomeDir(); home != "" && len(home) > 1 {
		s = strings.ReplaceAll(s, home, "~")
	}
	return m.cleanOut(uiSyncScrubPaths(s), n)
}

// outBlock cleans longer text and keeps its line breaks (rules and agent instructions).
func (m *uiManager) outBlock(s string, n int) string {
	s = uiSyncCtrlRE.ReplaceAllString(s, "")
	if home, _ := os.UserHomeDir(); home != "" && len(home) > 1 {
		s = strings.ReplaceAll(s, home, "~")
	}
	s = uiTaskSecretLike.ReplaceAllString(m.cfg.Tokens.redact(uiSyncScrubPaths(s)), "[removed]")
	if r := []rune(s); len(r) > n {
		s = string(r[:n])
	}
	return strings.TrimSpace(s)
}

// outFolder is the base name of a folder, never a path. The home folder has no name worth sending.
func (m *uiManager) outFolder(p string) string {
	if p == "" {
		return ""
	}
	p = strings.ReplaceAll(p, `\`, "/")
	if home, _ := os.UserHomeDir(); home != "" && filepath.Clean(p) == filepath.Clean(home) {
		return ""
	}
	b := filepath.Base(strings.TrimRight(p, "/"))
	if b == "." || b == "/" || b == "" {
		return ""
	}
	return m.outText(b, 60)
}

var (
	uiSyncRemoteMu    sync.Mutex
	uiSyncRemoteCache = map[string]struct {
		v  string
		at time.Time
	}{}
)

// outRemote is the repo remote of a folder as host/owner/name: no scheme, no credentials, no port.
func (m *uiManager) outRemote(dir string) string {
	if dir == "" {
		return ""
	}
	uiSyncRemoteMu.Lock()
	c, ok := uiSyncRemoteCache[dir]
	uiSyncRemoteMu.Unlock()
	if ok && time.Since(c.at) < 10*time.Minute {
		return c.v
	}
	v := ""
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		v = m.outText(uiRepoRemote(dir), 120)
	}
	uiSyncRemoteMu.Lock()
	uiSyncRemoteCache[dir] = struct {
		v  string
		at time.Time
	}{v, time.Now()}
	uiSyncRemoteMu.Unlock()
	return v
}

func uiSyncHash(parts ...any) string {
	b, _ := json.Marshal(parts)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// uiSyncRef is the stable reference of a session record. Harness session ids are globally unique, so the
// same session pushed twice, or from two machines, has one ref.
func uiSyncRef(agent, sessionID string) string {
	return "ms-" + uiSyncHash(agent, sessionID)[:16]
}

// ---- records

// uiSyncRecord is one session (Kind empty) or task (Kind "t") as it travels. Field names are short because
// a batch is limited to 8000 characters.
type uiSyncRecord struct {
	Ref      string   `json:"r"`
	Kind     string   `json:"k,omitempty"`
	Agent    string   `json:"a,omitempty"`
	Title    string   `json:"t,omitempty"`
	Summary  string   `json:"s,omitempty"`
	Task     string   `json:"g,omitempty"` // the goal
	Folder   string   `json:"f,omitempty"` // base name only
	Remote   string   `json:"u,omitempty"` // host/owner/name
	Branch   string   `json:"b,omitempty"`
	Started  int64    `json:"st,omitempty"`
	Updated  int64    `json:"up"`
	Turns    int      `json:"n,omitempty"`
	Files    int      `json:"fl,omitempty"`
	Checks   int      `json:"ck,omitempty"`
	Done     string   `json:"c,omitempty"` // completed (yes, partly, no) or the task's state
	Sessions []string `json:"ss,omitempty"`
}

type uiSyncItem struct {
	Ref, FP string
	JSON    string
	Session string // the session id, so it can be marked saved
}

type uiSyncOut struct {
	FP string    `json:"fp"`
	At time.Time `json:"at"`
}

func uiSyncHave(id, fp string) bool {
	var o uiSyncOut
	return uiDB().get(uiSyncOutNS, id, &o) && o.FP == fp
}

func uiSyncMark(id, fp string) { uiDB().put(uiSyncOutNS, id, uiSyncOut{FP: fp, At: time.Now().UTC()}) }

// syncSessionItems builds the records for sessions and tasks the store does not have yet, newest first.
// A record that fails the last outbound check is withheld and never retried.
func (m *uiManager) syncSessionItems() (items []uiSyncItem, waiting, withheld int) {
	machine, _ := uiMachine()
	now := time.Now()
	add := func(rec uiSyncRecord, fp, session string) {
		b, _ := json.Marshal(rec)
		if !m.outboundOK(string(b)) {
			uiSyncMark(rec.Ref, fp) // never sent, never retried
			withheld++
			return
		}
		items = append(items, uiSyncItem{Ref: rec.Ref, FP: fp, JSON: string(b), Session: session})
	}
	lib := m.sessionLibrary()
	for _, s := range lib.Sessions { // newest first
		if s.Turns == 0 || !uiAgentSessionRE.MatchString(s.ID) {
			continue
		}
		if s.Source != "ai" || s.Completed == "" || s.Title == "" {
			waiting++ // not summarised yet: there is nothing worth sending
			continue
		}
		if now.Sub(s.Updated) < uiTaskSettle {
			continue
		}
		ref := uiSyncRef(s.Agent, s.ID)
		fp := uiSyncHash(s.Title, s.Description, s.Task, s.Completed, s.Updated.Unix(), s.Turns, s.Files, s.Checks, s.Branch)
		if uiSyncHave(ref, fp) {
			continue
		}
		rec := uiSyncRecord{Ref: ref, Agent: s.Agent, Title: m.outText(s.Title, 100), Summary: m.outText(s.Description, 300), Task: m.outText(s.Task, 160),
			Folder: m.outFolder(firstNonEmpty(s.Name, s.Cwd)), Remote: m.outRemote(s.Cwd), Branch: m.outText(s.Branch, 80), Started: s.Started.Unix(), Updated: s.Updated.Unix(),
			Turns: s.Turns, Files: s.Files, Checks: s.Checks, Done: s.Completed}
		add(rec, fp, s.ID)
	}
	for _, r := range m.taskList("all") {
		if !uiTaskSettled(r, now) {
			continue
		}
		ref := "mt-" + uiSyncHash(machine, r.ID)[:16]
		fp := uiTaskFingerprint(r)
		if uiSyncHave(ref, fp) {
			continue
		}
		rec := uiSyncRecord{Ref: ref, Kind: "t", Title: m.outText(r.Title, 100), Summary: m.outText(r.Last, 300), Task: m.outText(r.Prompt, 160),
			Folder: m.outFolder(r.Repo), Remote: m.outRemote(r.Repo), Started: r.Created.Unix(), Updated: r.Updated.Unix(), Files: r.Files, Done: r.State}
		if r.Branch != "" && r.Branch != "no git" {
			rec.Branch = m.outText(r.Branch, 80)
		}
		for _, s := range r.Sessions {
			if uiAgentSessionRE.MatchString(s.ID) && len(rec.Sessions) < 8 {
				rec.Sessions = append(rec.Sessions, uiSyncRef(s.Agent, s.ID))
				if rec.Agent == "" {
					rec.Agent = s.Agent
				}
			}
		}
		add(rec, fp, "")
	}
	return items, waiting, withheld
}

// uiSyncHeader is the first line of every synced entry: the marker, then a small JSON object.
func uiSyncHeader(kind, machineID, machineName string, extra map[string]any) string {
	h := map[string]any{"k": kind, "m": machineID, "n": machineName, "v": 1}
	for k, v := range extra {
		h[k] = v
	}
	b, _ := json.Marshal(h)
	return uiSyncMarker + " " + string(b)
}

// uiSyncBatches packs items into entries that fit the server's text limit.
func uiSyncBatches(items []uiSyncItem, machineID, machineName string) (summaries []string, groups [][]uiSyncItem) {
	head := uiSyncHeader("sessions", machineID, machineName, nil)
	var cur []uiSyncItem
	size := len(head)
	flush := func() {
		if len(cur) == 0 {
			return
		}
		var b strings.Builder
		b.WriteString(head)
		for _, it := range cur {
			b.WriteString("\n" + it.JSON)
		}
		summaries, groups = append(summaries, b.String()), append(groups, cur)
		cur, size = nil, len(head)
	}
	for _, it := range items {
		if len(cur) >= uiSyncBatchMax || size+len(it.JSON)+1 > uiSyncBatchChars {
			flush()
		}
		cur = append(cur, it)
		size += len(it.JSON) + 1
	}
	flush()
	return summaries, groups
}

// ---- the other typed records: agents, rules, policy

type uiSyncAgentDef struct {
	Name         string          `json:"name"`
	Role         string          `json:"role"`
	Instructions string          `json:"instructions"`
	Scope        string          `json:"scope"`
	Groups       map[string]bool `json:"groups"`
	Mode         string          `json:"mode"`
	Schedule     string          `json:"schedule"`
	FolderName   string          `json:"folderName,omitempty"`
	FolderRemote string          `json:"folderRemote,omitempty"`
	Machine      string          `json:"machine,omitempty"`
}

// agentArgs is the cully_agent_save call for one agent: settings only, never notes, runs or a path.
func (m *uiManager) syncAgentArgs(x uiIdentity, machineName string) (args, fp string) {
	g := map[string]bool{}
	for k, v := range x.Groups {
		if v {
			g[k] = true
		}
	}
	def := uiSyncAgentDef{Name: m.outText(x.Name, 40), Role: m.outText(x.Role, 200), Instructions: m.outBlock(x.Instructions, 4000), Scope: x.Scope, Groups: g, Mode: x.Mode,
		Schedule: x.Schedule, FolderName: m.outFolder(x.Folder), FolderRemote: m.outRemote(x.Folder), Machine: machineName}
	d, _ := json.Marshal(def)
	b, _ := json.Marshal(map[string]any{"agent_id": x.ID, "name": def.Name, "scope": x.Scope, "approved": x.Approved, "definition": string(d)})
	def.Machine = ""
	d2, _ := json.Marshal(def)
	return string(b), uiSyncHash(string(d2), x.Approved)
}

// uiSyncPolicy drops what is local to this machine from the tool policy: any rule that names an absolute path.
func (m *uiManager) syncPolicyText() string {
	m.policyMu.Lock()
	m.loadPolicyLocked()
	p := m.policy
	m.policyMu.Unlock()
	keep := func(in []string) []string {
		var out []string
		for _, s := range in {
			if uiSyncScrubPaths(s) == s && !strings.Contains(s, "~/") {
				out = append(out, m.outText(s, 200))
			}
		}
		return out
	}
	p.Allow, p.McpOnly = keep(p.Allow), keep(p.McpOnly)
	if p.Deny != nil {
		p.Deny = keep(p.Deny)
	}
	b, _ := json.Marshal(p)
	return string(b)
}

// ---- push

type uiSyncResult struct {
	Done      bool   `json:"done"`
	Remaining int    `json:"remaining"` // calls still needed
	Calls     int    `json:"calls"`
	Sent      int    `json:"sent"`
	Withheld  int    `json:"withheld,omitempty"`
	Note      string `json:"note,omitempty"`
	Error     string `json:"error,omitempty"`
}

type uiSyncPlan struct {
	items        []uiSyncItem
	batches      []string
	groups       [][]uiSyncItem
	agents       []uiIdentity
	agentFP      map[string]string
	rules        string
	rulesFP      string
	policy       string
	policyFP     string
	waiting      int
	withheld     int
	rulesSkipped string
}

func (p uiSyncPlan) calls() int {
	n := len(p.batches) + len(p.agents)
	if p.rules != "" {
		n++
	}
	if p.policy != "" {
		n++
	}
	return n
}

func (m *uiManager) syncPlan() uiSyncPlan {
	var p uiSyncPlan
	id, name := uiMachine()
	p.items, p.waiting, p.withheld = m.syncSessionItems()
	p.batches, p.groups = uiSyncBatches(p.items, id, name)
	p.agentFP = map[string]string{}
	for _, x := range m.identityList() {
		if !x.Approved {
			continue
		}
		_, fp := m.syncAgentArgs(x, name)
		if !uiSyncHave("agent:"+x.ID, fp) {
			p.agents = append(p.agents, x)
			p.agentFP[x.ID] = fp
		}
	}
	if cur := uiRulesCurrent(); strings.TrimSpace(cur) != "" {
		text := m.outBlock(cur, 20000)
		switch {
		case len(text) > uiSyncRulesMax:
			p.rulesSkipped = "Your workflow rules are longer than " + uiItoa(uiSyncRulesMax) + " characters, so they are not synced. Shorten them to sync."
		case uiRulesSecret.MatchString(text):
			p.rulesSkipped = "Your workflow rules look like they hold a secret, so they are not synced."
		default:
			if fp := uiSyncHash(text); !uiSyncHave("rules", fp) {
				p.rules, p.rulesFP = text, fp
			}
		}
	}
	if pol := m.syncPolicyText(); pol != "{\"deny\":null}" && pol != "" {
		if fp := uiSyncHash(pol); !uiSyncHave("policy", fp) {
			p.policy, p.policyFP = pol, fp
		}
	}
	return p
}

// syncPush sends what the store lacks, at most maxCalls calls. It is incremental (the watermark) and
// resumable: each batch is marked as it lands, so a stopped run continues where it stopped.
func (m *uiManager) syncPush(maxCalls int) uiSyncResult {
	if m.syncMode() != "mcp" {
		return uiSyncResult{Error: "Sync is for MCP mode only. Nothing was sent."}
	}
	rt := m.syncRT()
	if !rt.run.TryLock() {
		return uiSyncResult{Error: "A sync is already running."}
	}
	defer rt.run.Unlock()
	if !uiCullyMCPConnected(m) {
		return uiSyncResult{Error: "The Cully MCP is not connected, so nothing was sent."}
	}
	id, name := uiMachine()
	cwd := m.syncCwd()
	plan := m.syncPlan()
	res := uiSyncResult{Withheld: plan.withheld}
	call := func(tool string, args any) bool {
		b, _ := json.Marshal(args)
		if !m.outboundOK(string(b)) {
			res.Error = "A record failed the safety check and was not sent."
			return false
		}
		if res.Calls >= maxCalls {
			return false
		}
		res.Calls++
		if err := uiCullyToolCall(m, cwd, tool, string(b)); err != nil {
			res.Error = "The Cully MCP did not accept a save: " + err.Error()
			return false
		}
		return true
	}
	entry := func(summary string) map[string]any {
		return map[string]any{"summary": summary, "assistant": "claude", "entry_type": "decision", "occurred_at": time.Now().UTC().Format(time.RFC3339)}
	}
	stop := false
	if plan.rules != "" && !stop {
		if call("cully_log", entry(uiSyncHeader("rules", id, name, map[string]any{"h": plan.rulesFP})+"\n"+plan.rules)) {
			uiSyncMark("rules", plan.rulesFP)
			res.Sent++
		} else {
			stop = true
		}
	}
	if plan.policy != "" && !stop {
		if call("cully_log", entry(uiSyncHeader("policy", id, name, map[string]any{"h": plan.policyFP})+"\n"+plan.policy)) {
			uiSyncMark("policy", plan.policyFP)
			res.Sent++
		} else {
			stop = true
		}
	}
	for _, x := range plan.agents {
		if stop {
			break
		}
		args, fp := m.syncAgentArgs(x, name)
		var a map[string]any
		_ = json.Unmarshal([]byte(args), &a)
		if !call("cully_agent_save", a) {
			stop = true
			break
		}
		uiSyncMark("agent:"+x.ID, fp)
		uiIdentityMu.Lock()
		for _, y := range m.loadIdentitiesLocked() {
			if y.ID == x.ID && y.Name == x.Name && y.Role == x.Role && y.Instructions == x.Instructions {
				y.Synced, y.SyncedAt = true, time.Now().UTC() // the older agent save would send notes
			}
		}
		m.saveIdentitiesLocked()
		uiIdentityMu.Unlock()
		res.Sent++
	}
	for i, summary := range plan.batches {
		if stop {
			break
		}
		if !call("cully_log", entry(summary)) {
			stop = true
			break
		}
		for _, it := range plan.groups[i] {
			uiSyncMark(it.Ref, it.FP)
			res.Sent++
		}
		m.markSessionsSynced(plan.groups[i])
	}
	left := plan.calls() - res.Calls
	if res.Error != "" {
		left = plan.calls() - (res.Calls - 1)
	}
	if left < 0 {
		left = 0
	}
	res.Remaining, res.Done = left, left == 0 && res.Error == ""
	if res.Calls >= maxCalls && left > 0 && res.Error == "" {
		res.Note = "Stopped at the limit of " + uiItoa(maxCalls) + " calls for one run. Run it again to continue."
	}
	if plan.rulesSkipped != "" {
		res.Note = strings.TrimSpace(res.Note + " " + plan.rulesSkipped)
	}
	if res.Sent > 0 {
		uiDB().metaSet("last_push", time.Now().UTC().Format(time.RFC3339))
	}
	return res
}

// markSessionsSynced tells the older per-session note saver these sessions are already in memory.
func (m *uiManager) markSessionsSynced(items []uiSyncItem) {
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	for _, it := range items {
		if e := m.index.Sessions[it.Session]; e != nil && it.Session != "" {
			e.Synced = true
		}
	}
	m.saveIndexLocked()
}

// mcpSyncIfDue is the scheduler's part: at most every 30 minutes, small, only after the user has pressed a
// sync button once, never while new work is paused and never in local mode.
func (m *uiManager) mcpSyncIfDue() (uiSyncResult, bool) {
	if m.paused() || uiDB().metaGet("sync_consent") != "1" || m.syncMode() != "mcp" {
		return uiSyncResult{}, false
	}
	rt := m.syncRT()
	rt.mu.Lock()
	if rt.busy != "" || time.Since(rt.lastAuto) < uiSyncAutoEvery {
		rt.mu.Unlock()
		return uiSyncResult{}, false
	}
	rt.lastAuto, rt.busy = time.Now(), "push"
	rt.mu.Unlock()

	result := m.syncPush(uiSyncAutoCalls)
	rt.mu.Lock()
	rt.busy, rt.last, rt.lastKind = "", &result, "push"
	rt.mu.Unlock()
	return result, true
}
