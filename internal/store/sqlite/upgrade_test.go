package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
)

func TestOpenLegacyVectorDatabase(t *testing.T) {
	// This synthetic fixture was written with go-sqlite3 v0.19.0 and
	// asg017/sqlite-vec-go-bindings v0.1.6, before the wasm2go migration.
	data, err := os.ReadFile("testdata/legacy-vec016.db")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "memory.db")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	var version string
	if err := s.db.QueryRow("SELECT sqlite_version()").Scan(&version); err != nil || version != "3.55.0" {
		t.Fatalf("SQLite version = %q, %v; want 3.55.0", version, err)
	}
	ctx := context.Background()
	m := memory.Service{Store: s}
	query := memory.Request{Operation: "recall", Search: &memory.SearchInput{Query: "schema upgrade", Embedding: []float32{1, 0, 0}, Limit: 5}}
	got, err := m.Execute(ctx, "alice", query)
	if err != nil || len(got.Entries) != 2 || got.Entries[0].Summary != "legacy database migration" {
		t.Fatalf("legacy vector recall: %v %+v", err, got)
	}
	keywords, err := m.Execute(ctx, "alice", memory.Request{Operation: "search", Search: &memory.SearchInput{Query: "migration"}})
	if err != nil || len(keywords.Entries) != 1 || keywords.Entries[0].Summary != "legacy database migration" {
		t.Fatalf("legacy keyword search: %v %+v", err, keywords)
	}
	added, err := m.Execute(ctx, "alice", logReq("log", "new vector after upgrade", []float32{0, 0, 1}))
	if err != nil || added.Entry == nil {
		t.Fatalf("new vector: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m.Store = s
	got, err = m.Execute(ctx, "alice", query)
	if err != nil || len(got.Entries) != 3 {
		t.Fatalf("recall after reopen: %v %+v", err, got)
	}
}
