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
	v, err := st.Verify(ctx)
	if err != nil || !v.OK() || v.Entries != 12 || v.Vectors != 12 || v.Dims != 64 {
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
	v, err := st.Verify(ctx)
	if err != nil || v.OK() {
		t.Fatalf("an orphaned vector passed verification: %+v, err = %v", v, err)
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
