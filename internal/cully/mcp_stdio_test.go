package cully

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStdioMCPIsAddedIdempotentlyAndRemovedOnlyWhenOurs(t *testing.T) {
	ep := StdioEndpoint("/opt/cully/bin/cully")
	for name, kind := range map[string]string{"claude.json": "json-http", "cursor.json": "json", "config.toml": "toml"} {
		path := filepath.Join(t.TempDir(), name)
		add := func() error {
			if kind == "toml" {
				return addTOMLMCP(path, ep)
			}
			return addJSONMCP(path, ep, kind == "json-http")
		}
		remove := func() error {
			if kind == "toml" {
				return removeTOMLMCPIfMatching(path, []string{ep})
			}
			return removeJSONMCPIfMatching(path, []string{ep})
		}
		if err := add(); err != nil {
			t.Fatalf("%s add: %v", name, err)
		}
		if err := add(); err != nil {
			t.Fatalf("%s second add must be a no-op: %v", name, err)
		}
		b, _ := os.ReadFile(path)
		if !strings.Contains(string(b), "/opt/cully/bin/cully") || !strings.Contains(string(b), "mcp-stdio") || strings.Contains(string(b), "url") {
			t.Fatalf("%s content: %s", name, b)
		}
		if err := remove(); err != nil {
			t.Fatal(err)
		}
		b, _ = os.ReadFile(path)
		if strings.Contains(string(b), "cully") {
			t.Fatalf("%s still has the entry: %s", name, b)
		}
	}
	// A different command under the same name is the user's own and is left alone.
	path := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(path, []byte(`{"mcpServers":{"cully":{"command":"/usr/bin/other","args":["x"]}}}`), 0o600)
	if err := removeJSONMCPIfMatching(path, []string{ep}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "/usr/bin/other") {
		t.Fatal("someone else's entry was removed")
	}
	if err := addJSONMCP(path, ep, true); err == nil {
		t.Fatal("a different cully entry must not be overwritten")
	}
}
