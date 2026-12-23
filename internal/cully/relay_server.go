package cully

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os/signal"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mcp-runtime/cully/internal/identity"
	"github.com/mcp-runtime/cully/internal/transport/authlimit"
	"github.com/modelcontextprotocol/go-sdk/auth"
)

// The relay runs on a machine with a public HTTPS address, such as a VM. It runs no agent. The
// phone app talks to it with the app secret using the same /webhook/ requests as a direct host;
// each machine that runs Cully connects out to it under a name, with the host secret, collects
// the commands queued for it, runs them, and pushes its task state back. A machine needs no open
// port or tunnel, and commands wait while it is offline. The app does not choose a machine: the
// relay picks one that is subscribed (a script may name one with "host"). Task ids the app sees
// are "machine~id". Everything is kept in memory: a relay restart drops the queues and snapshots,
// which each machine pushes again within seconds. All machines share one host secret.

const (
	relayMaxQueue   = 100 // per machine
	relayMaxHosts   = 50
	relayMaxTasks   = 200
	relayMaxDetails = 30
	relayStateLimit = 4 << 20
	relayMaxWait    = 30 * time.Second
	relayKeep       = time.Hour // how long a failed or finished command is remembered
)

var relayHostName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)

// relayPerm is the phone's answer to one waiting tool call.
type relayPerm struct {
	ID       string `json:"id"`
	Decision string `json:"decision"` // allow or deny, one call at a time
	Hash     string `json:"hash,omitempty"`
}

// relayCommand is one request from the app, waiting for a machine.
type relayCommand struct {
	ID     string           `json:"id"`
	Type   string           `json:"type"` // start, message, stop or permission
	TaskID string           `json:"taskId,omitempty"`
	Start  *webhookStartReq `json:"start,omitempty"`
	Text   string           `json:"text,omitempty"`
	Perm   *relayPerm       `json:"perm,omitempty"`

	title    string
	created  time.Time
	leasedAt time.Time
}

type relayRemembered struct {
	taskID string // the machine's task id, once it has started the task
	err    string // why the machine could not run the command
	at     time.Time
}

// relayHost is what the relay holds for one machine.
type relayHost struct {
	queue   []*relayCommand
	done    map[string]relayRemembered
	tasks   []map[string]any
	details map[string]map[string]any
	seen    time.Time
}

// relayOAuth makes the app endpoints accept a signed access token from an OAuth authorization
// server (the mcp-auth server in front of Keycloak) instead of the app secret. The token must name
// this relay as its audience, and its subject must be on the allow-list: logging in to the
// identity provider is not enough on its own.
type relayOAuth struct {
	verify   auth.TokenVerifier
	issuer   string
	resource string
	allow    map[string]bool
	scopes   bool // require tools:read / tools:write; off for a plain OIDC provider such as Keycloak
}

type relayServer struct {
	oauth   *relayOAuth
	mu      sync.Mutex
	now     func() time.Time
	ttl     time.Duration // a command not collected within this long is dropped
	lease   time.Duration // a delivered command not acknowledged within this long is offered again
	hosts   map[string]*relayHost
	wake    chan struct{}
	limiter *authlimit.Limiter
}

func newRelayServer(ttl time.Duration) *relayServer {
	return &relayServer{now: time.Now, ttl: ttl, lease: time.Minute, wake: make(chan struct{}),
		hosts: map[string]*relayHost{}, limiter: authlimit.New()}
}

func (s *relayServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.protectedResource)
	mux.HandleFunc("POST /webhook/task", s.appStart)
	mux.HandleFunc("GET /webhook/tasks", s.appList)
	mux.HandleFunc("GET /webhook/task/{id}", s.appDetail)
	mux.HandleFunc("POST /webhook/task/{id}/message", s.appMessage)
	mux.HandleFunc("POST /webhook/task/{id}/stop", s.appStop)
	mux.HandleFunc("POST /webhook/task/{id}/permission/{pid}", s.appPermission)
	mux.HandleFunc("GET /webhook/hosts", s.appHosts)
	mux.HandleFunc("GET /relay/commands", s.hostCommands)
	mux.HandleFunc("POST /relay/commands/{id}/done", s.hostDone)
	mux.HandleFunc("PUT /relay/state", s.hostState)
	return mux
}

// auth checks the named secret, read on each request so rotating it needs no restart. An
// endpoint whose secret was never created does not exist.
func (s *relayServer) auth(w http.ResponseWriter, r *http.Request, tokenName string) bool {
	want := loadTokenFile(tokenName)
	if want == "" {
		http.NotFound(w, r)
		return false
	}
	if !s.limiter.Check(w, r) {
		return false
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		if ok {
			s.limiter.Reject(r)
		}
		uiError(w, http.StatusUnauthorized, "send the secret as a Bearer token")
		return false
	}
	s.limiter.Accept(r)
	return true
}

// protectedResource tells a client which authorization server to log in with.
func (s *relayServer) protectedResource(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil {
		http.NotFound(w, r)
		return
	}
	uiJSON(w, http.StatusOK, map[string]any{"resource": s.oauth.resource, "authorization_servers": []string{s.oauth.issuer},
		"scopes_supported": []string{"tools:read", "tools:write"}, "bearer_methods_supported": []string{"header"}})
}

// appAuth admits the phone app: with OAuth configured, a valid token for an allowed subject whose
// scope covers the request (tools:write to change anything, tools:read or tools:write to read);
// otherwise the app secret.
func (s *relayServer) appAuth(w http.ResponseWriter, r *http.Request) bool {
	if s.oauth == nil {
		return s.auth(w, r, "relay-app-token")
	}
	if !s.limiter.Check(w, r) {
		return false
	}
	challenge := `Bearer resource_metadata="` + s.oauth.resource + `/.well-known/oauth-protected-resource"`
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || got == "" {
		w.Header().Set("WWW-Authenticate", challenge)
		uiError(w, http.StatusUnauthorized, "sign in to Cully")
		return false
	}
	info, err := s.oauth.verify(r.Context(), got, r)
	if err != nil {
		s.limiter.Reject(r)
		w.Header().Set("WWW-Authenticate", challenge+`, error="invalid_token"`)
		uiError(w, http.StatusUnauthorized, "the access token is not valid for this relay")
		return false
	}
	if !s.oauth.allow[info.UserID] {
		s.limiter.Reject(r)
		log.Printf("cully relay: refused account %q; to allow it add --allow-subject %q", info.UserID, info.UserID)
		uiError(w, http.StatusForbidden, "this account is not allowed to use this relay")
		return false
	}
	write := r.Method != http.MethodGet
	has := map[string]bool{}
	for _, sc := range info.Scopes {
		has[sc] = true
	}
	if s.oauth.scopes && !has["tools:write"] && (write || !has["tools:read"]) {
		need := "tools:read"
		if write {
			need = "tools:write"
		}
		w.Header().Set("WWW-Authenticate", challenge+`, error="insufficient_scope", scope="`+need+`"`)
		uiError(w, http.StatusForbidden, "the access token needs the "+need+" scope")
		return false
	}
	s.limiter.Accept(r)
	return true
}

func (s *relayServer) hostAuth(w http.ResponseWriter, r *http.Request) bool {
	return s.auth(w, r, "relay-host-token")
}

// expireLocked drops commands a machine did not collect in time and old memories of finished ones.
func (s *relayServer) expireLocked() {
	now := s.now()
	for _, h := range s.hosts {
		kept := h.queue[:0]
		for _, c := range h.queue {
			if now.Sub(c.created) > s.ttl {
				if c.Type == "start" {
					h.done[c.ID] = relayRemembered{err: "the machine did not pick this up in time", at: now}
				}
				continue
			}
			kept = append(kept, c)
		}
		h.queue = kept
		for id, d := range h.done {
			if now.Sub(d.at) > relayKeep {
				delete(h.done, id)
			}
		}
	}
}

// signalLocked wakes every machine request waiting for a command.
func (s *relayServer) signalLocked() {
	close(s.wake)
	s.wake = make(chan struct{})
}

func relayID() string {
	raw := make([]byte, 6)
	_, _ = rand.Read(raw)
	return "r" + hex.EncodeToString(raw)
}

// appID is the id the app holds for a machine's task.
func appID(host, local string) string { return host + "~" + local }

func splitAppID(id string) (host, local string, ok bool) {
	host, local, ok = strings.Cut(id, "~")
	return host, local, ok && host != "" && local != ""
}

// machine returns the stored state of a machine, creating it the first time the machine connects.
func (s *relayServer) machineLocked(name string, create bool) *relayHost {
	h := s.hosts[name]
	if h == nil && create && len(s.hosts) < relayMaxHosts {
		h = &relayHost{done: map[string]relayRemembered{}, details: map[string]map[string]any{}}
		s.hosts[name] = h
	}
	return h
}

func (s *relayServer) hostNameOK(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := r.URL.Query().Get("host")
	if !relayHostName.MatchString(name) {
		uiError(w, http.StatusBadRequest, "host must be a name of letters, digits, . _ - (up to 40)")
		return "", false
	}
	return name, true
}

func (s *relayServer) enqueueLocked(h *relayHost, c *relayCommand) error {
	if len(h.queue) >= relayMaxQueue {
		return errors.New("too many commands are waiting for that machine")
	}
	c.created = s.now()
	h.queue = append(h.queue, c)
	s.signalLocked()
	return nil
}

func (s *relayServer) hostNamesLocked() []string {
	names := make([]string, 0, len(s.hosts))
	for n := range s.hosts {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// pickMachineLocked chooses who runs a task the app did not address: an online machine with the
// fewest commands waiting, else the one seen most recently, so the command waits for it.
func (s *relayServer) pickMachineLocked() string {
	best := ""
	for _, name := range s.hostNamesLocked() {
		h := s.hosts[name]
		if best == "" {
			best = name
			continue
		}
		b := s.hosts[best]
		hOn, bOn := s.now().Sub(h.seen) < time.Minute, s.now().Sub(b.seen) < time.Minute
		switch {
		case hOn && !bOn, hOn == bOn && hOn && len(h.queue) < len(b.queue), hOn == bOn && !hOn && h.seen.After(b.seen):
			best = name
		}
	}
	return best
}

type relayStartBody struct {
	webhookStartReq
	Host string `json:"host"`
}

func (s *relayServer) appStart(w http.ResponseWriter, r *http.Request) {
	if !s.appAuth(w, r) {
		return
	}
	var req relayStartBody
	if !uiDecode(w, r, &req) {
		return
	}
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.Harness = strings.ToLower(strings.TrimSpace(req.Harness))
	switch {
	case req.Prompt == "":
		uiError(w, http.StatusBadRequest, "prompt is required")
		return
	case len([]rune(req.Prompt)) > uiMaxPromptRunes:
		uiError(w, http.StatusBadRequest, "prompt is too long")
		return
	case req.Mode != "" && req.Mode != "plan" && req.Mode != "edit":
		uiError(w, http.StatusBadRequest, `mode must be "plan" or "edit"`)
		return
	case req.Harness != "" && req.Harness != "claude" && req.Harness != "codex" && req.Harness != "cursor":
		uiError(w, http.StatusBadRequest, "harness must be claude, codex or cursor")
		return
	}
	if req.Mode == "" {
		req.Mode = "plan"
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = uiTaskTitle(req.Prompt)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	name := req.Host
	if name == "" {
		if name = s.pickMachineLocked(); name == "" {
			uiError(w, http.StatusServiceUnavailable, "no machine is subscribed to this webhook yet")
			return
		}
	}
	h := s.machineLocked(name, false)
	if h == nil {
		uiError(w, http.StatusBadRequest, "unknown host "+name+": it has not connected to this relay")
		return
	}
	start := req.webhookStartReq
	start.Prompt, start.Harness = req.Prompt, req.Harness
	c := &relayCommand{ID: relayID(), Type: "start", Start: &start, title: title}
	if err := s.enqueueLocked(h, c); err != nil {
		uiError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, map[string]any{"id": appID(name, c.ID), "title": title, "mode": req.Mode, "host": name})
}

func relayStamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func relayParse(v any) time.Time {
	str, _ := v.(string)
	t, _ := time.Parse(time.RFC3339Nano, str)
	return t
}

// summariesLocked is every machine's last task list, newest first, with a stub for each start
// still waiting for a machine or that failed, so the app sees what it asked for.
func (s *relayServer) summariesLocked() []map[string]any {
	out := []map[string]any{}
	for _, name := range s.hostNamesLocked() {
		h := s.hosts[name]
		for _, c := range h.queue {
			if c.Type == "start" {
				out = append(out, map[string]any{"id": appID(name, c.ID), "host": name, "title": c.title, "state": "queued",
					"last": "waiting for " + name + " to collect it", "agent": c.Start.Harness, "created": relayStamp(c.created),
					"updated": relayStamp(c.created), "approvals": 0})
			}
		}
		for id, d := range h.done {
			if d.err != "" {
				out = append(out, map[string]any{"id": appID(name, id), "host": name, "title": "Task not started", "state": "failed",
					"last": "error: " + d.err, "agent": "", "created": relayStamp(d.at), "updated": relayStamp(d.at), "approvals": 0})
			}
		}
		for _, t := range h.tasks {
			c := map[string]any{}
			for k, v := range t {
				c[k] = v
			}
			local, _ := t["id"].(string)
			c["id"], c["host"] = appID(name, local), name
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return relayParse(out[i]["updated"]).After(relayParse(out[j]["updated"])) })
	return out
}

func (s *relayServer) appList(w http.ResponseWriter, r *http.Request) {
	if !s.appAuth(w, r) {
		return
	}
	s.mu.Lock()
	s.expireLocked()
	out := s.summariesLocked()
	s.mu.Unlock()
	uiJSON(w, http.StatusOK, out)
}

// appHosts lists the machines that have connected, and whether each did lately.
func (s *relayServer) appHosts(w http.ResponseWriter, r *http.Request) {
	if !s.appAuth(w, r) {
		return
	}
	s.mu.Lock()
	out := []map[string]any{}
	for _, name := range s.hostNamesLocked() {
		h := s.hosts[name]
		out = append(out, map[string]any{"name": name, "online": !h.seen.IsZero() && s.now().Sub(h.seen) < time.Minute,
			"lastSeen": relayStamp(h.seen), "pending": len(h.queue)})
	}
	s.mu.Unlock()
	uiJSON(w, http.StatusOK, out)
}

func (s *relayServer) appDetail(w http.ResponseWriter, r *http.Request) {
	if !s.appAuth(w, r) {
		return
	}
	name, local, ok := splitAppID(r.PathValue("id"))
	s.mu.Lock()
	s.expireLocked()
	defer s.mu.Unlock()
	var h *relayHost
	if ok {
		h = s.machineLocked(name, false)
	}
	if h == nil {
		uiError(w, http.StatusNotFound, "no such task")
		return
	}
	id := appID(name, local)
	if d, ok := h.done[local]; ok && d.err != "" {
		uiJSON(w, http.StatusOK, map[string]any{"id": id, "host": name, "title": "Task not started", "state": "failed", "last": "error: " + d.err, "approvals": 0, "events": []any{}})
		return
	}
	for _, c := range h.queue {
		if c.ID == local && c.Type == "start" {
			uiJSON(w, http.StatusOK, map[string]any{"id": id, "host": name, "title": c.title, "state": "queued", "last": "waiting for " + name + " to collect it", "approvals": 0, "events": []any{}})
			return
		}
	}
	real := local
	if d, ok := h.done[local]; ok && d.taskID != "" {
		real = d.taskID
	}
	for _, t := range h.tasks {
		if t["id"] == real {
			out := map[string]any{}
			for k, v := range t {
				out[k] = v
			}
			out["id"], out["host"], out["events"] = id, name, []any{}
			if d, ok := h.details[real]; ok {
				if ev, ok := d["events"]; ok {
					out["events"] = ev
				}
				// The tool calls the task is waiting on, so the app can offer Allow and Deny.
				if perms, ok := d["permissions"]; ok {
					out["permissions"] = perms
				}
			}
			uiJSON(w, http.StatusOK, out)
			return
		}
	}
	uiError(w, http.StatusNotFound, "no such task")
}

// enqueueForTask queues a message or stop for a task the machine has reported.
func (s *relayServer) enqueueForTask(w http.ResponseWriter, r *http.Request, c *relayCommand) {
	name, local, ok := splitAppID(r.PathValue("id"))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked()
	var h *relayHost
	if ok {
		h = s.machineLocked(name, false)
	}
	if h == nil {
		uiError(w, http.StatusNotFound, "no such task")
		return
	}
	for _, q := range h.queue {
		if q.ID == local && q.Type == "start" {
			uiError(w, http.StatusConflict, "the task has not started yet")
			return
		}
	}
	real := local
	if d, ok := h.done[local]; ok && d.taskID != "" {
		real = d.taskID
	}
	known := false
	for _, t := range h.tasks {
		if t["id"] == real {
			known = true
			break
		}
	}
	if !known {
		uiError(w, http.StatusNotFound, "no such task")
		return
	}
	c.ID, c.TaskID = relayID(), real
	if err := s.enqueueLocked(h, c); err != nil {
		uiError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	uiJSON(w, http.StatusAccepted, map[string]any{"status": "queued", "id": c.ID})
}

func (s *relayServer) appMessage(w http.ResponseWriter, r *http.Request) {
	if !s.appAuth(w, r) {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		uiError(w, http.StatusBadRequest, "text is required")
		return
	}
	s.enqueueForTask(w, r, &relayCommand{Type: "message", Text: body.Text})
}

func (s *relayServer) appPermission(w http.ResponseWriter, r *http.Request) {
	if !s.appAuth(w, r) {
		return
	}
	var body struct {
		Decision string `json:"decision"`
		Hash     string `json:"hash"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	pid := r.PathValue("pid")
	if pid == "" || len(pid) > 128 || (body.Decision != "allow" && body.Decision != "deny") || (body.Decision == "allow" && (body.Hash == "" || len(body.Hash) > 128)) {
		uiError(w, http.StatusBadRequest, `send {"decision":"allow"|"deny"} and, to allow, the "hash" you were shown`)
		return
	}
	s.enqueueForTask(w, r, &relayCommand{Type: "permission", Perm: &relayPerm{ID: pid, Decision: body.Decision, Hash: body.Hash}})
}

func (s *relayServer) appStop(w http.ResponseWriter, r *http.Request) {
	if !s.appAuth(w, r) {
		return
	}
	s.enqueueForTask(w, r, &relayCommand{Type: "stop"})
}

// hostCommands hands a machine the commands it has not yet collected, waiting up to ?wait
// seconds for one to arrive.
func (s *relayServer) hostCommands(w http.ResponseWriter, r *http.Request) {
	if !s.hostAuth(w, r) {
		return
	}
	name, ok := s.hostNameOK(w, r)
	if !ok {
		return
	}
	wait := time.Duration(0)
	if n, err := strconv.Atoi(r.URL.Query().Get("wait")); err == nil && n > 0 {
		wait = min(time.Duration(n)*time.Second, relayMaxWait)
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		h := s.machineLocked(name, true)
		if h == nil {
			s.mu.Unlock()
			uiError(w, http.StatusServiceUnavailable, "too many machines are connected to this relay")
			return
		}
		h.seen = s.now()
		s.expireLocked()
		out := []*relayCommand{}
		for _, c := range h.queue {
			if c.leasedAt.IsZero() || s.now().Sub(c.leasedAt) > s.lease {
				c.leasedAt = s.now()
				out = append(out, c)
			}
		}
		wake := s.wake
		s.mu.Unlock()
		if len(out) > 0 {
			uiJSON(w, http.StatusOK, out)
			return
		}
		select {
		case <-wake:
		case <-deadline.C:
			uiJSON(w, http.StatusOK, []any{})
			return
		case <-r.Context().Done():
			return
		}
	}
}

// hostDone records that a machine ran a command, and the task id it started or the error it hit.
func (s *relayServer) hostDone(w http.ResponseWriter, r *http.Request) {
	if !s.hostAuth(w, r) {
		return
	}
	name, ok := s.hostNameOK(w, r)
	if !ok {
		return
	}
	var body struct {
		TaskID string `json:"taskId"`
		Error  string `json:"error"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.machineLocked(name, false)
	if h == nil {
		uiError(w, http.StatusNotFound, "unknown host")
		return
	}
	for i, c := range h.queue {
		if c.ID == id {
			h.queue = append(h.queue[:i], h.queue[i+1:]...)
			break
		}
	}
	if body.TaskID != "" || body.Error != "" {
		h.done[id] = relayRemembered{taskID: body.TaskID, err: body.Error, at: s.now()}
	}
	w.WriteHeader(http.StatusNoContent)
}

// hostState replaces a machine's stored task list and event details with its latest.
func (s *relayServer) hostState(w http.ResponseWriter, r *http.Request) {
	if !s.hostAuth(w, r) {
		return
	}
	name, ok := s.hostNameOK(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, relayStateLimit)
	var st struct {
		Tasks   []map[string]any          `json:"tasks"`
		Details map[string]map[string]any `json:"details"`
	}
	if err := json.NewDecoder(r.Body).Decode(&st); err != nil {
		uiError(w, http.StatusBadRequest, "invalid state")
		return
	}
	if len(st.Tasks) > relayMaxTasks {
		st.Tasks = st.Tasks[:relayMaxTasks]
	}
	if len(st.Details) > relayMaxDetails {
		uiError(w, http.StatusBadRequest, "too many task details")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.machineLocked(name, true)
	if h == nil {
		uiError(w, http.StatusServiceUnavailable, "too many machines are connected to this relay")
		return
	}
	h.seen = s.now()
	h.tasks, h.details = st.Tasks, st.Details
	if h.details == nil {
		h.details = map[string]map[string]any{}
	}
	w.WriteHeader(http.StatusNoContent)
}

const relayUsage = "usage: cully relay [--addr HOST:PORT] [--command-ttl DURATION] [--oauth-issuer URL --oauth-resource URL [--oauth-jwks URL] [--oauth-scopes=false] --allow-subject SUB]...\n       cully relay token app|host [--rotate]"

// RunRelay implements `cully relay`: the relay server, and the command that prints its secrets.
func RunRelay(w io.Writer, args []string) error {
	if len(args) > 0 && args[0] == "token" {
		rotate := false
		switch {
		case len(args) == 2:
		case len(args) == 3 && args[2] == "--rotate":
			rotate = true
		default:
			return errors.New(relayUsage)
		}
		if args[1] != "app" && args[1] != "host" {
			return errors.New(relayUsage)
		}
		tok, err := createTokenFile("relay-"+args[1]+"-token", rotate)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, tok)
		return err
	}
	fs := flag.NewFlagSet("relay", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	addr := fs.String("addr", "127.0.0.1:7800", "listen address; put HTTPS in front of it")
	ttl := fs.Duration("command-ttl", 15*time.Minute, "drop a command the host has not collected within this long")
	issuer := fs.String("oauth-issuer", "", "accept OAuth access tokens from this authorization server (mcp-auth) instead of the app secret")
	resource := fs.String("oauth-resource", "", "this relay's public URL, the audience its tokens must name")
	jwks := fs.String("oauth-jwks", "", "the issuer's JWKS URL (default: ISSUER/.well-known/jwks.json)")
	scopes := fs.Bool("oauth-scopes", true, "require the tools:read and tools:write scopes (mcp-auth); use --oauth-scopes=false for a plain OIDC provider such as Keycloak, where the audience and the allow-list are the check")
	var allow uiAgentFlag
	fs.Var(&allow, "allow-subject", "an account (token subject) allowed to use the relay (repeatable; required with --oauth-issuer)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return fmt.Errorf("%v\n%s", err, relayUsage)
	}
	rs := newRelayServer(*ttl)
	tokens := []string{"relay-host-token"}
	if *issuer != "" {
		if *resource == "" || len(allow) == 0 {
			return errors.New("--oauth-issuer needs --oauth-resource and at least one --allow-subject: without an allow-list anyone who can log in to the identity provider could use the relay")
		}
		if !strings.HasPrefix(*issuer, "https://") || !(strings.HasPrefix(*resource, "https://") || strings.HasPrefix(*resource, "http://127.0.0.1") || strings.HasPrefix(*resource, "http://localhost")) {
			return errors.New("--oauth-issuer must be https, and --oauth-resource https (or loopback for a test)")
		}
		jwksURL := *jwks
		if jwksURL == "" {
			jwksURL = strings.TrimRight(*issuer, "/") + "/.well-known/jwks.json"
		}
		verify, err := identity.NewVerifier(context.Background(), *issuer, strings.TrimRight(*resource, "/"), jwksURL)
		if err != nil {
			return err
		}
		subjects := map[string]bool{}
		for _, a := range allow {
			subjects[a] = true
		}
		rs.oauth = &relayOAuth{verify: verify, issuer: *issuer, resource: strings.TrimRight(*resource, "/"), allow: subjects, scopes: *scopes}
	} else {
		tokens = append(tokens, "relay-app-token")
	}
	for _, n := range tokens {
		if _, err := createTokenFile(n, false); err != nil {
			return err
		}
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: rs.handler(), ReadHeaderTimeout: 10 * time.Second, WriteTimeout: 90 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if srv.Shutdown(shutdown) != nil {
			_ = srv.Close()
		}
	}()
	fmt.Fprintf(w, "relay listening on %s (app and host secrets: cully relay token app|host)\n", ln.Addr())
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
