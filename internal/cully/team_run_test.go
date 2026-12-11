package cully

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTeamParseReply(t *testing.T) {
	r := parseTeamReply("OUT_OF_SCOPE|Sec\nnot mine")
	if !r.Declined || r.Owner != "sec" || r.Text != "not mine" {
		t.Fatalf("%+v", r)
	}
	if r := parseTeamReply("OUT_OF_SCOPE|none"); !r.Declined || r.Owner != "" {
		t.Fatalf("%+v", r)
	}
	r = parseTeamReply("STANCE|db|use sqlite\nhello")
	if r.Declined || !strings.HasPrefix(r.Text, "STANCE|db") {
		t.Fatalf("%+v", r)
	}
	long := parseTeamReply(strings.Repeat("x", teamMaxReplyChars*2))
	if len([]rune(long.Text)) > teamMaxReplyChars {
		t.Fatal("not truncated")
	}
}

func TestTeamPromptContents(t *testing.T) {
	roster := []Teammate{{Name: "a", Role: "r", Responsibility: "x", Memory: "none"}, {Name: "sec", Role: "security", Responsibility: "auth"}}
	p := teamPrompt(roster[0], roster, "q?", "sig=1")
	for _, want := range []string{"read-only", "OUT_OF_SCOPE|", "STANCE|", "@sec", "do not read memory", "never raw prompts"} {
		if !strings.Contains(strings.ToLower(p), strings.ToLower(want)) {
			t.Errorf("missing %q", want)
		}
	}
	roster[0].Memory = "task"
	if !strings.Contains(teamPrompt(roster[0], roster, "q", "s"), "cully_context") {
		t.Error("task memory should allow cully_context")
	}
}

func TestTeamRunTeammate(t *testing.T) {
	var gotAgent, gotProbe string
	old := teamAgentRun
	defer func() { teamAgentRun = old }()
	teamAgentRun = func(_ context.Context, agent, _ string, research bool, _ string, probe string) (string, error) {
		gotAgent, gotProbe = agent, probe
		if research {
			t.Error("research must be off")
		}
		return "fine", nil
	}
	r := runTeammate(context.Background(), Teammate{Name: "a"}, "/tmp", "q", "agent=codex")
	if r.Text != "fine" || gotAgent != "codex" || gotProbe == "" {
		t.Fatalf("%+v %s %s", r, gotAgent, gotProbe)
	}
	runTeammate(context.Background(), Teammate{Name: "a", Agent: "cursor"}, "/tmp", "q", "agent=codex")
	if gotAgent != "cursor" {
		t.Fatal(gotAgent)
	}
	teamAgentRun = func(context.Context, string, string, bool, string, string) (string, error) {
		return "secret stderr", &advisorProcessError{Agent: "x", Reason: "timed out", Cause: errors.New("secret")}
	}
	r = runTeammate(context.Background(), Teammate{Name: "a"}, "/tmp", "q", "")
	if r.Error != "timed out" || r.Text != "" {
		t.Fatalf("%+v", r)
	}
	teamAgentRun = func(context.Context, string, string, bool, string, string) (string, error) {
		return "", exec.ErrNotFound
	}
	if r = runTeammate(context.Background(), Teammate{Name: "a"}, "/tmp", "q", ""); r.Error != "agent executable missing" {
		t.Fatalf("%+v", r)
	}
}

func TestTeamNewRunnerAdmission(t *testing.T) {
	var calls int32
	old := teamAgentRun
	defer func() { teamAgentRun = old }()
	teamAgentRun = func(context.Context, string, string, bool, string, string) (string, error) {
		atomic.AddInt32(&calls, 1)
		return "ok", nil
	}
	run := newTeamRunner("/tmp", func(t Teammate, _ time.Time) string {
		if t.Name == "b" {
			return "hourly limit"
		}
		return ""
	})
	if r := run(context.Background(), Teammate{Name: "p", Paused: true}, "q", ""); r.Skipped != "paused" {
		t.Fatalf("%+v", r)
	}
	if r := run(context.Background(), Teammate{Name: "b"}, "q", ""); r.Skipped != "hourly limit" {
		t.Fatalf("%+v", r)
	}
	if r := run(context.Background(), Teammate{Name: "a"}, "q", ""); r.Text != "ok" {
		t.Fatalf("%+v", r)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
