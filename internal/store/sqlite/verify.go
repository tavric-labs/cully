package sqlite

import (
	"context"
	"fmt"

	"github.com/mcp-runtime/cully/internal/memory"
)

// Health implements memory.Diagnoser. It checks that the owner's records, full-text rows, vectors and
// provenance agree, and only reads. The integrity check covers the whole file, so it reports no one's data.
func (s *Store) Health(ctx context.Context, owner string) (memory.Health, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := memory.Health{Backend: "sqlite", Dims: s.dims(ctx, s.db), Model: s.vecModel(ctx, s.db)}
	if err := s.db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&h.Integrity); err != nil {
		return h, err
	}
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='schema_version'`).Scan(&h.SchemaVersion)
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM entries WHERE owner=?`, owner).Scan(&h.Entries); err != nil {
		return h, err
	}
	type check struct{ name, sql string }
	checks := []check{
		{"records missing from the full-text index", `SELECT count(*) FROM entries WHERE owner=? AND rowid NOT IN (SELECT rowid FROM entries_fts)`},
		{"revisions of a record with no current version", `SELECT count(*) FROM entry_revisions r JOIN entries e ON e.id=r.entry_id WHERE e.owner=? AND r.rev>e.rev`},
	}
	if h.Dims > 0 {
		checks = append(checks,
			check{"vectors owned by the owner without a record", `SELECT count(*) FROM entry_vec WHERE owner=? AND rowid NOT IN (SELECT rowid FROM entries)`},
			check{"vectors owned by another owner than their record", `SELECT count(*) FROM entry_vec v JOIN entries e ON e.rowid=v.rowid WHERE e.owner=? AND v.owner<>e.owner`},
			check{"records with a provenance row but no vector", `SELECT count(*) FROM embeddings b JOIN entries e ON e.id=b.entry_id WHERE e.owner=? AND e.rowid NOT IN (SELECT rowid FROM entry_vec)`},
			check{"vectors without a provenance row", `SELECT count(*) FROM entry_vec v WHERE v.owner=? AND v.rowid NOT IN (SELECT e.rowid FROM entries e JOIN embeddings b ON b.entry_id=e.id)`},
			check{"provenance rows with a stale text hash", `SELECT count(*) FROM embeddings b JOIN entries e ON e.id=b.entry_id WHERE e.owner=? AND b.model<>'unknown' AND b.text_hash IS NOT e.text_hash`},
		)
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM entry_vec WHERE owner=?`, owner).Scan(&h.Vectors); err != nil {
			return h, err
		}
	}
	// The index is external-content, so counting its rows reads the table it mirrors. integrity-check with rank=1
	// compares it with the table and fails when records are missing or stale.
	ftsName := "full-text index does not match the records"
	ftsBad := 0
	if _, err := s.db.ExecContext(ctx, `INSERT INTO entries_fts(entries_fts, rank) VALUES('integrity-check', 1)`); err != nil {
		ftsBad = 1
	}
	h.Checks = append(h.Checks, memory.Check{Name: ftsName, Count: ftsBad})
	for _, c := range checks {
		var n int
		if err := s.db.QueryRowContext(ctx, c.sql, owner).Scan(&n); err != nil {
			return h, fmt.Errorf("health check %q: %w", c.name, err)
		}
		h.Checks = append(h.Checks, memory.Check{Name: c.name, Count: n})
	}
	h.OK = h.Healthy()
	return h, nil
}

// Stats implements memory.Diagnoser: counts of the owner's records, by kind and status.
func (s *Store) Stats(ctx context.Context, owner string) (memory.Stats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := memory.Stats{Backend: "sqlite", ByKind: map[string]int{}, ByStatus: map[string]int{}, Dims: s.dims(ctx, s.db), Model: s.vecModel(ctx, s.db)}
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='schema_version'`).Scan(&st.SchemaVersion)
	for _, g := range []struct {
		col string
		out map[string]int
	}{{"kind", st.ByKind}, {"status", st.ByStatus}} {
		rs, err := s.db.QueryContext(ctx, `SELECT `+g.col+`, count(*) FROM entries WHERE owner=? GROUP BY 1`, owner)
		if err != nil {
			return st, err
		}
		for rs.Next() {
			var k string
			var n int
			if err := rs.Scan(&k, &n); err != nil {
				rs.Close()
				return st, err
			}
			g.out[k] = n
			if g.col == "kind" {
				st.Entries += n
			}
		}
		rs.Close()
		if err := rs.Err(); err != nil {
			return st, err
		}
	}
	for q, dst := range map[string]*int{
		`SELECT count(*) FROM sessions WHERE owner=?`: &st.Sessions,
		`SELECT count(*) FROM agents WHERE owner=?`:   &st.Agents,
	} {
		if err := s.db.QueryRowContext(ctx, q, owner).Scan(dst); err != nil {
			return st, err
		}
	}
	if st.Dims > 0 {
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM entry_vec WHERE owner=?`, owner).Scan(&st.Vectors); err != nil {
			return st, err
		}
	}
	_ = s.db.QueryRowContext(ctx, `SELECT min(occurred_at), max(occurred_at) FROM entries WHERE owner=?`, owner).Scan(&st.Oldest, &st.Newest)
	return st, nil
}
