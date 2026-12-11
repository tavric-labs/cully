package cully

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSwitchingModeReportsConflictsThenReplacesWithABackup(t *testing.T) {
	m, _ := setupFixture(t)
	e := newSetupEngine(m)
	if _, err := e.SetMode("local", ""); err != nil {
		t.Fatalf("local: %v", err)
	}
	const url = "https://mcp.example.com/mcp"

	// Without permission nothing is written and every agent is named with what it points at now.
	before := map[string][]byte{}
	for _, a := range []string{"claude", "codex", "cursor"} {
		spec, _ := lookupAgentSpec(a)
		p, _ := spec.MCPPath()
		before[a], _ = os.ReadFile(p)
	}
	_, err := e.SetModeReplace("mcp", url, false)
	var c *setupConflictError
	if !errors.As(err, &c) || len(c.Conflicts) != 3 {
		t.Fatalf("want a conflict for all three agents, got %v", err)
	}
	for _, x := range c.Conflicts {
		if !strings.Contains(x.Current, "Local mode") || x.Path == "" || x.Name == "" {
			t.Fatalf("conflict does not say what it points at: %+v", x)
		}
	}
	if e.State().Mode != "local" {
		t.Fatalf("a refused switch changed the stored mode to %q", e.State().Mode)
	}
	for a, b := range before {
		spec, _ := lookupAgentSpec(a)
		p, _ := spec.MCPPath()
		if now, _ := os.ReadFile(p); string(now) != string(b) {
			t.Fatalf("%s config changed although the switch was refused", a)
		}
	}

	// With permission each file is backed up first and only the cully entry changes.
	st, err := e.SetModeReplace("mcp", url, true)
	if err != nil || st.Mode != "mcp" {
		t.Fatalf("replace: %+v %v", st, err)
	}
	for a, old := range before {
		spec, _ := lookupAgentSpec(a)
		p, _ := spec.MCPPath()
		now, _ := os.ReadFile(p)
		if !strings.Contains(string(now), url) || strings.Contains(string(now), `"serve"`) {
			t.Fatalf("%s was not switched to the server: %s", a, now)
		}
		backups, _ := filepath.Glob(p + ".cully-backup-*")
		if len(backups) != 1 {
			t.Fatalf("%s: want one backup, got %v", a, backups)
		}
		if got, _ := os.ReadFile(backups[0]); string(got) != string(old) {
			t.Fatalf("%s backup is not the file as it was", a)
		}
	}
	// And back again, the same way.
	if _, err := e.SetModeReplace("local", "", true); err != nil {
		t.Fatalf("back to local: %v", err)
	}
	assertLocalSetupMCP(t)
}

func TestReplacingAnEntryKeepsTheRestOfTheConfig(t *testing.T) {
	m, _ := setupFixture(t)
	spec, _ := lookupAgentSpec("claude")
	p, _ := spec.MCPPath()
	if err := os.WriteFile(p, []byte(`{"theme":"dark","mcpServers":{"other":{"url":"https://o.example/mcp"},"cully":{"url":"https://old.example/mcp","headers":{"X":"1"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newSetupEngine(m).SetModeReplace("mcp", "https://new.example/mcp", true); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	s := string(b)
	if !strings.Contains(s, `"theme": "dark"`) || !strings.Contains(s, "https://o.example/mcp") || !strings.Contains(s, "https://new.example/mcp") || strings.Contains(s, "old.example") {
		t.Fatalf("replacement disturbed other settings or kept the old entry: %s", s)
	}
}

func TestSetupStateSaysWhereTheChosenModeKeepsItsData(t *testing.T) {
	m, _ := setupFixture(t)
	e := newSetupEngine(m)
	if s := e.State().Storage; s.Mode != "" || len(s.Files) != 0 {
		t.Fatalf("storage before a choice: %+v", s)
	}
	if _, err := e.SetMode("local", ""); err != nil {
		t.Fatal(err)
	}
	s := e.State().Storage
	if s.Mode != "local" || len(s.Files) != 2 || s.Files[0].Path != uiStorePath() || s.Files[1].Path != MemoryDBPath() {
		t.Fatalf("local storage = %+v", s)
	}
	for _, f := range s.Files {
		if f.Label == "" || f.Holds == "" {
			t.Fatalf("file without a description: %+v", f)
		}
	}
}
