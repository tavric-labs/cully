package postgres

import (
	"context"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/storetest"
)

// TestStoreContract runs the shared suite; it skips unless CULLY_TEST_DATABASE_URL is set, like the other
// database tests.
func TestStoreContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) memory.Repository { return testStore(t) })
}

func TestDeleteCascadesToRevisionsAndRefs(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	m := memory.Service{Store: s}
	out, err := m.Execute(ctx, "owner-a", memory.Request{Operation: "capture", Capture: &memory.CaptureInput{LogInput: memory.LogInput{Key: "k", Summary: "one", Assistant: "claude", Refs: []string{"a.go"}}}})
	if err != nil {
		t.Fatal(err)
	}
	count := func(table string) int {
		var n int
		if err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count("cully_entry_revisions") != 1 || count("cully_entry_refs") != 1 {
		t.Fatal("capture wrote no revision or ref")
	}
	if _, err := m.Execute(ctx, "owner-a", memory.Request{Operation: "delete", ID: &memory.IDInput{EntryID: out.Entry.ID}}); err != nil {
		t.Fatal(err)
	}
	if count("cully_entry_revisions") != 0 || count("cully_entry_refs") != 0 {
		t.Fatal("delete left revisions or refs behind")
	}
}

func TestTextHashMatchesGo(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	m := memory.Service{Store: s}
	a := "approach"
	out, err := m.Execute(ctx, "owner-a", memory.Request{Operation: "log", Log: &memory.LogInput{Summary: "héllo", Approach: &a, Assistant: "claude"}})
	if err != nil {
		t.Fatal(err)
	}
	var sqlHash string
	if err := s.Pool.QueryRow(ctx, "SELECT "+hashSQL+" FROM cully_entries WHERE id=$1::uuid", out.Entry.ID).Scan(&sqlHash); err != nil {
		t.Fatal(err)
	}
	if want := memory.TextHash("héllo", &a, nil, nil, nil, nil); sqlHash != want {
		t.Fatalf("SQL hash %s != Go hash %s", sqlHash, want)
	}
}

func TestCapabilities(t *testing.T) {
	s := &Store{}
	if c := s.Capabilities(); c.Backend != "postgres" || !c.Upsert || c.Semantic != "none" {
		t.Fatalf("without Mem0 = %+v", c)
	}
	s.Mem0Enabled = true
	if c := s.Capabilities(); c.Semantic != "mem0" || c.Embedder != "mem0" {
		t.Fatalf("with Mem0 = %+v", c)
	}
}
