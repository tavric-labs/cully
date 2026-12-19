package cully

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

// Automatic memory capture. The workers that already know something worth keeping (session analysis, task
// titles and run reports, agent create, update and archive) record it into Cully memory themselves, by a
// stable key (session/<id>, task/<id>, agent/<id>), so nobody has to ask. Capture is an upsert: the same key
// updates one record, an unchanged source writes nothing, and a locked or hand-edited record is never
// overwritten (the memory service enforces that). Memory-sync stays the transport that carries it.
//
// The setting lives in cully.db (config, not memory.db): capture is on or paused, with a list of folders that
// never capture. Every writer asks it first. Text is redacted before it leaves the worker, and no transcript
// or prompt is ever captured. A failed capture is logged and retried later; it never fails the worker.

const (
	uiCaptureOn     = "on"
	uiCapturePaused = "paused"
	// An MCP server older than the schema has no cully_capture tool; ask again after this long.
	uiCaptureRetryAfter = time.Hour
	uiCaptureLocalBatch = 25 // embedded memory costs nothing, so a backlog drains faster
	uiCaptureMCPBatch   = uiTaskSyncPerRun
)

type uiCaptureSettings struct {
	Mode   string   `json:"mode"`   // on or paused
	OptOut []string `json:"optOut"` // folders whose sessions, tasks and agents are never captured
}

// uiCaptureSettingsGet returns the saved setting; capture is on by default.
func uiCaptureSettingsGet() uiCaptureSettings {
	s := uiCaptureSettings{Mode: uiCaptureOn}
	uiDB().get("settings", "capture", &s)
	if s.Mode != uiCapturePaused {
		s.Mode = uiCaptureOn
	}
	if s.OptOut == nil {
		s.OptOut = []string{}
	}
	return s
}

// uiCaptureAllowed reports whether capture may write something that belongs to folder ("" means no folder).
func uiCaptureAllowed(folder string) bool {
	s := uiCaptureSettingsGet()
	if s.Mode == uiCapturePaused {
		return false
	}
	if folder == "" {
		return true
	}
	forms := []string{filepath.Clean(folder)}
	if real, err := canonicalDir(folder); err == nil {
		forms = append(forms, real)
	}
	for _, f := range forms {
		if uiHidden(f, s.OptOut) {
			return false
		}
	}
	return true
}

// uiCaptureNormalise checks a posted setting and turns each opted-out folder into a clean absolute path.
func uiCaptureNormalise(in uiCaptureSettings) (uiCaptureSettings, string) {
	out := uiCaptureSettings{Mode: in.Mode, OptOut: []string{}}
	if out.Mode != uiCaptureOn && out.Mode != uiCapturePaused {
		return out, `mode must be "on" or "paused"`
	}
	if len(in.OptOut) > 100 {
		return out, "at most 100 folders can be left out"
	}
	seen := map[string]bool{}
	for _, f := range in.OptOut {
		f = uiExpandPath(strings.TrimSpace(f))
		if f == "" {
			continue
		}
		if !filepath.IsAbs(f) {
			return out, "give the full path of each folder: " + uiClipWords(f, 60)
		}
		f = filepath.Clean(f)
		if real, err := canonicalDir(f); err == nil {
			f = real
		}
		if !seen[f] {
			seen[f] = true
			out.OptOut = append(out.OptOut, f)
		}
	}
	return out, ""
}

func (s *uiServer) captureGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, uiCaptureState())
}

func (s *uiServer) capturePost(w http.ResponseWriter, r *http.Request) {
	var body uiCaptureSettings
	if !uiDecode(w, r, &body) {
		return
	}
	next, msg := uiCaptureNormalise(body)
	if msg != "" {
		uiError(w, http.StatusBadRequest, msg)
		return
	}
	uiDB().put("settings", "capture", next)
	uiJSON(w, http.StatusOK, uiCaptureState())
}

// uiCaptureState is what the page shows: the setting and how many records have been captured.
func uiCaptureState() map[string]any {
	n := len(uiDB().all("capture"))
	return map[string]any{"settings": uiCaptureSettingsGet(), "captured": n, "hosted": embeddedMemory() == nil, "duplicates": len(uiDB().all("capture_dupes"))}
}

// A record kept to know what was captured and from what, so an unchanged source is not even sent. The key
// is per backend: switching between Local and MCP mode starts a fresh set.
type uiCaptureLedger struct {
	FP string    `json:"fp"`
	At time.Time `json:"at"`
}

var (
	uiCaptureMu     sync.Mutex
	uiCaptureOffTil = map[string]time.Time{} // hosted capture unavailable until, by cully.db path
)

func uiCaptureLedgerID(key string) string {
	if embeddedMemory() != nil {
		return "local:" + key
	}
	return "mcp:" + key
}

// Outcomes of a capture attempt.
const (
	uiCapSaved       = "saved"       // written, or already up to date
	uiCapSkipped     = "skipped"     // paused, opted out, or refused by the last redaction check
	uiCapUnchanged   = "unchanged"   // the source fingerprint is what was captured last time
	uiCapUnavailable = "unavailable" // the hosted server cannot capture (older than the schema); the caller may use the older note
	uiCapFailed      = "failed"      // a try that failed; it is retried on a later tick
)

func (m *uiManager) captureText(s string, n int) *string {
	s = m.cleanOut(s, n)
	if s == "" {
		return nil
	}
	return &s
}

// capturePrepare redacts and fingerprints one capture without sending it. result is uiCapSkipped when it must
// not be written (paused, opted out, nothing left after redaction), uiCapUnchanged when the ledger already holds
// this fingerprint, and "" when it should be sent. id is the ledger key. A dry run uses it to say what a run would do.
func (m *uiManager) capturePrepare(folder string, in memory.CaptureInput) (out memory.CaptureInput, id, result string) {
	if in.Key == "" || !uiCaptureAllowed(folder) {
		return in, "", uiCapSkipped
	}
	in.Summary = m.cleanOut(in.Summary, 700)
	if in.Summary == "" {
		return in, "", uiCapSkipped
	}
	in.Approach = m.redactPtr(in.Approach, 300)
	in.Outcome = m.redactPtr(in.Outcome, 300)
	in.Issue = m.redactPtr(in.Issue, 300)
	in.Learning = m.redactPtr(in.Learning, 300)
	in.NextSteps = m.redactPtr(in.NextSteps, 200)
	in.Project = m.cleanOut(in.Project, 80)
	sum := sha256.Sum256([]byte(strings.Join([]string{in.Hash(), in.Kind, in.Status, in.Area, in.Project, in.EntryType}, "\x1f")))
	in.Fingerprint = hex.EncodeToString(sum[:16])

	id = uiCaptureLedgerID(in.Key)
	var led uiCaptureLedger
	if uiDB().get("capture", id, &led) && led.FP == in.Fingerprint {
		return in, id, uiCapUnchanged
	}
	return in, id, ""
}

// capture records one item by key. folder is where the item belongs, for the opt-out list. Every text field is
// redacted here, so no caller can forget. It never returns an error and never panics out to the worker.
func (m *uiManager) capture(folder string, in memory.CaptureInput) (result string) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("cully: memory capture stopped on an internal error")
			result = uiCapFailed
		}
	}()
	in, id, result := m.capturePrepare(folder, in)
	if result != "" {
		return result
	}
	args, err := json.Marshal(in)
	if err != nil || !m.outboundOK(string(args)) {
		return uiCapSkipped
	}
	// Local mode with the model set up: send the record's vector too, so the store can report records that
	// say the same thing under another key. The text was checked above; a vector holds no text.
	if m.captureEmbed(&in) {
		if !m.captureSemantic(in) {
			return m.captureFailure()
		}
	} else if !m.captureCall(string(args)) {
		return m.captureFailure()
	}
	uiDB().put("capture", id, uiCaptureLedger{FP: in.Fingerprint, At: time.Now().UTC()})
	return uiCapSaved
}

func (m *uiManager) redactPtr(p *string, n int) *string {
	if p == nil {
		return nil
	}
	return m.captureText(*p, n)
}

// captureCall sends one capture to memory: the embedded service in Local mode, the MCP when hosted.
func (m *uiManager) captureCall(args string) bool {
	if ok, err := uiEmbeddedToolCall("cully_capture", args); ok {
		if err != nil {
			log.Printf("cully: memory capture was not saved (%s); it is retried later", uiClipWords(err.Error(), 120))
		}
		return err == nil
	}
	path := uiStorePath()
	uiCaptureMu.Lock()
	off := uiCaptureOffTil[path]
	uiCaptureMu.Unlock()
	if time.Now().Before(off) || !uiCullyMCPConnected(m) {
		return false
	}
	cwd := ConfigDir()
	if repos := m.repoList(); len(repos) > 0 {
		cwd = repos[0].Path
	}
	if err := uiCullyToolCall(m, cwd, "cully_capture", args); err != nil {
		// A server older than the schema has no such tool. Say so once, then leave it alone for a while.
		log.Printf("cully: hosted memory could not capture (%s); the server may be older than the schema, trying again in an hour", uiClipWords(err.Error(), 120))
		uiCaptureMu.Lock()
		uiCaptureOffTil[path] = time.Now().Add(uiCaptureRetryAfter)
		uiCaptureMu.Unlock()
		return false
	}
	return true
}

func (m *uiManager) captureFailure() string {
	if embeddedMemory() != nil {
		return uiCapFailed
	}
	uiCaptureMu.Lock()
	off := uiCaptureOffTil[uiStorePath()]
	uiCaptureMu.Unlock()
	if time.Now().Before(off) {
		return uiCapUnavailable
	}
	return uiCapFailed
}

func uiCaptureBatch() int {
	if embeddedMemory() != nil {
		return uiCaptureLocalBatch
	}
	return uiCaptureMCPBatch
}

// captureSession records what the analysis of one session found: its goal, how it ended, what went wrong and
// what it taught. Only the analysis is used, never the conversation.
func (m *uiManager) captureSession(s uiIndexed) string {
	return m.capture(s.Cwd, m.sessionCapture(s))
}

// sessionCapture builds the capture of one analysed session; nothing is sent or redacted yet.
func (m *uiManager) sessionCapture(s uiIndexed) memory.CaptureInput {
	goal := firstNonEmpty(s.Task, s.Title)
	var b strings.Builder
	b.WriteString(uiHarnessName(s.Agent) + " session in " + m.cleanOut(s.Name, 60) + ": " + m.cleanOut(firstNonEmpty(s.Title, s.Task), 100) + ".")
	if s.Description != "" {
		b.WriteString(" " + m.cleanOut(s.Description, 300))
	}
	if goal != "" {
		b.WriteString(" Goal: " + m.cleanOut(goal, 160) + ".")
	}
	outcome := "Finished the job: " + s.Completed + ". " + strconv.Itoa(s.Files) + " files changed, " + strconv.Itoa(s.Checks) + " test runs."
	if s.State != "" {
		outcome = "Ended " + s.State + ". " + outcome
	}
	var problems []string
	if s.OnTask == "drifted" && s.Drift != "" {
		problems = append(problems, "Drifted from the goal: "+s.Drift)
	}
	problems = append(problems, s.Signals...)
	entry, kind := "work", "note"
	switch s.State {
	case "failed", "stuck", "limit", "abandoned":
		entry, kind = "issue", "gap"
	}
	in := memory.CaptureInput{Project: s.Name, LogInput: memory.LogInput{
		Summary: b.String(), Assistant: s.Agent, AgentSessionID: &s.ID, EntryType: entry, Kind: kind, Area: "sessions",
		Key: "session/" + s.ID, Status: "active", OccurredAt: s.Updated.UTC().Format(time.RFC3339), Outcome: &outcome}}
	if len(problems) > 0 {
		p := strings.Join(problems, "; ")
		in.Issue = &p
	}
	if s.Different != "" && s.Different != "Nothing notable." {
		l := s.Different
		in.Learning = &l
	}
	if !assistantOK(in.Assistant) {
		in.Assistant = "other"
	}
	return in
}

func assistantOK(a string) bool {
	switch a {
	case "claude", "codex", "cursor", "chatgpt", "other":
		return true
	}
	return false
}

// captureTask records a settled task: its name, how it ended and what each session did.
func (m *uiManager) captureTask(r uiTaskRecord, summary, outcome, next string, lastRef string) string {
	return m.capture(r.Repo, m.taskCaptureInput(r, summary, outcome, next, lastRef))
}

// taskCaptureInput builds the capture of one settled task; nothing is sent or redacted yet.
func (m *uiManager) taskCaptureInput(r uiTaskRecord, summary, outcome, next string, lastRef string) memory.CaptureInput {
	in := memory.CaptureInput{Project: filepath.Base(r.Repo), Fingerprint: uiTaskFingerprint(r), LogInput: memory.LogInput{
		Summary: summary, Assistant: "other", EntryType: "work", Kind: "note", Area: "tasks", Key: "task/" + r.ID, Status: "active",
		OccurredAt: r.Updated.UTC().Format(time.RFC3339), Outcome: &outcome}}
	if next != "" {
		in.NextSteps = &next
	}
	if lastRef != "" {
		in.SessionRef = &lastRef
	}
	if r.Repo == "" {
		in.Project = "" // filepath.Base("") is ".", which is not a project
	}
	return in
}

// captureAgents records every approved agent: name, role and the folder it works in (its name only; a path on
// this machine means nothing on another). An archived agent is kept and marked archived in its text. Returns how many were sent.
func (m *uiManager) captureAgents() int {
	sent := 0
	for _, x := range m.identityAll() {
		if !x.Approved {
			continue
		}
		summary := "Agent " + x.Name + ": " + x.Role
		if x.Folder != "" {
			summary += " Works in " + filepath.Base(x.Folder) + "."
		} else if x.Scope == "global" {
			summary += " Works across all projects."
		}
		// Capture finds a record by key among the active ones and keeps its status, so an archived agent stays
		// active and says so in its text; a closed status would make the next capture write a second record.
		if x.Archived {
			summary += " Archived: kept, but not in use."
		}
		in := memory.CaptureInput{Project: filepath.Base(x.Folder), LogInput: memory.LogInput{
			Summary: summary, Assistant: "other", EntryType: "reference", Kind: "reference", Area: "agents", Key: "agent/" + x.ID, Status: "active",
			OccurredAt: time.Now().UTC().Format(time.RFC3339)}}
		if x.Folder == "" {
			in.Project = ""
		}
		switch m.capture(x.Folder, in) {
		case uiCapSaved:
			sent++
			if sent >= uiCaptureBatch() { // the rest follow on the next pass; hosted capture is one model call each
				return sent
			}
		case uiCapFailed, uiCapUnavailable:
			return sent // memory cannot be reached right now: do not retry every agent, and do not recheck the connection for each
		}
	}
	return sent
}
