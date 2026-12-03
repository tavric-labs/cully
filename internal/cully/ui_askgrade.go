package cully

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Grading an agent's answer from a task's chat without asking a model: a state-based check, the kind the
// agent-evaluation surveys prefer. An answer that names files is checked against the task's worktree, so a
// file it invented shows at once. It costs no tokens and cannot be argued with.

var uiAskPath = regexp.MustCompile("`?((?:[A-Za-z0-9_.-]+/)*[A-Za-z0-9_.-]+\\.[A-Za-z0-9]{1,5})(?::\\d+(?:-\\d+)?)?`?")

// uiAskFiles returns the file names an answer cites that look like paths inside a project. URLs, versions such
// as v1.2, absolute paths and bare words are ignored.
func uiAskFiles(answer string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range uiAskPath.FindAllStringSubmatchIndex(answer, -1) {
		p := answer[m[2]:m[3]]
		if m[0] > 0 && strings.ContainsAny(answer[m[0]-1:m[0]], "/:@") { // part of a URL or an address
			continue
		}
		ext := strings.ToLower(filepath.Ext(p))
		if len(ext) < 2 || strings.Trim(ext[1:], "0123456789") == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "..") {
			continue
		}
		switch ext {
		case ".com", ".org", ".net", ".io", ".dev", ".ai", ".app":
			continue
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// uiAskGrade checks the files an answer names against the worktree. It reports how many were named and how many
// exist, and a one-line note for the chat ("" when the answer names no files, which proves nothing either way).
func uiAskGrade(answer, worktree string) (cited, real int, note string) {
	if worktree == "" {
		return 0, 0, ""
	}
	var missing []string
	for _, p := range uiAskFiles(answer) {
		cited++
		if _, err := os.Stat(filepath.Join(worktree, filepath.FromSlash(p))); err == nil {
			real++
		} else if len(missing) < 3 {
			missing = append(missing, p)
		}
	}
	switch {
	case cited == 0:
		return 0, 0, ""
	case real == cited:
		return cited, real, fmt.Sprintf("Checked against the task's files: all %d named here exist.", cited)
	default:
		return cited, real, fmt.Sprintf("Checked against the task's files: %d of %d named here exist. Not found: %s. Check before relying on it.", real, cited, strings.Join(missing, ", "))
	}
}

// uiAskStats is what the answers of one agent have shown so far.
type uiAskStats struct {
	Answered int `json:"answered"` // answers given
	Checked  int `json:"checked"`  // answers that named files, so could be checked
	Grounded int `json:"grounded"` // of those, answers whose files all exist
	Sent     int `json:"sent"`     // answers the person passed on to the task
}

// noteAsk records one graded answer on the agent that gave it.
func (m *uiManager) noteAsk(agent string, graded, grounded bool) {
	uiIdentityMu.Lock()
	defer uiIdentityMu.Unlock()
	for _, id := range m.loadIdentitiesLocked() {
		if !strings.EqualFold(id.Name, agent) {
			continue
		}
		id.Asks.Answered++
		if graded {
			id.Asks.Checked++
			if grounded {
				id.Asks.Grounded++
			}
		}
		m.saveIdentitiesLocked()
		return
	}
}

// noteAskSent counts an answer the person found worth passing on.
func (m *uiManager) noteAskSent(agent string) {
	uiIdentityMu.Lock()
	defer uiIdentityMu.Unlock()
	for _, id := range m.loadIdentitiesLocked() {
		if strings.EqualFold(id.Name, agent) {
			id.Asks.Sent++
			m.saveIdentitiesLocked()
			return
		}
	}
}
