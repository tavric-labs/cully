package sqlite

import (
	"context"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
)

func TestForgetRemovesRecordsVectorsAndRevisionsOfOneOwner(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	add := func(owner, key, project string, emb []float32) string {
		res, err := memory.Service{Store: s}.Execute(ctx, owner, memory.Request{Operation: "capture", Capture: &memory.CaptureInput{Project: project,
			LogInput: memory.LogInput{Summary: "s " + key, Assistant: "claude", EntryType: "work", Key: key, Embedding: emb}}})
		if err != nil {
			t.Fatal(err)
		}
		return res.Entry.ID
	}
	a := add("me", "k1", "p", []float32{1, 0, 0})
	add("me", "k2", "p", []float32{0, 1, 0})
	add("me", "k3", "q", []float32{0, 0, 1})
	add("you", "k1", "p", []float32{1, 1, 0})
	n, err := s.Forget(ctx, "me", memory.ForgetInput{Project: "p"})
	if err != nil || n != 2 {
		t.Fatalf("forget: %d %v", n, err)
	}
	if revs, _ := s.Revisions(ctx, "me", a); len(revs) != 0 {
		t.Fatalf("revisions survive: %v", revs)
	}
	var left int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM entry_revisions`).Scan(&left); err != nil || left != 2 {
		t.Fatalf("revision rows left %d %v (want the other two records')", left, err)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM entry_vec`).Scan(&left); err != nil || left != 2 {
		t.Fatalf("vector rows left %d %v", left, err)
	}
	if got, _ := s.Browse(ctx, "you", memory.BrowseQuery{Limit: 10}); got.Total != 1 {
		t.Fatalf("other owner: %+v", got)
	}
	// % and _ in a search are literal
	if got, _ := s.Browse(ctx, "me", memory.BrowseQuery{Query: "%", Limit: 10}); got.Total != 0 {
		t.Fatalf("wildcard matched: %+v", got)
	}
}
