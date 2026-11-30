package cully

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	uiDiffMax      = 400_000
	uiUntrackedMax = 100_000 // bytes shown per untracked file
	uiUntrackedN   = 30      // untracked files shown with content
)

// uiReadGit runs one read-only git command in a task's worktree for the page (diff, summary). The task
// can write that worktree's git configuration, so the command runs with the same guards the checkpoint
// code uses: no file-system monitor, no hooks, no external diff program and every filter driver replaced
// by a pass-through. Otherwise reading a change could run a command the task planted.
func uiReadGit(dir string, args ...string) string {
	env := append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	pre := append([]string{"-C", dir, "-c", "core.quotepath=off"}, uiGitSafe(dir, env)...)
	cmd := exec.Command("git", append(pre, args...)...)
	cmd.Env = env
	out, _ := cmd.Output()
	return string(out)
}

// diff returns the agent's whole change against the commit its worktree
// started from: committed and uncommitted edits together, plus untracked
// files by name. Reviewing only the last turn can miss earlier edits.
func (a *uiAgent) diff() string {
	a.mu.Lock()
	base := a.base
	a.mu.Unlock()
	if base == "" {
		return "No worktree yet."
	}
	git := func(args ...string) string { return uiReadGit(a.worktree, args...) }
	var b strings.Builder
	if stat := strings.TrimSpace(git("diff", "--no-ext-diff", "--no-textconv", "--stat", base)); stat != "" {
		b.WriteString(stat + "\n\n")
	}
	b.WriteString(git("diff", "--no-ext-diff", "--no-textconv", base))
	// -z: names with non-ASCII or special characters come back whole, not quoted and escaped, so each
	// can be opened and diffed below.
	if untracked := strings.Trim(git("ls-files", "-z", "--others", "--exclude-standard"), "\x00"); untracked != "" {
		names := strings.Split(untracked, "\x00")
		b.WriteString("\nUntracked files:\n" + strings.Join(names, "\n") + "\n")
		for i, name := range names {
			if i >= uiUntrackedN {
				fmt.Fprintf(&b, "\n… %d more untracked files not shown\n", len(names)-i)
				break
			}
			if info, err := os.Lstat(filepath.Join(a.worktree, name)); err == nil && info.Mode().IsRegular() && info.Size() > uiUntrackedMax {
				fmt.Fprintf(&b, "\n%s: %d bytes, too large to show\n", name, info.Size())
				continue
			}
			// --no-index diffs against /dev/null without touching the index;
			// it exits 1 when the file differs, which is the normal case.
			b.WriteString("\n" + git("diff", "--no-ext-diff", "--no-textconv", "--no-index", "--", "/dev/null", name))
		}
	}
	out := b.String()
	if strings.TrimSpace(out) == "" {
		return "No changes yet."
	}
	if len(out) > uiDiffMax {
		out = out[:uiDiffMax] + "\n… diff truncated"
	}
	return out
}
