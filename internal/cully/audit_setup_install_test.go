package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallClaudeToleratesNullSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	p := filepath.Join(home, ".claude", "settings.json")
	os.WriteFile(p, []byte("null"), 0o644)
	if err := installClaude(); err != nil {
		t.Logf("clear error is acceptable: %v", err)
	}
}

func TestMCPConfigWritePreservesSymlinkAndMode(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "config.toml")
	os.MkdirAll(filepath.Dir(real), 0o755)
	os.WriteFile(real, []byte("model = \"x\"\n"), 0o644)
	os.Chmod(real, 0o644) // WriteFile applies the umask; the test needs this exact mode
	link := filepath.Join(dir, "config.toml")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	if err := addTOMLMCP(link, testMCPURL); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlinked config was replaced by a regular file")
	}
	b, _ := os.ReadFile(real)
	if !strings.Contains(string(b), "[mcp_servers.cully]") {
		t.Fatalf("target not updated: %s", b)
	}
	if fi, _ := os.Stat(real); fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode changed to %v", fi.Mode().Perm())
	}
}

func TestReplaceMCPTOMLWithSubtableAndComment(t *testing.T) {
	for name, text := range map[string]string{
		"comment":  "[mcp_servers.cully] # mine\nurl = \"https://old.example.test/mcp\"\n",
		"subtable": "[mcp_servers.cully]\nurl = \"https://old.example.test/mcp\"\n[mcp_servers.cully.env]\nA = \"b\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "config.toml")
			os.WriteFile(p, []byte(text), 0o600)
			if err := removeTOMLMCP(p, nil, true); err != nil {
				t.Fatal(err)
			}
			if err := addTOMLMCP(p, testMCPURL); err != nil {
				t.Fatalf("replace failed after forced removal: %v", err)
			}
		})
	}
}
