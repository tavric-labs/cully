package postgres

import (
	"context"
	"fmt"
	"github.com/mcp-runtime/cully/internal/memory"
	"strings"
)

func (s *Store) Browse(ctx context.Context, owner string, q memory.BrowseQuery) (memory.BrowseResult, error) {
	var out memory.BrowseResult
	out.Entries = []memory.Entry{}
	args := []any{owner}
	where := "owner_subject=$1"
	for _, p := range []struct{ column, value string }{{"kind", q.Kind}, {"area", q.Area}, {"project", q.Project}, {"source", q.Source}, {"status", q.Status}, {"session_ref", q.SessionRef}} {
		if p.value != "" {
			args = append(args, p.value)
			where += fmt.Sprintf(" AND %s=$%d", p.column, len(args))
		}
	}
	if q.Pinned != nil {
		args = append(args, *q.Pinned)
		where += fmt.Sprintf(" AND locked=$%d", len(args))
	}
	if term := strings.TrimSpace(q.Query); term != "" {
		args = append(args, term)
		where += fmt.Sprintf(" AND strpos(lower(concat_ws(chr(31),summary,approach,outcome,issue,learning,next_steps,dedupe_key,project,area)),lower($%d))>0", len(args))
	}
	if err := s.Pool.QueryRow(ctx, "SELECT count(*),count(*) FILTER (WHERE "+where+") FROM cully_entries WHERE owner_subject=$1", args...).Scan(&out.All, &out.Total); err != nil {
		return out, err
	}
	for _, v := range []struct {
		col string
		dst *[]string
	}{{"kind", &out.Facets.Kinds}, {"area", &out.Facets.Areas}, {"project", &out.Facets.Projects}, {"status", &out.Facets.Statuses}, {"source", &out.Facets.Sources}} {
		if err := s.Pool.QueryRow(ctx, "SELECT ARRAY(SELECT DISTINCT "+v.col+" FROM cully_entries WHERE owner_subject=$1 AND "+v.col+"<>'' ORDER BY 1 LIMIT 200)", owner).Scan(v.dst); err != nil {
			return out, err
		}
	}
	rows, err := s.Pool.Query(ctx, "SELECT "+record+" FROM cully_entries e WHERE "+where+fmt.Sprintf(" ORDER BY updated_at DESC,id LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2), append(args, q.Limit, q.Offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return out, err
		}
		entry, err := decode(b)
		if err != nil {
			return out, err
		}
		out.Entries = append(out.Entries, *entry)
	}
	return out, rows.Err()
}
func (s *Store) Revisions(ctx context.Context, owner, id string) ([]memory.Revision, error) {
	rows, err := s.Pool.Query(ctx, `SELECT r.rev,r.summary,r.approach,r.outcome,r.issue,r.learning,r.next_steps,coalesce(r.source,''),r.created_at FROM cully_entry_revisions r JOIN cully_entries e ON e.id=r.entry_id WHERE e.owner_subject=$1 AND e.id=$2 ORDER BY r.rev DESC`, owner, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []memory.Revision{}
	for rows.Next() {
		var r memory.Revision
		if err := rows.Scan(&r.Rev, &r.Summary, &r.Approach, &r.Outcome, &r.Issue, &r.Learning, &r.NextSteps, &r.Source, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Store) SetLocked(ctx context.Context, owner, id string, locked bool) (*memory.Entry, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	e, err := one(ctx, tx, "UPDATE cully_entries e SET locked=$3,updated_at=now() WHERE owner_subject=$1 AND id=$2 RETURNING "+record, owner, id, locked)
	if err != nil {
		return nil, err
	}
	return e, tx.Commit(ctx)
}
func (s *Store) Forget(ctx context.Context, owner string, f memory.ForgetInput) (int, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `DELETE FROM cully_entries WHERE owner_subject=$1 AND (($2<>'' AND project=$2) OR ($3<>'' AND session_ref=$3) OR ($4<>'' AND agent_session_id=$4)) RETURNING id::text`, owner, f.Project, f.SessionRef, f.AgentSessionID)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	if s.Mem0Enabled && len(ids) > 0 {
		_, err = tx.Exec(ctx, `INSERT INTO cully_mem0_jobs(owner_subject,entry_id) SELECT $1,id::uuid FROM unnest($2::text[]) id ON CONFLICT(owner_subject,entry_id) DO UPDATE SET generation=cully_mem0_jobs.generation+1,attempts=0,next_attempt=now()`, owner, ids)
		if err != nil {
			return 0, err
		}
	}
	return len(ids), tx.Commit(ctx)
}
