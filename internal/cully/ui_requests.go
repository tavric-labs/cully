package cully

import (
	"regexp"
	"strings"
	"time"
)

// Sorting what a person asked a task into kinds (a feature, a bug, a question, a review...), so a long task can
// be read at a glance and tasks compared. It is a plain keyword score, not a model: it costs nothing, gives the
// same answer every time and runs on every message as it arrives. It can be wrong on an odd phrasing, so the
// rail shows the kind next to the words it judged and the person can see why.

type uiRequestKind struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// uiRequestKinds is the order kinds are listed in.
var uiRequestKinds = []uiRequestKind{
	{"feature", "Feature request"},
	{"debug", "Debugging"},
	{"question", "Question"},
	{"review", "Review"},
	{"refactor", "Refactor"},
	{"test", "Tests"},
	{"docs", "Docs"},
	{"ops", "Deploy and release"},
	{"other", "Other"},
}

var uiRequestWords = map[string]*regexp.Regexp{
	"debug":    regexp.MustCompile(`\b(fix|fixes|fixing|bug|bugs|error|errors|fail|fails|failed|failing|failure|broken|break|breaks|crash|crashes|exception|traceback|stack ?trace|regression|debug|diagnose|investigate|freeze|freezes|frozen|stuck|hang|hangs|not working|doesn'?t work|does not work|didn'?t work|wrong|unexpected|can'?t|cannot|won'?t|timeout|flaky|404|500)\b`),
	"feature":  regexp.MustCompile(`\b(add|adds|adding|build|create|implement|support|introduce|enable|allow|let|new feature|feature|make it|make the|improve|extend|integrate|design|propose|should be able|i want|we need|need a|need to)\b`),
	"review":   regexp.MustCompile(`\b(review|audit|assess|evaluate|critique|look over|look at this|sanity check|double[- ]check|security review|risks?)\b`),
	"refactor": regexp.MustCompile(`\b(refactor|clean ?up|rename|simplify|tidy|reorgani[sz]e|restructure|dedupe|deduplicate|extract|move .* into|polish|consolidate|remove (the )?(unused|dead|duplicate))\b`),
	"test":     regexp.MustCompile(`\b(tests?|testing|unit test|e2e|coverage|verify|verification|spec|benchmark|assert)\b`),
	"docs":     regexp.MustCompile(`\b(docs?|documentation|document|readme|changelog|comment|explain in the|release notes|write up|writeup)\b`),
	"ops":      regexp.MustCompile(`\b(deploy|deployed|deploying|release|rollout|roll out|rollback|rebase|merge|push|tag|publish|ship|restart|reload|canary|staging|production|prod|pipeline|ci)\b`),
}

var uiQuestionStart = regexp.MustCompile(`^(what|why|how|when|where|which|who|can|could|would|should|is|are|does|do|did|will|explain|show|tell|describe|list|summari[sz]e|compare|find out|walk me|help me understand)\b`)

// uiClassifyRequest returns the kind of one message.
func uiClassifyRequest(text string) string {
	t := strings.ToLower(strings.TrimSpace(text))
	if len(t) > 600 {
		t = t[:600] // the opening says what a long message is for
	}
	if t == "" {
		return "other"
	}
	score := map[string]int{}
	for k, re := range uiRequestWords {
		score[k] = len(re.FindAllString(t, -1))
	}
	// Words a question often shares with an action (should, can, make) count for less than the shape of the sentence.
	question := strings.HasSuffix(t, "?") || uiQuestionStart.MatchString(t)
	if question {
		score["question"] = 2
	}
	// A bare acknowledgement or nudge says nothing about what is wanted.
	if len(strings.Fields(t)) <= 3 && !question {
		for k := range uiRequestWords {
			if score[k] < 2 {
				score[k] = 0
			}
		}
	}
	// Ties go to the stronger intent: a bug before a feature before the rest.
	best, top := "other", 0
	for _, k := range []string{"debug", "feature", "ops", "review", "refactor", "test", "docs", "question"} {
		if score[k] > top {
			best, top = k, score[k]
		}
	}
	// "test" and "docs" words often appear inside other work (fix the test, add a doc line): they win only alone.
	if (best == "test" || best == "docs") && (score["debug"] > 0 || score["feature"] > 0) {
		best = "debug"
		if score["feature"] >= score["debug"] {
			best = "feature"
		}
	}
	if question && score["question"] >= top && score["debug"] < 2 && score["feature"] < 2 {
		return "question"
	}
	return best
}

type uiRequestItem struct {
	Seq  int    `json:"seq"`
	Kind string `json:"kind"`
	// Text is what was typed. It stays on the server: the rail shows Summary, a short line made in the
	// background, never the plain prompt.
	Text    string    `json:"-"`
	Summary string    `json:"summary"`
	Pending bool      `json:"pending,omitempty"` // a summary is still being made
	At      time.Time `json:"t"`
}

type uiRequestList struct {
	Items  []uiRequestItem `json:"items"`
	Counts map[string]int  `json:"counts"`
	Kinds  []uiRequestKind `json:"kinds"`
}

// requests lists what the person has asked this task, each with its kind, oldest first.
func (a *uiAgent) requests() uiRequestList {
	out := uiRequestList{Items: []uiRequestItem{}, Counts: map[string]int{}, Kinds: uiRequestKinds}
	for _, ev := range a.allEvents() {
		if ev.Kind != "user" || strings.TrimSpace(ev.Text) == "" || uiAutomaticMessage(ev.Text) {
			continue
		}
		k := uiClassifyRequest(ev.Text)
		out.Counts[k]++
		out.Items = append(out.Items, uiRequestItem{Seq: ev.Seq, Kind: k, Text: uiClipWords(strings.Join(strings.Fields(ev.Text), " "), 110), At: ev.Time})
	}
	return out
}

// uiAutomaticMessage is a prompt a tool or the harness sent into the task, not something the person asked for.
func uiAutomaticMessage(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), "You have gone quiet")
}
