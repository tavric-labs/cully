package cully

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Suggestions for a project's AGENTS.md (or CLAUDE.md), made without a model from the file and the project
// itself. They follow what the studies of these files found, and say so on each card:
//
//   - Evaluating AGENTS.md (arXiv 2602.11988): context files did not generally raise task success and raised
//     cost by over 20%; agents follow the instructions closely, so every line costs work; project overviews
//     did not help agents find the right files; the commands and tools they name do get used; files that only
//     repeat the README added nothing. The authors advise only what is not already in the repository.
//   - How Many Instructions Can LLMs Follow at Once? (arXiv 2507.11538) and When Instructions Multiply
//     (arXiv 2509.21051): compliance falls as the number of instructions grows, and earlier ones are favoured.
//   - Large Language Models Cannot Self-Correct Reasoning Yet (arXiv 2310.01798): a model checking its own work
//     with no outside signal often does not improve it, so name the command that checks it.
//
// Cully reads the file, the README and the project's own build files here, and changes none of them: it shows
// text to paste.

const (
	uiAgentsMDMaxBytes     = 256 << 10
	uiAgentsMDManyRules    = 40
	uiAgentsMDREADMEShare  = 50 // percent of the file's lines that also appear in the README
	uiAgentsMDLongLines    = 150
	uiAgentsMDMinLineWords = 4
)

var (
	uiAgentsMDOverviewHead = regexp.MustCompile(`(?im)^#{1,4}\s*(project\s+)?(overview|structure|architecture|layout|directory|directories|repo(sitory)?\s+(map|layout|structure)|file\s+(tree|structure)|about)\b.*$`)
	uiAgentsMDTreeBlock    = regexp.MustCompile("(?s)```[a-z]*\\n(?:[^`]*?(?:├──|└──|│  )[^`]*?)```")
	uiAgentsMDCommandHint  = regexp.MustCompile("(?i)`[^`\\n]*\\b(test|vet|lint|check|verify|build|pytest|tox|ruff|eslint|golangci-lint|tsc|mypy|clippy)\\b[^`\\n]*`")
	uiAgentsMDRuleLine     = regexp.MustCompile(`(?m)^\s*(?:[-*]|\d+\.)\s+\S`)
	uiAgentsMDWord         = regexp.MustCompile(`[a-z0-9]{3,}`)
)

// uiProjectChecks lists the commands the project itself says run its checks, best first. It reads only the
// build files, never runs anything.
func uiProjectChecks(dir string) (verify string, build string) {
	has := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	if b, err := os.ReadFile(filepath.Join(dir, "Makefile")); err == nil {
		targets := map[string]bool{}
		for _, m := range regexp.MustCompile(`(?m)^([a-zA-Z][a-zA-Z0-9_-]*):`).FindAllStringSubmatch(string(b), -1) {
			targets[m[1]] = true
		}
		for _, t := range []string{"check", "verify", "ci", "test"} {
			if targets[t] {
				verify = "make " + t
				break
			}
		}
		if targets["build"] {
			build = "make build"
		}
	}
	switch {
	case has("go.mod"):
		if verify == "" {
			verify = "go vet ./... && go test ./..."
		}
		if build == "" {
			build = "go build ./..."
		}
	case has("package.json"):
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if b, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil && json.Unmarshal(b, &pkg) == nil {
			runner := "npm run"
			if has("pnpm-lock.yaml") {
				runner = "pnpm run"
			} else if has("yarn.lock") {
				runner = "yarn"
			}
			if verify == "" {
				for _, s := range []string{"check", "test", "lint"} {
					if _, ok := pkg.Scripts[s]; ok {
						verify = runner + " " + s
						break
					}
				}
			}
			if _, ok := pkg.Scripts["build"]; ok && build == "" {
				build = runner + " build"
			}
		}
	case has("Cargo.toml"):
		if verify == "" {
			verify = "cargo clippy && cargo test"
		}
		if build == "" {
			build = "cargo build"
		}
	case has("pyproject.toml") || has("pytest.ini") || has("tox.ini") || has("setup.cfg"):
		if verify == "" {
			verify = "pytest -q"
		}
	}
	return verify, build
}

func uiAgentsMDLines(text string) map[string]bool {
	out := map[string]bool{}
	for _, l := range strings.Split(strings.ToLower(text), "\n") {
		l = strings.TrimSpace(strings.Trim(l, "-*#> \t"))
		if w := uiAgentsMDWord.FindAllString(l, -1); len(w) >= uiAgentsMDMinLineWords {
			out[strings.Join(w, " ")] = true
		}
	}
	return out
}

// uiAgentsMDREADMEOverlap is the percent of the file's meaningful lines whose words also form a line in the README.
func uiAgentsMDREADMEOverlap(file, readme string) int {
	f, r := uiAgentsMDLines(file), uiAgentsMDLines(readme)
	if len(f) < 5 || len(r) == 0 {
		return 0
	}
	same := 0
	for l := range f {
		if r[l] {
			same++
		}
	}
	return same * 100 / len(f)
}

func uiReadCapped(path string) (string, bool) {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() || st.Size() > uiAgentsMDMaxBytes {
		return "", false
	}
	b, err := os.ReadFile(path)
	return string(b), err == nil
}

// agentsMDAdvice looks at one project folder's instruction file and says what the research would change.
// Every item carries text to paste or a plain description; nothing is written.
func agentsMDAdvice(dir string) []uiWorkflowItem {
	items := []uiWorkflowItem{}
	if dir == "" || !filepath.IsAbs(dir) {
		return items
	}
	name, text, found := "AGENTS.md", "", false
	for _, n := range []string{"AGENTS.md", "CLAUDE.md"} {
		if t, ok := uiReadCapped(filepath.Join(dir, n)); ok {
			name, text, found = n, t, true
			break
		}
	}
	base := filepath.Base(dir)
	where := filepath.Join(dir, name)
	verify, build := uiProjectChecks(dir)
	item := func(title, detail, snippet string) uiWorkflowItem {
		return uiWorkflowItem{Kind: "agentsmd", Title: title, Detail: detail, Snippet: snippet, Where: where, Folder: dir}
	}
	commands := func() string {
		var b strings.Builder
		b.WriteString("## Commands\n")
		if build != "" {
			b.WriteString("- Build: `" + build + "`\n")
		}
		if verify != "" {
			b.WriteString("- Before you say you are done, run `" + verify + "` and fix what it reports.\n")
		}
		return b.String()
	}
	if !found {
		if verify == "" && build == "" {
			return items
		}
		return append(items, item("Add a short AGENTS.md to "+base,
			"Agents follow the commands a context file names, and the studies found overviews of the project do not help. Start with the commands only; add a line later each time you have to correct the agent on something it could not learn from the code. Paste this into a new AGENTS.md at the project root.", commands()))
	}
	if verify != "" && !uiAgentsMDCommandHint.MatchString(text) {
		items = append(items, item(name+" in "+base+" names no command that checks the work",
			"A model checking its own work with nothing outside it often does not improve it (arXiv 2310.01798); a test, build or lint command is the outside signal, and agents run the commands a file names. Add one line saying which command must pass before the agent finishes.",
			"- Before you say you are done, run `"+verify+"` and fix what it reports."))
	}
	if uiAgentsMDOverviewHead.MatchString(text) || uiAgentsMDTreeBlock.MatchString(text) {
		items = append(items, item(name+" in "+base+" describes the project's structure",
			"In the study of 138 tasks across repositories with developer-written files, project overviews and directory tours did not help agents reach the right files sooner, while the file still cost extra steps (arXiv 2602.11988). Keep what the agent cannot see in the code, such as a rule or a tool it would not guess, and cut the tour.", ""))
	}
	if readme, ok := uiReadCapped(filepath.Join(dir, "README.md")); ok {
		if p := uiAgentsMDREADMEOverlap(text, readme); p >= uiAgentsMDREADMEShare {
			items = append(items, item(name+" in "+base+" mostly repeats the README",
				uiItoa(p)+"% of its lines also appear in README.md. Agents read the README anyway, and the study found files that only repeat existing documentation added cost without raising success (arXiv 2602.11988). Keep only what the README does not say.", ""))
		}
	}
	rules := len(uiAgentsMDRuleLine.FindAllString(text, -1))
	lines := strings.Count(text, "\n") + 1
	if rules > uiAgentsMDManyRules || lines > uiAgentsMDLongLines {
		items = append(items, item(name+" in "+base+" has "+uiItoa(rules)+" list items over "+uiItoa(lines)+" lines",
			"Models follow fewer of the rules as the number grows, and favour the ones listed first (arXiv 2507.11538, 2509.21051); the AGENTS.md study found agents follow the file closely, so each rule adds work. Put your strongest five first and remove any a test or linter already enforces.", ""))
	}
	return items
}
