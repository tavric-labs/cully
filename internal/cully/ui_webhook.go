package cully

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// The webhook lets another device (an iPhone Shortcut, a CI job) start a task on the
// machine that runs Cully. It has its own secret, separate from the UI sign-in code, and
// can only start a task: it cannot read tasks, memory or settings. Tasks it starts are
// read-only planning tasks unless the caller asks for "edit" explicitly.

// loadTokenFile returns a secret kept in a private file under the Cully state directory, or ""
// when it was never created or is too short.
func loadTokenFile(name string) string {
	b, err := os.ReadFile(filepath.Join(cullyDir(), name))
	if err != nil {
		return ""
	}
	if tok := strings.TrimSpace(string(b)); len(tok) >= 32 {
		return tok
	}
	return ""
}

// createTokenFile creates the named secret (mode 0600), or replaces it when rotate is true.
func createTokenFile(name string, rotate bool) (string, error) {
	if tok := loadTokenFile(name); tok != "" && !rotate {
		return tok, nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(raw)
	path := filepath.Join(cullyDir(), name)
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+name+"-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(tok + "\n")
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	return tok, nil
}

// loadWebhookToken returns the webhook secret, or "" when the webhook was never enabled.
func loadWebhookToken() string { return loadTokenFile("webhook-token") }

// createWebhookToken enables the webhook, or rotates its secret when rotate is true.
func createWebhookToken(rotate bool) (string, error) { return createTokenFile("webhook-token", rotate) }

// runUIWebhook implements `cully ui webhook [--rotate]`.
func runUIWebhook(args []string) (string, error) {
	rotate := false
	switch {
	case len(args) == 0:
	case len(args) == 1 && args[0] == "--rotate":
		rotate = true
	default:
		return "", errors.New(uiUsage)
	}
	return createWebhookToken(rotate)
}

// webhookAuth checks the webhook secret, read on each request so enabling or rotating it
// needs no restart. With no secret file the endpoints do not exist.
func (s *uiServer) webhookAuth(w http.ResponseWriter, r *http.Request) bool {
	want := loadWebhookToken()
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
		uiError(w, http.StatusUnauthorized, "send the Cully webhook secret as a Bearer token")
		return false
	}
	s.limiter.Accept(r)
	return true
}

// webhookSummary is the small view of a task the webhook returns. It leaves out the repo path,
// worktree, files, tool settings and cost, which stay on the machine.
func webhookSummary(v uiAgentView) map[string]any {
	return map[string]any{"id": v.ID, "title": v.Title, "state": v.State, "last": v.Last, "agent": v.Agent,
		"created": v.Created, "updated": v.Updated, "approvals": len(v.Permissions)}
}

const (
	webhookEventTail = 40
	webhookEventText = 2000
)

// webhookStartReq is the body that starts a task, from the webhook or from a relay command.
type webhookStartReq struct {
	Prompt  string `json:"prompt"`
	Repo    string `json:"repo"`
	Title   string `json:"title"`
	Harness string `json:"harness"`
	Mode    string `json:"mode"`
}

// errWebhookNoTask reports a task id this machine does not have.
var errWebhookNoTask = errors.New("no such task")

// webhookStart starts a read-only planning task unless the request asks for "edit".
func (m *uiManager) webhookStart(req webhookStartReq) (id, title, mode string, err error) {
	if req.Mode == "" {
		req.Mode = "plan"
	}
	a, err := m.start(uiStartRequest{Prompt: req.Prompt, Repo: req.Repo, Title: req.Title, Harness: req.Harness, Mode: req.Mode})
	if err != nil {
		return "", "", "", err
	}
	uiDB().put(webhookTaskNS, a.taskID(), true) // the phone lists only what it started
	v := a.snapshot()
	return v.ID, v.Title, req.Mode, nil
}

// webhookTaskNS records which tasks were started through the webhook (or the relay, which uses it). The webhook
// and the phone list only those, not tasks started in the browser or from a terminal on the same machine.
const webhookTaskNS = "webhooktask"

func webhookStarted(taskID string) bool {
	var on bool
	return uiDB().get(webhookTaskNS, taskID, &on) && on
}

// webhookAgent is the newest run of a task started through the webhook, found by task id. A task that is resumed
// after a stop or a restart is a new run under the same task id, so the phone keeps one id for it.
func (m *uiManager) webhookAgent(id string) (*uiAgent, bool) {
	if !webhookStarted(id) {
		return nil, false
	}
	m.mu.Lock()
	ids := append([]string(nil), m.order...)
	m.mu.Unlock()
	for i := len(ids) - 1; i >= 0; i-- {
		if a, ok := m.get(ids[i]); ok && a.taskID() == id {
			return a, true
		}
	}
	if a, ok := m.get(id); ok && a.taskID() == id {
		return a, true
	}
	return nil, false
}

// webhookList returns the tasks started through the webhook, newest first, one per task.
func (m *uiManager) webhookList() []map[string]any {
	all := m.list()
	out := make([]map[string]any, 0, len(all))
	seen := map[string]bool{}
	for _, v := range all { // newest first
		a, ok := m.get(v.ID)
		if !ok {
			continue
		}
		id := a.taskID()
		if seen[id] || !webhookStarted(id) {
			continue
		}
		seen[id] = true
		sum := webhookSummary(v)
		sum["id"] = id
		out = append(out, sum)
	}
	for _, r := range m.webhookSaved() {
		out = append(out, webhookSavedSummary(r))
	}
	return out
}

// webhookSaved are the tasks this server only knows from their saved record, such as everything that ran before
// the last restart. Without them the phone's list goes empty and every older task answers "no such task".
func (m *uiManager) webhookSaved() []uiTaskRecord {
	var out []uiTaskRecord
	for _, r := range m.taskList("") {
		if r.Live == "" && webhookStarted(r.ID) {
			if _, running := m.webhookAgent(r.ID); !running {
				out = append(out, r)
			}
		}
	}
	return out
}

func webhookSavedSummary(r uiTaskRecord) map[string]any {
	agent := r.Harness
	if agent == "" {
		agent = "claude"
	}
	return map[string]any{"id": r.ID, "title": r.Title, "state": r.State, "last": r.Last, "agent": agent,
		"created": r.Created, "updated": r.Updated, "approvals": 0}
}

// webhookEvents is a task's latest events, each cut to a bounded length.
func webhookEvents(a *uiAgent) []map[string]any {
	evs, _, _, _ := a.eventPage(webhookEventTail, 0)
	list := make([]map[string]any, 0, len(evs))
	for _, e := range evs {
		t := []rune(e.Text)
		if len(t) > webhookEventText {
			t = append(t[:webhookEventText], '…')
		}
		list = append(list, map[string]any{"seq": e.Seq, "kind": e.Kind, "text": string(t), "tool": e.Tool, "failed": e.Failed})
	}
	return list
}

// webhookDetail is one task's summary plus its latest events.
func (m *uiManager) webhookDetail(id string) (map[string]any, error) {
	a, ok := m.webhookAgent(id)
	if !ok {
		for _, r := range m.webhookSaved() {
			if r.ID == id {
				out := webhookSavedSummary(r)
				out["events"] = []map[string]any{{"seq": 1, "kind": "note", "tool": "", "failed": false,
					"text": "This task ran before the last restart of Cully on this machine. Reply to resume it where it stopped; its full history is in the Cully browser UI."}}
				out["permissions"] = []map[string]any{}
				return out, nil
			}
		}
		return nil, errWebhookNoTask
	}
	out := webhookSummary(a.snapshot())
	out["id"] = id
	out["events"] = webhookEvents(a)
	out["permissions"] = webhookPermissions(a)
	return out, nil
}

// webhookPermissions are the tool calls a task is waiting on, for the phone to show. The input is cut,
// and the hash lets an allow name exactly what was shown.
func webhookPermissions(a *uiAgent) []map[string]any {
	out := []map[string]any{}
	for _, p := range a.pendingPermissions() {
		in := []rune(p.Input)
		if len(in) > 1500 {
			in = append(in[:1500], '…')
		}
		summary := p.Summary
		if p.Tool == "ExitPlanMode" {
			// The plan is the thing being approved: show its text, not the JSON it arrived in.
			var plan struct {
				Plan string `json:"plan"`
			}
			if json.Unmarshal([]byte(p.Input), &plan) == nil && strings.TrimSpace(plan.Plan) != "" {
				text := []rune(strings.TrimSpace(plan.Plan))
				if len(text) > 1500 {
					text = append(text[:1500], '…')
				}
				summary, in = string(text), text
			}
		}
		out = append(out, map[string]any{"id": p.ID, "tool": p.Tool, "summary": summary, "input": string(in), "hash": p.Hash,
			"risk": p.Risk, "riskWhy": p.RiskWhy, "expires": p.Expires})
	}
	return out
}

// webhookPermission answers one waiting tool call. Only a single allow or a deny is possible from here:
// "allow for the rest of the task" stays a decision made at the machine.
func (m *uiManager) webhookPermission(id, pid, decision, hash string) error {
	if decision != "allow" && decision != "deny" {
		return errors.New(`decision must be "allow" or "deny"`)
	}
	a, ok := m.webhookAgent(id)
	if !ok {
		return errWebhookNoTask
	}
	return a.decidePermission(pid, decision, hash)
}

// webhookMessage sends text to a task, as the browser does. Approving a permission prompt is webhookPermission.
func (m *uiManager) webhookMessage(id, text string) (any, error) {
	a, ok := m.webhookAgent(id)
	if !ok || a.snapshot().State == uiStopped {
		// Stopped, or left over from before a restart: a message resumes the task where it stopped, as Resume does
		// in the browser, in the folder and mode it ran in.
		if !webhookStarted(id) {
			return nil, errWebhookNoTask
		}
		if strings.TrimSpace(text) == "" {
			return nil, errors.New("send a message to resume this task")
		}
		if _, err := m.taskContinue(id, text); err != nil {
			return nil, err
		}
		return map[string]any{"status": "resumed"}, nil
	}
	return a.submit(text, "")
}

// webhookStop stops a task.
func (m *uiManager) webhookStop(id string) error {
	a, ok := m.webhookAgent(id)
	if !ok {
		return errWebhookNoTask
	}
	a.stop()
	return nil
}

// webhookList answers GET /webhook/tasks with every task, newest first.
func (s *uiServer) webhookList(w http.ResponseWriter, r *http.Request) {
	if !s.webhookAuth(w, r) {
		return
	}
	uiJSON(w, http.StatusOK, s.m.webhookList())
}

// webhookStatus answers GET /webhook/task/{id} with the task's summary and its latest events.
func (s *uiServer) webhookStatus(w http.ResponseWriter, r *http.Request) {
	if !s.webhookAuth(w, r) {
		return
	}
	out, err := s.m.webhookDetail(r.PathValue("id"))
	if err != nil {
		uiError(w, http.StatusNotFound, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, out)
}

// webhookMessage answers POST /webhook/task/{id}/message.
func (s *uiServer) webhookMessage(w http.ResponseWriter, r *http.Request) {
	if !s.webhookAuth(w, r) {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	res, err := s.m.webhookMessage(r.PathValue("id"), body.Text)
	if err != nil {
		code := http.StatusConflict
		switch {
		case errors.Is(err, errWebhookNoTask):
			code = http.StatusNotFound
		case errors.Is(err, errBadMessage):
			code = http.StatusBadRequest
		}
		uiError(w, code, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, res)
}

// webhookStop answers POST /webhook/task/{id}/stop.
func (s *uiServer) webhookStop(w http.ResponseWriter, r *http.Request) {
	if !s.webhookAuth(w, r) {
		return
	}
	if err := s.m.webhookStop(r.PathValue("id")); err != nil {
		uiError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// webhookPermission answers POST /webhook/task/{id}/permission/{pid} with {"decision": "allow"|"deny", "hash": "..."}.
func (s *uiServer) webhookPermission(w http.ResponseWriter, r *http.Request) {
	if !s.webhookAuth(w, r) {
		return
	}
	var body struct {
		Decision string `json:"decision"`
		Hash     string `json:"hash"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if err := s.m.webhookPermission(r.PathValue("id"), r.PathValue("pid"), body.Decision, body.Hash); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, errWebhookNoTask) {
			code = http.StatusNotFound
		}
		uiError(w, code, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// webhookTask starts a task from POST /webhook/task.
func (s *uiServer) webhookTask(w http.ResponseWriter, r *http.Request) {
	if !s.webhookAuth(w, r) {
		return
	}
	if s.askIfPaused(w, r) {
		return
	}
	var req webhookStartReq
	if !uiDecode(w, r, &req) {
		return
	}
	id, title, mode, err := s.m.webhookStart(req)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, map[string]any{"id": id, "title": title, "mode": mode})
}
