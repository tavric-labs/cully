package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func agentsMDProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func agentsMDTitles(items []uiWorkflowItem) string {
	var s []string
	for _, i := range items {
		s = append(s, i.Title)
	}
	return strings.Join(s, " | ")
}

func TestNoInstructionFileGetsACommandsOnlyStarter(t *testing.T) {
	dir := agentsMDProject(t, map[string]string{"go.mod": "module x\n", "Makefile": "test:\n\tgo test ./...\nbuild:\n\tgo build ./...\n"})
	items := agentsMDAdvice(dir)
	if len(items) != 1 || !strings.Contains(items[0].Snippet, "make test") || !strings.Contains(items[0].Snippet, "make build") {
		t.Fatalf("items = %+v", items)
	}
	if strings.Contains(strings.ToLower(items[0].Snippet), "overview") || strings.Contains(strings.ToLower(items[0].Snippet), "structure") {
		t.Fatal("the starter must not contain a project overview")
	}
	if got := agentsMDAdvice(agentsMDProject(t, map[string]string{"notes.txt": "x"})); len(got) != 0 {
		t.Fatalf("a folder with no build files has nothing to suggest: %+v", got)
	}
}

func TestInstructionFileIsCheckedAgainstWhatTheResearchFound(t *testing.T) {
	readme := "# X\nThis service stores records for every owner in one place.\nRun the whole thing with the make test target before you push anything.\nEvery handler validates its input before it touches the store.\nThe client library retries three times before it gives up.\nConfiguration is read from the environment once at start.\n"
	agents := "# Project overview\nA service.\n## Rules\n- Never edit generated files by hand ever.\n" +
		"This service stores records for every owner in one place.\nRun the whole thing with the make test target before you push anything.\nEvery handler validates its input before it touches the store.\nThe client library retries three times before it gives up.\nConfiguration is read from the environment once at start.\n"
	dir := agentsMDProject(t, map[string]string{"go.mod": "module x\n", "README.md": readme, "AGENTS.md": agents})
	titles := agentsMDTitles(agentsMDAdvice(dir))
	for _, want := range []string{"names no command that checks the work", "describes the project's structure", "mostly repeats the README"} {
		if !strings.Contains(titles, want) {
			t.Errorf("missing %q in %q", want, titles)
		}
	}
}

func TestShortSpecificInstructionFileHasNothingToChange(t *testing.T) {
	dir := agentsMDProject(t, map[string]string{"go.mod": "module x\n", "AGENTS.md": "- Run `go vet ./... && go test ./...` before you say you are done.\n- Never edit files under gen/ by hand.\n"})
	if got := agentsMDAdvice(dir); len(got) != 0 {
		t.Fatalf("items = %+v", got)
	}
}

func TestLongRuleListIsFlaggedAndEvidenceIsCited(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 45; i++ {
		b.WriteString("- Rule number " + uiItoa(i) + " about something specific to this code.\n")
	}
	b.WriteString("- Run `go test ./...` before you finish.\n")
	dir := agentsMDProject(t, map[string]string{"go.mod": "module x\n", "AGENTS.md": b.String()})
	items := agentsMDAdvice(dir)
	if len(items) != 1 || !strings.Contains(items[0].Title, "list items") || !strings.Contains(items[0].Detail, "arXiv 2507.11538") {
		t.Fatalf("items = %+v", items)
	}
}

func TestProjectChecksReadTheBuildFilesWithoutRunningThem(t *testing.T) {
	dir := agentsMDProject(t, map[string]string{"package.json": `{"scripts":{"test":"jest","build":"tsc"}}`, "pnpm-lock.yaml": ""})
	v, b := uiProjectChecks(dir)
	if v != "pnpm run test" || b != "pnpm run build" {
		t.Fatalf("verify=%q build=%q", v, b)
	}
}
