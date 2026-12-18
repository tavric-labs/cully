package cully

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// A task that continues in the same folder must accept the rules file Cully wrote itself,
// and must not list it in info/exclude twice.
func TestCursorDenyRulesTwiceInSameFolder(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Skip(string(out))
	}
	deny := []string{"Bash(git push:*)"}
	if _, ok := uiCursorDenyRules(dir, deny); !ok {
		t.Fatal("first call refused")
	}
	if note, ok := uiCursorDenyRules(dir, deny); !ok {
		t.Fatalf("second call in the same folder refused: %s", note)
	}
	ex, _ := os.ReadFile(dir + "/.git/info/exclude")
	if n := strings.Count(string(ex), ".cursor/cli.json"); n != 1 {
		t.Fatalf("exclude lists the file %d times", n)
	}
}
