package cully

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupFileIsPrivateExclusiveAndBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg.json")
	if err := os.WriteFile(path, []byte("v0"), 0o644); err != nil {
		t.Fatal(err)
	}
	first, err := backupFile(path, "bak.")
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(first); fi.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %v, want 0600", fi.Mode().Perm())
	}
	os.WriteFile(path, []byte("v1"), 0o644)
	for i := 0; i < 10; i++ {
		if _, err := backupFile(path, "bak."); err != nil {
			t.Fatal(err)
		}
	}
	baks, _ := filepath.Glob(path + ".bak.*")
	if len(baks) > maxConfigBackups {
		t.Fatalf("kept %d backups, want <= %d", len(baks), maxConfigBackups)
	}
	if got, _ := backupFile(filepath.Join(t.TempDir(), "missing"), "bak."); got != "" {
		t.Fatalf("missing file produced backup %q", got)
	}
}

func TestBackupFileSameSecondDoesNotClobber(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg.toml")
	os.WriteFile(path, []byte("original"), 0o600)
	a, _ := backupFile(path, "cully-backup-")
	os.WriteFile(path, []byte("changed"), 0o600)
	b, err := backupFile(path, "cully-backup-")
	if err != nil || a == b {
		t.Fatalf("second backup %q err %v reused %q", b, err, a)
	}
	if got, _ := os.ReadFile(a); string(got) != "original" {
		t.Fatalf("first backup overwritten: %q", got)
	}
}

func TestWriteSettingsKeepsModeAndCreatesPrivate(t *testing.T) {
	dir := t.TempDir()
	fresh := filepath.Join(dir, "new.json")
	if err := writeSettings(fresh, map[string]any{"a": 1}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(fresh); fi.Mode().Perm() != 0o600 {
		t.Fatalf("new file mode = %v", fi.Mode().Perm())
	}
	old := filepath.Join(dir, "old.json")
	os.WriteFile(old, []byte("{}"), 0o640)
	os.Chmod(old, 0o640)
	if err := writeSettings(old, map[string]any{"a": 1}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(old); fi.Mode().Perm() != 0o640 {
		t.Fatalf("existing mode = %v, want 0640", fi.Mode().Perm())
	}
}

func TestUninstallKeepsUserSlashCommand(t *testing.T) {
	isolateAgentHome(t)
	path := slashCommandPath()
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("my own command"), 0o644)
	if err := removeOwnedSlashCommand(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("user-owned /cully command was deleted")
	}
	if err := writeSlashCommand("/bin/cully"); err == nil {
		t.Fatal("writeSlashCommand overwrote a user-owned command")
	}
	os.Remove(path)
	if err := writeSlashCommand("/bin/cully"); err != nil {
		t.Fatal(err)
	}
	if err := removeOwnedSlashCommand(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("managed /cully command was not removed")
	}
}

func TestHookConfigBackedUpAndShellRemovedOnUninstall(t *testing.T) {
	home := isolateAgentHome(t)
	for _, tc := range []struct {
		dir     string
		install func() error
		remove  func() error
		path    func() string
	}{
		{".codex", installCodexContinuityHooks, uninstallCodexContinuityHooks, codexHooksPath},
		{".cursor", installCursorContinuityHooks, uninstallCursorContinuityHooks, cursorHooksPath},
	} {
		path := tc.path()
		os.MkdirAll(filepath.Dir(path), 0o700)
		os.WriteFile(path, []byte(`{"hooks":{}}`), 0o600)
		if err := tc.install(); err != nil {
			t.Fatal(err)
		}
		if baks, _ := filepath.Glob(path + ".bak.*"); len(baks) != 1 {
			t.Fatalf("%s install backups = %v", tc.dir, baks)
		}
		if err := tc.remove(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("%s hooks.json left as an empty shell", tc.dir)
		}
		if baks, _ := filepath.Glob(path + ".bak.*"); len(baks) != 2 {
			t.Fatalf("%s uninstall backups = %v", tc.dir, baks)
		}
	}
	_ = home
}

func TestRemoveStagedCursorSandboxProfile(t *testing.T) {
	home := t.TempDir()
	p := filepath.Join(home, ".local", "share", "cully", "apparmor", "cursor-sandbox-1000")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(cursorSandboxMarker+"\nbody\n"), 0o644)
	var out bytes.Buffer
	if err := removeStagedCursorSandboxProfile(&out, home, 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("staged profile not removed")
	}
	os.WriteFile(p, []byte("user profile"), 0o644)
	if err := removeStagedCursorSandboxProfile(&out, home, 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("user-owned profile removed")
	}
	_ = strings.TrimSpace
}

func TestUninstallRefreshesLegacySlashCommand(t *testing.T) {
	isolateAgentHome(t)
	path := slashCommandPath()
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("---\ndescription: Manage Cully — status, suggestions and apply\n---\nold\n"), 0o644)
	if err := writeSlashCommand("/bin/cully"); err != nil {
		t.Fatalf("legacy managed command not refreshed: %v", err)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "CULLY_BIN=") {
		t.Fatal("legacy command not rewritten")
	}
}

func TestUninstallKeepsUserEmptyHooksFile(t *testing.T) {
	isolateAgentHome(t)
	path := codexHooksPath()
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte(`{}`), 0o600)
	if err := uninstallCodexContinuityHooks(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("user's pre-existing empty hooks.json was deleted")
	}
}
