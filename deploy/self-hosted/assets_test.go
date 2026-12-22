package selfhost

import (
	"strings"
	"testing"
)

func TestEmbeddedAssetsAreUsable(t *testing.T) {
	if !strings.HasPrefix(SetupScript, "#!/bin/sh\n") {
		t.Fatalf("setup script must start with a /bin/sh shebang, got %q", firstLine(SetupScript))
	}
	if !strings.Contains(SetupScript, "set -eu") {
		t.Fatal("setup script must fail on errors and unset variables (set -eu)")
	}
	if !strings.Contains(CustomAuthCompose, "services:") {
		t.Fatal("custom-auth compose overlay has no services block")
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
