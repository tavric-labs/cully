package cully

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A conversation you can share. The transcript is built from the task's recorded events only, the same for
// Claude, Codex and Cursor. A figure the harness did not record (Cursor keeps no timestamps and no results) is
// written as "not recorded", never estimated. Before it leaves the page, text goes through the rules in
// uiRedactRules; the browser shows how many items each rule removed so the reader can check first.

type uiRedactRule struct {
	ID    string
	Label string
	re    *regexp.Regexp
	repl  string
}

// The rules run in this order. A later rule never sees text an earlier one replaced.
var uiRedactRules = []uiRedactRule{
	{"private-key", "Private key blocks", regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`), "[redacted private key]"},
	{"auth-header", "Authorization headers", regexp.MustCompile(`(?i)\b(authorization|proxy-authorization|x-api-key|x-auth-token)(\s*[:=]\s*)(?:(?:bearer|basic|token)\s+)?[^\s"',;]+`), "${1}${2}[redacted]"},
	{"bearer", "Bearer tokens", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`), "Bearer [redacted]"},
	{"token-shape", "Tokens and keys by shape", regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|sk-ant-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,}|xox[abprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|GOCSPX-[A-Za-z0-9_-]{10,}|[sr]k_(?:live|test)_[A-Za-z0-9]{16,}|npm_[A-Za-z0-9]{30,}|AIza[0-9A-Za-z_-]{30,}|eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})`), "[redacted token]"},
	{"url-credentials", "Passwords inside web addresses", regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^\s/@:]+:[^\s/@]+@`), "${1}[redacted]@"},
	{"env-line", "Secret-looking .env lines", regexp.MustCompile(`(?mi)^(\s*(?:export\s+)?[A-Z][A-Z0-9_]*(?:TOKEN|SECRET|KEY|PASSWORD|PASSWD|CREDENTIAL|PRIVATE)[A-Z0-9_]*\s*=\s*)\S.*$`), "${1}[redacted]"},
	{"cookie", "Cookie headers", regexp.MustCompile(`(?i)\b((?:set-)?cookie\s*:\s*)[^\r\n]+`), "${1}[redacted]"},
	{"webhook", "Webhook URLs", regexp.MustCompile(`https://hooks\.slack\.com/services/[A-Za-z0-9/_-]+`), "[redacted webhook]"},
	{"basic-auth-flag", "Command-line user:password", regexp.MustCompile(`((?:^|\s)(?:-u|--user)(?:\s+|=)["']?)[^\s:"']+:[^\s"']+`), "${1}[redacted]"},
	{"assignment", "password, secret, token or api_key assignments", regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:password|passwd|passphrase|secret|token|api[_-]?key|access[_-]?key|credential)["']?\s*[:=]\s*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s"',;&\[][^\s"',;&]*)`), "${1}[redacted]"},
}

type uiRedaction struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// uiRedactor applies the rules and counts what each one removed.
type uiRedactor struct {
	extra  func(string) string // the task's own account tokens
	counts map[string]int
	paths  []string
}

func newUIRedactor(a *uiAgent) *uiRedactor {
	r := &uiRedactor{counts: map[string]int{}}
	if a != nil {
		if a.tokens != nil {
			r.extra = a.tokens.redact
		}
		for _, p := range []string{a.worktree, a.req.Repo} {
			if p = strings.TrimRight(p, "/"); len(p) > 1 {
				r.paths = append(r.paths, p)
			}
		}
		sort.Slice(r.paths, func(i, j int) bool { return len(r.paths[i]) > len(r.paths[j]) })
	}
	return r
}

// uiApplyRedactRules runs the shared rules without counting.
func uiApplyRedactRules(s string) string {
	for _, rule := range uiRedactRules {
		s = rule.re.ReplaceAllString(s, rule.repl)
	}
	return s
}

func (r *uiRedactor) clean(s string) string {
	if r.extra != nil {
		if t := r.extra(s); t != s {
			r.counts["account-token"] += strings.Count(t, "[redacted]") - strings.Count(s, "[redacted]")
			s = t
		}
	}
	for _, rule := range uiRedactRules {
		n := 0
		s = rule.re.ReplaceAllStringFunc(s, func(m string) string {
			n++
			return rule.re.ReplaceAllString(m, rule.repl)
		})
		if n > 0 {
			r.counts[rule.ID] += n
		}
	}
	for _, p := range r.paths {
		s = strings.ReplaceAll(s, p+"/", "")
	}
	return s
}

func (r *uiRedactor) report() []uiRedaction {
	out := []uiRedaction{}
	if n := r.counts["account-token"]; n > 0 {
		out = append(out, uiRedaction{"account-token", "Cully account tokens", n})
	}
	for _, rule := range uiRedactRules {
		if n := r.counts[rule.ID]; n > 0 {
			out = append(out, uiRedaction{rule.ID, rule.Label, n})
		}
	}
	return out
}

func (r *uiRedactor) total() int {
	n := 0
	for _, c := range r.counts {
		n += c
	}
	return n
}

type uiTurn struct {
	N        int
	Ask      string
	Reply    string // the last thing the agent said in the turn
	Tools    []uiToolCount
	ToolN    int
	Failed   int
	Files    []string
	Duration string // "" when the harness recorded no times
	Status   string // done, failed, running or not recorded
}

// uiTurns groups events into turns: each user message opens one. Events before the first user message (the
// opening prompt is one) belong to turn 1.
func uiTurns(evs []uiEvent, red *uiRedactor) []uiTurn {
	var turns []uiTurn
	var cur *uiTurn
	var t0, t1 time.Time
	counts := map[string]int{}
	files := map[string]bool{}
	flush := func() {
		if cur == nil {
			return
		}
		for n, c := range counts {
			cur.Tools = append(cur.Tools, uiToolCount{Name: n, Count: c})
		}
		sort.Slice(cur.Tools, func(i, j int) bool {
			return cur.Tools[i].Count > cur.Tools[j].Count || cur.Tools[i].Count == cur.Tools[j].Count && cur.Tools[i].Name < cur.Tools[j].Name
		})
		for f := range files {
			cur.Files = append(cur.Files, f)
		}
		sort.Strings(cur.Files)
		if !t0.IsZero() && t1.After(t0) {
			cur.Duration = uiShortDuration(t1.Sub(t0))
		}
		turns = append(turns, *cur)
		cur, counts, files, t0, t1 = nil, map[string]int{}, map[string]bool{}, time.Time{}, time.Time{}
	}
	stamp := func(e uiEvent) {
		if e.Time.IsZero() || e.Time.Year() < 2000 {
			return
		}
		if t0.IsZero() {
			t0 = e.Time
		}
		t1 = e.Time
	}
	for _, e := range evs {
		switch e.Kind {
		case "user":
			flush()
			cur = &uiTurn{N: len(turns) + 1, Ask: red.clean(strings.TrimSpace(e.Text)), Status: "running"}
			stamp(e)
			continue
		case "text", "tool", "tool_result", "result", "error":
		default:
			continue
		}
		if cur == nil {
			cur = &uiTurn{N: len(turns) + 1, Status: "running"}
		}
		stamp(e)
		switch e.Kind {
		case "text":
			cur.Reply = red.clean(strings.TrimSpace(e.Text))
		case "tool":
			counts[e.Tool]++
			cur.ToolN++
			if uiToolKind(e.Tool) == uiKindEdit {
				for _, p := range strings.Split(e.Text, ",") {
					if p = strings.TrimSpace(red.clean(p)); p != "" {
						files[p] = true
					}
				}
			}
		case "tool_result":
			if e.Failed {
				cur.Failed++
			}
		case "result":
			cur.Status = "done"
			if e.Failed {
				cur.Status = "failed"
			}
		case "error":
			cur.Status = "failed"
		}
	}
	flush()
	return turns
}

func uiFirstLine(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return uiClip(s, n)
}

type uiTranscript struct {
	Title, Harness, Task, Final, Checks, Duration string
	Turns                                         []uiTurn
	Files                                         []string
	Markdown                                      string
	Redactions                                    []uiRedaction
	Redacted                                      int
}

func (a *uiAgent) transcript() uiTranscript {
	v := a.snapshot()
	sum := a.summary()
	red := newUIRedactor(a)
	evs := a.allEvents()
	tr := uiTranscript{Title: red.clean(v.Title), Harness: uiHarnessName(a.req.Harness)}
	tr.Task = red.clean(uiClip(sum.Task, 600))
	tr.Final = red.clean(uiClip(a.lastReply(), 1500))
	for _, f := range sum.Files {
		tr.Files = append(tr.Files, red.clean(f))
	}
	switch sum.Checks.Last {
	case "passed":
		tr.Checks = "passed"
	case "failed":
		tr.Checks = "failed"
	default:
		tr.Checks = "not run"
	}
	tr.Turns = uiTurns(evs, red)
	if !v.Updated.IsZero() && !v.Created.IsZero() && v.Updated.After(v.Created) {
		tr.Duration = uiShortDuration(v.Updated.Sub(v.Created))
	}
	var b strings.Builder
	b.WriteString("# " + tr.Title + "\n\n")
	b.WriteString("- Agent: " + tr.Harness + "\n")
	b.WriteString("- Turns: " + strconv.Itoa(len(tr.Turns)) + "\n")
	b.WriteString("- Time: " + uiOrNot(tr.Duration) + "\n")
	b.WriteString("- Checks: " + tr.Checks + "\n")
	b.WriteString("- Files changed: " + strconv.Itoa(sum.FileCount) + "\n\n")
	if tr.Task != "" {
		b.WriteString("## What was asked\n\n" + tr.Task + "\n\n")
	}
	b.WriteString("## Turns\n\n")
	if len(tr.Turns) == 0 {
		b.WriteString("No turns recorded.\n\n")
	}
	for _, t := range tr.Turns {
		ask := uiFirstLine(t.Ask, 100)
		if ask == "" {
			ask = "(opening prompt)"
		}
		b.WriteString(fmt.Sprintf("### %d. %s\n\n", t.N, ask))
		if t.Ask != "" {
			b.WriteString("**You:** " + uiQuote(t.Ask) + "\n\n")
		}
		if t.Reply != "" {
			b.WriteString("**Agent:** " + uiQuote(uiClip(t.Reply, 1200)) + "\n\n")
		}
		var parts []string
		for _, tc := range t.Tools {
			parts = append(parts, tc.Name+" x"+strconv.Itoa(tc.Count))
		}
		tools := "none"
		if len(parts) > 0 {
			tools = strings.Join(parts, ", ")
			if t.Failed > 0 {
				tools += "; " + strconv.Itoa(t.Failed) + " failed"
			}
		}
		b.WriteString("- Tools: " + tools + "\n")
		if len(t.Files) > 0 {
			b.WriteString("- Files edited: " + strings.Join(t.Files, ", ") + "\n")
		}
		b.WriteString("- Time: " + uiOrNot(t.Duration) + "\n")
		b.WriteString("- Status: " + t.Status + "\n\n")
	}
	if len(tr.Files) > 0 {
		b.WriteString("## Files changed\n\n")
		for _, f := range tr.Files {
			b.WriteString("- `" + f + "`\n")
		}
		if sum.FileCount > len(tr.Files) {
			b.WriteString("- and " + strconv.Itoa(sum.FileCount-len(tr.Files)) + " more\n")
		}
		b.WriteString("\n")
	}
	if tr.Final != "" {
		b.WriteString("## Final result\n\n" + uiQuote(tr.Final) + "\n")
	}
	tr.Markdown = b.String()
	tr.Redactions = red.report()
	tr.Redacted = red.total()
	return tr
}

func uiOrNot(s string) string {
	if s == "" {
		return "not recorded"
	}
	return s
}

// uiQuote keeps a multi-line reply inside its list item or paragraph as a block quote.
func uiQuote(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) == 1 {
		return lines[0]
	}
	return "\n\n> " + strings.Join(lines, "\n> ")
}

// GET /api/agents/{id}/transcript returns the Markdown export and the redaction summary for the preview step.
func (s *uiServer) transcriptGet(w http.ResponseWriter, r *http.Request) {
	a, ok := s.agent(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("prompt") == "1" {
		// the handoff to paste into another agent, through the same redaction rules (its paths stay as they are)
		red := newUIRedactor(a)
		red.paths = nil
		text := red.clean(uiStripANSI(uiContextPack(a.worktree)))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"text": text, "redacted": red.total()})
		return
	}
	tr := a.transcript()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"markdown": tr.Markdown, "redactions": tr.Redactions, "redacted": tr.Redacted, "turns": len(tr.Turns), "name": uiSlug(a.snapshot().Title), "rules": uiRedactRuleLabels()})
}

func uiRedactRuleLabels() []string {
	out := []string{"Cully account tokens"}
	for _, r := range uiRedactRules {
		out = append(out, r.Label)
	}
	return out
}
