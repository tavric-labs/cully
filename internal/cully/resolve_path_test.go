package cully

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveExistingPathFollowsSymlinksBeforeTheDirectoryExists(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(root, "real")
	link := filepath.Join(root, "link")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	// The worktree directory does not exist yet; only its parent is a symlink.
	if got, want := resolveExistingPath(filepath.Join(link, "ui-worktrees")), filepath.Join(real, "ui-worktrees"); got != want {
		t.Fatalf("resolveExistingPath = %q, want %q", got, want)
	}
	if got := resolveExistingPath(filepath.Join(root, "missing", "deep")); got != filepath.Join(root, "missing", "deep") {
		t.Fatalf("a missing path must be kept as given: %q", got)
	}
}
