package sqlite

import (
	"context"
	"errors"
	"math"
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

func TestSetVectorAndNearestRefuseBadVectors(t *testing.T) {
	m, s := svc(t)
	ctx := context.Background()
	res, err := m.Execute(ctx, "a", logReq("log", "plain", nil))
	if err != nil {
		t.Fatal(err)
	}
	id := res.Entry.ID
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for _, v := range [][]float32{nil, {}, {1, nan}, {inf, 0}} {
		if err := s.SetVector(ctx, "a", id, "m", v); !errors.Is(err, memory.ErrInvalid) {
			t.Fatalf("SetVector(%v) = %v, want ErrInvalid", v, err)
		}
	}
	if d := s.dims(ctx, s.db); d != 0 {
		t.Fatalf("a refused vector fixed the dimension at %d", d)
	}
	if err := s.SetVector(ctx, "a", id, "m", []float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVector(ctx, "a", id, "m", []float32{1, 0, 0}); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("wrong-length SetVector = %v, want ErrInvalid", err)
	}
	for _, v := range [][]float32{nil, {1, nan}, {inf, 0}, {1, 0, 0}} {
		if _, err := s.Nearest(ctx, "a", v, 5); !errors.Is(err, memory.ErrInvalid) {
			t.Fatalf("Nearest(%v) = %v, want ErrInvalid", v, err)
		}
	}
	if n, err := s.Nearest(ctx, "a", []float32{1, 0}, 5); err != nil || len(n) != 1 {
		t.Fatalf("Nearest good vector = %v, %v", n, err)
	}
}

// Decision: deleting a record clears the other records' superseded_by / supersedes_id pointers to it and the
// entry_links rows that point at it; the superseded record keeps its status.
func TestDeleteClearsDanglingPointers(t *testing.T) {
	m, s := svc(t)
	ctx := context.Background()
	old, _ := m.Execute(ctx, "a", logReq("log", "old decision", nil))
	req := logReq("log", "new decision", nil)
	req.Log.Supersedes = &old.Entry.ID
	nw, err := m.Execute(ctx, "a", req)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := m.Execute(ctx, "a", logReq("log", "linked note", nil))
	if _, err := s.db.Exec(`INSERT INTO entry_links(entry_id,to_id,rel) VALUES(?,?,'related'),(?,?,'related')`, other.Entry.ID, nw.Entry.ID, nw.Entry.ID, other.Entry.ID); err != nil {
		t.Fatal(err)
	}
	count := func(q string, args ...any) int {
		var n int
		if err := s.db.QueryRow(q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	del := func(id string) {
		if _, err := m.Execute(ctx, "a", memory.Request{Operation: "delete", ID: &memory.IDInput{EntryID: id}}); err != nil {
			t.Fatal(err)
		}
	}
	if count(`SELECT count(*) FROM entries WHERE id=? AND superseded_by=?`, old.Entry.ID, nw.Entry.ID) != 1 {
		t.Fatal("setup: old record is not marked superseded")
	}
	del(nw.Entry.ID)
	if n := count(`SELECT count(*) FROM entries WHERE superseded_by IS NOT NULL OR supersedes_id IS NOT NULL`); n != 0 {
		t.Fatalf("%d dangling supersede pointers", n)
	}
	if n := count(`SELECT count(*) FROM entry_links`); n != 0 {
		t.Fatalf("%d dangling links", n)
	}
	if count(`SELECT count(*) FROM entries WHERE id=? AND status='superseded'`, old.Entry.ID) != 1 {
		t.Fatal("the superseded record should keep its status")
	}
	// The other direction: deleting the old record clears the new one's supersedes_id.
	old2, _ := m.Execute(ctx, "a", logReq("log", "older", nil))
	req = logReq("log", "newer", nil)
	req.Log.Supersedes = &old2.Entry.ID
	nw2, _ := m.Execute(ctx, "a", req)
	del(old2.Entry.ID)
	if count(`SELECT count(*) FROM entries WHERE id=? AND supersedes_id IS NULL`, nw2.Entry.ID) != 1 {
		t.Fatal("supersedes_id still points at the deleted record")
	}
}
