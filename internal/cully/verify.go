package cully

import "regexp"

// testCommand recognises commands that run a project's tests. Builds, vets and
// type checks are checks but not test runs, so they are not matched here.
var testCommand = regexp.MustCompile(`(^|[\s;&|'"(])(` +
	`go test|` +
	`(npm|pnpm|yarn|bun)( run)? test|(npm|pnpm|yarn|bun) t|` +
	`pytest|py\.test|python[0-9.]*[ \t]+-m[ \t]+(unittest|pytest)|tox|nox|` +
	`cargo (test|nextest)|` +
	`make (test|tests|check)|` +
	`jest|vitest|mocha|rspec|phpunit|ctest|` +
	`(mvn|\./mvnw|gradle|\./gradlew) test|dotnet test|deno test|mix test|swift test|` +
	`(bundle exec )?rake test` +
	`)([\s;&|'")]|$)`)

// isTestCommand reports whether a shell command line runs tests.
func isTestCommand(command string) bool { return testCommand.MatchString(command) }

// verifyKind tells the health bar how a tool call bears on verification: test
// is a recognised test command; opaque is any other shell command, which may
// have run tests the classifier does not know.
func verifyKind(event toolEvent, class byte) (test, opaque bool) {
	switch toolBaseName(event.ToolName) {
	case "bash", "exec_command", "shell":
		if class == 'G' || class == 'S' {
			return false, false
		}
		if isTestCommand(shellCommandOf(event.ToolInput)) {
			return true, false
		}
		return false, true
	}
	return false, false
}

// verifyText is the health bar's verification segment: tests ran after the
// last edit, did not, or are unknown because only unrecognised commands ran.
// It is empty until an edit has been seen.
func verifyText(stats toolStats) (string, string) {
	if !stats.VerifyTracked {
		return "", ""
	}
	switch {
	case stats.TestRun == "passed":
		return "✓ Tests passed after edit", green
	case stats.TestRun == "failed":
		return "✗ Tests failed after edit", red
	case stats.OpaqueRuns > 0:
		return "? Tests unknown", yellow
	}
	return "○ No tests since edit", yellow
}
