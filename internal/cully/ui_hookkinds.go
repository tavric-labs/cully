package cully

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The hook catalog. A hook is a command the agent's harness runs at a fixed moment. Cully only ever proposes
// kinds from this list, and builds each command itself: the model that reads sessions may choose a kind and
// write the reason, but never the command, the matcher or the argument.
//
//	check   Stop           run the project's check; a failure goes back to the agent, which keeps working
//	format  PostToolUse    run the project's formatter on each file the agent writes or edits
//	guard   PreToolUse     refuse a few shell commands that cannot be undone
//	context SessionStart   tell a new session how the project is checked, from the project's build files
const uiHookGuardSessions = 8

type uiHookKind struct {
	Kind, Event, Matcher, Label string
}

var uiHookKinds = map[string]uiHookKind{
	"check":   {"check", "Stop", "", "check the work"},
	"format":  {"format", "PostToolUse", "Edit|Write|MultiEdit", "format changed files"},
	"guard":   {"guard", "PreToolUse", "Bash", "block risky commands"},
	"context": {"context", "SessionStart", "", "tell sessions how to check"},
}

var uiHookFormatters = map[string]string{"gofmt": "gofmt", "prettier": "prettier", "ruff": "ruff format", "black": "black"}

// uiProjectFormatter names the formatter the project's own files ask for.
func uiProjectFormatter(dir string) string {
	read := func(n string) string { b, _ := os.ReadFile(filepath.Join(dir, n)); return string(b) }
	switch {
	case read("go.mod") != "":
		return "gofmt"
	case strings.Contains(read("package.json"), `"prettier"`):
		return "prettier"
	case strings.Contains(read("pyproject.toml"), "[tool.ruff"):
		return "ruff"
	case strings.Contains(read("pyproject.toml"), "[tool.black"):
		return "black"
	}
	return ""
}

// uiBuildHook makes the proposal for one kind in one folder, or reports that the folder does not suit it.
func uiBuildHook(folder, kind, why string) (uiHookSuggestion, bool) {
	k, ok := uiHookKinds[kind]
	exe, err := os.Executable()
	if !ok || err != nil || !filepath.IsAbs(folder) {
		return uiHookSuggestion{}, false
	}
	arg, label := "default", ""
	switch kind {
	case "check", "context":
		verify, _ := uiProjectChecks(folder)
		if !uiHookSafeVerify.MatchString(verify) {
			return uiHookSuggestion{}, false
		}
		if kind == "check" {
			arg, label = verify, verify
		} else {
			label = "a note of `" + verify + "`"
		}
	case "format":
		f := uiProjectFormatter(folder)
		if f == "" {
			return uiHookSuggestion{}, false
		}
		arg, label = f, f
	case "guard":
		label = "the risky-command list"
	}
	id := uiHookID(folder, k.Event)
	cmd := uiHookCommand(exe, kind, id, arg)
	return uiHookSuggestion{ID: id, Folder: folder, Kind: kind, Event: k.Event, Matcher: k.Matcher, Action: "add", Verify: label, Why: why,
		File: uiHookSettingsFile(folder), Command: cmd, Snippet: uiHookSnippet(k.Event, k.Matcher, cmd), State: "new", At: time.Now().UTC()}, true
}

// hookAllCandidates is the code-found proposals plus the advisor's, the advisor's reason replacing the plain one.
func (m *uiManager) hookAllCandidates() []uiHookSuggestion {
	out := m.hookCandidates()
	have := map[string]int{}
	for i, s := range out {
		have[s.ID] = i
	}
	for _, a := range m.hookAdviceGet().Items {
		s, ok := uiBuildHook(a.Folder, a.Kind, a.Why)
		if !ok {
			continue
		}
		if i, dup := have[s.ID]; dup {
			out[i].Why = a.Why
			continue
		}
		have[s.ID] = len(out)
		out = append(out, s)
	}
	return out
}

// The one command every added hook runs. Anything unexpected exits 0: a hook must never block work by accident.
type uiHookInput struct {
	StopHookActive bool   `json:"stop_hook_active"`
	Cwd            string `json:"cwd"`
	ToolInput      struct {
		FilePath string `json:"file_path"`
		Command  string `json:"command"`
	} `json:"tool_input"`
}

// RunHook runs one catalog hook: cully _internal hook-run KIND --id ID -- ARG.
func RunHook(stdin, stdout, stderr *os.File, kind, arg string) int {
	var in uiHookInput
	_ = json.NewDecoder(stdin).Decode(&in)
	switch kind {
	case "check":
		if in.StopHookActive || !uiHookSafeVerify.MatchString(arg) {
			return 0
		}
		return uiRunCheck(in.Cwd, arg, stderr)
	case "format":
		uiRunFormat(in, arg)
	case "guard":
		if why := uiGuardReason(in.ToolInput.Command); why != "" {
			fmt.Fprintln(stderr, "Blocked by a Cully hook: "+why+". If you really need this, ask the user to run it.")
			return 2
		}
	case "context":
		if verify, _ := uiProjectChecks(in.Cwd); in.Cwd != "" && uiHookSafeVerify.MatchString(verify) {
			fmt.Fprintln(stdout, "Check the work in this project with `"+verify+"` before you finish.")
		}
	}
	return 0
}

func uiRunCheck(cwd, verify string, stderr *os.File) int {
	cmd := exec.Command("sh", "-c", verify)
	if cwd != "" {
		cmd.Dir = cwd
	}
	done := make(chan struct{})
	var out []byte
	var err error
	go func() { out, err = cmd.CombinedOutput(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Minute):
		_ = cmd.Process.Kill()
		<-done
		fmt.Fprintln(stderr, "The check `"+verify+"` took more than 5 minutes and was stopped.")
		return 0
	}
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

var uiFormatExt = map[string]*regexp.Regexp{
	"gofmt":    regexp.MustCompile(`\.go$`),
	"prettier": regexp.MustCompile(`\.(jsx?|tsx?|json|css|html)$`),
	"ruff":     regexp.MustCompile(`\.py$`),
	"black":    regexp.MustCompile(`\.py$`),
}

// uiRunFormat formats the one file the agent just wrote, if it lies inside the project and the formatter exists.
func uiRunFormat(in uiHookInput, formatter string) {
	re := uiFormatExt[formatter]
	path := filepath.Clean(in.ToolInput.FilePath)
	if re == nil || !filepath.IsAbs(path) || !re.MatchString(path) || in.Cwd == "" {
		return
	}
	if rel, err := filepath.Rel(in.Cwd, path); err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
		return
	}
	var argv []string
	switch formatter {
	case "gofmt":
		argv = []string{"gofmt", "-w", path}
	case "prettier":
		argv = []string{"npx", "--no-install", "prettier", "--write", path}
	case "ruff":
		argv = []string{"ruff", "format", path}
	case "black":
		argv = []string{"black", "-q", path}
	}
	if _, err := exec.LookPath(argv[0]); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, argv[0], argv[1:]...)
	c.Dir = in.Cwd
	_ = c.Run()
}

var uiGuardPatterns = []struct {
	re  *regexp.Regexp
	why string
}{
	{regexp.MustCompile(`\brm\s+(-\S+\s+)*-\S*[rR]\S*\s+(-\S+\s+)*(/|~|\$HOME)(/?\*)?(\s|$)`), "it deletes the root or home folder"},
	{regexp.MustCompile(`\bgit\s+push\b.*\s(--force|-f)(\s|$)`), "it force-pushes and can overwrite other people's commits"},
	{regexp.MustCompile(`\b(curl|wget)\b[^|]*\|\s*(sudo\s+)?(ba|z)?sh\b`), "it runs a download without reading it"},
	{regexp.MustCompile(`\bchmod\s+-R\s+0?777\b`), "it makes a whole tree world-writable"},
}

func uiGuardReason(command string) string {
	for _, p := range uiGuardPatterns {
		if p.re.MatchString(command) {
			return p.why
		}
	}
	return ""
}
