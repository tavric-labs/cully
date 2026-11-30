package cully

import (
	"encoding/json"
	"sort"
	"time"
)

// What a restart of the server leaves behind. A task that was going when the process ended is kept as
// "interrupted by a restart" (its worktree and Claude session are still there), shown in the list with a
// Resume button; the queue of tasks waiting for a slot is kept in the database and comes back in order.

const (
	uiInterruptedDays = 14
	uiQueueKey        = "list"
)

// uiQueuedRec is a queued task as it is stored. The request's unexported fields (the fan-out group and
// option) are stored beside it.
type uiQueuedRec struct {
	ID     string         `json:"id"`
	Title  string         `json:"title"`
	Repo   string         `json:"repo"`
	Added  time.Time      `json:"added"`
	Req    uiStartRequest `json:"req"`
	Group  string         `json:"group,omitempty"`
	Option string         `json:"option,omitempty"`
}

type uiQueueFile struct {
	Items []uiQueuedRec `json:"items"`
}

// persistQueueLocked writes the queue; qmu is held. Text that could hold a secret is redacted as the
// task records are.
func (m *uiManager) persistQueueLocked() {
	f := uiQueueFile{Items: make([]uiQueuedRec, 0, len(m.queue))}
	for _, q := range m.queue {
		req := q.req
		req.Prompt = m.cfg.Tokens.redact(req.Prompt)
		req.DoneWhen = m.cfg.Tokens.redact(req.DoneWhen)
		f.Items = append(f.Items, uiQueuedRec{ID: q.id, Title: q.title, Repo: q.repo, Added: q.added, Req: req, Group: q.req.group, Option: q.req.option})
	}
	uiDB().put("queue", uiQueueKey, f)
}

// restoreQueue loads the stored queue, in the order it was stored, and says how many tasks came back.
func (m *uiManager) restoreQueue() int {
	var f uiQueueFile
	if !uiDB().get("queue", uiQueueKey, &f) {
		return 0
	}
	m.qmu.Lock()
	defer m.qmu.Unlock()
	n := 0
	for _, r := range f.Items {
		if r.ID == "" || r.Req.Prompt == "" || len(m.queue) >= uiQueueMax {
			continue
		}
		dup := false
		for _, q := range m.queue {
			dup = dup || q.id == r.ID
		}
		if dup {
			continue
		}
		req := r.Req
		req.group, req.option = r.Group, r.Option
		m.queue = append(m.queue, &uiQueued{id: r.ID, title: r.Title, repo: r.Repo, added: r.Added, req: req})
		n++
	}
	return n
}

// recoverAfterRestart is run once when the server starts. It finds the tasks a restart interrupted and
// brings the queue back, and tells the page how many of each, once, through /api/info.
func (m *uiManager) recoverAfterRestart() (interrupted, queued int) {
	m.imu.Lock()
	m.interrupted = map[string]bool{}
	cut := time.Now().AddDate(0, 0, -uiInterruptedDays)
	for _, raw := range uiDB().all("task") {
		var r uiTaskRecord
		if json.Unmarshal(raw, &r) != nil || r.ID == "" || r.Closed || r.Updated.Before(cut) || uiHidden(r.Repo, m.cfg.HideSessionsIn) {
			continue
		}
		if uiLive(r.State) || (r.State == uiStopped && r.Stop == "restart") {
			m.interrupted[r.ID] = true
		}
	}
	interrupted = len(m.interrupted)
	m.imu.Unlock()
	queued = m.restoreQueue()
	m.imu.Lock()
	m.restored = uiRestored{Boot: time.Now().Unix(), Queued: queued, Interrupted: interrupted}
	m.imu.Unlock()
	if queued > 0 {
		m.drainQueue()
	}
	return interrupted, queued
}

// uiRestored is what the last start brought back, for the page to say once.
type uiRestored struct {
	Boot        int64 `json:"boot"`
	Queued      int   `json:"queued"`
	Interrupted int   `json:"interrupted"`
}

func (m *uiManager) restoredInfo() uiRestored {
	m.imu.Lock()
	defer m.imu.Unlock()
	r := m.restored
	r.Interrupted = len(m.interrupted)
	return r
}

func (m *uiManager) clearInterrupted(id string) {
	m.imu.Lock()
	delete(m.interrupted, id)
	m.imu.Unlock()
}

// interruptedList is the tasks a restart interrupted that nothing has resumed, newest first. Each is
// checked against its stored record, so a task that was resumed, closed or finished since is left out.
func (m *uiManager) interruptedList() []uiTaskRecord {
	m.imu.Lock()
	ids := make([]string, 0, len(m.interrupted))
	for id := range m.interrupted {
		ids = append(ids, id)
	}
	m.imu.Unlock()
	live := map[string]bool{}
	m.mu.Lock()
	for _, a := range m.agents {
		if uiLive(a.snapshot().State) {
			live[a.taskID()] = true
		}
	}
	m.mu.Unlock()
	out := []uiTaskRecord{}
	for _, id := range ids {
		var r uiTaskRecord
		if !uiDB().get("task", id, &r) || r.Closed || live[id] {
			m.clearInterrupted(id)
			continue
		}
		if uiLive(r.State) { // the process that was running it is gone
			r.State, r.Stop = uiStopped, "restart"
		}
		if r.State != uiStopped || r.Stop != "restart" {
			m.clearInterrupted(id)
			continue
		}
		r.Graph, r.Interrupted = nil, true
		r.Status, r.Why = uiTaskStatus(r, uiAgentView{}, false)
		r.RecipeLabel = uiRecipeLabel(r.Recipe)
		r.Phase, r.PhaseLabel, r.Tags = uiPhase(uiPhaseIn{State: r.State, StopReason: r.Stop})
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out
}
