package cully

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParsePorcelainZ(t *testing.T) {
	out := " M a.txt\x00R  new name.txt\x00old.txt\x00?? caf\xc3\xa9\x1b[31m.txt\x00?? \"q\".txt\x00"
	files, total := parsePorcelainZ(out)
	want := []string{"a.txt", "new name.txt", "caf\xc3\xa9[31m.txt", `"q".txt`}
	if total != 4 || strings.Join(files, "|") != strings.Join(want, "|") {
		t.Fatalf("total=%d files=%q", total, files)
	}
}

func TestHandoffGitFailureNotClean(t *testing.T) {
	out := buildHandoff(handoffInput{Branch: "main", GitFailed: true})
	if strings.Contains(out, "Working tree is clean") || !strings.Contains(out, "Git state unavailable") {
		t.Fatalf("out:\n%s", out)
	}
	if !strings.Contains(buildHandoff(handoffInput{Branch: "main"}), "Working tree is clean") {
		t.Fatal("clean tree not reported")
	}
}

func TestGitLiveStateFailsOutsideRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	g := gitLiveState(filepath.Join(t.TempDir(), "missing"))
	if !g.Failed {
		t.Fatal("expected Failed")
	}
}
