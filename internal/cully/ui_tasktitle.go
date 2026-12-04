package cully

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// uiTaskTitle makes a short, readable name for a task from the words it was given: the first
// sentence without the politeness in front, links and long paths shortened to something you can
// read, capitalised, at most eight words. "can you please look at why the gateway times out when
// the upstream is slow?" becomes "Look at why the gateway times out when the".
var (
	uiTitleFiller = regexp.MustCompile(`(?i)^(?:(?:hey|hi|ok|okay|so|now|also|then|and|well|please|pls|kindly|just|can you|could you|would you|will you|can we|could we|i want you to|i want to|i need you to|i need to|i would like you to|i'd like you to|let's|lets|we need to|we should|go ahead and|try to|help me to|help me|you should|you need to)(?:[\s,:]+|$))+`)
	uiTitleURL    = regexp.MustCompile(`https?://\S+`)
	uiTitlePath   = regexp.MustCompile(`(?:~|\.{0,2})?/[\w.\-@]+(?:/[\w.\-@]+)+`)
	uiTitleStop   = regexp.MustCompile(`[.?!;](?:\s|$)`)
	uiTitleMarks  = regexp.MustCompile("[`*#]+|^>+")
)

var uiTitleWeak = map[string]bool{"a": true, "an": true, "the": true, "of": true, "to": true, "and": true, "or": true, "with": true, "in": true, "on": true, "for": true, "that": true, "when": true, "is": true, "so": true, "because": true, "if": true, "my": true, "our": true}

const (
	uiTitleWords = 8
	uiTitleChars = 56
)

func uiTaskTitle(prompt string) string {
	s := strings.TrimSpace(prompt)
	if i := strings.IndexAny(s, "\n\r"); i >= 0 {
		s = s[:i]
	}
	s = uiTitleURL.ReplaceAllString(s, "")
	s = uiTitlePath.ReplaceAllStringFunc(s, func(p string) string { return filepath.Base(p) })
	s = uiTitleMarks.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	for {
		t := strings.TrimSpace(uiTitleFiller.ReplaceAllString(s, ""))
		if t == s {
			break
		}
		s = t
	}
	if loc := uiTitleStop.FindStringIndex(s); loc != nil && loc[0] > 12 { // the first sentence; a dot inside a file name is not a stop
		s = s[:loc[0]]
	}
	words := strings.Fields(s)
	if len(words) > uiTitleWords {
		words = words[:uiTitleWords]
	}
	for len(words) > 3 && uiTitleWeak[strings.ToLower(strings.Trim(words[len(words)-1], ",:;"))] { // do not end on "the" or "with"
		words = words[:len(words)-1]
	}
	s = strings.Join(words, " ")
	s = strings.TrimRight(s, " ,:;-–—(")
	if len([]rune(s)) > uiTitleChars {
		r := []rune(s)[:uiTitleChars]
		s = strings.TrimRight(string(r), " ,:;-–—(")
		if i := strings.LastIndex(s, " "); i > 20 {
			s = s[:i]
		}
	}
	if s == "" {
		return "New task"
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

var uiHexTitle = regexp.MustCompile(`^[0-9a-f]{6,}(?:-[0-9a-f]{3,})*$`)

// uiWeakTaskTitle reports whether a task's name says too little to find it by: empty, one or two words,
// a bare session id, or a "Continue:" handoff title, which names the earlier session and not the work.
func uiWeakTaskTitle(t string) bool {
	t = strings.TrimSpace(t)
	if t == "" || uiHexTitle.MatchString(strings.ToLower(t)) {
		return true
	}
	if strings.HasPrefix(t, "Continue:") {
		return true
	}
	return len(strings.Fields(t)) <= 2
}

// retitleTasks is the background titler. A task is named from the words it was started with, which is often
// a one-word prompt or a handoff. Once one of its sessions has been analysed, that analysis says what the work
// really was, so the task takes its title and summary from the latest analysed session. It costs no tokens: the
// analysis already exists. The new title and summary are saved with the task, so they reach Cully memory
// through the normal task sync (the MCP, or PostgreSQL in self-hosted mode) with no extra store.
func (m *uiManager) retitleTasks() int {
	lib := m.sessionLibrary()
	by := map[string]uiIndexed{}
	for _, s := range lib.Sessions {
		if s.Source == "ai" && s.Title != "" {
			by[s.ID] = s
		}
	}
	if len(by) == 0 {
		return 0
	}
	changed := 0
	uiTaskMu.Lock()
	defer uiTaskMu.Unlock()
	for _, raw := range uiDB().all("task") {
		var r uiTaskRecord
		if json.Unmarshal(raw, &r) != nil || r.ID == "" {
			continue
		}
		var best *uiIndexed
		analysed := 0
		for i := len(r.Sessions) - 1; i >= 0; i-- {
			if s, ok := by[r.Sessions[i].ID]; ok {
				analysed++
				if best == nil {
					c := s
					best = &c
				}
			}
		}
		if best == nil {
			continue
		}
		title, summary := r.Title, best.Description
		if len(r.Sessions) > 1 && summary != "" && analysed < len(r.Sessions) {
			summary += " (" + uiItoa(len(r.Sessions)) + " sessions; the latest analysed one is described.)"
		}
		if uiWeakTaskTitle(r.Title) {
			title = best.Title // a bare id or a handoff name is no loss: replaced at once
		} else {
			// A name you or Cully chose is not replaced behind your back. When the analysis says the work was
			// something else, the better name is offered once for each analysed session, to accept or dismiss.
			if uiWordOverlap(uiGoalWords(r.Title), uiGoalWords(best.Title)) < uiTitleSameShare && (r.Suggest == nil || r.Suggest.Session != best.ID) {
				r.Suggest = &uiTitleSuggest{Title: best.Title, Summary: summary, Session: best.ID, State: "new", At: time.Now().UTC()}
				changed++
			}
			if r.Summary != "" { // its description is part of the offer; an existing one stays until accepted
				summary = r.Summary
			}
		}
		if title == r.Title && summary == r.Summary {
			if r.Suggest != nil && r.Suggest.State == "new" && r.Suggest.Session == best.ID {
				uiDB().put("task", r.ID, r)
			}
			continue
		}
		r.Title, r.Summary = title, summary
		uiDB().put("task", r.ID, r)
		changed++
	}
	return changed
}

// uiTitleSameShare is how many words two names must share to count as the same name.
const uiTitleSameShare = 0.5

// uiTitleSuggest is a better name for a task, taken from what its latest analysed session turned out to be.
type uiTitleSuggest struct {
	Title   string    `json:"title"`
	Summary string    `json:"summary,omitempty"`
	Session string    `json:"session"` // the analysed session it came from, so it is offered once per session
	State   string    `json:"state"`   // new, accepted or dismissed
	At      time.Time `json:"at"`
}

// taskOfSession finds the task a session belongs to, so continuing the session carries on that task and keeps its name.
func (m *uiManager) taskOfSession(sessionID string) (uiTaskRecord, bool) {
	if sessionID == "" {
		return uiTaskRecord{}, false
	}
	uiTaskMu.Lock()
	defer uiTaskMu.Unlock()
	for _, raw := range uiDB().all("task") {
		var r uiTaskRecord
		if json.Unmarshal(raw, &r) != nil || r.ID == "" {
			continue
		}
		for _, s := range r.Sessions {
			if s.ID == sessionID {
				return r, true
			}
		}
	}
	return uiTaskRecord{}, false
}

// taskLive reports whether a run of the task is working now.
func (m *uiManager) taskLive(taskID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.agents {
		if a.taskID() == taskID && uiLive(a.snapshot().State) {
			return true
		}
	}
	return false
}

// titleSuggestion is the better name waiting for the task this run belongs to, if any.
func (m *uiManager) titleSuggestion(a *uiAgent) *uiTitleSuggest {
	var rec uiTaskRecord
	if !uiDB().get("task", a.taskID(), &rec) || rec.Suggest == nil || rec.Suggest.State != "new" {
		return nil
	}
	c := *rec.Suggest
	return &c
}

// decideTitle accepts or dismisses the waiting name. Accepting renames the task and takes the new description.
func (m *uiManager) decideTitle(a *uiAgent, accept bool) error {
	uiTaskMu.Lock()
	var rec uiTaskRecord
	if !uiDB().get("task", a.taskID(), &rec) || rec.Suggest == nil || rec.Suggest.State != "new" {
		uiTaskMu.Unlock()
		return errors.New("there is no new name waiting")
	}
	if accept {
		rec.Title = rec.Suggest.Title
		if rec.Suggest.Summary != "" {
			rec.Summary = rec.Suggest.Summary
		}
		rec.Suggest.State = "accepted"
	} else {
		rec.Suggest.State = "dismissed"
	}
	uiDB().put("task", rec.ID, rec)
	uiTaskMu.Unlock()
	if accept {
		m.mu.Lock()
		for _, x := range m.agents {
			if x.taskID() == rec.ID {
				x.mu.Lock()
				x.title = rec.Title
				x.mu.Unlock()
			}
		}
		m.mu.Unlock()
	}
	return nil
}
