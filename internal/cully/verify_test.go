package cully

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestIsTestCommand(t *testing.T) {
	for cmd, want := range map[string]bool{
		"go test ./...":                        true,
		"cd x && go test -race ./internal/...": true,
		"env -u A go test -timeout 30m ./pkg":  true,
		"npm test":                             true,
		"npm run test -- --watch=false":        true,
		"pnpm test":                            true,
		"pnpm run test":                        true,
		"yarn test":                            true,
		"bun test":                             true,
		"pytest -q":                            true,
		"python3 -m pytest tests":              true,
		"python -m unittest":                   true,
		"cargo test --all":                     true,
		"cargo nextest run":                    true,
		"make test":                            true,
		"make check":                           true,
		"./gradlew test":                       true,
		"dotnet test":                          true,
		"bundle exec rspec":                    true,
		"vitest run":                           true,
		"go vet ./...":                         false,
		"go build ./...":                       false,
		"cargo build":                          false,
		"npm install":                          false,
		"npm run build":                        false,
		"make build":                           false,
		"git status":                           false,
		"ls testdata":                          false,
		"echo gotest":                          false,
		"./run-tests.sh":                       false,
		"":                                     false,
	} {
		if got := isTestCommand(cmd); got != want {
			t.Errorf("isTestCommand(%q) = %v, want %v", cmd, got, want)
		}
	}
}

func TestVerifyText(t *testing.T) {
	for name, tc := range map[string]struct {
		stats toolStats
		want  string
	}{
		"no edit seen": {toolStats{Edits: 3}, ""},
		"no tests":     {toolStats{VerifyTracked: true}, "No tests since edit"},
		"unknown":      {toolStats{VerifyTracked: true, OpaqueRuns: 2}, "Tests unknown"},
		"passed":       {toolStats{VerifyTracked: true, TestRun: "passed"}, "Tests passed after edit"},
		"failed":       {toolStats{VerifyTracked: true, TestRun: "failed", OpaqueRuns: 1}, "Tests failed after edit"},
	} {
		got, _ := verifyText(tc.stats)
		if !strings.Contains(got, tc.want) || (tc.want == "" && got != "") {
			t.Errorf("%s: verifyText = %q, want %q", name, got, tc.want)
		}
	}
}

func TestVerifyStateAcrossToolCalls(t *testing.T) {
	bash := func(cmd string) toolEvent {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		return toolEvent{ToolName: "Bash", ToolInput: in}
	}
	var stats toolStats
	apply := func(ev toolEvent, failure byte) {
		class := toolClass(ev)
		test, opaque := verifyKind(ev, class)
		applyToolStats(&stats, class, failure, test, opaque)
	}
	apply(toolEvent{ToolName: "Edit"}, '.')
	if got, _ := verifyText(stats); !strings.Contains(got, "No tests") {
		t.Fatalf("after edit: %q", got)
	}
	apply(bash("./deploy.sh"), '.')
	if got, _ := verifyText(stats); !strings.Contains(got, "unknown") {
		t.Fatalf("after opaque: %q", got)
	}
	apply(bash("go test ./..."), '!')
	if got, _ := verifyText(stats); !strings.Contains(got, "failed") {
		t.Fatalf("after failing test: %q", got)
	}
	apply(bash("go test ./..."), '.')
	if got, _ := verifyText(stats); !strings.Contains(got, "passed") {
		t.Fatalf("after passing test: %q", got)
	}
	apply(toolEvent{ToolName: "Edit"}, '.')
	if got, _ := verifyText(stats); !strings.Contains(got, "No tests") {
		t.Fatalf("a new edit resets verification: %q", got)
	}
	apply(bash("go test ./..."), '?')
	if got, _ := verifyText(stats); !strings.Contains(got, "unknown") {
		t.Fatalf("test with unknown outcome: %q", got)
	}
}
