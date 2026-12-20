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
	if s.dims(context.Background(), s.db) > 0 {
		c.Semantic, c.Embedder = "vector", "caller"
		if m := s.vecModel(context.Background(), s.db); m != "" && m != "caller" {
			c.Embedder = m
		}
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
		if err := s.storeVector(ctx, tx, owner, rowid, id, v.EmbeddingModel, v.Embedding, hash); err != nil {
			return "", err
		}
	}
	return id, nil
}

func (s *Store) writeRevision(ctx context.Context, tx *sql.Tx, id string, rev int, summary string, a, o, i, l, n *string, hash, source string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO entry_revisions(entry_id,rev,summary,approach,outcome,issue,learning,next_steps,text_hash,source,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		id, rev, summary, a, o, i, l, n, hash, nullIf(source), now())
	if err != nil {
		return err
	}
	// Retention: only the newest maxRevisions versions stay, so superseded text does not live on forever.
	_, err = tx.ExecContext(ctx, `DELETE FROM entry_revisions WHERE entry_id=? AND rev<=?`, id, rev-maxRevisions)
	return err
}

// maxRevisions is how many saved versions of a record are kept, including the current one.
const maxRevisions = 20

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
func (s *Store) storeVector(ctx context.Context, tx *sql.Tx, owner string, rowid int64, id, model string, v []float32, hash string) error {
	if model == "" {
		model = "caller"
	}
	if s.dims(ctx, tx) > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM entry_vec WHERE rowid=?`, rowid); err != nil {
			return err
		}
	}
	if have := s.vecModel(ctx, tx); model == "caller" && have != "" && have != "caller" && s.dims(ctx, tx) > 0 {
		// The index was made by a named model and this vector names none, so it cannot be compared with the rest.
		// Keep the record and leave it without a vector: it is listed as unembedded and the named model embeds it
		// later. Refusing here would roll back the whole write and lose the record.
		return nil
	}
	if err := s.putVector(ctx, tx, owner, rowid, model, v); err != nil {
		return err
	}
	// One vector per record, so the provenance row is that vector's: any note of another model is stale.
	if _, err := tx.ExecContext(ctx, `DELETE FROM embeddings WHERE entry_id=? AND model<>?`, id, model); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO embeddings(entry_id,model,dims,text_hash,created_at) VALUES(?,?,?,?,?) ON CONFLICT(entry_id,model) DO UPDATE SET dims=excluded.dims, text_hash=excluded.text_hash, created_at=excluded.created_at`, id, model, len(v), nullIf(hash), now())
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
	var cands []memory.Candidate
	switch {
	case errors.Is(err, sql.ErrNoRows):
		var near []near
		if cands, near, err = s.similar(ctx, tx, owner, c); err != nil {
			return memory.Result{}, err
		}
		if t := mergeTarget(c, near); t != nil {
			cands[t.idx].Merged = true
			id.String = t.id
			if outcome, err = s.mergeInto(ctx, tx, owner, t.id, v, hash); err != nil {
				return memory.Result{}, err
			}
			break
		}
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
		if err := s.rewrite(ctx, tx, owner, rowid, id.String, rev, v, hash); err != nil {
			return memory.Result{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return memory.Result{}, err
	}
	e, err := s.one(ctx, owner, id.String)
	return memory.Result{Entry: e, Outcome: outcome, Candidates: cands}, err
}

// rewrite replaces the text of an existing record with a capture's, as the next revision.
func (s *Store) rewrite(ctx context.Context, tx *sql.Tx, owner string, rowid int64, id string, rev int, v *memory.LogInput, hash string) error {
	kind := v.Kind
	if kind == "" {
		kind = memory.KindFor(v.EntryType)
	}
	stamp := now()
	if _, err := tx.ExecContext(ctx, `UPDATE entries SET summary=?,approach=?,outcome=?,issue=?,learning=?,next_steps=?,entry_type=?,kind=?,area=?,project=?,rev=rev+1,text_hash=?,source='session',verified_at=?,updated_at=? WHERE id=?`,
		v.Summary, v.Approach, v.Outcome, v.Issue, v.Learning, v.NextSteps, v.EntryType, kind, nullIf(v.Area), nullIf(v.Project), hash, stamp, stamp, id); err != nil {
		return err
	}
	if err := s.writeRevision(ctx, tx, id, rev+1, v.Summary, v.Approach, v.Outcome, v.Issue, v.Learning, v.NextSteps, hash, "session"); err != nil {
		return err
	}
	if v.Refs != nil {
		if err := s.setRefs(ctx, tx, id, v.Refs); err != nil {
			return err
		}
	}
	if len(v.Embedding) > 0 {
		return s.storeVector(ctx, tx, owner, rowid, id, v.EmbeddingModel, v.Embedding, hash)
	}
	// The text changed and no new vector came with it: the old vector describes words that are gone. Drop it and
	// its provenance row so the record is listed as unembedded, as a hand edit does.
	if s.dims(ctx, tx) > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM entry_vec WHERE rowid=?`, rowid); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM embeddings WHERE entry_id=?`, id)
	return err
}

// near is an internal candidate with what the merge rule needs.
type near struct {
	memory.Candidate
	source, kind string
}

// similar finds the owner's active records that this capture resembles by meaning. It reports candidates only
// when the caller asked for a duplicate check (an embedding plus thresholds) and the index has vectors.
func (s *Store) similar(ctx context.Context, tx *sql.Tx, owner string, c *memory.CaptureInput) ([]memory.Candidate, []near, error) {
	if len(c.Embedding) == 0 || c.RelatedAt <= 0 {
		return nil, nil, nil
	}
	if d := s.dims(ctx, s.querier(tx)); d == 0 || len(c.Embedding) != d {
		return nil, nil, nil
	}
	ns, err := s.neighbors(ctx, tx, owner, c.Embedding, 8)
	if err != nil {
		return nil, nil, err
	}
	var cands []memory.Candidate
	var out []near
	for _, n := range ns {
		if n.Key == c.Key || n.Score < c.RelatedAt || len(cands) >= 5 {
			continue
		}
		verdict := "related"
		if n.Score >= c.MergeAt {
			verdict = "duplicate"
		}
		cand := memory.Candidate{ID: n.ID, Key: n.Key, Summary: n.Summary, Score: float64(int(n.Score*1000+0.5)) / 1000, Verdict: verdict, Locked: n.Locked}
		cands = append(cands, cand)
		out = append(out, near{Candidate: cand, source: n.Source, kind: n.Kind})
	}
	return cands, out, nil
}

type mergeTargetRef struct {
	id  string
	idx int
}

// mergeTarget picks the record a capture may be written into: only on request, only the best candidate, only
// when it scores as a duplicate, is not locked, was not hand-edited and has the same kind. Anything else is
// reported, never merged.
func mergeTarget(c *memory.CaptureInput, ns []near) *mergeTargetRef {
	if c.OnDuplicate != memory.OnDuplicateMerge || len(ns) == 0 {
		return nil
	}
	n := ns[0]
	kind := c.Kind
	if kind == "" {
		kind = memory.KindFor(c.EntryType)
	}
	if n.Verdict != "duplicate" || n.Locked || n.source == "user" || n.kind != kind {
		return nil
	}
	return &mergeTargetRef{id: n.ID, idx: 0}
}

// mergeInto writes a capture into an existing record that matched it by meaning.
func (s *Store) mergeInto(ctx context.Context, tx *sql.Tx, owner, id string, v *memory.LogInput, hash string) (string, error) {
	var rowid int64
	var rev int
	var old sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT rowid, rev, text_hash FROM entries WHERE owner=? AND id=?`, owner, id).Scan(&rowid, &rev, &old); err != nil {
		return "", err
	}
	if old.String == hash {
		return memory.CaptureUnchanged, nil
	}
	if err := s.rewrite(ctx, tx, owner, rowid, id, rev, v, hash); err != nil {
		return "", err
	}
	return memory.CaptureMerged, nil
}

// afterUpdate records the edit as a new revision. A hand edit marks the record user-edited so capture leaves it alone.
func (s *Store) afterUpdate(ctx context.Context, tx *sql.Tx, owner, id string) error {
	var summary string
	var a, o, i, l, n *string
	var rev, rowid int64
	var oldHash sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT summary,approach,outcome,issue,learning,next_steps,rev,rowid,text_hash FROM entries WHERE owner=? AND id=?`, owner, id).Scan(&summary, &a, &o, &i, &l, &n, &rev, &rowid, &oldHash); err != nil {
		return err
	}
	hash := memory.TextHash(summary, a, o, i, l, n)
	if oldHash.Valid && oldHash.String != hash {
		// The text changed, so the old vector describes text that no longer exists. Drop it (it stops ranking by
		// the old words) and its provenance row, which lists the record as unembedded for the next backfill.
		if s.dims(ctx, tx) > 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM entry_vec WHERE rowid=?`, rowid); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM embeddings WHERE entry_id=?`, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE entries SET text_hash=? WHERE id=?`, hash, id); err != nil {
		return err
	}
	return s.writeRevision(ctx, tx, id, int(rev), summary, a, o, i, l, n, hash, "user")
}

// dryRun reports what a log or capture would do, without writing. A capture follows the capture rules for an
// existing key; a new record whose text matches an active record is a duplicate candidate.
func (s *Store) dryRun(ctx context.Context, owner string, v *memory.LogInput, hash string, c *memory.CaptureInput) (memory.Result, error) {
	capture := c != nil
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
	if capture {
		// A new key whose meaning matches an existing record: say what a real capture would do with it (report the
		// candidates, or merge into the best one when the caller asked for that), writing nothing.
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return out, err
		}
		cands, nears, err := s.similar(ctx, tx, owner, c)
		tx.Rollback() // release the connection before the next query: the pool may hold only one
		if err != nil {
			return out, err
		}
		out.Candidates = cands
		if t := mergeTarget(c, nears); t != nil {
			out.Candidates[t.idx].Merged = true
			out.Outcome = memory.CaptureMerged
			out.Entry, err = s.one(ctx, owner, t.id)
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
