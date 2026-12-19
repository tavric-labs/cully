package cully

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

// Copy memory between modes. Local mode keeps memory in a SQLite file on this computer; MCP mode keeps it on a
// shared server. Switching mode does not move anything, so a person who switches can copy what they had across:
// export the records of one side and capture them into the other. It is never automatic: the page asks first,
// shows a dry run, and only then writes. Each record goes in by its key (a record with no key gets
// legacy/<hash of its text>), so copying twice, or copying after a partial run, never makes a second record, and
// a locked or hand-edited record on the target is left alone. Task and optimisation records cannot be captured
// by key and are not copied. Redaction and the outbound secret check apply to every record.

const (
	uiCopyToMCP   = "to-mcp"   // this computer's memory file into the connected server
	uiCopyToLocal = "to-local" // the connected server into this computer's memory file
	uiCopyPage    = 50
	uiCopyMax     = 5000 // records one run reads at most
	uiCopyLastKey = "memcopy_last"
)

type uiCopyResult struct {
	Direction string `json:"direction"`
	DryRun    bool   `json:"dryRun"`
	Found     int    `json:"found"`     // records read from the source
	Legacy    int    `json:"legacy"`    // of those, ones with no key (they get a legacy/ key)
	Unsupp    int    `json:"unsupp"`    // task and optimisation records, which are not copied
	Blocked   int    `json:"blocked"`   // refused by the secret check
	Created   int    `json:"created"`   // new on the target
	Updated   int    `json:"updated"`   // changed on the target
	Unchanged int    `json:"unchanged"` // already there
	Locked    int    `json:"locked"`    // target record is locked or hand-edited, left alone
	Sent      int    `json:"sent"`      // written to a server that does not report what it did
	Tokens    int    `json:"tokens"`
	Cap       int    `json:"cap"`
	Capped    bool   `json:"capped,omitempty"` // stopped at the token cap or the per-run record limit
}

type uiCopyState struct {
	Status   string       `json:"status"` // idle, running, done, stopped, failed
	Result   uiCopyResult `json:"result"`
	Message  string       `json:"message,omitempty"`
	Started  time.Time    `json:"started,omitzero"`
	Finished time.Time    `json:"finished,omitzero"`
}

type uiCopySource func(until string, limit int) ([]memory.Entry, error)
type uiCopySink func(in memory.CaptureInput) (outcome string, err error)

// uiOpenLocalMemory opens this computer's memory file; a variable so tests use a fake.
var uiOpenLocalMemory = uiOpenEmbeddedOrLocalMemory

func uiCopyLegacyKey(e memory.Entry) string {
	return "legacy/" + memory.TextHash(e.Summary, e.Approach, e.Outcome, e.Issue, e.Learning, e.NextSteps)[:32]
}

// uiCopyInput turns a stored record into a capture of the same record.
func uiCopyInput(e memory.Entry) (in memory.CaptureInput, legacy bool) {
	key := e.Key
	if key == "" {
		key, legacy = uiCopyLegacyKey(e), true
	}
	status := "active"
	if slices.Contains(memory.Statuses, e.Status) {
		status = e.Status // a closed or superseded record must not come back as active
	}
	in = memory.CaptureInput{Project: e.Project, LogInput: memory.LogInput{
		Summary: e.Summary, Assistant: e.Assistant, SessionRef: e.SessionRef, AgentSessionID: e.AgentSessionID, EntryType: e.EntryType,
		Approach: e.Approach, Outcome: e.Outcome, Issue: e.Issue, Learning: e.Learning, NextSteps: e.NextSteps,
		OccurredAt: e.OccurredAt.UTC().Format(time.RFC3339), Key: key, Kind: e.Kind, Area: e.Area, Status: status, Refs: e.Refs}}
	if in.Assistant == "" || !assistantOK(strings.SplitN(strings.ToLower(in.Assistant), "-", 2)[0]) {
		in.Assistant = "other"
	}
	return in, legacy
}

func uiLocalSource(repo memory.Repository) uiCopySource {
	return func(until string, limit int) ([]memory.Entry, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := repo.Execute(ctx, uiMemoryOwner(), memory.Request{Operation: "recent", Recent: &memory.RecentInput{Until: until, Limit: limit}})
		return res.Entries, err
	}
}

func uiLocalSink(repo memory.Repository) uiCopySink {
	return func(in memory.CaptureInput) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := repo.Execute(ctx, uiMemoryOwner(), memory.Request{Operation: "capture", Capture: &in})
		return res.Outcome, err
	}
}

func (m *uiManager) hostedSource() uiCopySource {
	return func(until string, limit int) ([]memory.Entry, error) {
		args := map[string]any{"limit": limit}
		if until != "" {
			args["until"] = until
		}
		b, _ := json.Marshal(args)
		out, err := uiCullyToolRead(m, m.copyCwd(), "cully_recent", string(b))
		if err != nil {
			return nil, err
		}
		var wrap struct {
			Entries []memory.Entry `json:"entries"`
		}
		if json.Unmarshal([]byte(out), &wrap) == nil && wrap.Entries != nil {
			return wrap.Entries, nil
		}
		var arr []memory.Entry
		if json.Unmarshal([]byte(out), &arr) == nil {
			return arr, nil
		}
		return nil, errors.New("the server's answer could not be read")
	}
}

func (m *uiManager) hostedSink() uiCopySink {
	return func(in memory.CaptureInput) (string, error) {
		b, _ := json.Marshal(in)
		return "", uiCullyToolCall(m, m.copyCwd(), "cully_capture", string(b))
	}
}

func (m *uiManager) copyCwd() string {
	if repos := m.repoList(); len(repos) > 0 {
		return repos[0].Path
	}
	return ConfigDir()
}

// uiCopyMemory reads the source newest first and captures each record into the sink. With dryRun it only
// counts. progress is called after each record; stop is polled between records.
func (m *uiManager) uiCopyMemory(src uiCopySource, sink uiCopySink, hosted, dryRun bool, capTokens int, stop <-chan struct{}, progress func(uiCopyResult)) (res uiCopyResult, err error) {
	res.DryRun, res.Cap = dryRun, uiBackfillCap(capTokens)
	seen := map[string]bool{}
	until, prevUntil := "", "-"
	for res.Found < uiCopyMax {
		select {
		case <-stop:
			return res, errors.New("stopped")
		default:
		}
		page, err := src(until, uiCopyPage)
		if err != nil {
			return res, err
		}
		fresh := 0
		oldest := ""
		for _, e := range page {
			if e.ID == "" || seen[e.ID] {
				continue
			}
			seen[e.ID] = true
			fresh++
			oldest = e.OccurredAt.UTC().Format(time.RFC3339)
			select {
			case <-stop:
				return res, errors.New("stopped")
			default:
			}
			res.Found++
			if e.EntryType == "task" || e.EntryType == "optimization" {
				res.Unsupp++
				continue
			}
			in, legacy := uiCopyInput(e)
			if legacy {
				res.Legacy++
			}
			args, _ := json.Marshal(in)
			if !m.outboundOK(string(args)) {
				res.Blocked++
				continue
			}
			cost := uiBackfillTokens(string(args), hosted)
			if dryRun {
				res.Tokens += cost
				res.Sent++ // a dry run only counts what would be sent
				continue
			}
			if res.Cap > 0 && res.Tokens+cost > res.Cap {
				res.Capped = true
				return res, nil
			}
			outcome, err := sink(in)
			if err != nil {
				return res, err
			}
			res.Tokens += cost
			switch outcome {
			case memory.CaptureCreated:
				res.Created++
			case memory.CaptureUpdated:
				res.Updated++
			case memory.CaptureUnchanged:
				res.Unchanged++
			case memory.CaptureLocked:
				res.Locked++
			default:
				res.Sent++
			}
			if progress != nil {
				progress(res)
			}
		}
		if len(page) < uiCopyPage || oldest == "" {
			return res, nil
		}
		// A page ends at the second its oldest record was made; start the next one a second later and rely on the
		// seen set, so records made in that same second are not lost between pages.
		t, _ := time.Parse(time.RFC3339, oldest)
		next := t.Add(time.Second).Format(time.RFC3339)
		if fresh == 0 || next == prevUntil {
			next = oldest
		}
		if next == until {
			return res, nil
		}
		prevUntil, until = until, next
	}
	res.Capped = true
	return res, nil
}

// ---- the job

type uiCopyRT struct {
	mu   sync.Mutex
	st   uiCopyState
	stop chan struct{}
	done chan struct{}
}

var uiCopyRTs sync.Map

func (m *uiManager) copyRT() *uiCopyRT {
	if v, ok := uiCopyRTs.Load(m); ok {
		return v.(*uiCopyRT)
	}
	rt := &uiCopyRT{st: uiCopyState{Status: uiBfIdle}}
	var last uiCopyState
	if uiDB().get("settings", uiCopyLastKey, &last) {
		if last.Status == uiBfRunning {
			last.Status, last.Message = uiBfStopped, "Interrupted by a restart. Copy again to carry on; what was copied stays."
		}
		rt.st = last
	}
	v, _ := uiCopyRTs.LoadOrStore(m, rt)
	return v.(*uiCopyRT)
}

func (rt *uiCopyRT) snapshot() uiCopyState {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.st
}

func (rt *uiCopyRT) set(f func(*uiCopyState)) {
	rt.mu.Lock()
	f(&rt.st)
	st := rt.st
	rt.mu.Unlock()
	uiDB().put("settings", uiCopyLastKey, st)
}

// copyStart begins a dry run or a copy in the background. Copying needs the page to be connected to the server
// (cully ui --mcp-url): in Local mode the server is not reachable from this process.
func (m *uiManager) copyStart(direction string, dryRun bool, capTokens int) error {
	if direction != uiCopyToMCP && direction != uiCopyToLocal {
		return errors.New("direction must be to-mcp or to-local")
	}
	if embeddedMemory() != nil {
		return errors.New("copying needs Cully started against your server: switch to MCP mode, restart with cully ui --mcp-url URL, then copy from here")
	}
	// The capture pause governs what Cully records on its own; a copy is something the person asked for.
	rt := m.copyRT()
	rt.mu.Lock()
	if rt.st.Status == uiBfRunning {
		rt.mu.Unlock()
		return errors.New("a copy is already running")
	}
	if !uiCullyMCPConnected(m) {
		rt.mu.Unlock()
		return errors.New("the server is not connected")
	}
	rt.st = uiCopyState{Status: uiBfRunning, Started: time.Now().UTC(), Result: uiCopyResult{Direction: direction, DryRun: dryRun, Cap: uiBackfillCap(capTokens)}}
	rt.stop, rt.done = make(chan struct{}), make(chan struct{})
	stop, done := rt.stop, rt.done
	rt.mu.Unlock()
	rt.set(func(*uiCopyState) {})
	go func() {
		defer close(done)
		m.copyRun(rt, direction, dryRun, capTokens, stop)
	}()
	return nil
}

func (m *uiManager) copyRun(rt *uiCopyRT, direction string, dryRun bool, capTokens int, stop <-chan struct{}) {
	finish := func(status, msg string, res uiCopyResult) {
		rt.set(func(s *uiCopyState) {
			res.Direction = direction
			s.Status, s.Message, s.Finished, s.Result = status, msg, time.Now().UTC(), res
		})
	}
	defer func() {
		if r := recover(); r != nil {
			finish(uiBfFailed, "The copy stopped on an internal error. Copy again to carry on.", rt.snapshot().Result)
		}
	}()
	repo, closeRepo, err := uiOpenLocalMemory()
	if err != nil {
		finish(uiBfFailed, "This computer's memory file could not be opened: "+uiClipWords(err.Error(), 120), uiCopyResult{})
		return
	}
	defer closeRepo()
	var src uiCopySource
	var sink uiCopySink
	if state := hostedState(); state != nil {
		if err = state.check(); err != nil {
			finish(uiBfFailed, err.Error(), uiCopyResult{})
			return
		}
		remote := hostedMemory{state.call}
		if direction == uiCopyToMCP {
			src, sink = uiLocalSource(repo), uiLocalSink(remote)
		} else {
			src, sink = uiLocalSource(remote), uiLocalSink(repo)
		}
	} else if direction == uiCopyToMCP {
		src, sink = uiLocalSource(repo), m.hostedSink()
	} else {
		src, sink = m.hostedSource(), uiLocalSink(repo)
	}
	res, err := m.uiCopyMemory(src, sink, direction == uiCopyToMCP, dryRun, capTokens, stop, func(r uiCopyResult) {
		rt.set(func(s *uiCopyState) { r.Direction = direction; s.Result = r })
	})
	switch {
	case err != nil && err.Error() == "stopped":
		finish(uiBfStopped, "Stopped. Copy again to carry on; what was copied stays and is not copied twice.", res)
	case err != nil:
		finish(uiBfFailed, "The copy stopped: "+uiClipWords(err.Error(), 160)+". Copy again to carry on.", res)
	case res.Capped:
		limit := fmt.Sprintf("%d records", uiCopyMax)
		if res.Cap > 0 {
			limit = uiBackfillK(res.Cap) + " token cap or " + limit
		}
		finish(uiBfCapped, "Stopped at the limit ("+limit+"). Copy again to carry on.", res)
	default:
		if state := hostedState(); state != nil {
			if e := state.check(); e != nil {
				finish(uiBfFailed, e.Error(), res)
				return
			}
		}
		finish(uiBfDone, "Done.", res)
	}
}

func (m *uiManager) copyStop() bool {
	rt := m.copyRT()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.st.Status != uiBfRunning || rt.stop == nil {
		return false
	}
	select {
	case <-rt.stop:
	default:
		close(rt.stop)
	}
	return true
}

func (m *uiManager) copyWait() {
	rt := m.copyRT()
	rt.mu.Lock()
	d := rt.done
	rt.mu.Unlock()
	if d != nil {
		<-d
	}
}
