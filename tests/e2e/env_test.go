package e2e

import (
	"os"
	"testing"
)

// requireEnv returns the variable's value. When it is unset the test skips,
// so `go test ./...` in the unit job and on a laptop stays green. A workflow
// that is meant to run these tests sets CULLY_E2E_REQUIRED=true (with CI=true);
// then a missing variable fails the test instead of passing it by skipping.
func requireEnv(t *testing.T, name string) string {
	t.Helper()
	if v := os.Getenv(name); v != "" {
		return v
	}
	if os.Getenv("CI") == "true" && os.Getenv("CULLY_E2E_REQUIRED") == "true" {
		t.Fatalf("%s is not set; the e2e job requires it", name)
	}
	t.Skipf("%s not set", name)
	return ""
}
