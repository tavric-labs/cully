// Package testutil supplies isolated fixtures; it never reads agent credentials.
package testutil

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Home redirects user configuration for tests that execute production setup code.
// Like testing.T.Setenv, it must not be used from a parallel test.
func Home(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for key, suffix := range map[string]string{"HOME": "", "CODEX_HOME": ".codex", "CLAUDE_CONFIG_DIR": ".claude", "CURSOR_CONFIG_DIR": ".cursor", "CULLY_STATE_DIR": ".cully"} {
		t.Setenv(key, filepath.Join(home, suffix))
	}
	return home
}

// FakeBin writes one fake executable without changing the process PATH.
// Callers pass its directory in cmd.Env, allowing independent parallel children.
func FakeBin(t testing.TB, name, script string) string {
	t.Helper()
	if filepath.Base(name) != name || name == "." || strings.ContainsAny(name, "/\\") {
		t.Fatal("fake executable name must be a basename")
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

// Server ties a loopback server's lifetime to its test, including failed assertions.
func Server(t testing.TB, handler http.Handler) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}
