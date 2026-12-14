package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
)

func vecRows(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM entry_vec`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A rolled-back first embedding must not leave the store believing a vector table exists.
func TestRolledBackFirstVectorLeavesNoStaleDimension(t *testing.T) {
	m, s := svc(t)
	ctx := context.Background()
	plain, err := m.Execute(ctx, "a", logReq("log", "no vector yet", nil))
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.putVector(ctx, tx, "a", 1, "m", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if d := s.dims(ctx, s.db); d != 0 {
		t.Fatalf("dimension after rollback = %d, want 0", d)
	}
	// Before the fix these failed with "no such table: entry_vec" until the process restarted.
	if _, err := m.Execute(ctx, "a", memory.Request{Operation: "delete", ID: &memory.IDInput{EntryID: plain.Entry.ID}}); err != nil {
		t.Fatalf("delete after rollback: %v", err)
	}
	if _, err := m.Execute(ctx, "a", logReq("log", "now with a vector", []float32{1, 0})); err != nil {
		t.Fatalf("log with a vector after rollback: %v", err)
	}
	if vecRows(t, s) != 1 {
		t.Fatal("the vector was not stored")
	}
}

// Two handles on one file (the UI and an MCP stdio server) must agree on the vector table.
func TestHandlesOnTheSameFileSeeEachOthersVectorTable(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "shared.db")
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(path) // opened while there is no vector table yet
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ma, mb := memory.Service{Store: a}, memory.Service{Store: b}

	r, err := ma.Execute(ctx, "o", logReq("log", "made by a", []float32{1, 0}))
	if err != nil {
		t.Fatal(err)
	}
	// b did not create the table, but deleting the record must still remove its vector.
	if _, err := mb.Execute(ctx, "o", memory.Request{Operation: "delete", ID: &memory.IDInput{EntryID: r.Entry.ID}}); err != nil {
		t.Fatal(err)
	}
	if n := vecRows(t, a); n != 0 {
		t.Fatalf("%d orphan vector rows after delete through the other handle", n)
	}

	// An embedding-model switch through b (reset, new dimension) must be visible to a.
	if _, err := ma.Execute(ctx, "o", logReq("log", "again", []float32{1, 0})); err != nil {
		t.Fatal(err)
	}
	if err := b.ResetVectors(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := ma.Execute(ctx, "o", logReq("log", "new model", []float32{1, 0, 0})); err != nil {
		t.Fatalf("a kept the old dimension after b reset the index: %v", err)
	}
	st, err := a.VectorState(ctx)
	if err != nil || st.Dims != 3 {
		t.Fatalf("state %+v err %v", st, err)
	}
}
