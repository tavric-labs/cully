package cully

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// A harness roadmap from the person's own failure logs. What an agent keeps getting wrong in a project is
// already recorded: each session's tool calls and which of them failed. Cully groups those failures by
// project and by kind of call, keeps the ones seen in several sessions on several days, and says which part of
// the harness would stop the repeat: a line in the project's AGENTS.md, a hook, or a look at an MCP server.
// It reads tool names and the redacted command each call ran (the same data the session page shows), uses no
// model, and changes nothing: each item carries text to paste.

const (
	uiFailMinSessions = 3
	uiFailMinDays     = 2
	uiFailSessionCap  = 40
	uiFailKeepFor     = 30 * time.Minute
	uiFailFolders     = 5
)

var (
	uiFailCommandRE = regexp.MustCompile(`"command"\s*:\s*"((?:[^"\\]|\\.)*)"`)
	uiFailTwoWord   = map[string]bool{"go": true, "git": true, "npm": true, "pnpm": true, "yarn": true, "make": true, "cargo": true, "docker": true, "kubectl": true, "pip": true, "python": true, "python3": true, "node": true}
	uiFailCheckWord = map[string]bool{"test": true, "vet": true, "lint": true, "check": true, "build": true, "tsc": true, "pytest": true, "mypy": true, "ruff": true, "eslint": true, "clippy": true}
)

// uiFailSession is one session's calls, reduced to what the grouping needs.
type uiFailSession struct {
	ID     string
	Folder string // the project's full path
	Day    string
	Calls  []uiSessionCall
}

type uiFailClass struct {
	Key      string
	Folder   string
	Tool     string
	Head     string // the command's first words for a shell call, else the tool name
	Sessions int
	Days     int
	Calls    int
	Example  string
	days     map[string]bool
	sess     map[string]bool
}

// uiFailHead is what the failing call was, in words fit for a rule: "go test" for a shell call that ran
// `go test ./...`, the tool's name for any other call.
func uiFailHead(c uiSessionCall) (head, example string) {
	if c.Name != "Bash" && !strings.EqualFold(c.Name, "shell") {
		return c.Name, ""
	}
	cmd := ""
	if m := uiFailCommandRE.FindStringSubmatch(c.Params); m != nil {
		cmd = m[1]
	} else {
		cmd = c.Params
	}
	cmd = strings.TrimSpace(strings.NewReplacer(`\"`, `"`, `\n`, " ", `\\`, `\`).Replace(cmd))
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return "Bash", ""
	}
	h := filepath.Base(f[0])
	if uiFailTwoWord[h] && len(f) > 1 && !strings.HasPrefix(f[1], "-") {
		h += " " + f[1]
	}
	return h, uiClipWords(cmd, 100)
}

// uiFailureClasses groups the failed calls of many sessions and keeps the classes that repeat.
func uiFailureClasses(sessions []uiFailSession) []uiFailClass {
	by := map[string]*uiFailClass{}
	for _, s := range sessions {
		for _, c := range s.Calls {
			if c.Result != "failed" {
				continue
			}
			head, ex := uiFailHead(c)
			key := s.Folder + "\x00" + head
			x := by[key]
			if x == nil {
				x = &uiFailClass{Key: key, Folder: s.Folder, Tool: c.Name, Head: head, Example: ex, days: map[string]bool{}, sess: map[string]bool{}}
				by[key] = x
			}
			x.Calls++
			x.sess[s.ID], x.days[s.Day] = true, true
			if x.Example == "" {
				x.Example = ex
			}
		}
	}
	var out []uiFailClass
	for _, x := range by {
		x.Sessions, x.Days = len(x.sess), len(x.days)
		if x.Sessions >= uiFailMinSessions && x.Days >= uiFailMinDays {
			out = append(out, *x)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Sessions != out[j].Sessions {
			return out[i].Sessions > out[j].Sessions
		}
		if out[i].Calls != out[j].Calls {
			return out[i].Calls > out[j].Calls
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func uiFailIsCheck(head string) bool {
	for _, w := range strings.Fields(head) {
		if uiFailCheckWord[w] {
			return true
		}
	}
	return false
}

// uiFailureItems turns repeated failure classes into roadmap items, at most two for each project.
func uiFailureItems(classes []uiFailClass) []uiWorkflowItem {
	var out []uiWorkflowItem
	perFolder := map[string]int{}
	for _, c := range classes {
		if perFolder[c.Folder] >= 2 {
			continue
		}
		base := filepath.Base(c.Folder)
		seen := uiItoa(c.Sessions) + " sessions on " + uiItoa(c.Days) + " days (" + uiItoa(c.Calls) + " failed calls)"
		where := filepath.Join(c.Folder, "AGENTS.md")
		it := uiWorkflowItem{Kind: "failure", Folder: c.Folder, Where: where}
		switch {
		case strings.HasPrefix(c.Tool, "mcp__"):
			server := strings.SplitN(strings.TrimPrefix(c.Tool, "mcp__"), "__", 2)[0]
			it.Title = "Calls to the " + server + " server keep failing in " + base
			it.Detail = seen + ". A tool that fails this often wastes turns and teaches the agent to give up on it. Check the server's connection and sign-in on the Harness page, or turn it off for this project."
			it.Where = ""
		case uiFailIsCheck(c.Head):
			it.Title = "`" + c.Head + "` failed in " + seen
			it.Detail = "Seen in " + base + ". Agents try the command they guess, and a wrong one fails again each time. Write the command that works in AGENTS.md; agents follow the commands a file names (arXiv 2602.11988). Replace the line with the exact command your project uses." + exampleNote(c.Example)
			it.Snippet = "- Run the checks with `" + c.Head + "` (replace with the exact working command) and fix what it reports before you finish."
		case c.Tool == "Edit" || c.Tool == "MultiEdit" || c.Tool == "Write":
			it.Title = c.Tool + " calls kept failing in " + base
			it.Detail = seen + ". An edit fails when the text it expects is not in the file any more, which usually means the agent edited from memory. A rule to read a file again before changing it removes the repeat."
			it.Snippet = "- Read a file again right before you edit it, and make the smallest edit that works."
		default:
			it.Title = "`" + c.Head + "` failed in " + seen
			it.Detail = "Seen in " + base + "." + exampleNote(c.Example) + " If the agent should use a different command or tool here, say which in AGENTS.md: agents follow the commands a file names (arXiv 2602.11988). If the failure is expected, ignore this."
			it.Snippet = "- Do not use `" + c.Head + "` here; use `<the command that works>` instead."
		}
		perFolder[c.Folder]++
		out = append(out, it)
	}
	return out
}

func exampleNote(ex string) string {
	if ex == "" {
		return ""
	}
	return " Example: " + ex + "."
}

type uiFailCache struct {
	mu    sync.Mutex
	at    time.Time
	items []uiWorkflowItem
}

var uiFailCaches sync.Map // *uiManager -> *uiFailCache

// failureRoadmap reads the recent sessions' calls once in a while (it opens transcripts, so the answer is kept
// for half an hour) and returns the roadmap items.
func (m *uiManager) failureRoadmap() []uiWorkflowItem {
	v, _ := uiFailCaches.LoadOrStore(m, &uiFailCache{})
	c := v.(*uiFailCache)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < uiFailKeepFor {
		return c.items
	}
	cut := time.Now().AddDate(0, 0, -uiMCPAuditDays)
	type pick struct {
		id, cwd string
		at      time.Time
	}
	var picks []pick
	m.idxMu.Lock()
	m.loadIndexLocked()
	for _, e := range m.index.Sessions {
		if e.Updated.Before(cut) || e.Cwd == "" || e.Errors == 0 || uiHidden(e.Cwd, m.cfg.HideSessionsIn) || uiIsCullyCall(e) || uiAutomatedCall(*e) {
			continue
		}
		picks = append(picks, pick{e.ID, e.Cwd, e.Updated})
	}
	m.idxMu.Unlock()
	sort.Slice(picks, func(i, j int) bool { return picks[i].at.After(picks[j].at) })
	if len(picks) > uiFailSessionCap {
		picks = picks[:uiFailSessionCap]
	}
	var sessions []uiFailSession
	for _, p := range picks {
		d, err := m.sessionDetail(p.id, 0)
		if err != nil || len(d.Activity.Calls) == 0 {
			continue
		}
		sessions = append(sessions, uiFailSession{ID: p.id, Folder: p.cwd, Day: p.at.Format("2006-01-02"), Calls: d.Activity.Calls})
	}
	items := uiFailureItems(uiFailureClasses(sessions))
	c.at, c.items = time.Now(), items
	return items
}
