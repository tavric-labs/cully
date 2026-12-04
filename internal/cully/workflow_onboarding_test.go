package cully

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolateWorkflow(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex"))
	t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(home, "cursor"))
}

func TestWorkflowOnboardingInstallsStarterWithoutAsking(t *testing.T) {
	isolateWorkflow(t)
	if err := os.MkdirAll(CodexConfigDir(), 0700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := RunWorkflowOnboarding(strings.NewReader("never read"), &out, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "[y/N]") || strings.Contains(out.String(), "?") {
		t.Fatalf("onboarding must not ask questions: %q", out.String())
	}
	data, err := os.ReadFile(workflowSkillPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: dev-workflow-rules", "do not grant tool access", "## Infrastructure", "<!--"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("starter missing %q", want)
		}
	}
	for _, ref := range []string{"codebases.md", "workflow.md", "infrastructure.md"} {
		info, err := os.Stat(filepath.Join(filepath.Dir(workflowSkillPath()), "references", ref))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("reference %s: %v", ref, err)
		}
	}
	if _, err := os.ReadFile(filepath.Join(CodexConfigDir(), ".cully-runtime", "skills", "dev-workflow-rules", "SKILL.md")); err != nil {
		t.Fatalf("agent link: %v", err)
	}
	if state, _ := os.ReadFile(workflowOnboardingState()); string(state) != "created\n" {
		t.Fatalf("state = %q", state)
	}
	context := workflowAdvisorContext()
	if strings.Contains(context, "HOW TO USE") || strings.Contains(context, "Example:") || !strings.Contains(context, "Work and responsibilities") {
		t.Fatalf("hint comments must not reach the advisor: %q", context)
	}
	// Running again, or after the user edits, never overwrites their skill.
	edited := []byte("---\nname: dev-workflow-rules\n---\nstaging-vm is read only\n")
	if err := os.WriteFile(workflowSkillPath(), edited, 0600); err != nil {
		t.Fatal(err)
	}
	if err := RunWorkflowOnboarding(strings.NewReader(""), &out, nil); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(workflowSkillPath())
	if string(again) != string(edited) || !strings.Contains(workflowAdvisorContext(), "staging-vm") {
		t.Fatal("overwrote user skill")
	}
	// An integration configured later also discovers the skill.
	if err := installMemorySkill("cursor"); err != nil {
		t.Fatal(err)
	}
	late, err := os.ReadFile(filepath.Join(CursorConfigDir(), ".cully-runtime", "skills", "dev-workflow-rules", "SKILL.md"))
	if err != nil || string(late) != string(edited) {
		t.Fatalf("late agent integration missed workflow skill: %v", err)
	}
}

func TestWorkflowSkipAndNonInteractive(t *testing.T) {
	isolateWorkflow(t)
	input, _ := os.CreateTemp(t.TempDir(), "input")
	defer input.Close()
	output, _ := os.CreateTemp(t.TempDir(), "output")
	defer output.Close()
	if err := MaybeWorkflowOnboarding(input, output); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(workflowOnboardingState()); !os.IsNotExist(err) {
		t.Fatal("non-TTY invocation changed onboarding")
	}
	if err := RunWorkflowOnboarding(strings.NewReader(""), output, []string{"--skip"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(workflowOnboardingState())
	if string(data) != "skipped\n" {
		t.Fatal("skip not remembered")
	}
}

func TestWorkflowExistingSkillAndBoundedRedactedContext(t *testing.T) {
	isolateWorkflow(t)
	path := filepath.Join(CodexConfigDir(), ".cully-runtime", "skills", "dev-workflow-rules", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("existing rules token=secret12345678901234567890"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := RunWorkflowOnboarding(strings.NewReader("y\n"), &out, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "existing") {
		t.Fatal(out.String())
	}
	context := workflowAdvisorContext()
	if !strings.Contains(context, "existing rules") || strings.Contains(context, "secret12345678901234567890") {
		t.Fatal("missing context or unredacted credential")
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 13<<10), 0600); err != nil {
		t.Fatal(err)
	}
	if got := workflowAdvisorContext(); got == "" || len(got) > workflowContextMax+1024 || !strings.Contains(got, "SKILL.md is longer than 10 KiB") {
		t.Fatalf("an oversized skill must be cut with a notice, not dropped or sent whole (len %d)", len(got))
	}
}

func TestWorkflowContextCutsAtALineAndKeepsRecentLessons(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".cully", "skills", "dev-workflow-rules")
	if err := os.MkdirAll(filepath.Join(dir, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	var skill strings.Builder
	skill.WriteString("# Workflow\nFIRST-LINE-KEPT\n")
	for skill.Len() < 30<<10 {
		skill.WriteString("a line of workflow notes that is long enough to fill the budget quickly\n")
	}
	skill.WriteString("LAST-LINE-CUT\n")
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(skill.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	var lessons strings.Builder
	lessons.WriteString("OLDEST-LESSON-DROPPED\n")
	for lessons.Len() < 6<<10 {
		lessons.WriteString("2026-11-02 | an older lesson with some detail | cause | fix | high\n")
	}
	lessons.WriteString("NEWEST-LESSON-KEPT token=secret12345678901234567890\n")
	if err := os.WriteFile(filepath.Join(dir, "references", "lessons.md"), []byte(lessons.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	got := workflowAdvisorContext()
	for _, want := range []string{"FIRST-LINE-KEPT", "NEWEST-LESSON-KEPT", "RECENT LESSONS"} {
		if !strings.Contains(got, want) {
			t.Errorf("context lacks %q", want)
		}
	}
	for _, unwanted := range []string{"LAST-LINE-CUT", "OLDEST-LESSON-DROPPED", "secret12345678901234567890"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("context contains %q", unwanted)
		}
	}
	if len(got) > workflowContextMax+1024 {
		t.Fatalf("context is %d bytes, over the 12 KiB budget", len(got))
	}
}

func TestWorkflowContextWithoutLessonsFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".cully", "skills", "dev-workflow-rules")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# Workflow\nsmall\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := workflowAdvisorContext()
	if !strings.Contains(got, "small") || strings.Contains(got, "RECENT LESSONS") || strings.Contains(got, "Cut here") {
		t.Fatalf("unexpected context: %s", got)
	}
}

func TestWorkflowOnboardingReusesExistingDevWorkflow(t *testing.T) {
	isolateWorkflow(t)
	path := filepath.Join(CodexConfigDir(), "skills", "dev-workflow", "SKILL.md")
	const profile = "---\nname: dev-workflow\ndescription: My workflow.\n---\nUse the staging VM.\n"
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(profile), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := RunWorkflowOnboarding(nil, &out, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacyWorkflowSkillPath()); !os.IsNotExist(err) {
		t.Fatalf("created a duplicate workflow profile: %v", err)
	}
	if err := installMemorySkill("cursor"); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{CursorConfigDir(), runtimeAgentDir("cursor")} {
		b, err := os.ReadFile(filepath.Join(root, "skills", "dev-workflow", "SKILL.md"))
		if err != nil || string(b) != profile {
			t.Fatalf("profile in %s: %v", root, err)
		}
	}
	if !strings.Contains(workflowAdvisorContext(), "Use the staging VM") || uiRulesCurrent() != profile {
		t.Fatal("advisor and browser must reuse the same profile")
	}
}
