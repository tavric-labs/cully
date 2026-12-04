package cully

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The workflow check looks at two things in the person's own setup and sessions and says, in plain words,
// what could be better:
//   - Instruction files (CLAUDE.md, AGENTS.md): how large each is, because it is added to every request, and
//     (on request) habits from the person's own prompts that no file mentions yet. Studies of these files
//     disagree about whether they help, so Cully only advises keeping them short and specific.
//   - Verification: how often sessions that changed files ended without a test or check after the last
//     change, and a hook that would run one. Agents that claim to be done without checking are the most
//     common failure in the research.
// It reads sizes, counts and the person's own prompts. File contents stay on this machine except for the
// habits the advisor is asked to find, which come from prompts, not from the files.

const (
	uiCtxLongLines  = 200
	uiCtxLongTokens = 3000
	uiCtxMaxFolders = 20
	uiVerifyMinSess = 5
	uiVerifyPercent = 30
)

type uiCtxFile struct {
	Agent  string `json:"agent"`
	Name   string `json:"name"`
	Scope  string `json:"scope"` // yours (all projects) or the project's folder name
	Lines  int    `json:"lines"`
	Tokens int    `json:"tokens"`
	Long   bool   `json:"long"`
}

type uiWorkflowItem struct {
	Kind    string `json:"kind"` // context or verify
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Snippet string `json:"snippet,omitempty"` // text to paste, never applied by Cully
	Where   string `json:"where,omitempty"`   // where the snippet goes
	Folder  string `json:"folder,omitempty"`  // the project folder an instruction-file item is about
}

type uiWorkflowAdvice struct {
	Files []uiCtxFile      `json:"files"`
	Items []uiWorkflowItem `json:"items"`
	// Verification, over the last 30 days.
	WithEdits  int `json:"withEdits"`
	Unverified int `json:"unverified"`
}

var uiCheckHookProgram = regexp.MustCompile(`(?i)^(make|go|npm|pnpm|yarn|pytest|cargo|tox|mvn|gradle|ruff|eslint|golangci-lint|test|check|lint|verify)`)

func uiCtxMeasure(path string) (lines, tokens int, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil || len(b) > 1<<20 {
		return 0, 0, err == nil
	}
	return strings.Count(string(b), "\n") + 1, len(b) / uiMCPTokensPerChars, true
}

// workflowAdvice measures the instruction files and the verification habit. It never changes anything.
func (m *uiManager) workflowAdvice() uiWorkflowAdvice {
	out := uiWorkflowAdvice{Files: []uiCtxFile{}, Items: []uiWorkflowItem{}}
	add := func(agent, name, scope, path string) {
		if lines, tokens, ok := uiCtxMeasure(path); ok && lines > 0 {
			out.Files = append(out.Files, uiCtxFile{Agent: agent, Name: name, Scope: scope, Lines: lines, Tokens: tokens, Long: lines > uiCtxLongLines || tokens > uiCtxLongTokens})
		}
	}
	add("claude", "CLAUDE.md", "yours", filepath.Join(ConfigDir(), "CLAUDE.md"))
	add("codex", "AGENTS.md", "yours", filepath.Join(uiCodexHome(), "AGENTS.md"))

	cut := time.Now().AddDate(0, 0, -uiMCPAuditDays)
	folders := map[string]int{}
	hasCheckHook := false
	m.idxMu.Lock()
	m.loadIndexLocked()
	for _, e := range m.index.Sessions {
		if e.Updated.Before(cut) || uiHidden(e.Cwd, m.cfg.HideSessionsIn) || uiIsCullyCall(e) {
			continue
		}
		folders[e.Cwd]++
		if e.Edits > 0 {
			out.WithEdits++
			if e.Unverified {
				out.Unverified++
			}
		}
	}
	m.idxMu.Unlock()
	type fc struct {
		dir string
		n   int
	}
	var fs []fc
	for d, n := range folders {
		if d != "" {
			fs = append(fs, fc{d, n})
		}
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].n > fs[j].n || (fs[i].n == fs[j].n && fs[i].dir < fs[j].dir) })
	if len(fs) > uiCtxMaxFolders {
		fs = fs[:uiCtxMaxFolders]
	}
	for _, f := range fs {
		add("claude", "CLAUDE.md", filepath.Base(f.dir), filepath.Join(f.dir, "CLAUDE.md"))
		add("codex", "AGENTS.md", filepath.Base(f.dir), filepath.Join(f.dir, "AGENTS.md"))
	}
	for _, f := range out.Files {
		if f.Long {
			out.Items = append(out.Items, uiWorkflowItem{Kind: "context", Title: f.Name + " (" + f.Scope + ") is long",
				Detail: uiItoa(f.Lines) + " lines, about " + uiItoa(f.Tokens) + " tokens added to every request. Studies of these files disagree on whether they help, and the one that measured cost found them raising it by over 20%. Keep what the agent cannot find out from the code itself: the commands to run, the rules you have had to repeat."})
		}
	}
	for _, f := range fs {
		out.Items = append(out.Items, agentsMDAdvice(f.dir)...)
	}
	out.Items = append(out.Items, m.failureRoadmap()...)
	for _, h := range m.harnessInfo("claude").Hooks {
		for _, r := range h.Runs {
			if uiCheckHookProgram.MatchString(r) {
				hasCheckHook = true
			}
		}
	}
	if !hasCheckHook && out.WithEdits >= uiVerifyMinSess && out.Unverified*100/out.WithEdits >= uiVerifyPercent {
		out.Items = append(out.Items, uiWorkflowItem{Kind: "verify",
			Title:  uiItoa(out.Unverified) + " of " + uiItoa(out.WithEdits) + " sessions that changed files never ran a check afterwards",
			Detail: "Agents that say they are done without checking are the most common failure in the research. A hook can run your test command when the agent finishes a turn and send a failure back to it. Replace the command with your own; paste this into your Claude Code settings. Cully does not change your settings.",
			Where:  "~/.claude/settings.json",
			Snippet: `{
  "hooks": {
    "Stop": [
      { "hooks": [ { "type": "command", "command": "sh -c 'make test >&2 || exit 2'" } ] }
    ]
  }
}`})
	}
	return out
}

func (s *uiServer) workflowAdviceGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.workflowAdvice())
}

type uiWorkflowRules struct {
	Missing []string `json:"missing"` // habits from your prompts that no instruction file mentions
	Covered int      `json:"covered"` // habits an instruction file already states
	Note    string   `json:"note"`
}

// uiCovers says an instruction file already states a habit: most of its meaningful words appear.
func uiCovers(text, habit string) bool {
	words := regexp.MustCompile(`[a-z0-9]{4,}`).FindAllString(strings.ToLower(habit), -1)
	if len(words) == 0 {
		return false
	}
	text = strings.ToLower(text)
	hit := 0
	for _, w := range words {
		if strings.Contains(text, w) {
			hit++
		}
	}
	return hit*10 >= len(words)*6
}

// workflowRules finds habits in the person's own prompts (the same vetted, bounded list the rules interview
// uses) and drops the ones an instruction file already covers. It asks the advisor once and changes nothing.
func (m *uiManager) workflowRules() uiWorkflowRules {
	habits, note := newSetupEngine(m).learnHabits(0)
	out := uiWorkflowRules{Missing: []string{}, Note: strings.TrimSpace(note)}
	if len(habits) == 0 {
		return out
	}
	var text strings.Builder
	for _, f := range m.workflowAdvice().Files {
		var path string
		switch {
		case f.Scope == "yours" && f.Agent == "claude":
			path = filepath.Join(ConfigDir(), f.Name)
		case f.Scope == "yours":
			path = filepath.Join(uiCodexHome(), f.Name)
		}
		if path != "" {
			text.WriteString(readCapped(path))
			text.WriteByte('\n')
		}
	}
	for _, h := range habits {
		if uiCovers(text.String(), h) {
			out.Covered++
		} else {
			out.Missing = append(out.Missing, h)
		}
	}
	out.Note = strings.TrimSpace(out.Note + " " + uiItoa(len(out.Missing)) + " not in your instruction files yet.")
	return out
}

func (s *uiServer) workflowRulesPost(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.workflowRules())
}
