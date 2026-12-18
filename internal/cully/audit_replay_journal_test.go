package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReplayFooterDoesNotCountUnknownCheckAsPassed(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	events := []journalEvent{
		{Time: t0, Class: journalCheck, Cmd: "go test", Unknown: true},
		{Time: t0.Add(time.Second), Class: journalCheck, Cmd: "go vet"},
	}
	steps := buildSteps(events)
	if got := steps[len(steps)-1].Footer.ChecksPassed; got != 1 {
		t.Fatalf("footer ChecksPassed = %d, want 1 (unknown outcome is not a pass)", got)
	}
}

func TestCommandLabelIgnoresWrapperFlags(t *testing.T) {
	for _, c := range []string{"sudo -u root true", "env -i FOO=1 true", "time -p true"} {
		if got := commandLabelOf(c); strings.HasPrefix(got, "-") {
			t.Errorf("commandLabelOf(%q) = %q, a flag is not a program", c, got)
		}
	}
}

func TestMeasureTranscriptsSurvivesOversizedLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	var b strings.Builder
	for i := 0; i < 30; i++ {
		b.WriteString("{\"type\":\"x\"}\n")
	}
	b.WriteString(strings.Repeat("a", 9<<20) + "\n")
	for i := 0; i < 30; i++ {
		b.WriteString("{\"type\":\"x\"}\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	n := 0
	ev := measureTranscripts([]transcriptFile{{Path: path, Mod: time.Now()}}, 5, func(*TokenWaste, []byte) int { n++; return 0 })
	if ev.Sessions != 1 {
		t.Fatalf("Sessions = %d, want 1: one oversized line must not discard the session", ev.Sessions)
	}
	if n != 60 {
		t.Fatalf("scanned %d lines, want the 60 normal ones", n)
	}
}
