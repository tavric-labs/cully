package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	vec "github.com/asg017/sqlite-vec-go-bindings/ncruces"
	"github.com/mcp-runtime/cully/internal/embed"
	"github.com/mcp-runtime/cully/internal/memory"
)

func TestVerifyCleanAfterWritesAndReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "memory.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m := memory.Service{Store: st}
	e := &embed.Fake{Name: "m1", Size: 64}
	for i := 0; i < 12; i++ {
		owner := fmt.Sprintf("o%d", i%2)
		if _, err := m.Execute(ctx, owner, capReq(e, fmt.Sprintf("k/%d", i), fmt.Sprintf("record %d about topic %d", i, i*7), nil)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 4; i++ { // rewrite the text of some records
		if _, err := m.Execute(ctx, fmt.Sprintf("o%d", i%2), capReq(e, fmt.Sprintf("k/%d", i), fmt.Sprintf("rewritten %d with other words %d", i, i*13), nil)); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	v, err := st.Health(ctx, "o0")
	if err != nil || !v.OK || v.Entries != 6 || v.Vectors != 6 || v.Dims != 64 {
		t.Fatalf("verification = %+v, err = %v", v, err)
	}
}

func TestVerifyReportsOrphanedVector(t *testing.T) {
	ctx := context.Background()
	m, st := svc(t)
	e := &embed.Fake{Name: "m1", Size: 16}
	if _, err := m.Execute(ctx, "me", capReq(e, "k/1", "one record", nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO entry_vec(rowid, owner, embedding) VALUES(9999,'me',?)`, mustBlob(t, make([]float32, 16))); err != nil {
		t.Fatal(err)
	}
	v, err := st.Health(ctx, "me")
	if err != nil || v.OK {
		t.Fatalf("an orphaned vector passed verification: %+v, err = %v", v, err)
	}
}

func TestStatsAndHealthAreScopedToTheOwner(t *testing.T) {
	ctx := context.Background()
	m, st := svc(t)
	e := &embed.Fake{Name: "m1", Size: 16}
	for i, owner := range []string{"a", "a", "b"} {
		if _, err := m.Execute(ctx, owner, capReq(e, fmt.Sprintf("k/%d", i), fmt.Sprintf("record %d about topic %d", i, i*5), nil)); err != nil {
			t.Fatal(err)
		}
	}
	s, err := st.Stats(ctx, "a")
	if err != nil || s.Entries != 2 || s.Vectors != 2 || s.Dims != 16 || s.Model != "m1" || s.ByKind["reference"] != 2 || s.ByStatus["active"] != 2 {
		t.Fatalf("stats = %+v, err = %v", s, err)
	}
	if h, err := st.Health(ctx, "b"); err != nil || !h.OK || h.Entries != 1 {
		t.Fatalf("health = %+v, err = %v", h, err)
	}
	if s, _ := st.Stats(ctx, "nobody"); s.Entries != 0 || s.Vectors != 0 {
		t.Fatalf("another owner's data leaked into the stats: %+v", s)
	}
}

func mustBlob(t *testing.T, v []float32) []byte {
	t.Helper()
	b, err := vec.SerializeFloat32(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestVerifyReportsFullTextIndexMissingARecord(t *testing.T) {
	ctx := context.Background()
	m, st := svc(t)
	if _, err := m.Execute(ctx, "me", logReq("log", "alpha beta", nil)); err != nil {
		t.Fatal(err)
	}
	if h, err := st.Health(ctx, "me"); err != nil || !h.OK {
		t.Fatalf("a fresh store is unhealthy: %+v, err = %v", h, err)
	}
	// Drop the record from the index only, as a crashed writer or an old build could.
	if _, err := st.db.Exec(`INSERT INTO entries_fts(entries_fts, rowid, summary, approach, outcome, issue, learning, next_steps) SELECT 'delete', rowid, summary, approach, outcome, issue, learning, next_steps FROM entries`); err != nil {
		t.Fatal(err)
	}
	h, err := st.Health(ctx, "me")
	if err != nil || h.OK {
		t.Fatalf("a record missing from the full-text index passed verification: %+v, err = %v", h, err)
	}
}
