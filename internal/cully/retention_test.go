package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPruneSessionDataAndPurge(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CULLY_STATE_DIR", dir)
	old := time.Now().Add(-40 * 24 * time.Hour)
	for name, mod := range map[string]time.Time{"old-1.log": old, "new-1.log": time.Now(), "ui.log": old, ".cully-debug.log": old} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	pruneSessionData(time.Now())
	for name, want := range map[string]bool{"old-1.log": false, "new-1.log": true, "ui.log": true, ".cully-debug.log": true} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s present=%v want %v", name, err == nil, want)
		}
	}
	if err := PurgeSessionData(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "new-1.log")); err == nil {
		t.Error("purge kept a session log")
	}
	if _, err := os.Stat(filepath.Join(dir, "ui.log")); err != nil {
		t.Error("purge removed ui.log")
	}
}

func TestHistoryIsPrivateAndBounded(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CULLY_STATE_DIR", dir)
	path := historyFile()
	line := strings.Repeat("a", 200) + "\n"
	if err := os.WriteFile(path, []byte(strings.Repeat(line, 2000)), 0o644); err != nil {
		t.Fatal(err)
	}
	trimHistory(path)
	b, _ := os.ReadFile(path)
	if n := strings.Count(string(b), "\n"); n != historyKeepLines {
		t.Fatalf("kept %d lines", n)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}
