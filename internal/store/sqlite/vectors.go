package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"math"

	vec "github.com/asg017/sqlite-vec-go-bindings/ncruces"
	"github.com/mcp-runtime/cully/internal/embed"
	"github.com/mcp-runtime/cully/internal/memory"
)

var _ memory.VectorAdmin = (*Store)(nil)

// neighbors returns the owner's active records nearest to v. sqlite-vec reports L2 distance; for unit-length
// vectors cosine = 1 - d^2/2, so v is normalised here and the stored vectors are expected to be unit length
// (the embedding worker's are).
func (s *Store) neighbors(ctx context.Context, tx *sql.Tx, owner string, v []float32, k int) ([]memory.Neighbor, error) {
	if d := s.dims(ctx, s.querier(tx)); d == 0 || len(v) != d {
		return nil, nil
	}
	q := embed.Normalize(append([]float32(nil), v...))
	blob, err := vec.SerializeFloat32(q)
	if err != nil {
		return nil, err
	}
	const sel = `SELECT rowid, distance FROM entry_vec WHERE embedding MATCH ? AND owner=? AND k=?`
	var rs *sql.Rows
	if tx != nil {
		rs, err = tx.QueryContext(ctx, sel, blob, owner, k*2)
	} else {
		rs, err = s.db.QueryContext(ctx, sel, blob, owner, k*2)
	}
	if err != nil {
		return nil, err
	}
	type hit struct {
		rowid int64
		d     float64
	}
	var hits []hit
	for rs.Next() {
		var h hit
		if err := rs.Scan(&h.rowid, &h.d); err != nil {
			rs.Close()
			return nil, err
		}
		hits = append(hits, h)
	}
	rs.Close()
	var out []memory.Neighbor
	for _, h := range hits {
		if len(out) >= k {
			break
		}
		var n memory.Neighbor
		var key, src sql.NullString
		var locked int
		row := `SELECT id, dedupe_key, summary, locked, source, kind FROM entries WHERE rowid=? AND owner=? AND status='active'`
		var qr *sql.Row
		if tx != nil {
			qr = tx.QueryRowContext(ctx, row, h.rowid, owner)
		} else {
			qr = s.db.QueryRowContext(ctx, row, h.rowid, owner)
		}
		if err := qr.Scan(&n.ID, &key, &n.Summary, &locked, &src, &n.Kind); err != nil {
			if err == sql.ErrNoRows {
				continue
			}
			return nil, err
		}
		n.Key, n.Source, n.Locked = key.String, src.String, locked == 1
		n.Score = math.Max(-1, math.Min(1, 1-h.d*h.d/2))
		out = append(out, n)
	}
	return out, nil
}

// checkVector refuses vectors the index cannot compare: empty, NaN or infinite.
func checkVector(v []float32) error {
	if len(v) == 0 {
		return fmt.Errorf("%w: the vector is empty", memory.ErrInvalid)
	}
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return fmt.Errorf("%w: the vector contains NaN or Inf", memory.ErrInvalid)
		}
	}
	return nil
}

// Nearest implements memory.VectorAdmin.
func (s *Store) Nearest(ctx context.Context, owner string, v []float32, k int) ([]memory.Neighbor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if k <= 0 || k > 50 {
		k = 10
	}
	if err := checkVector(v); err != nil {
		return nil, err
	}
	if d := s.dims(ctx, s.db); d > 0 && len(v) != d {
		return nil, fmt.Errorf("%w: the vector has %d dimensions but this store uses %d", memory.ErrInvalid, len(v), d)
	}
	return s.neighbors(ctx, nil, owner, v, k)
}

// VectorState implements memory.VectorAdmin.
func (s *Store) VectorState(ctx context.Context) (memory.VectorState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := memory.VectorState{Dims: s.dims(ctx, s.db), Model: s.vecModel(ctx, s.db)}
	if st.Dims > 0 {
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM embeddings`).Scan(&st.Vectors); err != nil {
			return st, err
		}
		if st.Model == "" {
			st.Model = "caller"
		}
	}
	return st, nil
}

// ResetVectors drops the vector index and every provenance row, so a different model (and dimension) can start
// fresh. Records are untouched. Unembedded then lists every record again.
func (s *Store) ResetVectors(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`DROP TABLE IF EXISTS entry_vec`, `DELETE FROM embeddings`, `DELETE FROM meta WHERE key IN ('embedding_dims','embedding_model')`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

// Unembedded lists up to limit active records of owner that have no vector from model for their current text.
func (s *Store) Unembedded(ctx context.Context, owner, model string, limit int) ([]memory.Unembedded, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rs, err := s.db.QueryContext(ctx, `SELECT e.id, e.summary, e.approach, e.outcome, e.issue, e.learning, e.next_steps FROM entries e
LEFT JOIN embeddings m ON m.entry_id=e.id AND m.model=? AND m.text_hash IS e.text_hash
WHERE e.owner=? AND e.status='active' AND m.entry_id IS NULL ORDER BY e.updated_at DESC LIMIT ?`, model, owner, limit)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []memory.Unembedded
	for rs.Next() {
		var id, summary string
		var a, o, i, l, n *string
		if err := rs.Scan(&id, &summary, &a, &o, &i, &l, &n); err != nil {
			return nil, err
		}
		out = append(out, memory.Unembedded{ID: id, Text: memory.EmbedText(summary, a, o, i, l, n)})
	}
	return out, rs.Err()
}

// SetVector stores the vector of an existing record, replacing any earlier one.
func (s *Store) SetVector(ctx context.Context, owner, id, model string, v []float32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if model == "" || model == "caller" {
		return fmt.Errorf("%w: name the model that made the vector", memory.ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var rowid int64
	var hash sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT rowid, text_hash FROM entries WHERE owner=? AND id=?`, owner, id).Scan(&rowid, &hash); err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("%w: no such record", memory.ErrInvalid)
		}
		return err
	}
	if err := s.storeVector(ctx, tx, owner, rowid, id, model, v, hash.String); err != nil {
		return err
	}
	return tx.Commit()
}
