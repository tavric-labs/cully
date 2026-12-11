package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mcp-runtime/cully/internal/memory"
)

// Capabilities implements memory.CapabilityReporter.
func (s *Store) Capabilities() memory.Capabilities {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := memory.Capabilities{Backend: "sqlite", Upsert: true, FullText: true, Semantic: "none", Embedder: "none"}
	if s.dim > 0 {
		c.Semantic, c.Embedder = "vector", "caller"
	}
	return c
}

func nullIf(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// insertEntry writes one record with its quality fields, revision 1, refs and any supersession, inside tx.
func (s *Store) insertEntry(ctx context.Context, tx *sql.Tx, owner string, v *memory.LogInput, source, hash string) (id string, err error) {
	when := time.Now().UTC()
	if v.OccurredAt != "" {
		if t, perr := time.Parse(time.RFC3339, v.OccurredAt); perr == nil {
			when = t.UTC()
		}
	}
	kind, status := v.Kind, v.Status
	if kind == "" {
		kind = memory.KindFor(v.EntryType)
	}
	if status == "" {
		status = "active"
	}
	locked := 0
	if v.Locked != nil && *v.Locked {
		locked = 1
	}
	id, stamp := uuid.NewString(), now()
	if v.Supersedes != nil {
		r, err := tx.ExecContext(ctx, `UPDATE entries SET status='superseded', superseded_by=?, updated_at=? WHERE owner=? AND id=? AND id<>?`, id, stamp, owner, *v.Supersedes, id)
		if err != nil {
			return "", err
		}
		if n, _ := r.RowsAffected(); n == 0 {
			return "", fmt.Errorf("%w: supersedes names no record of yours", memory.ErrInvalid)
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO entries(id,owner,session_ref,agent_session_id,entry_type,summary,approach,outcome,issue,learning,next_steps,assistant,occurred_at,created_at,updated_at,
dedupe_key,kind,area,project,status,source,locked,rev,text_hash,supersedes_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,1,?,?)`,
		id, owner, v.SessionRef, v.AgentSessionID, v.EntryType, v.Summary, v.Approach, v.Outcome, v.Issue, v.Learning, v.NextSteps, v.Assistant, when.Format(tsLayout), stamp, stamp,
		nullIf(v.Key), kind, nullIf(v.Area), nullIf(v.Project), status, source, locked, hash, v.Supersedes)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") && v.Key != "" {
			return "", fmt.Errorf("%w: an active record with key %q already exists; use capture to update it", memory.ErrConflict, v.Key)
		}
		return "", err
	}
	if err := s.writeRevision(ctx, tx, id, 1, v.Summary, v.Approach, v.Outcome, v.Issue, v.Learning, v.NextSteps, hash, source); err != nil {
		return "", err
	}
	if err := s.setRefs(ctx, tx, id, v.Refs); err != nil {
		return "", err
	}
	if len(v.Embedding) > 0 {
		rowid, _ := res.LastInsertId()
		if err := s.storeVector(ctx, tx, owner, rowid, id, v.Embedding, hash); err != nil {
			return "", err
		}
	}
	return id, nil
}

func (s *Store) writeRevision(ctx context.Context, tx *sql.Tx, id string, rev int, summary string, a, o, i, l, n *string, hash, source string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO entry_revisions(entry_id,rev,summary,approach,outcome,issue,learning,next_steps,text_hash,source,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		id, rev, summary, a, o, i, l, n, hash, nullIf(source), now())
	return err
}

func (s *Store) setRefs(ctx context.Context, tx *sql.Tx, id string, refs []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM entry_refs WHERE entry_id=?`, id); err != nil {
		return err
	}
	for _, r := range refs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO entry_refs(entry_id,ref) VALUES(?,?)`, id, r); err != nil {
			return err
		}
	}
	return nil
}

// storeVector replaces the record's vector and notes its provenance.
func (s *Store) storeVector(ctx context.Context, tx *sql.Tx, owner string, rowid int64, id string, v []float32, hash string) error {
	if s.dim > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM entry_vec WHERE rowid=?`, rowid); err != nil {
			return err
		}
	}
	if err := s.putVector(ctx, tx, owner, rowid, v); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO embeddings(entry_id,model,dims,text_hash,created_at) VALUES(?,'caller',?,?,?) ON CONFLICT(entry_id,model) DO UPDATE SET dims=excluded.dims, text_hash=excluded.text_hash, created_at=excluded.created_at`, id, len(v), hash, now())
	return err
}

// capture upserts by (owner, key). It never overwrites a locked or user-edited record and writes nothing when
// the source fingerprint is unchanged.
func (s *Store) capture(ctx context.Context, owner string, c *memory.CaptureInput) (memory.Result, error) {
	v, hash := &c.LogInput, c.Hash()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return memory.Result{}, err
	}
	defer tx.Rollback()
	var id, oldHash, src sql.NullString
	var rev, locked int
	var rowid int64
	err = tx.QueryRowContext(ctx, `SELECT rowid, id, rev, text_hash, locked, source FROM entries WHERE owner=? AND dedupe_key=? AND status='active'`, owner, v.Key).Scan(&rowid, &id, &rev, &oldHash, &locked, &src)
	outcome := memory.CaptureCreated
	switch {
	case errors.Is(err, sql.ErrNoRows):
		nid, err := s.insertEntry(ctx, tx, owner, v, "session", hash)
		if err != nil {
			return memory.Result{}, err
		}
		id.String = nid
	case err != nil:
		return memory.Result{}, err
	case locked == 1 || src.String == "user":
		outcome = memory.CaptureLocked
	case oldHash.String == hash:
		outcome = memory.CaptureUnchanged
	default:
		outcome = memory.CaptureUpdated
		kind := v.Kind
		if kind == "" {
			kind = memory.KindFor(v.EntryType)
		}
		stamp := now()
		if _, err := tx.ExecContext(ctx, `UPDATE entries SET summary=?,approach=?,outcome=?,issue=?,learning=?,next_steps=?,entry_type=?,kind=?,area=?,project=?,rev=rev+1,text_hash=?,source='session',verified_at=?,updated_at=? WHERE id=?`,
			v.Summary, v.Approach, v.Outcome, v.Issue, v.Learning, v.NextSteps, v.EntryType, kind, nullIf(v.Area), nullIf(v.Project), hash, stamp, stamp, id.String); err != nil {
			return memory.Result{}, err
		}
		if err := s.writeRevision(ctx, tx, id.String, rev+1, v.Summary, v.Approach, v.Outcome, v.Issue, v.Learning, v.NextSteps, hash, "session"); err != nil {
			return memory.Result{}, err
		}
		if v.Refs != nil {
			if err := s.setRefs(ctx, tx, id.String, v.Refs); err != nil {
				return memory.Result{}, err
			}
		}
		if len(v.Embedding) > 0 {
			if err := s.storeVector(ctx, tx, owner, rowid, id.String, v.Embedding, hash); err != nil {
				return memory.Result{}, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return memory.Result{}, err
	}
	e, err := s.one(ctx, owner, id.String)
	return memory.Result{Entry: e, Outcome: outcome}, err
}

// afterUpdate records the edit as a new revision. A hand edit marks the record user-edited so capture leaves it alone.
func (s *Store) afterUpdate(ctx context.Context, tx *sql.Tx, owner, id string) error {
	var summary string
	var a, o, i, l, n *string
	var rev int
	if err := tx.QueryRowContext(ctx, `SELECT summary,approach,outcome,issue,learning,next_steps,rev FROM entries WHERE owner=? AND id=?`, owner, id).Scan(&summary, &a, &o, &i, &l, &n, &rev); err != nil {
		return err
	}
	hash := memory.TextHash(summary, a, o, i, l, n)
	if _, err := tx.ExecContext(ctx, `UPDATE entries SET text_hash=? WHERE id=?`, hash, id); err != nil {
		return err
	}
	return s.writeRevision(ctx, tx, id, rev, summary, a, o, i, l, n, hash, "user")
}

// dryRun reports what a log or capture would do, without writing. A capture follows the capture rules for an
// existing key; a new record whose text matches an active record is a duplicate candidate.
func (s *Store) dryRun(ctx context.Context, owner string, v *memory.LogInput, hash string, capture bool) (memory.Result, error) {
	out := memory.Result{DryRun: true, Outcome: memory.CaptureCreated}
	if v.Key != "" {
		var id string
		var oldHash, src sql.NullString
		var locked int
		err := s.db.QueryRowContext(ctx, `SELECT id, text_hash, locked, source FROM entries WHERE owner=? AND dedupe_key=? AND status='active'`, owner, v.Key).Scan(&id, &oldHash, &locked, &src)
		switch {
		case err == nil:
			e, err := s.one(ctx, owner, id)
			out.Entry = e
			switch {
			case !capture:
				out.Outcome = memory.DuplicateCandidate // a real log would fail on the taken key
			case locked == 1 || src.String == "user":
				out.Outcome = memory.CaptureLocked
			case oldHash.String == hash:
				out.Outcome = memory.CaptureUnchanged
			default:
				out.Outcome = memory.CaptureUpdated
			}
			return out, err
		case !errors.Is(err, sql.ErrNoRows):
			return out, err
		}
	}
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM entries WHERE owner=? AND text_hash=? AND status='active' ORDER BY occurred_at DESC LIMIT 1`, owner, hash).Scan(&id)
	switch {
	case err == nil:
		out.Outcome = memory.DuplicateCandidate
		out.Entry, err = s.one(ctx, owner, id)
		return out, err
	case errors.Is(err, sql.ErrNoRows):
		return out, nil
	}
	return out, err
}
