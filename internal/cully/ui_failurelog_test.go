package cully

import (
	"strings"
	"testing"
)

func failSess(id, day, folder string, calls ...uiSessionCall) uiFailSession {
	return uiFailSession{ID: id, Day: day, Folder: folder, Calls: calls}
}

func bashFail(cmd string) uiSessionCall {
	return uiSessionCall{Name: "Bash", Result: "failed", Params: `{"command":"` + cmd + `"}`}
}

func TestRepeatedFailuresInAProjectBecomeRoadmapItems(t *testing.T) {
	f := "/work/app"
	sessions := []uiFailSession{
		failSess("s1", "2026-12-01", f, bashFail("go test ./..."), bashFail("go test ./pkg")),
		failSess("s2", "2026-12-02", f, bashFail("go test -race ./...")),
		failSess("s3", "2026-12-03", f, bashFail("go test ./..."), uiSessionCall{Name: "Edit", Result: "failed"}),
		failSess("s4", "2026-12-03", f, uiSessionCall{Name: "Edit", Result: "failed"}),
		failSess("s5", "2026-12-03", "/work/other", bashFail("npm test")),
	}
	classes := uiFailureClasses(sessions)
	if len(classes) != 1 || classes[0].Head != "go test" || classes[0].Sessions != 3 || classes[0].Days != 3 || classes[0].Calls != 4 {
		t.Fatalf("classes = %+v", classes)
	}
	items := uiFailureItems(classes)
	if len(items) != 1 || items[0].Folder != f || !strings.Contains(items[0].Title, "go test") || !strings.Contains(items[0].Snippet, "go test") || items[0].Where != "/work/app/AGENTS.md" {
		t.Fatalf("items = %+v", items)
	}
}

func TestOneBadDayOrOneSessionIsNotAPattern(t *testing.T) {
	f := "/work/app"
	same := []uiFailSession{failSess("a", "2026-12-01", f, bashFail("make test")), failSess("b", "2026-12-01", f, bashFail("make test")), failSess("c", "2026-12-01", f, bashFail("make test"))}
	if got := uiFailureClasses(same); len(got) != 0 {
		t.Fatalf("one day is not a pattern: %+v", got)
	}
	loop := []uiFailSession{failSess("a", "2026-12-01", f, bashFail("make test"), bashFail("make test"), bashFail("make test"), bashFail("make test"))}
	if got := uiFailureClasses(loop); len(got) != 0 {
		t.Fatalf("one session is not a pattern: %+v", got)
	}
}

func TestMCPAndEditFailuresGetTheirOwnAdvice(t *testing.T) {
	f := "/work/app"
	var ss []uiFailSession
	for i, d := range []string{"2026-12-01", "2026-12-02", "2026-12-03"} {
		ss = append(ss, failSess("m"+uiItoa(i), d, f, uiSessionCall{Name: "mcp__github__create_issue", Result: "failed"}, uiSessionCall{Name: "Edit", Result: "failed"}))
	}
	items := uiFailureItems(uiFailureClasses(ss))
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	var mcp, edit *uiWorkflowItem
	for i := range items {
		if strings.Contains(items[i].Title, "github") {
			mcp = &items[i]
		} else {
			edit = &items[i]
		}
	}
	if mcp == nil || mcp.Snippet != "" || mcp.Where != "" || edit == nil || !strings.Contains(edit.Snippet, "Read a file again") {
		t.Fatalf("mcp=%+v edit=%+v", mcp, edit)
	}
}

func TestFailureHeadNamesTheCommandNotItsArguments(t *testing.T) {
	for cmd, want := range map[string]string{"go test ./... -race": "go test", "git -C x status": "git", "/usr/bin/make build": "make build", "pytest -q tests/": "pytest", "ls": "ls"} {
		if got, _ := uiFailHead(bashFail(cmd)); got != want {
			t.Errorf("%q -> %q, want %q", cmd, got, want)
		}
	}
}
