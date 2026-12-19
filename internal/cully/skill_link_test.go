package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func linkedSkillEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(home, ".cursor"))
	t.Setenv("CULLY_STATE_DIR", "")
	return home
}

func TestRuntimeSkillsAreLinksToOneSourceUnderCully(t *testing.T) {
	home := linkedSkillEnv(t)
	for _, agent := range []string{"claude", "codex", "cursor"} {
		if err := installMemorySkill(agent); err != nil {
			t.Fatal(err)
		}
	}
	source := filepath.Join(home, ".cully", "skills", "cully", "SKILL.md")
	if b, err := os.ReadFile(source); err != nil || !strings.Contains(string(b), managedSkillMarker) {
		t.Fatalf("source missing or unmarked: %v", err)
	}
	for _, agent := range []string{"claude", "codex", "cursor"} {
		p := runtimeSkillPath(agent)
		st, err := os.Lstat(p)
		if err != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s runtime skill is not a symlink: %v", agent, err)
		}
		if got, _ := filepath.EvalSymlinks(p); got != mustEval(t, source) {
			t.Fatalf("%s links to %s, want %s", agent, got, source)
		}
	}
	// Nothing lands in the agent's native skills folder, so native sessions stay clean.
	if _, err := os.Lstat(filepath.Join(home, ".claude", "skills", "cully")); err == nil {
		t.Fatal("skill must not be written to the native skills folder")
	}
	// Installing again is a no-op, and uninstalling removes the links.
	if err := installMemorySkill("claude"); err != nil {
		t.Fatal(err)
	}
	if err := removeManagedMemorySkill("claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(runtimeSkillPath("claude")); !os.IsNotExist(err) {
		t.Fatalf("link survived uninstall: %v", err)
	}
	if _, err := os.Lstat(runtimeSkillPath("codex")); err != nil {
		t.Fatalf("uninstalling one agent removed another's link: %v", err)
	}
}

func TestLinkedSkillKeepsUserOwnedFiles(t *testing.T) {
	home := linkedSkillEnv(t)
	own := runtimeSkillPath("claude")
	if err := os.MkdirAll(filepath.Dir(own), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte("my own skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installMemorySkill("claude"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(own); string(b) != "my own skill\n" {
		t.Fatalf("user-owned skill was replaced: %q", b)
	}
	// A user-edited source is never overwritten either.
	src := filepath.Join(home, ".cully", "skills", "cully-setup", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installMemorySkill("claude"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(src); string(b) != "edited\n" {
		t.Fatalf("user-edited source was replaced: %q", b)
	}
}

func TestPlainCopyFromAnEarlierVersionBecomesALink(t *testing.T) {
	linkedSkillEnv(t)
	p := runtimeSkillPath("codex")
	if _, err := writeOwnedFile(p, managedSkillMarker, "old copy "+managedSkillMarker); err != nil {
		t.Fatal(err)
	}
	if err := installMemorySkill("codex"); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(p); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("earlier plain copy was not replaced by a link: %v", err)
	}
}

func mustEval(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
