package cully

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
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

// Executable eval checks.
//
// A check a model wrote is text, and text must never become a command. So a check runs only when it has one of
// four fixed shapes that Cully parses itself, never a shell line:
//
//	file exists: PATH
//	file contains: PATH | TEXT
//	file not contains: PATH | TEXT
//	command passes: COMMAND
//
// The first three are done by Cully reading a file inside the eval's worktree (relative path, no "..", symlinks
// resolved and checked to stay inside, read capped). The fourth runs a command only when it is one of the folder's
// own recorded check commands (go test, a package.json script, a Makefile target) and the user has approved that
// exact string for that folder. It runs by argv with no shell, so a pipe, redirect or substitution is just text,
// with a time limit and a cap on the output kept. An approval is a visible record that can be revoked.

const (
	uiCheckReadMax   = 1 << 20         // bytes of a file looked at
	uiCheckOutMax    = 16 << 10        // bytes of command output kept
	uiCheckCmdLimit  = 5 * time.Minute // time one command may take
	uiCheckPathMax   = 240
	uiCheckTextMax   = 200
	uiCheckCmdMax    = 120
	uiCheckKindFile  = "file exists"
	uiCheckKindHas   = "file contains"
	uiCheckKindNot   = "file not contains"
	uiCheckKindCmd   = "command passes"
	uiCheckSkipNoOK  = "not approved"
	uiCheckSkipBadFm = "not an allowed form"
)

type uiExecCheck struct {
	Kind string
	Path string
	Text string
	Argv []string
}

// uiCheckResult is what one executable check did.
type uiCheckResult struct {
	Check   string `json:"check"`
	Kind    string `json:"kind"`
	Status  string `json:"status"` // pass, fail, skipped
	Detail  string `json:"detail,omitempty"`
	Seconds int    `json:"seconds,omitempty"`
}

var uiCheckArg = regexp.MustCompile(`^[A-Za-z0-9_./:=@%+,-]{1,80}$`)

// uiCheckRelPath returns a cleaned relative path, or an error. It only judges the words; the file system guard
// in uiCheckResolve is the one that stops a symlink.
func uiCheckRelPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, "`\"'")
	if p == "" || len(p) > uiCheckPathMax {
		return "", errors.New("the path is empty or too long")
	}
	if strings.ContainsAny(p, "\x00\n\r\\") || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") || strings.Contains(p, "://") || (len(p) > 1 && p[1] == ':') {
		return "", errors.New("the path must be relative to the folder")
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return "", errors.New("the path may not leave the folder")
		}
	}
	c := filepath.ToSlash(filepath.Clean(p))
	if c == "." || strings.HasPrefix(c, "../") {
		return "", errors.New("the path must name a file inside the folder")
	}
	return c, nil
}

// uiCheckArgv splits a command into words and refuses anything that is not plain words.
func uiCheckArgv(s string) ([]string, error) {
	s = strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "`"))
	if s == "" || len(s) > uiCheckCmdMax {
		return nil, errors.New("the command is empty or too long")
	}
	if strings.ContainsAny(s, "\n\r\t\x00") {
		return nil, errors.New("a command is one line of plain words")
	}
	argv := strings.Fields(s)
	if len(argv) > 6 {
		return nil, errors.New("a command has at most 6 words")
	}
	for _, a := range argv {
		if !uiCheckArg.MatchString(a) {
			return nil, errors.New("a word in the command is not plain text")
		}
	}
	switch argv[0] {
	case "go", "npm", "make":
	default:
		return nil, errors.New(argv[0] + " is not one of go, npm or make")
	}
	return argv, nil
}

// uiParseCheck reads a check written in one of the fixed forms. ok is false for any other text (it is then judged
// by the model as before). err explains a check that has the form but a hostile or malformed part.
func uiParseCheck(s string) (uiExecCheck, bool, error) {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	for _, kind := range []string{uiCheckKindNot, uiCheckKindHas, uiCheckKindCmd, uiCheckKindFile} {
		if !strings.HasPrefix(low, kind+":") {
			continue
		}
		rest := strings.TrimSpace(s[len(kind)+1:])
		c := uiExecCheck{Kind: kind}
		switch kind {
		case uiCheckKindFile:
			p, err := uiCheckRelPath(rest)
			if err != nil {
				return c, true, err
			}
			c.Path = p
		case uiCheckKindHas, uiCheckKindNot:
			path, text, found := strings.Cut(rest, "|")
			if !found {
				return c, true, errors.New("write it as: " + kind + ": path | text")
			}
			p, err := uiCheckRelPath(path)
			if err != nil {
				return c, true, err
			}
			text = strings.TrimSpace(text)
			if text == "" || len(text) > uiCheckTextMax || strings.ContainsAny(text, "\x00\n\r") {
				return c, true, errors.New("the text is empty, too long or has a line break")
			}
			c.Path, c.Text = p, text
		case uiCheckKindCmd:
			argv, err := uiCheckArgv(rest)
			if err != nil {
				return c, true, err
			}
			c.Argv = argv
		}
		return c, true, nil
	}
	return uiExecCheck{}, false, nil
}

// uiCheckResolve returns the real path of rel inside root, refusing a path that resolves outside it. A path that
// does not exist yet is reported by exists=false, still checked through its nearest existing parent.
func uiCheckResolve(root, rel string) (real string, exists bool, err error) {
	rr, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false, errors.New("the worktree is gone")
	}
	full := filepath.Join(rr, filepath.FromSlash(rel))
	inside := func(p string) bool { return p == rr || strings.HasPrefix(p, rr+string(filepath.Separator)) }
	if !inside(full) {
		return "", false, errors.New("the path leaves the folder")
	}
	real, err = filepath.EvalSymlinks(full)
	if err == nil {
		if !inside(real) {
			return "", false, errors.New("the path leads outside the folder through a link")
		}
		return real, true, nil
	}
	if !os.IsNotExist(err) {
		return "", false, errors.New("the path could not be read")
	}
	// A missing file: a dangling link must not slip out either.
	if li, lerr := os.Lstat(full); lerr == nil && li.Mode()&os.ModeSymlink != 0 {
		return "", false, errors.New("the path is a link that leads nowhere inside the folder")
	}
	for p := filepath.Dir(full); inside(p); p = filepath.Dir(p) {
		if rp, e := filepath.EvalSymlinks(p); e == nil {
			if !inside(rp) {
				return "", false, errors.New("the path leads outside the folder through a link")
			}
			break
		}
		if p == rr {
			break
		}
	}
	return full, false, nil
}

// uiCheckApprovals

type uiEvalCmdApproval struct {
	ID      string    `json:"id"`
	Cwd     string    `json:"cwd"`
	Command string    `json:"command"`
	At      time.Time `json:"at"`
}

func uiEvalCmdKey(cwd, command string) string {
	h := sha256.Sum256([]byte(cwd + "\x00" + command))
	return hex.EncodeToString(h[:8])
}

func uiEvalCmdApproved(cwd, command string) bool {
	var a uiEvalCmdApproval
	return uiDB().get("evalcmd", uiEvalCmdKey(cwd, command), &a) && a.Cwd == cwd && a.Command == command
}

func uiEvalCmdApprovals() []uiEvalCmdApproval {
	out := []uiEvalCmdApproval{}
	for _, raw := range uiDB().all("evalcmd") {
		var a uiEvalCmdApproval
		if json.Unmarshal(raw, &a) == nil && a.ID != "" {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

var uiMakeTarget = regexp.MustCompile(`(?m)^([a-z][a-z0-9_-]*)\s*:`)

// uiEvalRepoCommands lists the check commands a folder itself records: go test and vet when there is a go.mod,
// test-like scripts of package.json, test-like Makefile targets. It reads those files and runs nothing.
func uiEvalRepoCommands(dir string) []string {
	var out []string
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
		out = append(out, "go test ./...", "go vet ./...", "go build ./...")
	}
	want := map[string]bool{"test": true, "lint": true, "build": true, "check": true, "typecheck": true, "vet": true}
	if b, err := uiCheckReadSmall(filepath.Join(dir, "package.json")); err == nil {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(b, &pkg) == nil {
			var names []string
			for k := range pkg.Scripts {
				if want[k] {
					names = append(names, k)
				}
			}
			sort.Strings(names)
			for _, k := range names {
				if k == "test" {
					out = append(out, "npm test")
				} else {
					out = append(out, "npm run "+k)
				}
			}
		}
	}
	if b, err := uiCheckReadSmall(filepath.Join(dir, "Makefile")); err == nil {
		seen := map[string]bool{}
		for _, m := range uiMakeTarget.FindAllStringSubmatch(string(b), -1) {
			if want[m[1]] && !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, "make "+m[1])
			}
		}
	}
	return out
}

func uiCheckReadSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, uiCheckReadMax))
}

// uiEvalCmdRecorded reports whether the command is one the folder records now.
func uiEvalCmdRecorded(dir, command string) bool {
	for _, c := range uiEvalRepoCommands(dir) {
		if c == command {
			return true
		}
	}
	return false
}

// uiCheckDefinitionSame guards an npm or make command against the run having changed what the command means.
// Every file that can change it must equal the one in the folder the case came from, or the check is skipped and
// a judge covers it instead:
//   - npm: package.json, a project .npmrc (it can name another script shell or run a script on load), and the
//     tools npm puts on the path (node_modules/.bin), which may not contain one the folder does not have.
//   - make: Makefile and every file it includes. GNU make reads GNUmakefile, then makefile, before Makefile, so a
//     run could plant one; uiCheckRun also passes -f Makefile so those are never read, and a differing one is
//     refused here as well so the reason is plain.
func uiCheckDefinitionSame(src, wt string, argv []string) error {
	switch argv[0] {
	case "npm":
		if err := uiCheckSameFile(src, wt, "package.json", true); err != nil {
			return err
		}
		if err := uiCheckSameFile(src, wt, ".npmrc", false); err != nil {
			return err
		}
		return uiCheckBinsFromSource(src, wt)
	case "make":
		if err := uiCheckSameFile(src, wt, "Makefile", true); err != nil {
			return err
		}
		for _, f := range []string{"GNUmakefile", "makefile"} {
			if err := uiCheckSameFile(src, wt, f, false); err != nil {
				return err
			}
		}
		return uiCheckMakeIncludesSame(src, wt, "Makefile", 0, map[string]bool{})
	}
	return nil
}

// uiCheckSameFile says an error when rel differs between the folder and the worktree. A file that is missing from
// both is the same, unless mustExist. A file that fills the whole read limit is refused: only its start was
// compared, so a change after that point would go unseen.
func uiCheckSameFile(src, wt, rel string, mustExist bool) error {
	a, e1 := uiCheckReadSmall(filepath.Join(src, rel))
	b, e2 := uiCheckReadSmall(filepath.Join(wt, rel))
	if !mustExist && os.IsNotExist(e1) && os.IsNotExist(e2) {
		return nil
	}
	if e1 != nil || e2 != nil || !bytes.Equal(a, b) {
		return errors.New(rel + " was changed by the run, so the approved command no longer means what you approved")
	}
	if len(a) >= uiCheckReadMax {
		return errors.New(rel + " is too large to compare with the approved copy")
	}
	return nil
}

// uiCheckBinsFromSource refuses a worktree that has a node_modules of its own. npm puts node_modules/.bin first on
// the path, so a script such as "jest" would run whatever the run left there, and the packages those tools load
// live in the same folder. The only worktree node_modules it accepts is a link to the folder's own, which the run
// cannot have changed without changing the folder.
func uiCheckBinsFromSource(src, wt string) error {
	nm := filepath.Join(wt, "node_modules")
	fi, err := os.Lstat(nm)
	if err != nil {
		return nil // none: npm uses the tools on the system path
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		a, e1 := filepath.EvalSymlinks(nm)
		b, e2 := filepath.EvalSymlinks(filepath.Join(src, "node_modules"))
		if e1 == nil && e2 == nil && a == b {
			return nil
		}
	}
	return errors.New("the run has its own node_modules, so the approved command could run tools you never approved")
}

// uiMakeLines is a makefile's logical lines: a line that ends in a backslash continues on the next one, as make
// reads it, so an include split across lines is seen whole.
func uiMakeLines(text string) []string {
	var out []string
	var cur strings.Builder
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.HasSuffix(raw, "\\") {
			cur.WriteString(strings.TrimSuffix(raw, "\\"))
			cur.WriteByte(' ')
			continue
		}
		cur.WriteString(raw)
		out = append(out, cur.String())
		cur.Reset()
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// uiMakeIncludeDepth is how many levels of included makefiles are followed. Reaching it refuses the check: a
// chain that deep is not one that was looked at all the way down.
const uiMakeIncludeDepth = 6

// uiCheckMakeIncludesSame follows the include, -include, sinclude, load and -load lines of a makefile and
// requires every file they name to be the same in the worktree, all the way down. It fails closed: a name that
// holds a variable, a pattern, an absolute path or a parent directory, an include made through $(eval ...), a
// chain past the depth limit and a file too large to compare cannot be checked, so each is refused and a judge
// covers the check instead.
func uiCheckMakeIncludesSame(src, wt, rel string, depth int, seen map[string]bool) error {
	if seen[rel] {
		return nil
	}
	if depth > uiMakeIncludeDepth {
		return errors.New("Makefile includes are nested too deeply to check against the approved copy")
	}
	seen[rel] = true
	text, err := uiCheckReadSmall(filepath.Join(src, rel))
	if err != nil {
		return nil // not in the folder; uiCheckSameFile already refused one the run added
	}
	if len(text) >= uiCheckReadMax {
		return errors.New(rel + " is too large to compare with the approved copy")
	}
	// $(eval ...) turns any text, built from anything, into makefile syntax, so whatever else is on the line it
	// can add an include or a load that no line-by-line reading would see.
	// Guile can do the same through gmk-eval, so $(guile ...) is refused with it.
	if low := string(text); strings.Contains(low, "$(eval") || strings.Contains(low, "${eval") ||
		strings.Contains(low, "$(guile") || strings.Contains(low, "${guile") || strings.Contains(low, "gmk-eval") {
		return errors.New("Makefile builds makefile text with eval or guile, which cannot be checked against the approved copy")
	}
	defining := 0
	for _, line := range uiMakeLines(string(text)) {
		l := strings.TrimSpace(line)
		if l == "define" || strings.HasPrefix(l, "define ") || strings.HasPrefix(l, "define\t") {
			defining++
			continue
		}
		if l == "endef" || strings.HasPrefix(l, "endef ") || strings.HasPrefix(l, "endef\t") {
			if defining > 0 {
				defining--
			}
			continue
		}
		var rest string
		isLoad := false
		switch {
		case strings.HasPrefix(l, "include "), strings.HasPrefix(l, "include\t"):
			rest = l[len("include"):]
		case strings.HasPrefix(l, "-include "), strings.HasPrefix(l, "-include\t"):
			rest = l[len("-include"):]
		case strings.HasPrefix(l, "sinclude "), strings.HasPrefix(l, "sinclude\t"):
			rest = l[len("sinclude"):]
		case strings.HasPrefix(l, "load "), strings.HasPrefix(l, "load\t"):
			rest, isLoad = l[len("load"):], true // a shared object make loads and runs
		case strings.HasPrefix(l, "-load "), strings.HasPrefix(l, "-load\t"):
			rest, isLoad = l[len("-load"):], true
		default:
			// a function call that mentions include or load is not a line the walk above can follow
			if (strings.Contains(l, "include") || strings.Contains(l, "load")) && (strings.Contains(l, "$(call") || strings.Contains(l, "${call") || strings.Contains(l, "eval")) {
				return errors.New("Makefile includes a file through a function, which cannot be checked against the approved copy")
			}
			continue
		}
		if defining > 0 {
			// text in a define block is expanded wherever the variable is used, so it is not one fixed line
			return errors.New("Makefile holds an include or load inside a define block, which cannot be checked against the approved copy")
		}
		if i := strings.Index(rest, "#"); i >= 0 {
			rest = rest[:i]
		}
		for _, name := range strings.Fields(rest) {
			if isLoad {
				if i := strings.Index(name, "("); i >= 0 {
					name = name[:i] // load file(symbol): the file is the part before the symbol
				}
			}
			if name == "" || strings.ContainsAny(name, "$*?[]~%()") || filepath.IsAbs(name) || strings.Contains(name, "..") {
				return errors.New("Makefile includes " + name + ", which cannot be checked against the approved copy")
			}
			clean := filepath.Clean(name)
			if err := uiCheckSameFile(src, wt, clean, false); err != nil {
				return err
			}
			if isLoad {
				// make may add the platform's suffix to a load name, so the file with it is held to the same rule
				if err := uiCheckSameFile(src, wt, clean+".so", false); err != nil {
					return err
				}
			}
			if isLoad {
				continue // a shared object is compared, not read as a makefile
			}
			if err := uiCheckMakeIncludesSame(src, wt, clean, depth+1, seen); err != nil {
				return err
			}
		}
	}
	return nil
}

// A note on what this does not cover. A check such as "make test" or "npm test" runs the folder's own recipe, and
// the recipe runs the code the agent wrote (go test compiles it, a test script imports it). That is what an eval
// is for, and it is the same code the agent's own loop runs; this guard keeps the approved command's meaning fixed,
// it does not sandbox the code under test.

type uiCapWriter struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (w *uiCapWriter) Write(p []byte) (int, error) {
	if room := w.max - w.buf.Len(); room > 0 {
		if len(p) > room {
			w.buf.Write(p[:room])
			w.over = true
		} else {
			w.buf.Write(p)
		}
	} else {
		w.over = true
	}
	return len(p), nil // never block or fail the program for talking too much
}

// uiCheckRun executes one parsed check in worktree wt. src is the folder the case came from, where an approval
// and a recorded command are looked up.
func uiCheckRun(c uiExecCheck, src, wt, text string, timeout time.Duration) uiCheckResult {
	res := uiCheckResult{Check: text, Kind: c.Kind}
	start := time.Now()
	defer func() { res.Seconds = int(time.Since(start).Seconds()) }()
	switch c.Kind {
	case uiCheckKindFile:
		_, ok, err := uiCheckResolve(wt, c.Path)
		switch {
		case err != nil:
			res.Status, res.Detail = "fail", err.Error()
		case ok:
			res.Status, res.Detail = "pass", c.Path+" exists"
		default:
			res.Status, res.Detail = "fail", c.Path+" does not exist"
		}
	case uiCheckKindHas, uiCheckKindNot:
		real, ok, err := uiCheckResolve(wt, c.Path)
		if err != nil {
			res.Status, res.Detail = "fail", err.Error()
			return res
		}
		if !ok {
			res.Status, res.Detail = "fail", c.Path+" does not exist"
			return res
		}
		if st, e := os.Stat(real); e != nil || !st.Mode().IsRegular() {
			res.Status, res.Detail = "fail", c.Path+" is not a regular file"
			return res
		}
		b, e := uiCheckReadSmall(real)
		if e != nil {
			res.Status, res.Detail = "fail", "could not read "+c.Path
			return res
		}
		has := bytes.Contains(b, []byte(c.Text))
		if has == (c.Kind == uiCheckKindHas) {
			res.Status, res.Detail = "pass", c.Path+map[bool]string{true: " contains the text", false: " does not contain the text"}[has]
		} else {
			res.Status, res.Detail = "fail", c.Path+map[bool]string{true: " contains the text", false: " does not contain the text"}[has]
		}
	case uiCheckKindCmd:
		command := strings.Join(c.Argv, " ")
		if !uiEvalCmdApproved(src, command) {
			res.Status, res.Detail = "skipped", "Command "+uiCheckSkipNoOK+" for this folder; a judge covers this check instead."
			return res
		}
		if !uiEvalCmdRecorded(src, command) {
			res.Status, res.Detail = "skipped", "This folder no longer records that command; a judge covers this check instead."
			return res
		}
		if err := uiCheckDefinitionSame(src, wt, c.Argv); err != nil {
			res.Status, res.Detail = "skipped", err.Error()+". A judge covers this check instead."
			return res
		}
		bin, err := exec.LookPath(c.Argv[0])
		if err != nil {
			res.Status, res.Detail = "skipped", c.Argv[0]+" is not installed here."
			return res
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		args := c.Argv[1:]
		if c.Argv[0] == "make" {
			// Name the makefile outright: make would otherwise read a GNUmakefile or makefile the run planted.
			args = append([]string{"-f", "Makefile"}, args...)
		}
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = wt
		cmd.Env = uiAgentEnv("") // no server secrets reach a check the run could influence
		cmd.Stdin = nil
		out := &uiCapWriter{max: uiCheckOutMax}
		cmd.Stdout, cmd.Stderr = out, out
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = 2 * time.Second
		err = cmd.Run()
		tail := strings.TrimSpace(out.buf.String())
		if len(tail) > 600 {
			tail = "..." + tail[len(tail)-600:]
		}
		switch {
		case ctx.Err() != nil:
			res.Status, res.Detail = "fail", "timed out after "+timeout.String()
		case err != nil:
			res.Status, res.Detail = "fail", "`"+command+"` failed. "+uiClipWords(tail, 400)
		default:
			res.Status, res.Detail = "pass", "`"+command+"` passed"
		}
		if out.over && res.Status == "pass" {
			res.Detail += " (output over " + uiItoa(uiCheckOutMax>>10) + " KB was cut)"
		}
	}
	return res
}

// uiEvalRunChecks runs the executable checks among criteria. rest holds the checks a judge must still cover:
// text that is not in a fixed form, and checks that were skipped (an unapproved command).
func uiEvalRunChecks(criteria []string, src, wt string, timeout time.Duration) (results []uiCheckResult, rest []string) {
	for _, text := range criteria {
		c, isExec, err := uiParseCheck(text)
		switch {
		case !isExec:
			rest = append(rest, text)
		case err != nil:
			results = append(results, uiCheckResult{Check: text, Kind: "invalid", Status: "skipped", Detail: uiCheckSkipBadFm + ": " + err.Error()})
			rest = append(rest, text)
		default:
			r := uiCheckRun(c, src, wt, text, timeout)
			results = append(results, r)
			if r.Status == "skipped" {
				rest = append(rest, text)
			}
		}
	}
	return results, rest
}

// uiEvalChecksVerdict says what the executable results decide. Any failed check fails the run and the judge is
// not asked; when everything passed and nothing is left for a judge, the run passes. Otherwise the judge covers
// the rest and a pass stands only as far as the judge agrees.
func uiEvalChecksVerdict(results []uiCheckResult, rest []string) (status, reason string, decided bool) {
	pass, fail := 0, 0
	var failed []string
	for _, r := range results {
		switch r.Status {
		case "pass":
			pass++
		case "fail":
			fail++
			failed = append(failed, r.Check+" ("+r.Detail+")")
		}
	}
	switch {
	case fail > 0:
		return "fail", "Executable check failed: " + uiClipWords(strings.Join(failed, "; "), 280) + ". Cully ran it itself; the judge was not asked.", true
	case pass > 0 && len(rest) == 0:
		return "pass", "Executable: all " + uiItoa(pass) + " checks passed, run by Cully itself. The judge was not asked.", true
	}
	return "", "", false
}

// ---- making a judge-only check executable ----

var (
	uiSugExistsRe   = regexp.MustCompile("(?i)^(?:the )?(?:file )?[`\"']?([A-Za-z0-9_./-]+\\.[A-Za-z0-9]{1,6}|[A-Za-z0-9_-]+/[A-Za-z0-9_./-]+)[`\"']? (?:exists|is created|is present)\\.?$")
	uiSugExists2Re  = regexp.MustCompile("(?i)^(?:file|create|creates|created) [`\"']?([A-Za-z0-9_./-]+\\.[A-Za-z0-9]{1,6}|[A-Za-z0-9_-]+/[A-Za-z0-9_./-]+)[`\"']?(?: exists| is created)?\\.?$")
	uiSugContainsRe = regexp.MustCompile("(?i)^(?:the )?(?:file )?[`\"']?([A-Za-z0-9_./-]+\\.[A-Za-z0-9]{1,6})[`\"']? (contains|has|does not contain|no longer contains|doesn't contain) [`\"']([^`\"'\\n|]{1,120})[`\"']\\.?$")
	uiSugTicksRe    = regexp.MustCompile("`([^`\\n]{2,80})`")
)

// uiEvalSuggestCheck proposes the fixed form for a check written in words, when the words match one. It only
// suggests; the user applies it. cwd is the case's folder, where a command must be recorded.
func uiEvalSuggestCheck(text, cwd string) (string, bool) {
	text = strings.TrimSpace(text)
	if _, isExec, _ := uiParseCheck(text); isExec {
		return "", false
	}
	var cand string
	if m := uiSugExistsRe.FindStringSubmatch(text); m != nil {
		cand = uiCheckKindFile + ": " + m[1]
	} else if m := uiSugExists2Re.FindStringSubmatch(text); m != nil {
		cand = uiCheckKindFile + ": " + m[1]
	} else if m := uiSugContainsRe.FindStringSubmatch(text); m != nil {
		kind := uiCheckKindHas
		if strings.Contains(strings.ToLower(m[2]), "not") || strings.Contains(strings.ToLower(m[2]), "no longer") || strings.Contains(strings.ToLower(m[2]), "n't") {
			kind = uiCheckKindNot
		}
		cand = kind + ": " + m[1] + " | " + m[3]
	} else if cwd != "" {
		for _, m := range uiSugTicksRe.FindAllStringSubmatch(text, -1) {
			if uiEvalCmdRecorded(cwd, strings.TrimSpace(m[1])) {
				cand = uiCheckKindCmd + ": " + strings.TrimSpace(m[1])
				break
			}
		}
	}
	if cand == "" {
		return "", false
	}
	if _, isExec, err := uiParseCheck(cand); !isExec || err != nil {
		return "", false
	}
	return cand, true
}

// evalMakeCheckExecutable replaces check number idx of a session case with a fixed-form check that parses.
func (m *uiManager) evalMakeCheckExecutable(id string, idx int, check string) (uiEvalCase, error) {
	c, ok := m.evalCase(id)
	if !ok {
		return c, errors.New("no eval for this session")
	}
	if idx < 0 || idx >= len(c.Criteria) {
		return c, errors.New("no such check")
	}
	if _, isExec, err := uiParseCheck(check); !isExec || err != nil {
		if err == nil {
			err = errors.New("that is not one of the four executable forms")
		}
		return c, err
	}
	c.Criteria = append([]string(nil), c.Criteria...)
	c.Criteria[idx] = strings.TrimSpace(check)
	uiDB().put("eval", id, c)
	return c, nil
}

// ---- HTTP ----

type uiEvalCmdView struct {
	Folder   string          `json:"folder"`
	Commands []uiEvalCmdItem `json:"commands"`
}

type uiEvalCmdItem struct {
	Command  string    `json:"command"`
	Approved bool      `json:"approved"`
	At       time.Time `json:"at,omitempty"`
}

// evalCommandsGet lists, for every folder that has an eval, the commands it records and which are approved,
// plus approvals whose folder no longer records them (so they can still be revoked).
func (s *uiServer) evalCommandsGet(w http.ResponseWriter, r *http.Request) {
	byDir := map[string]*uiEvalCmdView{}
	order := []string{}
	add := func(dir string) *uiEvalCmdView {
		if v, ok := byDir[dir]; ok {
			return v
		}
		v := &uiEvalCmdView{Folder: dir, Commands: []uiEvalCmdItem{}}
		byDir[dir] = v
		order = append(order, dir)
		return v
	}
	for _, c := range s.m.listEvals() {
		if c.Cwd == "" {
			continue
		}
		if _, ok := byDir[c.Cwd]; !ok {
			v := add(c.Cwd)
			for _, cmd := range uiEvalRepoCommands(c.Cwd) {
				it := uiEvalCmdItem{Command: cmd}
				var a uiEvalCmdApproval
				if uiDB().get("evalcmd", uiEvalCmdKey(c.Cwd, cmd), &a) {
					it.Approved, it.At = true, a.At
				}
				v.Commands = append(v.Commands, it)
			}
		}
	}
	for _, a := range uiEvalCmdApprovals() {
		v := add(a.Cwd)
		found := false
		for _, it := range v.Commands {
			if it.Command == a.Command {
				found = true
			}
		}
		if !found {
			v.Commands = append(v.Commands, uiEvalCmdItem{Command: a.Command, Approved: true, At: a.At})
		}
	}
	out := []uiEvalCmdView{}
	for _, d := range order {
		out = append(out, *byDir[d])
	}
	uiJSON(w, http.StatusOK, out)
}

func (s *uiServer) evalCommandSet(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, rq *http.Request) {
		var body struct {
			Folder  string `json:"folder"`
			Command string `json:"command"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, rq.Body, 4096)).Decode(&body); err != nil {
			uiError(w, http.StatusBadRequest, "invalid request")
			return
		}
		cmd := strings.Join(strings.Fields(body.Command), " ")
		known := false
		for _, c := range s.m.listEvals() {
			if c.Cwd == body.Folder && body.Folder != "" {
				known = true
			}
		}
		if approve {
			if !known {
				uiError(w, http.StatusBadRequest, "that folder has no eval")
				return
			}
			if _, err := uiCheckArgv(cmd); err != nil {
				uiError(w, http.StatusBadRequest, err.Error())
				return
			}
			if !uiEvalCmdRecorded(body.Folder, cmd) {
				uiError(w, http.StatusBadRequest, "the folder does not record that command (go test, a package.json script or a Makefile target)")
				return
			}
			uiDB().put("evalcmd", uiEvalCmdKey(body.Folder, cmd), uiEvalCmdApproval{ID: uiEvalCmdKey(body.Folder, cmd), Cwd: body.Folder, Command: cmd, At: time.Now().UTC()})
		} else {
			uiDB().del("evalcmd", uiEvalCmdKey(body.Folder, cmd))
		}
		uiJSON(w, http.StatusOK, map[string]bool{"approved": approve})
	}
}

func (s *uiServer) evalCheckMake(w http.ResponseWriter, rq *http.Request) {
	var body struct {
		Index int    `json:"index"`
		Check string `json:"check"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, rq.Body, 4096)).Decode(&body); err != nil {
		uiError(w, http.StatusBadRequest, "invalid request")
		return
	}
	c, err := s.m.evalMakeCheckExecutable(rq.PathValue("id"), body.Index, body.Check)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, c)
}
