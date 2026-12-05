package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCursorSandboxProfileScopesNamespacesToActualHelper(t *testing.T) {
	helper := "/srv/users/engineer/.local/share/cursor-agent/versions/2026.12.01/cursorsandbox"
	profile, err := cursorSandboxProfile(helper, 10410)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`profile cully_cursor_sandbox_10410 "` + helper + `"`, "  userns,", "  network unix,", "  network inet stream,", "  signal (receive) peer=unconfined,"} {
		if !strings.Contains(profile, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, unwanted := range []string{"/home/*", "versions/*", "sysctl", "sandbox disabled", "flags=(unconfined)"} {
		if strings.Contains(profile, unwanted) {
			t.Errorf("unexpected broad policy %q", unwanted)
		}
	}
	for _, path := range []string{"relative", "/tmp/helper\nprofile injected", "/tmp/helper\x00", "/tmp/*/helper", "/tmp/{other}/helper", "/tmp/[ab]/helper"} {
		if _, err := cursorSandboxProfile(path, 1000); err == nil {
			t.Errorf("accepted unsafe path %q", path)
		}
	}
	if _, err := cursorSandboxProfile(`/tmp/a "quoted" helper`, 1000); err != nil {
		t.Fatal(err)
	}
}

func TestCursorSandboxInspectionDoesNotClaimKernelPolicyWasLoaded(t *testing.T) {
	helper := "/srv/users/engineer/cursorsandbox"
	profile, _ := cursorSandboxProfile(helper, 1000)
	for _, tc := range []struct {
		name, goos, restriction, installed string
		want, needs                        bool
	}{
		{"macOS", "darwin", "1", "", false, false},
		{"no restriction file", "linux", "", "", false, false},
		{"restriction off", "linux", "0\n", "", false, false},
		{"restricted", "linux", "1\n", "", true, true},
		{"another helper", "linux", "1", "profile for an old helper", true, true},
		{"profile installed", "linux", "1", profile, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(path string) ([]byte, error) {
				if path == "/proc/sys/kernel/apparmor_restrict_unprivileged_userns" && tc.restriction != "" {
					return []byte(tc.restriction), nil
				}
				if path == cursorSandboxSystemPath(1000) && tc.installed != "" {
					return []byte(tc.installed), nil
				}
				return nil, os.ErrNotExist
			}
			got := inspectCursorSandbox(tc.goos, helper, 1000, read)
			if (got != nil) != tc.want || got != nil && got.NeedsProfile != tc.needs {
				t.Fatalf("status = %+v", got)
			}
			if tc.name == "profile installed" && !strings.Contains(got.Detail, "verify that the kernel has loaded it") {
				t.Fatal("profile on disk was treated as proof of a working sandbox")
			}
		})
	}
}

func TestCursorSandboxStagingPreservesUserFilesAndRejectsLinks(t *testing.T) {
	home := t.TempDir()
	helper := "/srv/users/engineer/cursorsandbox"
	p, err := stageCursorSandboxProfile(home, helper, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p, filepath.Join(home, ".local", "share", "cully")) {
		t.Fatalf("not a user-local profile: %s", p)
	}
	before, _ := os.ReadFile(p)
	if _, err := stageCursorSandboxProfile(home, helper, 1000); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(p)
	if string(before) != string(after) {
		t.Fatal("repeated setup changed the profile")
	}
	if err := os.WriteFile(p, []byte("my own profile\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := stageCursorSandboxProfile(home, helper, 1000); err == nil {
		t.Fatal("overwrote a user-owned profile")
	}
	got, _ := os.ReadFile(p)
	if string(got) != "my own profile\n" {
		t.Fatal("changed a user-owned profile")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte(cursorSandboxMarker+"\nkeep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	if _, err := stageCursorSandboxProfile(home, helper, 1000); err == nil {
		t.Fatal("wrote through a symbolic link")
	}
	got, _ = os.ReadFile(target)
	if string(got) != cursorSandboxMarker+"\nkeep" {
		t.Fatal("changed the link target")
	}
}

func TestCursorSandboxFailureKeepsSandboxAndGivesSetupRepair(t *testing.T) {
	message := "Error: Sandbox mode is enabled but not available on this system."
	got := cursorSandboxFailureHint(message)
	if !strings.HasPrefix(got, message) || !strings.Contains(got, "cully setup --cursor-sandbox") || !strings.Contains(got, "kept Cursor's sandbox enabled") {
		t.Fatalf("failure hint = %q", got)
	}
	if got := cursorSandboxFailureHint("Authentication required"); got != "Authentication required" {
		t.Fatalf("unrelated error was changed: %q", got)
	}
}
