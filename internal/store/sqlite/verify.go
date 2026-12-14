package sqlite

import (
	"context"
	"fmt"
)

// Check is one consistency check: Count is how many rows broke it, so 0 is healthy.
type Check struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Verification is the result of Verify. Integrity is the output of PRAGMA integrity_check ("ok" when healthy).
type Verification struct {
	SchemaVersion string  `json:"schema_version"`
	Entries       int     `json:"entries"`
	Vectors       int     `json:"vectors"`
	Dims          int     `json:"dims"`
	Model         string  `json:"model,omitempty"`
	Integrity     string  `json:"integrity"`
	Checks        []Check `json:"checks"`
}

// OK reports whether the database passed every check.
func (v Verification) OK() bool {
	if v.Integrity != "ok" {
		return false
	}
	for _, c := range v.Checks {
		if c.Count != 0 {
			return false
		}
	}
	return true
}

// Verify checks that records, full-text rows, vectors and their provenance agree. It only reads.
func (s *Store) Verify(ctx context.Context) (Verification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var v Verification
	v.Dims, v.Model = s.dims(ctx, s.db), s.vecModel(ctx, s.db)
	if err := s.db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&v.Integrity); err != nil {
		return v, err
	}
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='schema_version'`).Scan(&v.SchemaVersion)
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM entries`).Scan(&v.Entries); err != nil {
		return v, err
	}
	queries := []Check{
		{Name: "full-text rows missing a record or count mismatch"},
		{Name: "embeddings without a record"},
		{Name: "revisions without a record"},
	}
	sqls := []string{
		`SELECT abs((SELECT count(*) FROM entries) - (SELECT count(*) FROM entries_fts))`,
		`SELECT count(*) FROM embeddings WHERE entry_id NOT IN (SELECT id FROM entries)`,
		`SELECT count(*) FROM entry_revisions WHERE entry_id NOT IN (SELECT id FROM entries)`,
	}
	if v.Dims > 0 {
		queries = append(queries,
			Check{Name: "vectors without a record"},
			Check{Name: "vectors owned by another owner than their record"},
			Check{Name: "records with a provenance row but no vector"},
			Check{Name: "vectors without a provenance row"},
			Check{Name: "provenance rows with a stale text hash"},
		)
		sqls = append(sqls,
			`SELECT count(*) FROM entry_vec WHERE rowid NOT IN (SELECT rowid FROM entries)`,
			`SELECT count(*) FROM entry_vec v JOIN entries e ON e.rowid=v.rowid WHERE v.owner<>e.owner`,
			`SELECT count(*) FROM embeddings b JOIN entries e ON e.id=b.entry_id WHERE e.rowid NOT IN (SELECT rowid FROM entry_vec)`,
			`SELECT count(*) FROM entry_vec WHERE rowid NOT IN (SELECT e.rowid FROM entries e JOIN embeddings b ON b.entry_id=e.id)`,
			`SELECT count(*) FROM embeddings b JOIN entries e ON e.id=b.entry_id WHERE b.model<>'unknown' AND b.text_hash IS NOT e.text_hash`,
		)
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM entry_vec`).Scan(&v.Vectors); err != nil {
			return v, err
		}
	}
	for i, q := range sqls {
		if err := s.db.QueryRowContext(ctx, q).Scan(&queries[i].Count); err != nil {
			return v, fmt.Errorf("verify %q: %w", queries[i].Name, err)
		}
	}
	v.Checks = queries
	return v, nil
}
