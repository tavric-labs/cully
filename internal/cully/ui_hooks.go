package cully

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Hook suggestions. A hook is a command the agent's harness runs by itself at a fixed moment, with no model: it
// is how a step you keep asking for by hand becomes automatic. Cully looks at the analysed sessions of each
// project and, when many of the sessions that changed files ended without any check afterwards and the project's
// own build files say how to check it, proposes a Stop hook: when the agent finishes a turn, run the project's
// check and send a failure back so the agent keeps going. A model checking its own work with no outside signal
// often does not improve it (arXiv 2310.01798); a failing test is an outside signal.
//
// A hook is only a proposal. The card shows the exact settings text; accepting writes it into the project's own
// .claude/settings.local.json (which Claude Code keeps out of version control), after a backup, and the same
// card can take it out again. The command run is a fixed Cully entry point with a check taken from the
// project's build files by code, never text from a model or from a session.

const (
	uiHookMinSessions = 5
	uiHookPercent     = 30
	uiHookMaxFolders  = 8
	uiHookDecisionNS  = "hookdecision"
)

type uiHookSuggestion struct {
	ID       string       `json:"id"`
	Folder   string       `json:"folder"`
	Kind     string       `json:"kind"`    // check, format, guard or context: a fixed catalog, see ui_hookkinds.go
	Event    string       `json:"event"`   // the harness moment it runs at: Stop, PostToolUse, PreToolUse or SessionStart
	Matcher  string       `json:"matcher"` // which tools it applies to, for the tool events
	Action   string       `json:"action"`  // add, or update when a hook Cully added earlier is out of date
	Before   string       `json:"before,omitempty"`
	Verify   string       `json:"verify"` // what the hook runs, in plain words: the project's check, a formatter, or a short label
	Why      string       `json:"why"`
	File     string       `json:"file"`    // the settings file it would be added to
	Command  string       `json:"command"` // the exact hook command
	Snippet  string       `json:"snippet"` // the settings text
	Evidence []uiEvidence `json:"evidence,omitempty"`
	Count    int          `json:"count"`
	Days     int          `json:"days"`
	State    string       `json:"state"` // new, accepted or dismissed
	At       time.Time    `json:"at"`
}

type uiHookDecision struct {
	ID    string    `json:"id"`
	Event string    `json:"event,omitempty"`
	State string    `json:"state"`
	File  string    `json:"file,omitempty"`
	At    time.Time `json:"at"`
}

// A check is run through the shell inside hook-check, so it may only be text Cully itself built from known parts.
var uiHookSafeVerify = regexp.MustCompile(`^(make [a-z][a-z0-9_-]*|go vet \./\.\.\. && go test \./\.\.\.|(npm|pnpm) run [a-z][a-z0-9:_-]*|yarn [a-z][a-z0-9:_-]*|cargo clippy && cargo test|pytest -q)$`)

func uiHookID(folder, event string) string {
	sum := sha256.Sum256([]byte("hook\x00" + folder + "\x00" + event))
	return "hk-" + hex.EncodeToString(sum[:])[:12]
}

// uiHookCommand is the one command a proposed hook runs. The argument is chosen from a fixed list by code.
func uiHookCommand(exe, kind, id, arg string) string {
	return uiShellQuote(exe) + " _internal hook-run " + kind + " --id " + id + " -- " + uiShellQuote(arg)
}

func uiHookGroup(matcher, command string) map[string]any {
	g := map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command}}}
	if matcher != "" {
		g["matcher"] = matcher
	}
	return g
}

func uiHookSnippet(event, matcher, command string) string {
	b, _ := json.MarshalIndent(map[string]any{"hooks": map[string]any{event: []any{uiHookGroup(matcher, command)}}}, "", "  ")
	return string(b)
}

func uiHookSettingsFile(folder string) string {
	return filepath.Join(folder, ".claude", "settings.local.json")
}

// uiHookFacts is what the analysed sessions of one project show, counted by code.
type uiHookFacts struct {
	Folder                          string
	WithEdits, Unverified, WithBash int
	Days                            map[string]bool
	Ev                              []uiEvidence
	Signals                         map[string]int // plain-language problems the sessions lost points for
}

func (m *uiManager) hookFacts() []*uiHookFacts {
	cut := time.Now().AddDate(0, 0, -uiMCPAuditDays)
	by := map[string]*uiHookFacts{}
	m.idxMu.Lock()
	m.loadIndexLocked()
	for _, e := range m.index.Sessions {
		if e.Updated.Before(cut) || e.Cwd == "" || !filepath.IsAbs(e.Cwd) || uiHidden(e.Cwd, m.cfg.HideSessionsIn) || uiIsCullyCall(e) {
			continue
		}
		t := by[e.Cwd]
		if t == nil {
			t = &uiHookFacts{Folder: e.Cwd, Days: map[string]bool{}, Signals: map[string]int{}}
			by[e.Cwd] = t
		}
		if e.ToolNames["Bash"] > 0 {
			t.WithBash++
		}
		for _, sg := range e.Signals {
			t.Signals[sg]++
		}
		if e.Edits == 0 {
			continue
		}
		t.WithEdits++
		if e.Unverified {
			t.Unverified++
			t.Days[e.Updated.Format("2006-01-02")] = true
			if len(t.Ev) < 6 {
				t.Ev = append(t.Ev, uiEvidence{ID: e.ID, Agent: e.Agent, Title: uiFirstNonEmpty(e.Title, e.Name), At: e.Updated, Sec: e.ActiveSec})
			}
		}
	}
	m.idxMu.Unlock()
	out := make([]*uiHookFacts, 0, len(by))
	for _, t := range by {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].WithEdits > out[j].WithEdits || (out[i].WithEdits == out[j].WithEdits && out[i].Folder < out[j].Folder)
	})
	return out
}

// hookCandidates is what code alone proposes: the projects whose sessions keep ending unchecked, edit many files
// with no formatter run, or run many shell commands. The background hook advisor adds model-written reasons and
// the "context" kind on top (see ui_hookadvisor.go).
func (m *uiManager) hookCandidates() []uiHookSuggestion {
	var out []uiHookSuggestion
	for _, t := range m.hookFacts() {
		if t.WithEdits >= uiHookMinSessions && t.Unverified*100/t.WithEdits >= uiHookPercent {
			if s, ok := uiBuildHook(t.Folder, "check", ""); ok {
				s.Why = uiItoa(t.Unverified) + " of " + uiItoa(t.WithEdits) + " sessions in " + filepath.Base(t.Folder) + " that changed files ended without a check. A hook can run `" + s.Verify + "` when the agent finishes and send a failure back, so it fixes it before stopping."
				s.Evidence, s.Count, s.Days = t.Ev, t.Unverified, len(t.Days)
				out = append(out, s)
			}
		}
		if t.WithEdits >= uiHookMinSessions {
			if s, ok := uiBuildHook(t.Folder, "format", ""); ok {
				s.Why = uiItoa(t.WithEdits) + " sessions in " + filepath.Base(t.Folder) + " changed files. A hook can run " + s.Verify + " on each file the agent writes, so the code stays formatted without asking."
				s.Count = t.WithEdits
				out = append(out, s)
			}
		}
		if t.WithBash >= uiHookGuardSessions {
			if s, ok := uiBuildHook(t.Folder, "guard", ""); ok {
				s.Why = uiItoa(t.WithBash) + " sessions in " + filepath.Base(t.Folder) + " ran shell commands. A hook can stop the few that cannot be undone (deleting the home folder, force pushes, piping a download into a shell) before they run."
				s.Count = t.WithBash
				out = append(out, s)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Count > out[j].Count || (out[i].Count == out[j].Count && out[i].Folder+out[i].Kind < out[j].Folder+out[j].Kind)
	})
	if len(out) > uiHookMaxFolders {
		out = out[:uiHookMaxFolders]
	}
	return out
}

func uiFirstNonEmpty(a ...string) string {
	for _, s := range a {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func uiHookDecisionOf(id string) (uiHookDecision, bool) {
	var d uiHookDecision
	return d, uiDB().get(uiHookDecisionNS, id, &d)
}

// hookSuggestionsList is the proposals still waiting: code-found and advisor-found ones, minus those dismissed,
// already in place unchanged, or in a spot the project already uses for its own hook. A hook Cully added that no
// longer matches what Cully would write today (the check changed, or the program moved) comes back as an update.
func (m *uiManager) hookSuggestionsList() []uiHookSuggestion {
	out := []uiHookSuggestion{}
	seen := map[string]bool{}
	for _, s := range m.hookAllCandidates() {
		if seen[s.ID] {
			continue
		}
		seen[s.ID] = true
		if d, ok := uiHookDecisionOf(s.ID); ok && d.State != "" && d.State != "accepted" {
			continue
		}
		if cur, has := uiHookCurrent(s.File, s.Event, s.ID); has {
			if cur == s.Command {
				continue
			}
			s.Action, s.Before = "update", cur
		} else if d, ok := uiHookDecisionOf(s.ID); ok && d.State == "accepted" {
			continue
		} else if uiProjectHasOtherHook(s.Folder, s.Event, s.Matcher) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// uiHookCurrent returns the command of the hook with this id in the settings file, if there is one.
func uiHookCurrent(file, event, id string) (string, bool) {
	cfg, err := loadSettings(file)
	if err != nil || cfg == nil {
		return "", false
	}
	h, _ := cfg["hooks"].(map[string]any)
	groups, _ := h[event].([]any)
	for _, g := range groups {
		gm, _ := g.(map[string]any)
		cmds, _ := gm["hooks"].([]any)
		for _, c := range cmds {
			cm, _ := c.(map[string]any)
			if cmd, _ := cm["command"].(string); strings.Contains(cmd, " --id "+id+" ") {
				return cmd, true
			}
		}
	}
	return "", false
}

// uiProjectHasOtherHook reports whether the project's settings already run something of its own at that moment
// (for the tool events, for the same tools), so Cully does not pile a second one on top.
func uiProjectHasOtherHook(folder, event, matcher string) bool {
	for _, n := range []string{"settings.json", "settings.local.json"} {
		cfg, err := loadSettings(filepath.Join(folder, ".claude", n))
		if err != nil || cfg == nil {
			continue
		}
		h, _ := cfg["hooks"].(map[string]any)
		groups, _ := h[event].([]any)
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			if gmatch, _ := gm["matcher"].(string); event == "Stop" || event == "SessionStart" || gmatch == matcher {
				return true
			}
		}
	}
	return false
}

func uiHookPresent(file, id string) bool {
	b, err := os.ReadFile(file)
	return err == nil && strings.Contains(string(b), " --id "+id+" ")
}

// hookApply writes the proposed hook into the project's local settings. It re-derives the proposal, so the page
// cannot supply a command, and it keeps every other setting in the file.
func (m *uiManager) hookApply(id string) (string, error) {
	for _, s := range m.hookSuggestionsList() {
		if s.ID != id {
			continue
		}
		if err := uiWriteHook(s); err != nil {
			return "", err
		}
		uiDB().put(uiHookDecisionNS, id, uiHookDecision{ID: id, Event: s.Event, State: "accepted", File: s.File, At: time.Now().UTC()})
		return s.File, nil
	}
	return "", errors.New("this hook suggestion is not waiting any more")
}

// uiHookPathsSafe refuses to touch the project's settings when the .claude folder, the settings file or the
// backup is a symlink or not what it should be: a repository can contain a link, and a write through it would
// land outside the project.
func uiHookPathsSafe(folder, file string) error {
	for _, p := range []string{filepath.Dir(file), file, file + ".cully-backup"} {
		st, err := os.Lstat(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return errors.New(p + " is a symbolic link; Cully will not write through it")
		}
		if p == filepath.Dir(file) && !st.IsDir() || p != filepath.Dir(file) && !st.Mode().IsRegular() {
			return errors.New(p + " is not an ordinary " + map[bool]string{true: "folder", false: "file"}[p == filepath.Dir(file)])
		}
	}
	return nil
}

func uiWriteHook(s uiHookSuggestion) error {
	if st, err := os.Lstat(s.Folder); err != nil || !st.IsDir() {
		return errors.New("the project folder is gone")
	}
	if err := uiHookPathsSafe(s.Folder, s.File); err != nil {
		return err
	}
	cfg, err := loadSettings(s.File)
	if err != nil {
		return fmt.Errorf("%s is not readable settings: %w", s.File, err)
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	if _, err := os.Stat(s.File); err == nil {
		if _, err := os.Stat(s.File + ".cully-backup"); os.IsNotExist(err) {
			data, rerr := os.ReadFile(s.File)
			if rerr != nil {
				return rerr
			}
			bf, berr := os.OpenFile(s.File+".cully-backup", os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
			if berr != nil {
				return berr
			}
			_, werr := bf.Write(data)
			if cerr := bf.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				return werr
			}
		}
	}
	hooks, _ := cfg["hooks"].(map[string]any)
	if _, has := cfg["hooks"]; has && hooks == nil {
		return errors.New(s.File + ": hooks must be an object")
	}
	if hooks == nil {
		hooks = map[string]any{}
	}
	groups, _ := hooks[s.Event].([]any)
	kept := make([]any, 0, len(groups)+1)
	for _, g := range groups { // an update replaces the group Cully wrote earlier; the user's own groups stay
		if b, _ := json.Marshal(g); strings.Contains(string(b), " --id "+s.ID+" ") {
			continue
		}
		kept = append(kept, g)
	}
	hooks[s.Event] = append(kept, uiHookGroup(s.Matcher, s.Command))
	cfg["hooks"] = hooks
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeMCPConfig(s.File, append(data, '\n'))
}

// hookRemove takes a hook Cully added out of the project's settings, leaving everything else.
func (m *uiManager) hookRemove(id string) error {
	d, ok := uiHookDecisionOf(id)
	if !ok || d.State != "accepted" || d.File == "" {
		return errors.New("Cully did not add this hook")
	}
	if err := uiHookPathsSafe(filepath.Dir(filepath.Dir(d.File)), d.File); err != nil {
		return err
	}
	cfg, err := loadSettings(d.File)
	if err != nil {
		return err
	}
	event := uiFirstNonEmpty(d.Event, "Stop")
	hooks, _ := cfg["hooks"].(map[string]any)
	stops, _ := hooks[event].([]any)
	var keep []any
	for _, g := range stops {
		if b, _ := json.Marshal(g); strings.Contains(string(b), " --id "+id+" ") {
			continue
		}
		keep = append(keep, g)
	}
	if len(keep) == 0 {
		delete(hooks, event)
	} else {
		hooks[event] = keep
	}
	if len(hooks) == 0 {
		delete(cfg, "hooks")
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := writeMCPConfig(d.File, append(data, '\n')); err != nil {
		return err
	}
	uiDB().put(uiHookDecisionNS, id, uiHookDecision{ID: id, Event: event, State: "removed", File: d.File, At: time.Now().UTC()})
	return nil
}

func (m *uiManager) hookDismiss(id string) {
	uiDB().put(uiHookDecisionNS, id, uiHookDecision{ID: id, State: "dismissed", At: time.Now().UTC()})
}

// hooksAdded lists the hooks Cully added that are still in place, so each can be taken out again.
func (m *uiManager) hooksAdded() []uiHookDecision {
	out := []uiHookDecision{}
	for _, raw := range uiDB().all(uiHookDecisionNS) {
		var d uiHookDecision
		if json.Unmarshal(raw, &d) == nil && d.State == "accepted" && uiHookPresent(d.File, d.ID) {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

func (s *uiServer) hooksAddedGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.hooksAdded())
}

func (s *uiServer) hookSuggestionsGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.hookSuggestionsList())
}

func (s *uiServer) hookSuggestAccept(w http.ResponseWriter, r *http.Request) {
	file, err := s.m.hookApply(r.PathValue("id"))
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, map[string]string{"file": file})
}

func (s *uiServer) hookSuggestDismiss(w http.ResponseWriter, r *http.Request) {
	s.m.hookDismiss(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) hookSuggestRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.m.hookRemove(r.PathValue("id")); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RunHookCheck is what hooks added before the catalog run (hook-check stop): the same check as `hook-run check`.
func RunHookCheck(stdin *os.File, stderr *os.File, verify string) int {
	return RunHook(stdin, os.Stdout, stderr, "check", verify)
}
