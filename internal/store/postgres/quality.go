package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mcp-runtime/cully/internal/memory"
)

// hashSQL is memory.TextHash computed in SQL: sha256 over the six text fields joined by 0x1f.
const hashSQL = `encode(sha256(convert_to(concat_ws(chr(31), summary, coalesce(approach,''), coalesce(outcome,''), coalesce(issue,''), coalesce(learning,''), coalesce(next_steps,'')), 'UTF8')), 'hex')`

// Capabilities implements memory.CapabilityReporter. Semantic recall exists only when Mem0 indexing is on.
func (s *Store) Capabilities() memory.Capabilities {
	c := memory.Capabilities{Backend: "postgres", Upsert: true, FullText: true, Semantic: "none", Embedder: "none"}
	if s.Mem0Enabled {
		c.Semantic, c.Embedder = "mem0", "mem0"
		if s.Pool != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = s.Pool.QueryRow(ctx, `SELECT count(*) FROM cully_mem0_jobs`).Scan(&c.IndexLag)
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
func insertEntry(ctx context.Context, tx pgx.Tx, owner string, v *memory.LogInput, source, hash string) (string, error) {
	when := time.Now()
	if v.OccurredAt != "" {
		when, _ = time.Parse(time.RFC3339, v.OccurredAt)
	}
	kind, status := v.Kind, v.Status
	if kind == "" {
		kind = memory.KindFor(v.EntryType)
	}
	if status == "" {
		status = "active"
	}
	locked := v.Locked != nil && *v.Locked
	id := uuid.NewString()
	if v.Supersedes != nil {
		tag, err := tx.Exec(ctx, `UPDATE cully_entries SET status='superseded', superseded_by=$3::uuid, updated_at=now() WHERE owner_subject=$1 AND id=$2::uuid AND id<>$3::uuid`, owner, *v.Supersedes, id)
		if err != nil {
			return "", err
		}
		if tag.RowsAffected() == 0 {
			return "", fmt.Errorf("%w: supersedes names no record of yours", memory.ErrInvalid)
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO cully_entries (id,owner_subject,session_ref,agent_session_id,entry_type,summary,approach,outcome,issue,learning,next_steps,assistant,occurred_at,
dedupe_key,kind,area,project,status,source,locked,text_hash,supersedes_id) VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22::uuid)`,
		id, owner, v.SessionRef, v.AgentSessionID, v.EntryType, v.Summary, v.Approach, v.Outcome, v.Issue, v.Learning, v.NextSteps, v.Assistant, when,
		nullIf(v.Key), kind, nullIf(v.Area), nullIf(v.Project), status, source, locked, hash, v.Supersedes)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" && v.Key != "" {
			return "", fmt.Errorf("%w: an active record with key %q already exists; use capture to update it", memory.ErrConflict, v.Key)
		}
		return "", err
	}
	if err := writeRevision(ctx, tx, id, source); err != nil {
		return "", err
	}
	if err := setRefs(ctx, tx, id, v.Refs); err != nil {
		return "", err
	}
	return id, nil
}

// writeRevision snapshots the record's current text as its current revision.
func writeRevision(ctx context.Context, tx pgx.Tx, id, source string) error {
	_, err := tx.Exec(ctx, `INSERT INTO cully_entry_revisions(entry_id,rev,summary,approach,outcome,issue,learning,next_steps,text_hash,source)
SELECT id, rev, summary, approach, outcome, issue, learning, next_steps, text_hash, $2 FROM cully_entries WHERE id=$1::uuid ON CONFLICT DO NOTHING`, id, nullIf(source))
	return err
}

func setRefs(ctx context.Context, tx pgx.Tx, id string, refs []string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM cully_entry_refs WHERE entry_id=$1::uuid`, id); err != nil {
		return err
	}
	for _, r := range refs {
		if _, err := tx.Exec(ctx, `INSERT INTO cully_entry_refs(entry_id,ref) VALUES($1::uuid,$2) ON CONFLICT DO NOTHING`, id, r); err != nil {
			return err
		}
	}
	return nil
}

// capture upserts by (owner, key). It never overwrites a locked or user-edited record and writes nothing when
// the source fingerprint is unchanged.
func (s *Store) capture(ctx context.Context, tx pgx.Tx, owner string, c *memory.CaptureInput) (memory.Result, error) {
	v, hash := &c.LogInput, c.Hash()
	var id string
	var rev int
	var oldHash, src *string
	var locked bool
	err := tx.QueryRow(ctx, `SELECT id::text, rev, text_hash, locked, source FROM cully_entries WHERE owner_subject=$1 AND dedupe_key=$2 AND status='active' FOR UPDATE`, owner, v.Key).Scan(&id, &rev, &oldHash, &locked, &src)
	outcome := memory.CaptureCreated
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if id, err = insertEntry(ctx, tx, owner, v, "session", hash); err != nil {
			return memory.Result{}, err
		}
	case err != nil:
		return memory.Result{}, err
	case locked || (src != nil && *src == "user"):
		outcome = memory.CaptureLocked
	case oldHash != nil && *oldHash == hash:
		outcome = memory.CaptureUnchanged
	default:
		outcome = memory.CaptureUpdated
		kind := v.Kind
		if kind == "" {
			kind = memory.KindFor(v.EntryType)
		}
		if _, err := tx.Exec(ctx, `UPDATE cully_entries SET summary=$2,approach=$3,outcome=$4,issue=$5,learning=$6,next_steps=$7,entry_type=$8,kind=$9,area=$10,project=$11,rev=rev+1,text_hash=$12,source='session',verified_at=now(),updated_at=now() WHERE id=$1::uuid`,
			id, v.Summary, v.Approach, v.Outcome, v.Issue, v.Learning, v.NextSteps, v.EntryType, kind, nullIf(v.Area), nullIf(v.Project), hash); err != nil {
			return memory.Result{}, err
		}
		if err := writeRevision(ctx, tx, id, "session"); err != nil {
			return memory.Result{}, err
		}
		if v.Refs != nil {
			if err := setRefs(ctx, tx, id, v.Refs); err != nil {
				return memory.Result{}, err
			}
		}
	}
	e, err := one(ctx, tx, "SELECT "+record+" FROM cully_entries e WHERE owner_subject=$1 AND id=$2::uuid", owner, id)
	return memory.Result{Entry: e, Outcome: outcome}, err
}

// dryRun reports what a log or capture would do, without writing. A capture follows the capture rules for an
// existing key; a new record whose text matches an active record is a duplicate candidate.
func dryRun(ctx context.Context, tx pgx.Tx, owner string, v *memory.LogInput, hash string, capture bool) (memory.Result, error) {
	out := memory.Result{DryRun: true, Outcome: memory.CaptureCreated}
	load := func(id string) error {
		e, err := one(ctx, tx, "SELECT "+record+" FROM cully_entries e WHERE owner_subject=$1 AND id=$2::uuid", owner, id)
		out.Entry = e
		return err
	}
	if v.Key != "" {
		var id string
		var oldHash, src *string
		var locked bool
		err := tx.QueryRow(ctx, `SELECT id::text, text_hash, locked, source FROM cully_entries WHERE owner_subject=$1 AND dedupe_key=$2 AND status='active'`, owner, v.Key).Scan(&id, &oldHash, &locked, &src)
		switch {
		case err == nil:
			switch {
			case !capture:
				out.Outcome = memory.DuplicateCandidate // a real log would fail on the taken key
			case locked || (src != nil && *src == "user"):
				out.Outcome = memory.CaptureLocked
			case oldHash != nil && *oldHash == hash:
				out.Outcome = memory.CaptureUnchanged
			default:
				out.Outcome = memory.CaptureUpdated
			}
			return out, load(id)
		case !errors.Is(err, pgx.ErrNoRows):
			return out, err
		}
	}
	var id string
	err := tx.QueryRow(ctx, `SELECT id::text FROM cully_entries WHERE owner_subject=$1 AND text_hash=$2 AND status='active' ORDER BY occurred_at DESC LIMIT 1`, owner, hash).Scan(&id)
	switch {
	case err == nil:
		out.Outcome = memory.DuplicateCandidate
		return out, load(id)
	case errors.Is(err, pgx.ErrNoRows):
		return out, nil
	}
	return out, err
}
