package cully

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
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

var uiHookCheckLimit = 5 * time.Minute

const (
	uiHookMinSessions = 5
	uiHookPercent     = 30
	uiHookMaxFolders  = 8
	uiHookDecisionNS  = "hookdecision"
)

type uiHookSuggestion struct {
	ID       string       `json:"id"`
	Folder   string       `json:"folder"`
	Event    string       `json:"event"`  // Stop
	Verify   string       `json:"verify"` // the check, as the project's build files give it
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

// uiHookCommand is the one command a proposed hook runs.
func uiHookCommand(exe, id, verify string) string {
	return uiShellQuote(exe) + " _internal hook-check stop --id " + id + " -- " + uiShellQuote(verify)
}

func uiHookSnippet(command string) string {
	b, _ := json.MarshalIndent(map[string]any{"hooks": map[string]any{"Stop": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command}}}}}}, "", "  ")
	return string(b)
}

func uiHookSettingsFile(folder string) string {
	return filepath.Join(folder, ".claude", "settings.local.json")
}

// hookCandidates finds the projects whose sessions keep ending unchecked and that have a known check.
func (m *uiManager) hookCandidates() []uiHookSuggestion {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	cut := time.Now().AddDate(0, 0, -uiMCPAuditDays)
	type tally struct {
		withEdits, unverified int
		days                  map[string]bool
		ev                    []uiEvidence
	}
	by := map[string]*tally{}
	m.idxMu.Lock()
	m.loadIndexLocked()
	for _, e := range m.index.Sessions {
		if e.Updated.Before(cut) || e.Cwd == "" || e.Edits == 0 || uiHidden(e.Cwd, m.cfg.HideSessionsIn) || uiIsCullyCall(e) {
			continue
		}
		t := by[e.Cwd]
		if t == nil {
			t = &tally{days: map[string]bool{}}
			by[e.Cwd] = t
		}
		t.withEdits++
		if e.Unverified {
			t.unverified++
			t.days[e.Updated.Format("2006-01-02")] = true
			if len(t.ev) < 6 {
				t.ev = append(t.ev, uiEvidence{ID: e.ID, Agent: e.Agent, Title: uiFirstNonEmpty(e.Title, e.Name), At: e.Updated, Sec: e.ActiveSec})
			}
		}
	}
	m.idxMu.Unlock()
	var out []uiHookSuggestion
	for folder, t := range by {
		if t.withEdits < uiHookMinSessions || t.unverified*100/t.withEdits < uiHookPercent || !filepath.IsAbs(folder) {
			continue
		}
		verify, _ := uiProjectChecks(folder)
		if !uiHookSafeVerify.MatchString(verify) {
			continue
		}
		id := uiHookID(folder, "Stop")
		cmd := uiHookCommand(exe, id, verify)
		out = append(out, uiHookSuggestion{ID: id, Folder: folder, Event: "Stop", Verify: verify, File: uiHookSettingsFile(folder), Command: cmd, Snippet: uiHookSnippet(cmd),
			Why:      uiItoa(t.unverified) + " of " + uiItoa(t.withEdits) + " sessions in " + filepath.Base(folder) + " that changed files ended without a check. A hook can run `" + verify + "` when the agent finishes and send a failure back, so it fixes it before stopping.",
			Evidence: t.ev, Count: t.unverified, Days: len(t.days), State: "new", At: time.Now().UTC()})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Count > out[j].Count || (out[i].Count == out[j].Count && out[i].Folder < out[j].Folder)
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

// hookSuggestionsList is the proposals still waiting: not dismissed, not already added, and not already
// covered by a hook in the project's settings.
func (m *uiManager) hookSuggestionsList() []uiHookSuggestion {
	out := []uiHookSuggestion{}
	for _, s := range m.hookCandidates() {
		if d, ok := uiHookDecisionOf(s.ID); ok && d.State != "" {
			continue
		}
		if uiHookPresent(s.File, s.ID) || uiProjectHasStopHook(s.Folder) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// uiProjectHasStopHook reports whether the project's settings already run something when the agent stops.
func uiProjectHasStopHook(folder string) bool {
	for _, n := range []string{"settings.json", "settings.local.json"} {
		cfg, err := loadSettings(filepath.Join(folder, ".claude", n))
		if err != nil || cfg == nil {
			continue
		}
		if h, ok := cfg["hooks"].(map[string]any); ok {
			if stops, ok := h["Stop"].([]any); ok && len(stops) > 0 {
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
		uiDB().put(uiHookDecisionNS, id, uiHookDecision{ID: id, State: "accepted", File: s.File, At: time.Now().UTC()})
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
	stops, _ := hooks["Stop"].([]any)
	hooks["Stop"] = append(stops, map[string]any{"hooks": []any{map[string]any{"type": "command", "command": s.Command}}})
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
	hooks, _ := cfg["hooks"].(map[string]any)
	stops, _ := hooks["Stop"].([]any)
	var keep []any
	for _, g := range stops {
		if b, _ := json.Marshal(g); strings.Contains(string(b), " --id "+id+" ") {
			continue
		}
		keep = append(keep, g)
	}
	if len(keep) == 0 {
		delete(hooks, "Stop")
	} else {
		hooks["Stop"] = keep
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
	uiDB().put(uiHookDecisionNS, id, uiHookDecision{ID: id, State: "removed", File: d.File, At: time.Now().UTC()})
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

// RunHookCheck is what an added Stop hook runs: read the harness's JSON from stdin, do nothing if the agent is
// already continuing because of this hook (so it cannot loop), run the project's check, and on a failure print
// the end of its output on stderr and exit 2, which tells Claude Code to keep working and shows it the output.
func RunHookCheck(stdin *os.File, stderr *os.File, verify string) int {
	var in struct {
		StopHookActive bool   `json:"stop_hook_active"`
		Cwd            string `json:"cwd"`
	}
	_ = json.NewDecoder(stdin).Decode(&in)
	if in.StopHookActive || !uiHookSafeVerify.MatchString(verify) {
		return 0
	}
	// Own process group: killing only the shell would leave the check's children running and holding the
	// output pipe open, so waiting for the output would never end.
	dir := in.Cwd
	var buf bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), uiHookCheckLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", verify)
	cmd.Dir, cmd.SysProcAttr = dir, &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = uiHookCheckEnv(os.Environ())
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	if ctx.Err() != nil {
		fmt.Fprintln(stderr, "The check `"+verify+"` took more than "+uiHookCheckLimit.String()+" and was stopped.")
		return 0
	}
	out := buf.Bytes()
	if err == nil {
		return 0
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) > 40 {
		lines = lines[len(lines)-40:]
	}
	fmt.Fprintln(stderr, "The check `"+verify+"` failed. Fix what it reports, then finish.\n"+strings.Join(lines, "\n"))
	return 2
}

// uiHookCheckEnv drops Cully's own credential-like variables so the project's check cannot read them.
func uiHookCheckEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "CULLY_") {
			for _, w := range []string{"TOKEN", "SECRET", "PASSWORD", "KEY", "DATABASE_URL"} {
				if strings.Contains(name, w) {
					goto skip
				}
			}
		}
		out = append(out, kv)
	skip:
	}
	return out
}
