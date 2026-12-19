package cully

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

// Only Setup grants permission to upload private UI records. A server URL or
// an agent's sign-in alone is insufficient, even for a manual CLI sync.
func localSyncPlan() (statePlan, bool) {
	p := savedPlan()
	return p, p.URL != "" && p.Account != "" && p.Copy != uiCopyToLocal && setupMode() == "mcp" && uiLocalDB().metaGet(metaSetupURL) == p.URL
}

func runLocalSyncCLI(w io.Writer, args []string) error {
	if len(args) != 0 {
		return errors.New("usage: cully ui sync")
	}
	m := newUIManager(uiConfig{})
	result := m.syncLocalData()
	if result.Error != "" {
		return errors.New(result.Error)
	}
	fmt.Fprintln(w, result.Note)
	return nil
}

func (m *uiManager) syncLocalData() (result uiSyncResult) {
	rt := m.syncRT()
	if !rt.run.TryLock() {
		return uiSyncResult{Error: "A sync is already running."}
	}
	defer rt.run.Unlock()
	plan, ok := localSyncPlan()
	if !ok {
		return uiSyncResult{Error: "Choose MCP mode and approve private UI storage in Setup before syncing local data."}
	}
	lock, err := os.OpenFile(filepath.Join(cullyDir(), "upload.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return uiSyncResult{Error: "Cannot open local sync lock."}
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return uiSyncResult{Error: "Another local upload is running."}
	}
	state, closeState, err := openState(plan.URL)
	if err != nil {
		return uiSyncResult{Error: err.Error()}
	}
	defer closeState()
	if state.account != plan.Account {
		return uiSyncResult{Error: "The MCP account changed. Review it in Setup."}
	}
	repo, closeRepo, err := uiOpenLocalMemory()
	if err != nil {
		return uiSyncResult{Error: "Could not open this machine's memory service."}
	}
	defer closeRepo()
	id, _ := uiMachine()
	sync := localUpload{machine: id, m: m, remote: state, scope: uiRowKey(plan.URL + "\x00" + plan.Account + "\x00" + id), result: &result}
	if err = sync.upload(repo); err == nil {
		err = state.check()
	}
	result.Note = fmt.Sprintf("%d saved, %d already synced, %d protected or withheld.", result.Sent, sync.skipped, result.Withheld)
	if err != nil {
		result.Error = err.Error() + " Run Sync local data again to resume."
		return result
	}
	result.Done = true
	return result
}

type localUpload struct {
	m       *uiManager
	remote  *remoteUIState
	scope   string
	machine string
	result  *uiSyncResult
	skipped int
}

// Each acknowledgement is durable before the next call. A retry after the
// server committed but before the checkpoint uses the same destination key.
func (u *localUpload) send(key string, v any, write func(previous string) (bool, error)) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	// Stop a long upload if the account or the selected mode changes.
	if u.remote.account != "" {
		if plan, ok := localSyncPlan(); !ok || plan.Account != u.remote.account || uiRowKey(plan.URL+"\x00"+plan.Account+"\x00"+u.machine) != u.scope {
			return errors.New("Sync destination changed.")
		}
	}
	if !u.m.outboundOK(string(data)) {
		u.result.Withheld++
		return nil
	}
	checkpoint := "upload/" + uiRowKey(u.scope+"\x00"+key)
	fp := uiRowKey(string(data))
	var previous string
	u.remote.local.get("bootstrap", checkpoint, &previous)
	if previous == fp {
		u.skipped++
		return nil
	}
	u.result.Calls++
	stored, err := write(previous)
	if err != nil {
		return err
	}
	if !stored {
		u.result.Withheld++
		return nil
	}
	if err = u.remote.local.putStrict("bootstrap", checkpoint, fp); err != nil {
		return errors.New("Could not save the local sync checkpoint.")
	}
	u.result.Sent++
	return nil
}

func (u *localUpload) tool(name string, in any) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var result memory.Result
	if err := u.remote.call(ctx, name, in, &result); err != nil {
		return false, err
	}
	return result.Outcome != memory.CaptureLocked, nil
}
func (u *localUpload) upload(repo memory.Repository) error {
	ctx := context.Background()
	browser, ok := repo.(memory.Browser)
	if !ok {
		return memory.ErrNotBrowsable
	}
	owner := uiMemoryOwner()
	// Page by offset so records with identical timestamps are not lost.
	var tasks []memory.Entry
	for offset := 0; ; {
		page, err := browser.Browse(ctx, owner, memory.BrowseQuery{Limit: 50, Offset: offset})
		if err != nil {
			return err
		}
		for _, entry := range page.Entries {
			if entry.EntryType == "task" {
				tasks = append(tasks, entry)
				continue
			}
			if entry.EntryType == "optimization" || entry.Status != "" && entry.Status != "active" {
				u.result.Withheld++
				continue
			}
			in, legacy := uiCopyInput(entry)
			if legacy {
				in.Key = "local/" + uiRowKey(u.scope+entry.ID)
			}
			if err = u.send("memory/"+entry.ID, in, func(string) (bool, error) { return u.tool("cully_capture", in) }); err != nil {
				return err
			}
		}
		offset += len(page.Entries)
		if offset >= page.Total {
			break
		}
		if len(page.Entries) == 0 {
			return errors.New("Local memory returned an incomplete page.")
		}
	}
	// Task entries belong to the session tool. Replay oldest first to keep the latest link.
	for i := len(tasks) - 1; i >= 0; i-- {
		e := tasks[i]
		if e.SessionRef == nil {
			u.result.Withheld++
			continue
		}
		in := memory.SessionInput{SessionRef: *e.SessionRef, Assistant: e.Assistant, AgentSessionID: e.AgentSessionID, Task: &e.Summary}
		if err := u.send("task/"+e.ID, in, func(string) (bool, error) { return u.tool("cully_session", in) }); err != nil {
			return err
		}
	}
	for offset := 0; ; {
		res, err := repo.Execute(ctx, owner, memory.Request{Operation: "agent_list", AgentQuery: &memory.AgentQueryInput{Limit: 20, Offset: offset}})
		if err != nil {
			return err
		}
		for _, a := range res.Agents {
			in := memory.AgentInput{AgentID: a.AgentID, Name: a.Name, Scope: a.Scope, Approved: a.Approved, Definition: a.Definition, Notes: a.Notes}
			if err = u.send("agent/"+a.AgentID, in, func(string) (bool, error) { return u.tool("cully_agent_save", in) }); err != nil {
				return err
			}
		}
		if len(res.Agents) < 20 {
			break
		}
		offset += len(res.Agents)
	}
	// Restore the current task link (including an explicit clear) after importing task history.
	after := ""
	for {
		page, err := repo.Execute(ctx, owner, memory.Request{Operation: "sessions", SessionPage: &memory.SessionPage{After: after}})
		if err != nil {
			return err
		}
		for _, session := range page.Sessions {
			if session.SessionRef == after {
				return errors.New("session cursor stalled")
			}
			after = session.SessionRef
			in := memory.SessionInput{SessionRef: after, Assistant: session.Assistant, AgentSessionID: session.AgentSessionID, Task: session.Task, Branch: session.Branch}
			if session.Task == nil {
				clear := true
				in.ClearTask = &clear
			}
			if err = u.send("session/"+after, in, func(string) (bool, error) { return u.tool("cully_session", in) }); err != nil {
				return err
			}
		}
		if len(page.Sessions) < 50 {
			break
		}
	}
	rows, err := u.remote.local.snapshotRows()
	if err != nil {
		return err
	}
	for _, r := range rows {
		if err = u.send("ui/"+r.bucket()+r.item(), r, func(previous string) (bool, error) {
			return u.remote.syncRow(r, previous)
		}); err != nil {
			return err
		}
	}
	return nil
}

// Never replace another machine's edits. Compare the last acknowledged
// plaintext fingerprint and require the server sequence to still match.
func (s *remoteUIState) syncRow(r uiPrivateRow, previous string) (bool, error) {
	q := memory.UIInput{Action: "get", Bucket: r.bucket(), Item: r.item()}
	out, err := s.request(q)
	if err != nil {
		return false, err
	}
	action := "insert"
	var seq int64
	if len(out.Rows) > 0 {
		old, err := s.decodeRow(out.Rows[0])
		if err != nil {
			return false, err
		}
		data, _ := json.Marshal(old)
		next, _ := json.Marshal(r)
		if string(data) == string(next) {
			return true, nil
		}
		if previous != uiRowKey(string(data)) {
			return false, nil
		}
		seq = out.Rows[0].Seq
		action = "replace"
	}
	return s.writeRow(action, r, 0, seq)
}
