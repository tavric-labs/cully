package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
)

func TestSecureDeleteIsOn(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var v int
	if err := s.db.QueryRow(`PRAGMA secure_delete`).Scan(&v); err != nil || v != 1 {
		t.Fatalf("secure_delete = %d %v", v, err)
	}
}

func TestRevisionsAreCapped(t *testing.T) {
	m, s := svc(t)
	ctx := context.Background()
	id := logFull(t, m, "o", memory.LogInput{Summary: "v0", EntryType: "work", Assistant: "claude"})
	for i := 1; i <= maxRevisions+5; i++ {
		if _, err := m.Execute(ctx, "o", memory.Request{Operation: "update", Update: &memory.UpdateInput{EntryID: id, Summary: strp(fmt.Sprintf("version %d", i))}}); err != nil {
			t.Fatal(err)
		}
	}
	revs, err := s.Revisions(ctx, "o", id)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != maxRevisions {
		t.Fatalf("%d revisions kept, want %d", len(revs), maxRevisions)
	}
	if revs[0].Summary != fmt.Sprintf("version %d", maxRevisions+5) {
		t.Fatalf("newest revision = %q", revs[0].Summary)
	}
}

func TestMigrateReportsUnreadableVersion(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(`UPDATE meta SET value='abc' WHERE key='schema_version'`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(context.Background(), s.db); err == nil {
		t.Fatal("a non-numeric schema_version was treated as a fresh file")
	}
}
