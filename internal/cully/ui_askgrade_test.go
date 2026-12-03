package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAskGradeChecksNamedFilesAgainstTheWorktree(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "cmd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd", "main.go"), []byte("package main"), 0o644); err != nil {
		t.Fatal(err)
	}
	cited, real, note := uiAskGrade("The bug is in `cmd/main.go:12`; see https://example.com/page.html and v1.2 too.", dir)
	if cited != 1 || real != 1 || !strings.Contains(note, "all 1") {
		t.Fatalf("real file: %d %d %q", cited, real, note)
	}
	cited, real, note = uiAskGrade("Look at cmd/main.go and internal/gone.go.", dir)
	if cited != 2 || real != 1 || !strings.Contains(note, "internal/gone.go") {
		t.Fatalf("invented file: %d %d %q", cited, real, note)
	}
	if c, _, n := uiAskGrade("It looks fine to me.", dir); c != 0 || n != "" {
		t.Fatalf("an answer naming no file proves nothing: %d %q", c, n)
	}
	if got := uiAskFiles("see /etc/passwd.conf and ../x.go"); len(got) != 0 {
		t.Fatalf("paths outside the project were taken: %v", got)
	}
}

func TestNudgeSaysOnlyWhatTheCountsSupport(t *testing.T) {
	if k, _ := uiNudgeFor(0, 1, 0); k != "" {
		t.Fatal("nudged a healthy task")
	}
	if k, txt := uiNudgeFor(2, 0, 3); k != "loop" || !strings.Contains(txt, "2 times") {
		t.Fatalf("loop: %q %q", k, txt)
	}
	if k, _ := uiNudgeFor(0, 4, 0); k != "unverified" {
		t.Fatalf("edits with no check: %q", k)
	}
	if k, _ := uiNudgeFor(0, 4, 2); k != "" {
		t.Fatal("nudged although checks had run recently enough")
	}
	if k, _ := uiNudgeFor(0, 8, 2); k != "unverified-late" {
		t.Fatalf("many edits since the last check: %q", k)
	}
}
