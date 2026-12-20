package cully

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	uiMaxPromptRunes = 20000
	uiEventCap       = 5000
	uiEventBytesCap  = 4 << 20 // retained event text per task; the oldest events go first
	uiUsesCap        = 2000    // tool calls waiting for their result, per task
	uiFilesCap       = 2000    // edited files remembered per task
	uiAdviceCap      = 50      // advisor notes kept per task
	uiStderrTail     = 4096
)

// uiDeniedTools blocks the obvious ways an agent could publish its work or
// reach the network. It is defense in depth, not a sandbox: a determined
// command can still find another route, so run cully ui as a user with no
// credentials you would not give the agent.
// Agents the page runs are headless, so nothing can answer a permission prompt:
// a tool that is not listed here is refused, even when its server is connected.
// These are the Cully memory tools an agent needs to read what the project
// already knows and to save its own summary. Delete and update are left out.
const (
	uiCullyReadTools  = "ToolSearch,mcp__cully__cully_context,mcp__cully__cully_get,mcp__cully__cully_search,mcp__cully__cully_recall,mcp__cully__cully_recent,mcp__cully__cully_projects"
	uiCullyWriteTools = "mcp__cully__cully_log,mcp__cully__cully_session"
)

const uiDeniedTools = "Bash(git push:*),Bash(curl:*),Bash(wget:*),Bash(ssh:*),Bash(scp:*),Bash(nc:*),Bash(kubectl:*)"

// uiAskableTools are the default blocks that become questions when the task can ask you (the permission
// card) and "Ask me about risky commands" is on, which it is by default. Claude lets a rule say "ask"
// as well as "allow" or "deny", and an ask rule wins over a broad allow such as Bash, so these stop and
// ask even when commands are allowed in general. Without the card they stay blocked.
var uiAskableTools = uiSplitTools(uiDeniedTools)

var (
	uiModelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\[\]-]{0,63}$`)
	uiSlugChars = regexp.MustCompile(`[^a-z0-9]+`)
)

// Agent states.
const (
	uiPreparing = "preparing"
	uiWorking   = "working"
	uiWaiting   = "waiting"
	uiDone      = "done"
	uiFailed    = "failed"
	uiStopped   = "stopped"
)

type uiConfig struct {
	// ScoutStream runs the scout with live progress; when nil the scout uses Advisor.
	ScoutStream uiScoutFunc
	Repos       []string // allow-list of git repositories agents may work in
	Tokens      *uiTokenPool
	OpenAIKey   string // Codex app-server auth, sent only over stdin
	ClaudeBin   string // default: claudeExecutable()
	CodexBin    string // default: the codex found on the PATH
	CursorBin   string // default: cursor-agent or agent on the PATH
	MaxAgents   int    // live agents at once; default 4
	// NoConflictAlerts stops Cully telling two agents that they edited the same file.
	NoConflictAlerts bool
	// TrackGoals keeps each task's living goal up to date from the person's messages (one advisor call per message that could change it).
	TrackGoals bool
	// HideSessionsIn keeps sessions started in these folders (and below) out of the Sessions list.
	HideSessionsIn []string
	// Advisor runs headless model jobs, using the manager's credentials by default.
	Advisor func(agent, cwd string, research bool, prompt string) (string, error)
	// AdvisorIsolated runs a prompt built from untrusted text with no Cully tools. Unset, Advisor is used.
	AdvisorIsolated func(agent, cwd, prompt string) (string, error)
}

type uiStartRequest struct {
	Repo   string `json:"repo"`
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
	Model  string `json:"model"`
	// Effort is how hard Claude Code thinks: low, medium, high, xhigh or max. Claude Code tasks only.
	Effort  string `json:"effort"`
	Context bool   `json:"context"`
	Recall  bool   `json:"recall"`
	Scout   bool   `json:"scout"`
	Mode    string `json:"mode"` // "" or "edit" (accept edits) or "plan" (read-only planning)
	// Harness is the program that runs the task: "" or "claude", or "codex".
	Harness string `json:"harness"`
	// ResumeThread continues an earlier Codex thread by its id (Codex only).
	ResumeThread string `json:"resumeThread"`

	// Set by Cully for review agents; never read from the request body.
	addDirs       []string
	rules         string
	Loop          bool            `json:"loop"`     // keep going until the agent has checked its work
	DoneWhen      string          `json:"doneWhen"` // checks that say the task is done, one per line
	Factory       bool            `json:"factory"`  // factory mode: spec, plan, implement, verify against held-back scenarios, then review
	Recipe        string          `json:"recipe"`   // a named way of starting: "", factory, tdd, debug, fix or bestofn (see ui_recipes.go)
	recipeApplied bool            // the recipe's settings and brief are already in this request (a continuation)
	Holdout       bool            `json:"holdout"`  // keep the checks from the agent: it is told what is missing, never the checks themselves
	MaxCost       float64         `json:"maxCost"`  // stop the task when its list-price cost reaches this many dollars; 0 means no limit
	MaxTurns      int             `json:"maxTurns"` // stop it after this many turns; 0 means no limit
	MaxRounds     int             `json:"maxRounds"`
	Helpers       []string        `json:"helpers"` // named agents the loop asks to review the finished work
	identityName  string          // the named agent this run is for
	inPlaceDir    string          // a folder with no git: the task works in it directly
	helperNames   []string        // named agents the loop asks for a review
	groups        map[string]bool // tool groups of a named agent; nil means the global switches
	appendSystem  string          // identity text added to the system prompt
	resumeID      string          // continue this Claude session instead of starting a new one
	resumeDir     string          // ...in this folder, run in place (no worktree)
	fork          bool            // start a new session from resumeID; the original stays as it is
	group         string          // fan-out options share a group
	option        string          // "A", "B", ...
	taskRef       string          // this run continues an existing task record, adding a session to it
	originID      string          // a session of any harness this task was started from
	originAgent   string
}

type uiStage struct {
	Name   string   `json:"name"`
	Status string   `json:"status"`
	Detail string   `json:"detail,omitempty"`
	Log    []string `json:"log,omitempty"` // searches and page reads, as they happen
	Output string   `json:"-"`             // findings; read through /api/scout
}

type uiAgentView struct {
	ID          string           `json:"id"`
	Title       string           `json:"title"`
	Repo        string           `json:"repo"`
	Branch      string           `json:"branch"`
	Worktree    string           `json:"worktree"`
	Token       int              `json:"token"` // 1-based index; the value is never exposed
	State       string           `json:"state"`
	Created     time.Time        `json:"created"`
	Stages      []uiStage        `json:"stages"`
	Events      int              `json:"events"`
	Files       []string         `json:"files"`   // project-relative files this agent has edited
	MCP         []uiMCPServer    `json:"mcp"`     // MCP servers as the agent saw them at start
	Last        string           `json:"last"`    // one line describing the latest activity
	Updated     time.Time        `json:"updated"` // when the latest activity happened
	Harness     *uiHarnessView   `json:"harness,omitempty"`
	Agent       string           `json:"agent"` // the program running the task: claude or codex
	Usage       *uiUsageView     `json:"usage,omitempty"`
	Context     *uiContextView   `json:"context,omitempty"`     // how full the model's context is
	Cost        float64          `json:"cost,omitempty"`        // list price of the session so far, in dollars
	Limits      *uiLimits        `json:"limits,omitempty"`      // the account's five-hour and seven-day limits
	Run         *uiRunInfo       `json:"run,omitempty"`         // how the harness underneath was set up for this task
	Permissions []uiPermView     `json:"permissions,omitempty"` // tool uses waiting for your answer
	Stuck       *uiStuck         `json:"stuck,omitempty"`       // the task is going in circles
	Queue       []uiMsg          `json:"queue"`                 // messages sent while it works
	StopReason  string           `json:"stopReason,omitempty"`  // cost_limit or turn_limit: Cully stopped it at the limit you set
	MaxCost     float64          `json:"maxCost,omitempty"`
	MaxTurns    int              `json:"maxTurns,omitempty"`
	Recipe      string           `json:"recipe,omitempty"`      // how it was started: factory, tdd, debug, fix or bestofn
	RecipeLabel string           `json:"recipeLabel,omitempty"` // the same in a few words
	Group       string           `json:"group,omitempty"`       // fan-out: options of one task share it
	Option      string           `json:"option,omitempty"`      // fan-out: "A", "B", ...
	Phase       string           `json:"phase"`                 // what it is doing now, in one word: see ui_phase.go
	PhaseLabel  string           `json:"phaseLabel"`            // the same in plain words
	Tags        []string         `json:"tags,omitempty"`
	Activity    *uiActivityBrief `json:"activity,omitempty"` // work going on inside the task: see ui_activity.go
}

type uiManager struct {
	mineMu  sync.Mutex     // guards the cached look for repeated jobs by meaning
	mineAt  time.Time      // when it was made
	mineRes []uiRepeat     // what it found, shared by agent and background-job proposals
	bg      sync.WaitGroup // background work that writes to the database after a task ends
	voice   uiVoice        // speech to text for the page's microphone button
	embed   uiEmbed        // local embeddings for semantic duplicate checks
	cfg     uiConfig
	repos   []string
	// launchAgents are the harnesses Cully was started with (`cully ui --agent codex`): the ones the owner works
	// in. When Cully needs a model itself it asks one of these first.
	launchAgents []string
	mcp          *uiMCP
	scout        uiScoutRuns
	repoMu       sync.RWMutex
	repoInfos    []uiRepoInfo

	alerted map[string]struct{} // file|idA|idB pairs already warned about

	evalRuns  []*uiEvalRun
	infoMu    sync.Mutex
	infoCache map[string]struct {
		at   time.Time
		info uiHarnessInfo
	}
	lastMCPAt  int64 // when lastMCP was last reported, unix seconds
	lastMCP    map[string]string
	taskSyncAt time.Time // when tasks were last saved to Cully memory
	syncMu     sync.Mutex
	initNames  *uiInitNames
	idxWritten map[string]string // session documents as last written, so only changes are saved
	syncAt     time.Time
	snapMu     sync.Mutex
	snapCache  map[string]struct {
		at   time.Time
		snap uiSnapshot
	}
	limitMu        sync.Mutex
	accountLimits  map[int]uiLimits
	claudeRetryAt  map[int]time.Time // cooldowns learned from quota failures
	claudeRejected map[int]bool      // tokens Claude refused as invalid or expired; skipped until Cully restarts
	limitsChanged  chan struct{}     // wakes tasks waiting for a subscription account
	libCache       uiSWR             // the session library as a ready JSON body, see ui_apicache.go
	setupCache     uiSWR             // the setup state, the same way
	codexLim       uiCodexLimitsCache
	identities     []*uiIdentity
	coachMu        sync.Mutex
	idxMu          sync.Mutex
	index          *uiIndexFile
	analyzedAt     []time.Time
	anaFailures    int // failed analysis tries since the worker last reported
	advDownMu      sync.Mutex
	advDown        map[string]time.Time // harness -> when it last failed at account level (signed out, over limit, offline)
	anaLastFailure string               // the latest reason
	anaPrio        map[string]bool      // sessions the owner opened; analysed first (guarded by idxMu)
	indexerRole    string               // "indexer" when this process runs the background analysis, "follower" when another one does

	anaBusy map[string]bool // sessions being analysed now (guarded by idxMu)

	policyMu     sync.Mutex
	policy       uiPolicy
	policyLoaded bool

	queueStartMu sync.Mutex // serializes claiming and starting waiting tasks
	qmu          sync.Mutex
	queue        []*uiQueued

	imu         sync.Mutex      // guards interrupted and restored
	interrupted map[string]bool // task ids a restart interrupted that nothing has resumed
	restored    uiRestored      // what the last start brought back

	mu     sync.Mutex
	agents map[string]*uiAgent
	order  []string
}

func newUIManager(cfg uiConfig) *uiManager {
	if cfg.MaxAgents <= 0 {
		cfg.MaxAgents = 4
	}
	if cfg.Tokens == nil {
		cfg.Tokens = &uiTokenPool{}
	}
	m := &uiManager{cfg: cfg, agents: map[string]*uiAgent{}, mcp: newUIMCP(), alerted: map[string]struct{}{}}
	if m.cfg.Advisor == nil {
		m.cfg.Advisor = m.runAdvisor
		if m.cfg.AdvisorIsolated == nil {
			m.cfg.AdvisorIsolated = m.runAdvisorIsolated
		}
	}
	m.libCache.TTL, m.libCache.MinRefresh = uiLibraryTTL, time.Second
	m.setupCache.TTL, m.setupCache.MinRefresh = uiSetupTTL, time.Second
	for _, r := range cfg.Repos {
		_, _ = m.addRepo(r) // folders that are not git repositories are skipped
	}
	return m
}

func canonicalDir(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// addRepo allows agents to run in a git repository. The folder must be an
// absolute path to a directory the current user owns, inside a git repository;
// the repository root is what gets added.
func (m *uiManager) addRepo(path string) (uiRepoInfo, error) { return m.addRepoInit(path, false) }

// addRepoInit allows a folder for agents. With initGit a folder that is not a
// git repository becomes one, with an empty first commit, so agents can get
// worktrees. It refuses the home folder and the filesystem root.
func (m *uiManager) addRepoInit(path string, initGit bool) (uiRepoInfo, error) {
	path = uiExpandPath(path)
	if !filepath.IsAbs(path) {
		return uiRepoInfo{}, errors.New("give the full path of the folder")
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return uiRepoInfo{}, errors.New("that folder does not exist")
	}
	// On a shared machine the folder may belong to a teammate: what matters is
	// whether this user can write in it, which the operating system decides.
	if !uiWritable(path) {
		return uiRepoInfo{}, errors.New("you do not have write access to that folder")
	}
	root, err := uiRepoRoot(path)
	if err != nil && initGit {
		if err = uiInitRepo(path); err == nil {
			root, err = uiRepoRoot(path)
		}
	}
	noGit := false
	if err != nil {
		if strings.Contains(err.Error(), "dubious ownership") {
			return uiRepoInfo{}, errors.New("git does not trust this folder because another user owns it; ask the owner to run: git config --global --add safe.directory " + path)
		}
		// No git here. That is fine: a task works in the folder directly, with no branch or
		// worktree. Only a folder far too broad to work in is refused.
		real, cerr := canonicalDir(path)
		if cerr != nil {
			return uiRepoInfo{}, errors.New("that folder does not exist")
		}
		if home, _ := os.UserHomeDir(); real == "/" || (home != "" && real == filepath.Clean(home)) {
			return uiRepoInfo{}, errors.New("choose a project folder, not your home folder or the filesystem root")
		}
		root, noGit = real, true
	}
	m.repoMu.Lock()
	defer m.repoMu.Unlock()
	for _, r := range m.repoInfos {
		if r.Path == root {
			return r, nil
		}
	}
	ri := uiRepoInfo{Path: root, Name: filepath.Base(root), Git: !noGit}
	if !noGit {
		ri.Remote = uiRepoRemote(root)
	}
	m.repos = append(m.repos, root)
	m.repoInfos = append(m.repoInfos, ri)
	return ri, nil
}

func (m *uiManager) repoList() []uiRepoInfo {
	m.repoMu.RLock()
	defer m.repoMu.RUnlock()
	return append([]uiRepoInfo{}, m.repoInfos...)
}

func (m *uiManager) resolveRepo(req string) (string, error) {
	m.repoMu.RLock()
	defer m.repoMu.RUnlock()
	if len(m.repos) == 0 {
		return "", errors.New("no folder has been added yet; add a git repository folder first")
	}
	if req == "" {
		return m.repos[0], nil
	}
	real, err := canonicalDir(req)
	if err != nil {
		return "", errors.New("repo is not an allowed repository")
	}
	for _, r := range m.repos {
		if r == real {
			return r, nil
		}
	}
	return "", errors.New("repo is not an allowed repository")
}

func uiNewID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func uiSlug(s string) string {
	s = strings.Trim(uiSlugChars.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 24 {
		s = strings.Trim(s[:24], "-")
	}
	if s == "" {
		s = "task"
	}
	return s
}

func (m *uiManager) liveCount() int {
	n := 0
	for _, a := range m.agents {
		switch a.snapshot().State {
		case uiPreparing, uiWorking, uiWaiting:
			n++
		}
	}
	return n
}

// start validates the request and launches the agent pipeline in the
// background; progress is visible through the agent's state and events.
func (m *uiManager) start(req uiStartRequest) (*uiAgent, error) {
	req.Prompt = strings.TrimSpace(req.Prompt)
	if req.Prompt == "" {
		return nil, errors.New("prompt is required")
	}
	if len([]rune(req.Prompt)) > uiMaxPromptRunes {
		return nil, errors.New("prompt is too long")
	}
	if req.Mode != "" && req.Mode != "edit" && req.Mode != "plan" {
		return nil, errors.New(`mode must be "edit" or "plan"`)
	}
	titlePrompt := req.Prompt
	uiTaskRecipe(&req)
	if err := m.applyRecipe(&req); err != nil {
		return nil, err
	}
	if req.MaxCost < 0 || req.MaxCost > 10000 || req.MaxTurns < 0 || req.MaxTurns > 10000 {
		return nil, errors.New("the cost limit must be 0 to 10000 dollars and the turn limit 0 to 10000 turns (0 means no limit)")
	}
	if req.Model != "" && !uiModelName.MatchString(req.Model) {
		return nil, errors.New("invalid model name")
	}
	if err := m.prepareHarness(&req); err != nil {
		return nil, err
	}
	if err := uiCheckEffort(&req); err != nil {
		return nil, err
	}
	var repo string
	if req.inPlaceDir != "" { // an agent's own folder: no git, no worktree
		repo = req.inPlaceDir
	} else {
		var err error
		repo, err = m.resolveRepo(req.Repo)
		if err != nil {
			return nil, err
		}
		if err := exec.Command("git", "-C", repo, "rev-parse", "--git-dir").Run(); err != nil {
			req.inPlaceDir = repo // no git: the task works in the folder itself, no worktree
		}
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = uiTaskTitle(titlePrompt)
	}
	if r := []rune(title); len(r) > 60 {
		title = string(r[:60]) + "…"
	}
	if req.Loop && len(req.Helpers) > 0 {
		names, err := m.resolveHelpers(req.Helpers)
		if err != nil {
			return nil, err
		}
		req.helperNames = names
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if req.taskRef != "" {
		for _, a := range m.agents {
			if a.taskID() == req.taskRef && uiLive(a.snapshot().State) {
				return nil, errors.New("this task is already running")
			}
		}
	}
	if m.liveCount() >= m.cfg.MaxAgents {
		return nil, fmt.Errorf("already running %d agents; stop one first", m.cfg.MaxAgents)
	}
	id := uiNewID()
	branch := "cully/" + uiSlug(req.Title+" "+boolText(req.Title == "", req.Prompt)) + "-" + id
	worktree := filepath.Join(uiWorktreesDir(), id)
	if req.resumeDir != "" { // a resumed session runs where it started, on the branch that is checked out
		worktree = req.resumeDir
		branch = uiCurrentBranch(req.resumeDir)
	}
	if req.inPlaceDir != "" {
		worktree, branch = req.inPlaceDir, "no git"
	}
	a := &uiAgent{
		id: id, title: title, repo: repo, req: req, created: time.Now().UTC(),
		branch:   branch,
		worktree: worktree,
		tokens:   m.cfg.Tokens, mgr: m, state: uiPreparing,
		stopSignal: make(chan struct{}),
		notify:     make(chan struct{}), uses: map[string]uiToolUse{}, files: map[string]struct{}{}, done: make(chan struct{}),
	}
	if req.Loop {
		a.harness = newUIHarness(req)
	}
	m.agents[id] = a
	m.order = append(m.order, id)
	_ = m.mcp.markInUse(uiHarnessID(req.Harness)) // UI-spawned agents run Claude or Codex
	defer m.saveTask(a)
	go a.run(m)
	a.noteUserMessage(req.Prompt)
	return a, nil
}

func boolText(use bool, s string) string {
	if use {
		return s
	}
	return ""
}

func (m *uiManager) get(id string) (*uiAgent, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[id]
	return a, ok
}

func (m *uiManager) list() []uiAgentView {
	m.mu.Lock()
	ids := append([]string(nil), m.order...)
	m.mu.Unlock()
	out := make([]uiAgentView, 0, len(ids))
	for i := len(ids) - 1; i >= 0; i-- { // newest first
		if a, ok := m.get(ids[i]); ok {
			out = append(out, a.snapshot())
		}
	}
	return out
}

func (m *uiManager) stopAll() {
	m.mcp.stopAll()
	m.mu.Lock()
	var all []*uiAgent
	for _, a := range m.agents {
		all = append(all, a)
	}
	m.mu.Unlock()
	for _, a := range all {
		a.mu.Lock()
		if uiLive(a.state) && a.stopReason == "" {
			a.stopReason = "restart" // the server is going down: the task is interrupted, not stopped by you
		}
		a.mu.Unlock()
		a.stop()
	}
	for _, a := range all {
		select {
		case <-a.done:
		case <-time.After(5 * time.Second):
		}
	}
}

type uiAgent struct {
	id, title, repo, branch, worktree string
	req                               uiStartRequest
	created                           time.Time
	tokens                            *uiTokenPool
	done                              chan struct{}
	sessionID                         string       // the harness session this run is, once it has said
	counted                           bool         // this run has been counted in its task record
	watch                             uiStuckWatch // notices the task going in circles
	lastEventAt                       time.Time    // when it last produced an event, for the silence check (guarded by mu)
	stopReason                        string       // why Cully stopped it: cost_limit or turn_limit
	doneTurns                         int          // turns the harness has finished, for the turn limit
	perm                              uiPermState  // questions about tools the task is not already allowed to use
	mq                                uiMsgQueue   // messages sent while it works: steers and follow-ups
	runner                            uiRunner     // set when the task runs on a harness other than Claude Code
	graph                             uiGraph      // what the task did, as nodes and edges; see ui_graph.go

	mu      sync.Mutex
	state   string
	token   int
	stages  []uiStage
	events  []uiEvent
	nextSeq int
	evBytes int // text kept in events, for the byte cap
	notify  chan struct{}
	cmd     *exec.Cmd
	stdin   interface {
		Write([]byte) (int, error)
		Close() error
	}
	stopped       bool
	stopSignal    chan struct{}
	claudeWrite   sync.Mutex // keep in-flight messages in the same order as the wire
	claudeInput   []string   // in-flight messages on the subscription Claude process
	pending       int        // turns sent and not yet answered by a result
	harness       *uiHarness
	runInfo       *uiRunInfo
	model         string  // reported by the agent when it starts
	window        int     // the model's context window, as reported
	compactions   int     // times the harness compacted this task's history
	cost          float64 // what the session has cost at list price, as reported
	limits        *uiLimits
	ctx           int // tokens in its context after its latest call
	usage         uiTokens
	turns         int // turns that reported usage
	usageRecorded bool
	turnKinds     map[string]int // tool calls by kind since the last usage report
	byKind        map[string]int // estimated tokens by kind of work, see uiAttribute
	mcpFiltered   bool           // the task loaded only chosen MCP servers
	uses          map[string]uiToolUse
	openTools     map[string]string // tool calls started and not yet returned, by id, to the tool's name
	openLast      string            // the id of the latest of them
	activity      uiActivityTracker // subagents, workflows and background jobs inside the task
	files         map[string]struct{}
	base          string // commit the worktree started from
	mgr           *uiManager
	cpMu          sync.Mutex // one checkpoint or revert at a time

	advice           []uiAdvice
	goal             uiGoal          // the living goal, see ui_goal.go
	asks             []uiAsk         // questions put to the person's agents from this task's chat
	nudged           map[string]bool // which free nudges this task has shown already
	adviceStatus     string
	adviceError      string
	adviceAsked      time.Time
	last             string
	updated          time.Time
	mcp              []uiMCPServer
	claudeSwitchNote string // why the next attempt moves to another account; guarded by mu
	transientTries   int    // automatic retries after a network or overload error; guarded by mu
}

func (a *uiAgent) snapshot() uiAgentView {
	a.mu.Lock()
	defer a.mu.Unlock()
	h := a.harnessView()
	hs := ""
	if h != nil {
		hs = h.Status
	}
	stuck := a.watch.current()
	perms := a.pendingPermissions()
	if stuck == nil { // a repeated call is the stronger sign; silence is the fallback
		stuck = a.silenceLocked(hs == "verifying" || hs == "judging" || hs == "reviewing", len(perms) > 0)
	}
	phase, label, tags := uiPhase(uiPhaseIn{State: a.state, StopReason: a.stopReason, Permission: len(perms) > 0, Stuck: stuck != nil, Harness: hs, OpenTool: a.openToolLocked()})
	if stuck != nil && stuck.Kind == "silent" && phase == uiPhStuck {
		label, tags = stuck.Label, []string{"agent", "silent"}
	}
	return uiAgentView{
		Phase: phase, PhaseLabel: label, Tags: tags, Activity: a.activityBriefLocked(),
		ID: a.id, Title: a.title, Repo: a.repo, Branch: a.branch, Worktree: a.worktree,
		Token: a.token, State: a.state, Created: a.created,
		Stages: a.stagesCopyLocked(), Events: len(a.events), Files: a.sortedFilesLocked(), Last: a.last, Updated: a.updated, Group: a.req.group, Option: a.req.option, Recipe: a.req.Recipe, RecipeLabel: uiRecipeLabel(a.req.Recipe), Harness: a.harnessView(), Agent: uiHarnessID(a.req.Harness), Usage: usageOf(a.usage), Run: a.runInfo, Context: contextOf(a.model, a.ctx, a.window, a.compactions), Cost: a.cost, Limits: a.limitsView(), MCP: append([]uiMCPServer(nil), a.mcp...), Permissions: a.pendingPermissions(), Stuck: stuck, Queue: a.mq.list(), StopReason: a.stopReason, MaxCost: a.req.MaxCost, MaxTurns: a.req.MaxTurns,
	}
}

// openToolLocked is the name of the tool the task is waiting on, if one has started and not returned.
func (a *uiAgent) openToolLocked() string {
	if n, ok := a.openTools[a.openLast]; ok {
		return n
	}
	for _, n := range a.openTools {
		return n
	}
	return ""
}

func (a *uiAgent) add(ev uiEvent) {
	ev = a.addEvent(ev)
	a.graphAct(ev)
	if ev.Kind == "result" && !ev.Failed {
		go a.nudge()
	}
}

func (a *uiAgent) addEvent(ev uiEvent) uiEvent {
	ev.Text = a.tokens.redact(ev.Text)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.nextSeq++
	ev.Seq, ev.Time = a.nextSeq, time.Now().UTC()
	a.lastEventAt = uiNow()
	a.events = append(a.events, ev)
	a.evBytes += uiEventSize(ev)
	if line := uiLastLine(ev); line != "" {
		a.last, a.updated = line, ev.Time
	}
	a.trimEventsLocked()
	close(a.notify)
	a.notify = make(chan struct{})
	return ev
}

// uiEventSize is what an event costs to keep, for the byte cap.
func uiEventSize(ev uiEvent) int { return len(ev.Text) + len(ev.Tool) + 64 }

// trimEventsLocked drops the oldest events past the count cap or the byte cap. The slice is copied only when
// something goes, so the dropped events can be freed.
func (a *uiAgent) trimEventsLocked() {
	drop := 0
	for n := len(a.events); n-drop > 1 && (n-drop > uiEventCap || a.evBytes > uiEventBytesCap); drop++ {
		a.evBytes -= uiEventSize(a.events[drop])
	}
	if drop > 0 {
		a.events = append([]uiEvent(nil), a.events[drop:]...)
	}
}

// eventsSince returns events after seq and a channel closed by the next append.
func (a *uiAgent) eventsSince(seq int) ([]uiEvent, <-chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := sort.Search(len(a.events), func(i int) bool { return a.events[i].Seq > seq }) // Seq only grows
	return append([]uiEvent(nil), a.events[i:]...), a.notify
}

// eventPage returns up to limit events older than seq before (the newest ones when before is 0), oldest first.
// total is how many events the task keeps, first the Seq of the first one returned (0 when none) and more
// whether older ones remain.
func (a *uiAgent) eventPage(limit, before int) (evs []uiEvent, total, first int, more bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	end := len(a.events)
	if before > 0 {
		end = sort.Search(len(a.events), func(i int) bool { return a.events[i].Seq >= before })
	}
	start := end - limit
	if start < 0 || limit <= 0 {
		start = 0
	}
	evs = append([]uiEvent{}, a.events[start:end]...)
	if len(evs) > 0 {
		first = evs[0].Seq
	}
	return evs, len(a.events), first, start > 0
}

func (a *uiAgent) allEvents() []uiEvent {
	evs, _ := a.eventsSince(0)
	return evs
}

func (a *uiAgent) setState(s string) {
	a.mu.Lock()
	a.state = s
	a.mu.Unlock()
	a.graphSync("state")
	if a.mgr != nil {
		a.mgr.saveTask(a) // the task is kept in the database, so it survives a restart
		a.mgr.noteHarnessOutcome(a, s, time.Now())
	}
	if a.mgr != nil && (s == uiDone || s == uiFailed || s == uiStopped) {
		a.mgr.bg.Add(1)
		go func() {
			defer a.mgr.bg.Done()
			a.mgr.drainQueue()
		}()
		a.mgr.recordUsage(a)
	}
	if s == uiDone || s == uiFailed || s == uiStopped {
		a.dropQueue()
		a.activity.endAll(time.Now()) // what the task started ends with it
	}
}

func (a *uiAgent) fail(msg string) {
	a.add(uiEvent{Kind: "error", Text: msg})
	a.setState(uiFailed)
}

func (a *uiAgent) journal(ev journalEvent) {
	appendJournal(a.worktree, "ui-"+a.id, ev)
}

func (a *uiAgent) addWorktree() error {
	if err := os.MkdirAll(filepath.Dir(a.worktree), 0o700); err != nil {
		return err
	}
	out, err := exec.Command("git", "-C", a.repo, "worktree", "add", "-q", "-b", a.branch, a.worktree).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	a.recordBase()
	return nil
}

// recordBase remembers the commit the agent started from, so its changes can be shown against it.
func (a *uiAgent) recordBase() {
	if head, err := exec.Command("git", "-C", a.worktree, "rev-parse", "HEAD").Output(); err == nil {
		a.mu.Lock()
		a.base = strings.TrimSpace(string(head))
		a.mu.Unlock()
	}
}

func uiCurrentBranch(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(out)) == "" {
		return "current branch"
	}
	return strings.TrimSpace(string(out))
}

func uiAgentEnv(token string) []string {
	env, _ := uiHarnessEnv(token, false)
	return env
}

func uiClaudeEnv(token string) ([]string, *uiTokenPool) {
	return uiHarnessEnv(token, true)
}

func uiClaudeCredential(name string) bool {
	return name == "ANTHROPIC_API_KEY" || name == "ANTHROPIC_AUTH_TOKEN" || name == "CLAUDE_CODE_OAUTH_TOKEN"
}

func uiHarnessEnv(token string, inheritClaudeAuth bool) ([]string, *uiTokenPool) {
	var env []string
	secrets := &uiTokenPool{}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		switch {
		case uiTokenKey.MatchString(k), strings.HasPrefix(k, "CULLY_PANE"), k == "OPENAI_API_KEY", k == "CULLY_SESSION", k == "CULLY_AGENT", k == "MODEL_HINT_GUARD":
			continue
		case uiClaudeCredential(k):
			if !inheritClaudeAuth || token != "" {
				continue
			}
			if v != "" {
				secrets.vals = append(secrets.vals, v)
			}
		}
		env = append(env, kv)
	}
	if token != "" {
		env = append(env, "CLAUDE_CODE_OAUTH_TOKEN="+token)
		secrets.vals = append(secrets.vals, token)
	}
	return env, secrets
}

type uiTail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *uiTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > uiStderrTail {
		t.buf = t.buf[len(t.buf)-uiStderrTail:]
	}
	return len(p), nil
}

func (t *uiTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

func (a *uiAgent) isStopped() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stopped
}

func (a *uiAgent) run(m *uiManager) {
	defer close(a.done)
	a.graphSync("started")
	var prompt string
	if a.req.resumeID != "" || a.req.resumeDir != "" || a.req.inPlaceDir != "" || uiOwnRunner(a.req.Harness) {
		prompt = a.req.Prompt
		for _, st := range []string{"context", "recall", "scout"} {
			a.setStage(st, "skipped", "")
		}
		if uiOwnRunner(a.req.Harness) && a.req.inPlaceDir == "" && a.req.resumeDir == "" { // Codex and Cursor work in its own worktree too
			if err := a.addWorktree(); err != nil {
				a.fail("could not create worktree: " + err.Error())
				return
			}
		}
		a.recordBase()
	} else {
		prompt = a.prepare(m)
		if err := a.addWorktree(); err != nil {
			a.fail("could not create worktree: " + err.Error())
			return
		}
	}
	if a.isStopped() {
		a.setState(uiStopped)
		return
	}
	a.checkpointBefore()
	if a.req.Harness == "codex" {
		a.runCodex(m, prompt)
		return
	}
	if a.req.Harness == "cursor" {
		a.runCursor(m, prompt)
		return
	}
	bin := m.cfg.ClaudeBin
	if bin == "" {
		bin = claudeExecutable()
	}
	permission := "acceptEdits"
	if a.req.Mode == "plan" {
		permission = "plan"
	}
	permCfg := ""
	if uiClaudeHas("--permission-prompt-tool") && uiClaudeHas("--settings") {
		permCfg = a.startPermServer() // the private socket the permission card talks over; "" if it could not be made
	} else {
		a.add(uiEvent{Kind: "note", Text: "This version of Claude Code lacks the options Cully needs (--permission-prompt-tool and --settings), so Cully cannot ask you before a risky command: risky commands stay blocked. Update Claude Code to get approval cards."})
	}
	relay := permCfg != ""
	allowed, denied, asks := m.toolPolicyAsk(a.req.Mode == "plan", a.req.groups, relay)
	// Bash runs in Claude Code's OS sandbox when the host has one. Where it does not, every Bash call
	// becomes a question instead, so no command runs unconfined without your say-so.
	sandbox := "off"
	sandboxOn := false
	if relay && uiSandboxAvailable() {
		sandbox, sandboxOn = "on", true
	} else if relay {
		sandbox = "unsupported"
		asks = append(asks, "Bash")
		a.add(uiEvent{Kind: "note", Text: "This host cannot run Claude Code's OS sandbox (it needs Seatbelt on macOS, or bubblewrap and socat on Linux), so Cully asks before every Bash command."})
	} else {
		a.add(uiEvent{Kind: "note", Text: "Bash runs without an OS sandbox in this task: Cully could not set up its settings file."})
	}
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--permission-mode", permission, "--allowedTools", allowed,
		"--disallowedTools", denied}
	mcpArgs := m.mcpFilterArgs()
	args = append(args, mcpArgs...)
	if relay { // ask you instead of refusing
		args = append(args, "--permission-prompt-tool", "mcp__"+uiPermServer+"__"+uiPermTool, "--mcp-config", permCfg)
		if sp := uiWriteAskSettings(filepath.Dir(permCfg), asks, sandboxOn); sp != "" {
			args = append(args, "--settings", sp)
		}
		defer a.stopPermServer()
	}
	if len(mcpArgs) > 0 {
		a.mu.Lock()
		a.mcpFiltered = true
		a.mu.Unlock()
	}
	a.mu.Lock()
	a.runInfo = m.describeRun(a, permission, allowed, denied, mcpArgs, asks)
	a.runInfo.Sandbox = sandbox
	a.mu.Unlock()
	// The built-in hints are single lines joined by a space, so the argument stays one line in process listings
	// and in the test harness's attempt log; only the caller's own text may span lines.
	hints := strings.TrimSpace(uiDiagramHint() + " " + uiQuestionHint())
	sys := strings.TrimSpace(a.req.appendSystem + "\n\n" + hints)
	if sys != "" {
		args = append(args, "--append-system-prompt", sys)
	}
	if a.req.Model != "" {
		args = append(args, "--model", a.req.Model)
	}
	if a.req.Effort != "" {
		args = append(args, "--effort", a.req.Effort)
	}
	for _, dir := range a.req.addDirs {
		args = append(args, "--add-dir", dir)
	}
	bin, binErr := uiAwaitBinary(bin)
	if binErr != nil {
		a.fail("cannot start claude: " + binErr.Error())
		return
	}
	a.runClaude(m, bin, args, prompt)
}

func (a *uiAgent) handleLine(line []byte) {
	a.applyParsed(parseStreamLine(line))
}

// applyParsed feeds one parsed harness message into the task: events, tool journal, usage, context
// and turn accounting. Every harness's runner ends up here.
func (a *uiAgent) applyParsed(p uiParsed) {
	a.activityFromParsed(p)
	a.mu.Lock()
	for id, u := range p.Uses {
		if len(a.uses) >= uiUsesCap {
			for old := range a.uses { // a call that never came back; any one will do
				delete(a.uses, old)
				break
			}
		}
		a.uses[id] = u
		if a.turnKinds == nil {
			a.turnKinds = map[string]int{}
		}
		a.turnKinds[uiToolKind(u.Name)]++
		if a.openTools == nil {
			a.openTools = map[string]string{}
		}
		a.openTools[id], a.openLast = u.Name, id
	}
	for _, r := range p.Results {
		delete(a.openTools, r.ID)
	}
	uses := p.Uses
	toolText := ""
	if len(p.MCP) > 0 {
		a.mcp = p.MCP
		if a.mgr != nil {
			a.mgr.rememberMCP(p.MCP)
		}
	}
	a.mu.Unlock()
	for id, u := range uses {
		a.harnessUse(id, u)
	}
	for _, ev := range p.Events {
		if ev.Kind == "tool" || ev.Kind == "tool_result" {
			// Show paths as the agent's own project sees them.
			ev.Text = strings.ReplaceAll(ev.Text, a.worktree+string(os.PathSeparator), "")
		}
		a.add(ev)
		switch ev.Kind {
		case "tool":
			toolText = ev.Text
			a.watch.call(ev.Tool, ev.Text)
		case "tool_result":
			a.watch.result(ev.Failed, ev.Text)
		}
	}
	for _, r := range p.Results {
		a.mu.Lock()
		use, ok := a.uses[r.ID]
		delete(a.uses, r.ID) // the call is answered; keeping it would grow without end
		a.mu.Unlock()
		if ok {
			a.journalToolResult(use, r.Failed)
		}
		a.harnessResult(r.ID, r.Failed)
	}
	if len(uses) > 0 {
		a.graphSync("tool-started", toolText)
	} else if len(p.Results) > 0 {
		a.graphSync("tool-finished")
	}
	if len(p.InitTools) > 0 && a.mgr != nil {
		a.mgr.rememberInit(p.InitTools, p.InitCommands)
	}
	if p.Compacted {
		a.mu.Lock()
		a.compactions++
		a.mu.Unlock()
	}
	if p.Window > 0 || p.Cost > 0 || p.Limits != nil {
		a.mu.Lock()
		if p.Window > 0 {
			a.window = p.Window
		}
		if p.Cost > 0 {
			a.cost = p.Cost
			a.graph.meter(p.Cost, 0)
		}
		if p.Limits != nil {
			p.Limits.Seen = time.Now().Unix()
			if a.limits != nil {
				*p.Limits = uiMergeLimits(*a.limits, *p.Limits)
			}
			a.limits = p.Limits
			if a.mgr != nil {
				a.mgr.setLimits(a.token, *p.Limits)
			}
		}
		a.mu.Unlock()
	}
	if p.SessionID != "" {
		a.mu.Lock()
		first := a.sessionID == ""
		a.sessionID = p.SessionID
		a.mu.Unlock()
		a.graph.setSession(p.SessionID)
		if first && a.mgr != nil {
			a.mgr.saveTask(a)
		}
	}
	if p.Model != "" || p.Context > 0 {
		a.mu.Lock()
		if p.Model != "" {
			a.model = p.Model
		}
		if p.Context > 0 {
			a.ctx = p.Context
		}
		a.mu.Unlock()
	}
	if p.Usage != nil {
		a.mu.Lock()
		a.usage = a.usage.add(*p.Usage)
		if a.byKind == nil {
			a.byKind = map[string]int{}
		}
		uiAttribute(a.byKind, *p.Usage, a.turnKinds)
		a.turnKinds = nil
		a.graph.meter(0, a.usage.Input+a.usage.Output)
		a.turns++
		a.mu.Unlock()
	}
	a.enforceLimits()
	if p.TurnDone {
		a.mu.Lock()
		turnNo := a.doneTurns + 1
		a.mu.Unlock()
		a.checkpointTurn(turnNo) // before the state leaves working, so a revert cannot race it
		a.mergeGitFiles()        // files changed by a command (mv, rm, sed, a generator) are not edit calls
		a.mu.Lock()
		a.doneTurns++
		if a.pending > 0 {
			a.pending--
		}
		if len(a.claudeInput) > 0 {
			a.claudeInput[0] = ""
			a.claudeInput = a.claudeInput[1:]
		}
		turnOver := a.pending == 0
		a.openTools = nil
		if a.pending == 0 && (a.state == uiWorking || a.state == uiPreparing) {
			a.state = uiWaiting
		}
		a.mu.Unlock()
		a.graphSync("turn-ended")
		if a.mgr != nil {
			a.mgr.saveTask(a) // a turn ended: keep what the task now looks like
		}
		a.enforceLimits()
		if turnOver {
			a.turnEnded()
		}
		if turnOver && a.harness != nil {
			go a.harnessAfterTurn()
		}
	}
}

func (a *uiAgent) journalToolResult(use uiToolUse, failed bool) {
	class := journalClassFor(use.Name, use.Command)
	ev := journalEvent{Agent: uiHarnessID(a.req.Harness), Class: class, Failed: failed, Tool: use.Name}
	if class == journalCheck || use.Name == "Bash" {
		ev.Sig = use.Sig
	}
	rel := ""
	if use.Path != "" {
		rel = relProjectPath(a.worktree, use.Path)
	}
	if class == journalEdit && !failed && rel != "" {
		a.mu.Lock()
		_, seen := a.files[rel]
		if seen || len(a.files) < uiFilesCap {
			a.files[rel] = struct{}{} // board only; held in memory
		}
		a.mu.Unlock()
		if !seen && a.mgr != nil && !a.mgr.cfg.NoConflictAlerts {
			go a.mgr.conflictAlerts(a, rel)
		}
	}
	if journalPathsEnabled() && rel != "" {
		ev.Path = rel
		switch use.Name {
		case "Read":
			ev.Op = opRead
		case "Write":
			ev.Op = opWrite
		case "Edit", "MultiEdit":
			ev.Op = opEdit
		}
	}
	a.journal(ev)
}

func (a *uiAgent) write(text string) error {
	line, err := json.Marshal(map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": text},
	})
	if err != nil {
		return err
	}
	if !uiOwnRunner(a.req.Harness) {
		a.claudeWrite.Lock()
		defer a.claudeWrite.Unlock()
	}
	a.mu.Lock()
	stdin := a.stdin
	if a.runner != nil { // a harness with its own protocol: same turn accounting, its own wire format
		a.pending++
		if a.state == uiPreparing || a.state == uiWaiting {
			a.state = uiWorking
		}
		r := a.runner
		a.mu.Unlock()
		if a.mgr != nil {
			a.mgr.saveTask(a)
		}
		if err := r.Send(text); err != nil {
			a.mu.Lock()
			if a.pending > 0 {
				a.pending--
			}
			a.mu.Unlock()
			return err
		}
		return nil
	}
	if stdin != nil {
		a.pending++
		if a.token > 0 {
			a.claudeInput = append(a.claudeInput, text)
		}
		if a.state == uiPreparing || a.state == uiWaiting {
			a.state = uiWorking
		}
	}
	a.mu.Unlock()
	if stdin != nil {
		a.graphSync("user-message")
	}
	if a.mgr != nil {
		a.mgr.saveTask(a)
	}
	if stdin == nil {
		return errors.New("agent is not running")
	}
	_, err = stdin.Write(append(line, '\n'))
	return err
}

// send delivers a message to a running agent.
func (a *uiAgent) send(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("message is empty")
	}
	if len([]rune(text)) > uiMaxPromptRunes {
		return errors.New("message is too long")
	}
	switch a.snapshot().State {
	case uiDone, uiFailed, uiStopped:
		return errors.New("agent has finished")
	}
	if err := a.write(text); err != nil {
		return err
	}
	a.add(uiEvent{Kind: "user", Text: text})
	return nil
}

func (a *uiAgent) kill() {
	a.mu.Lock()
	cmd := a.cmd
	a.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	time.AfterFunc(2*time.Second, func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
}

// stop ends the agent and everything it started.
func (a *uiAgent) stop() {
	a.mu.Lock()
	if !a.stopped && a.stopSignal != nil {
		close(a.stopSignal)
	}
	a.stopped = true
	stdin := a.stdin
	a.mu.Unlock()
	a.dropQueue() // a stopped task takes no more messages
	a.kill()
	if stdin != nil {
		_ = stdin.Close()
	}
}

const uiLastMax = 90

// uiLastLine summarises an event for the agent list. Stage and system events
// are bookkeeping and do not count as activity.
func uiLastLine(ev uiEvent) string {
	var line string
	switch ev.Kind {
	case "text":
		line = ev.Text
	case "tool":
		line = strings.TrimSpace(ev.Tool + " " + ev.Text)
	case "user":
		line = "you: " + ev.Text
	case "error":
		line = "error: " + ev.Text
	case "result":
		line = "turn done"
	default:
		return ""
	}
	line = strings.Join(strings.Fields(line), " ")
	if r := []rune(line); len(r) > uiLastMax {
		line = string(r[:uiLastMax]) + "…"
	}
	return line
}

type uiRepoInfo struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Remote string `json:"remote,omitempty"` // host/owner/name, never with credentials
	Branch string `json:"branch,omitempty"` // the branch checked out now
	Git    bool   `json:"git"`              // false for a folder with no git: tasks there work in it directly
}

func uiRepoRemote(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", path, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return uiCleanRemote(string(out))
}

// uiCleanRemote turns a git remote into host/owner/name for display, dropping
// the scheme, any user:password, the port and a trailing .git.
func uiCleanRemote(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		colon := strings.Index(raw, ":")
		if colon <= 0 || strings.ContainsAny(raw, " \t") {
			return ""
		}
		host := raw[:colon]
		if at := strings.Index(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		path := strings.TrimSuffix(strings.Trim(raw[colon+1:], "/"), ".git")
		if host == "" || path == "" {
			return ""
		}
		return host + "/" + path
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	return u.Hostname() + "/" + strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
}

func uiInitRepo(path string) error {
	real, err := canonicalDir(path)
	if err != nil {
		return errors.New("that folder does not exist")
	}
	if home, _ := os.UserHomeDir(); real == "/" || (home != "" && real == filepath.Clean(home)) {
		return errors.New("choose a project folder, not your home folder or the filesystem root")
	}
	if !uiWritable(real) {
		return errors.New("you cannot write in that folder")
	}
	if out, err := exec.Command("git", "-C", real, "init", "-q").CombinedOutput(); err != nil {
		return fmt.Errorf("git init failed: %s", strings.TrimSpace(string(out)))
	}
	cmd := exec.Command("git", "-C", real, "commit", "-q", "--allow-empty", "-m", "Start with Cully")
	if out, err := cmd.CombinedOutput(); err != nil {
		retry := exec.Command("git", "-C", real, "-c", "user.name=Cully", "-c", "user.email=cully@localhost", "commit", "-q", "--allow-empty", "-m", "Start with Cully")
		if out2, err2 := retry.CombinedOutput(); err2 != nil {
			return fmt.Errorf("could not make the first commit: %s %s", strings.TrimSpace(string(out)), strings.TrimSpace(string(out2)))
		}
	}
	return nil
}

type uiUsageView struct {
	Tokens      int `json:"tokens"` // everything the task handled
	Fresh       int `json:"fresh"`  // input read at full price
	Cached      int `json:"cached"` // input served from the prompt cache
	Output      int `json:"output"`
	CachedShare int `json:"cachedShare"` // percent of input that came from the cache
	// Saved is the cost the cache saved, in tokens at full price: a cache read costs about a tenth of fresh input.
	Saved int `json:"saved"`
}

// usageOf turns a task's token counts into what the page shows. The caller holds the agent's lock.
func usageOf(u uiTokens) *uiUsageView {
	if u.Total() == 0 {
		return nil
	}
	return &uiUsageView{Tokens: u.Total(), Fresh: u.Input + u.CacheWrite, Cached: u.CacheRead, Output: u.Output, CachedShare: u.CachedShare(), Saved: u.CacheRead * 9 / 10}
}

// uiContextView is how full the model's context window is. The window size is
// worked out from the model's name, so it is shown as an estimate.
type uiContextView struct {
	Model   string `json:"model"`
	Used    int    `json:"used"`
	Window  int    `json:"window"`
	Left    int    `json:"left"`
	Percent int    `json:"percent"`
	Near    bool   `json:"near"` // the window is nearly full; the harness is about to compact it
	// Compactions is how many times the harness has summarised this task's history to make room.
	Compactions int `json:"compactions"`
}

func uiContextWindow(model string, reported int) int {
	if reported > 0 {
		return reported
	}
	m := strings.ToLower(model)
	if strings.Contains(m, "1m") {
		return 1_000_000
	}
	return 200_000
}

func contextOf(model string, used, reported, compactions int) *uiContextView {
	if used <= 0 {
		return nil
	}
	w := uiContextWindow(model, reported)
	left := w - used
	if left < 0 {
		left = 0
	}
	p := used * 100 / w
	if p > 100 {
		p = 100
	}
	return &uiContextView{Model: model, Used: used, Window: w, Left: left, Percent: p, Near: p >= uiNearFull, Compactions: compactions}
}

// limitsView is the latest limits heard on this task, or on any task that used the same account.
// The caller holds the agent's lock.
func (a *uiAgent) limitsView() *uiLimits {
	var own, acct *uiLimits
	if a.limits != nil {
		l := *a.limits
		own = &l
	}
	if a.mgr != nil {
		if l, ok := a.mgr.limitsFor(a.token); ok {
			acct = &l
		}
	}
	// The newest word wins: another task on the same account, or a refresh, may have heard more
	// recently than this task did at its start.
	if acct != nil && (own == nil || acct.Seen >= own.Seen) {
		return acct
	}
	return own
}

func (m *uiManager) setLimits(token int, l uiLimits) {
	m.limitMu.Lock()
	defer m.limitMu.Unlock()
	if m.accountLimits == nil {
		m.accountLimits = map[int]uiLimits{}
	}
	if old, ok := m.accountLimits[token]; ok {
		l = uiMergeLimits(old, l)
	}
	m.accountLimits[token] = l
	if (l.Status == "allowed" || l.Status == "allowed_warning") && uiClaudeWindowReset(l, time.Now()).IsZero() {
		delete(m.claudeRetryAt, token)
	}
	m.notifyLimitsChangedLocked()
}

// uiMergeLimits keeps a figure heard earlier when the new report leaves it out and its window has not
// reset: Claude Code reports a window's use only some of the time, and a missing figure is not zero.
func uiMergeLimits(old, nw uiLimits) uiLimits {
	now := time.Now().Unix()
	keep := func(o, n uiWindow) uiWindow {
		if !n.Known && o.Known && o.ResetsAt > now && (n.ResetsAt == 0 || n.ResetsAt == o.ResetsAt) {
			n.Used, n.Known = o.Used, true
			if n.ResetsAt == 0 {
				n.ResetsAt = o.ResetsAt
			}
		}
		return n
	}
	nw.FiveHour, nw.SevenDay = keep(old.FiveHour, nw.FiveHour), keep(old.SevenDay, nw.SevenDay)
	return nw
}

func (m *uiManager) limitsFor(token int) (uiLimits, bool) {
	m.limitMu.Lock()
	defer m.limitMu.Unlock()
	l, ok := m.accountLimits[token]
	return l, ok
}

const uiHelpersMax = 2

// resolveHelpers checks that every helper is one of the user's approved agents.
func (m *uiManager) resolveHelpers(ids []string) ([]string, error) {
	if len(ids) > uiHelpersMax {
		return nil, errors.New("ask at most two agents to review a task")
	}
	have := map[string]uiIdentity{}
	for _, x := range m.identityList() {
		have[x.ID] = x
	}
	var names []string
	for _, id := range ids {
		x, ok := have[id]
		if !ok || !x.Approved {
			return nil, errors.New("a reviewer is not one of your approved agents")
		}
		names = append(names, x.Name)
	}
	return names, nil
}

// uiNearFull is where a context window counts as nearly full. Claude Code
// compacts its own history before the window fills, so this is only the point
// where that is about to happen, not a reason to start over.
const uiNearFull = 92

// uiCompactedOften is how many compactions make a task worth restarting from a handoff:
// each one loses detail from early on.
const uiCompactedOften = 3

// enforceLimits stops the task when it reaches the cost or turn limit set when it started. The stop is
// typed (cost_limit or turn_limit), so the board can say why, and what the task did stays on its branch.
func (a *uiAgent) enforceLimits() {
	a.mu.Lock()
	reason, text := "", ""
	if a.stopReason == "" {
		switch {
		case a.req.MaxCost > 0 && a.cost >= a.req.MaxCost:
			reason, text = "cost_limit", "Stopped: the task reached its cost limit of $"+strconv.FormatFloat(a.req.MaxCost, 'f', -1, 64)+" (list price)."
		case a.req.MaxTurns > 0 && a.doneTurns >= a.req.MaxTurns:
			reason, text = "turn_limit", "Stopped: the task reached its limit of "+strconv.Itoa(a.req.MaxTurns)+" turns."
		}
		a.stopReason = reason
	}
	a.mu.Unlock()
	if reason == "" {
		return
	}
	a.add(uiEvent{Kind: "note", Text: text})
	a.stop()
}

// uiEfforts are the values `claude --effort` accepts.
var uiEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// uiCheckEffort rejects an effort Claude Code would ignore and one the chosen harness has no flag for, instead
// of starting a task that quietly runs at the default.
func uiCheckEffort(req *uiStartRequest) error {
	req.Effort = strings.ToLower(strings.TrimSpace(req.Effort))
	if req.Effort == "" {
		return nil
	}
	if !slices.Contains(uiEfforts, req.Effort) {
		return errors.New("effort must be " + strings.Join(uiEfforts, ", "))
	}
	if h := req.Harness; h != "" && h != "claude" {
		return errors.New("effort applies to Claude Code tasks only")
	}
	return nil
}
