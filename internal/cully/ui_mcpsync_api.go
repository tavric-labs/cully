package cully

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The sync API. In local mode every route answers "MCP mode only" and nothing leaves the machine.

const uiSyncLocalMsg = "MCP mode only: sync needs your Cully MCP. In local mode everything stays on this machine."

func (s *uiServer) registerSyncRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/sync/state", s.api(s.syncState))
	mux.Handle("POST /api/sync/push", s.api(s.syncRun("push")))
	mux.Handle("POST /api/sync/local", s.api(s.syncRun("local")))
	mux.Handle("POST /api/sync/pull", s.api(s.syncRun("pull")))
	mux.Handle("POST /api/sync/machine", s.api(s.syncMachine))
	mux.Handle("GET /api/sync/remote/sessions", s.api(s.syncRemoteSessions))
	mux.Handle("GET /api/sync/remote/agents", s.api(s.syncRemoteAgents))
	mux.Handle("POST /api/sync/remote/agents/{id}/restore", s.api(s.syncRestoreAgent))
	mux.Handle("POST /api/sync/remote/rules/restore", s.api(s.syncRestoreRules))
	mux.Handle("POST /api/sync/remote/sessions/{ref}/continue", s.api(s.syncContinue))
}

func (s *uiServer) syncLocalOnly(w http.ResponseWriter) bool {
	if s.m.syncMode() == "mcp" {
		return false
	}
	uiJSON(w, http.StatusConflict, map[string]any{"error": uiSyncLocalMsg, "mode": "local"})
	return true
}

type uiSyncMachineCount struct {
	Name  string    `json:"name"`
	Count int       `json:"count"`
	Last  time.Time `json:"last"`
}

func (m *uiManager) syncState() map[string]any {
	id, name := uiMachine()
	mode := m.syncMode()
	st := map[string]any{"mode": mode, "machine": map[string]string{"id": id, "name": name}}
	if mode != "mcp" {
		st["connected"] = false
		st["note"] = uiSyncLocalMsg
		return st
	}
	db := uiDB()
	rt := m.syncRT()
	rt.mu.Lock()
	busy, last, lastKind := rt.busy, rt.last, rt.lastKind
	rt.mu.Unlock()
	plan := m.syncPlan()
	byMachine := map[string]*uiSyncMachineCount{}
	rs := uiRemoteSessions()
	for _, r := range rs {
		c := byMachine[r.MachineID]
		if c == nil {
			c = &uiSyncMachineCount{Name: r.Machine}
			byMachine[r.MachineID] = c
		}
		c.Count++
		if r.Updated.After(c.Last) {
			c.Last = r.Updated
		}
	}
	machines := []uiSyncMachineCount{}
	for _, c := range byMachine {
		machines = append(machines, *c)
	}
	agents := 0
	for _, a := range uiRemoteAgents() {
		if a.Restored == "" {
			agents++
		}
	}
	_, hasRules := uiRemoteRulesGet("rules")
	chars := 0
	for _, b := range plan.batches {
		chars += len(b)
	}
	pushCalls := plan.calls()
	checked := db.metaGet("last_pull") != ""
	pullCalls := 0
	if !checked {
		pullCalls = 2 + (len(rs)+uiSyncBatchMax*uiSyncPullPage-1)/(uiSyncBatchMax*uiSyncPullPage)
	}
	capCalls := uiSyncManualCalls
	st["connected"] = m.syncConnected()
	_, st["localUpload"] = localSyncPlan()
	st["lastPush"], st["lastPull"] = db.metaGet("last_push"), db.metaGet("last_pull")
	st["pending"] = map[string]int{"push": len(plan.items) + len(plan.agents), "pull": pullCalls}
	st["remote"] = map[string]any{"sessions": len(rs), "machines": machines, "agents": agents, "rules": hasRules, "checked": checked}
	st["budget"] = map[string]int{"estimateTokens": (pushCalls+pullCalls)*6000 + chars, "estimateCalls": pushCalls + pullCalls, "capCalls": capCalls, "pushCalls": pushCalls, "pullCalls": pullCalls}
	st["waiting"] = plan.waiting // sessions not summarised yet
	st["consent"] = db.metaGet("sync_consent") == "1"
	st["paused"] = m.paused()
	st["run"] = map[string]any{"busy": busy, "kind": lastKind, "last": last}
	note := "Session summaries include the title, harness, folder name, repo, branch, times and counts. They exclude transcripts and files."
	if plan.rulesSkipped != "" {
		note += " " + plan.rulesSkipped
	}
	st["note"] = note
	return st
}

func (s *uiServer) syncState(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.syncState())
}

// syncRun starts a push or a pull in the background (each call takes tens of seconds) and answers at once;
// the page reads progress from the state. Calling it again continues where a capped run stopped.
func (s *uiServer) syncRun(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if kind == "local" {
			if _, approved := localSyncPlan(); !approved {
				uiError(w, http.StatusConflict, "Approve private UI storage in Setup before uploading.")
				return
			}
		}
		if s.syncLocalOnly(w) || s.askIfPaused(w, r) {
			return
		}
		rt := s.m.syncRT()
		rt.mu.Lock()
		if rt.busy != "" {
			rt.mu.Unlock()
			uiJSON(w, http.StatusConflict, map[string]any{"error": "A sync is already running.", "busy": rt.busy})
			return
		}
		rt.busy = kind
		rt.mu.Unlock()
		if kind != "local" {
			uiDB().metaSet("sync_consent", "1")
		}
		go func() {
			var res uiSyncResult
			if kind == "local" {
				res = s.m.syncLocalData()
			} else if kind == "push" {
				res = s.m.syncPush(uiSyncManualCalls)
			} else {
				res = s.m.syncPull(uiSyncPullCap)
			}
			rt.mu.Lock()
			rt.busy, rt.last, rt.lastKind = "", &res, kind
			rt.mu.Unlock()
		}()
		uiJSON(w, http.StatusAccepted, map[string]any{"running": kind, "done": false, "remaining": 0, "calls": 0})
	}
}

func (s *uiServer) syncMachine(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	name, err := uiSetMachineName(body.Name)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	id, _ := uiMachine()
	uiJSON(w, http.StatusOK, map[string]string{"id": id, "name": name})
}

type uiRemoteSessionView struct {
	uiRemoteSession
	Match *uiFolderMatch `json:"match,omitempty"`
}

func (s *uiServer) syncRemoteSessions(w http.ResponseWriter, r *http.Request) {
	if s.syncLocalOnly(w) {
		return
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	machine := r.URL.Query().Get("machine")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	out := []uiRemoteSessionView{}
	total := 0
	for _, x := range uiRemoteSessions() {
		if machine != "" && machine != x.MachineID && !strings.EqualFold(machine, x.Machine) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(strings.Join([]string{x.Title, x.Summary, x.Task, x.Folder, x.Machine, x.Branch}, " ")), q) {
			continue
		}
		total++
		if len(out) < limit {
			out = append(out, uiRemoteSessionView{x, s.m.matchFolder(x.Folder, x.Remote)})
		}
	}
	uiJSON(w, http.StatusOK, map[string]any{"sessions": out, "total": total})
}

type uiRemoteAgentView struct {
	uiRemoteAgent
	Present bool           `json:"present"` // an agent with this name is already here
	Match   *uiFolderMatch `json:"match,omitempty"`
}

func (s *uiServer) syncRemoteAgents(w http.ResponseWriter, r *http.Request) {
	if s.syncLocalOnly(w) {
		return
	}
	names := map[string]bool{}
	for _, x := range s.m.identityList() {
		names[strings.ToLower(x.Name)] = true
	}
	out := []uiRemoteAgentView{}
	for _, a := range uiRemoteAgents() {
		out = append(out, uiRemoteAgentView{a, names[strings.ToLower(a.Name)], s.m.matchFolder(a.FolderName, a.FolderRemote)})
	}
	rules, hasRules := uiRemoteRulesGet("rules")
	_, hasPolicy := uiRemoteRulesGet("policy")
	uiJSON(w, http.StatusOK, map[string]any{"agents": out, "rules": hasRules, "policy": hasPolicy, "rulesFrom": rules.Machine})
}

func (s *uiServer) syncRestoreAgent(w http.ResponseWriter, r *http.Request) {
	if s.syncLocalOnly(w) {
		return
	}
	var body struct {
		Folder string `json:"folder"`
		Name   string `json:"name"`
	}
	if r.ContentLength > 0 && !uiDecode(w, r, &body) {
		return
	}
	a, err := s.m.restoreAgent(r.PathValue("id"), body.Folder, body.Name)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, a)
}

func (s *uiServer) syncRestoreRules(w http.ResponseWriter, r *http.Request) {
	if s.syncLocalOnly(w) {
		return
	}
	var body struct {
		Approve       bool `json:"approve"`
		ApprovePolicy bool `json:"approvePolicy"`
	}
	if r.ContentLength > 0 && !uiDecode(w, r, &body) {
		return
	}
	v, err := s.m.restoreRules(body.Approve, body.ApprovePolicy)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, v)
}

func (s *uiServer) syncContinue(w http.ResponseWriter, r *http.Request) {
	if s.syncLocalOnly(w) {
		return
	}
	var body struct {
		Folder  string `json:"folder"`
		Prompt  string `json:"prompt"`
		Preview bool   `json:"preview"`
	}
	if r.ContentLength > 0 && !uiDecode(w, r, &body) {
		return
	}
	if body.Preview { // the message the task would start with, to be read before it starts
		text, err := s.m.previewRemote(r.PathValue("ref"), body.Folder)
		if err != nil {
			uiError(w, http.StatusBadRequest, err.Error())
			return
		}
		uiJSON(w, http.StatusOK, map[string]string{"prompt": text})
		return
	}
	a, err := s.m.continueRemote(r.PathValue("ref"), body.Folder, body.Prompt)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, a.snapshot())
}
