package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

// Browse, Revisions, SetLocked and Forget implement memory.Browser: what the browser UI's Memory page uses.
// Each takes the owner and touches only that owner's rows.

var _ memory.Browser = (*Store)(nil)

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// Browse filters the owner's records, newest change first.
func (s *Store) Browse(ctx context.Context, owner string, q memory.BrowseQuery) (memory.BrowseResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	parts, args := []string{"e.owner=?"}, []any{owner}
	for _, f := range []struct{ col, v string }{{"kind", q.Kind}, {"area", q.Area}, {"project", q.Project}, {"status", q.Status}, {"source", q.Source}, {"session_ref", q.SessionRef}} {
		if f.v != "" {
			parts, args = append(parts, "e."+f.col+"=?"), append(args, f.v)
		}
	}
	if q.Pinned != nil {
		n := 0
		if *q.Pinned {
			n = 1
		}
		parts, args = append(parts, "e.locked=?"), append(args, n)
	}
	if t := strings.TrimSpace(q.Query); t != "" {
		pat := "%" + likeEscape(strings.ToLower(t)) + "%"
		var ors []string
		for _, c := range []string{"summary", "approach", "outcome", "issue", "learning", "next_steps", "dedupe_key", "project", "area"} {
			ors = append(ors, "lower(COALESCE(e."+c+",'')) LIKE ? ESCAPE '\\'")
			args = append(args, pat)
		}
		parts = append(parts, "("+strings.Join(ors, " OR ")+")")
	}
	w := strings.Join(parts, " AND ")
	out := memory.BrowseResult{Entries: []memory.Entry{}}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries e WHERE `+w, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE owner=?`, owner).Scan(&out.All); err != nil {
		return out, err
	}
	res, err := s.entries(ctx, `SELECT `+cols+` FROM entries e WHERE `+w+` ORDER BY e.updated_at DESC, e.id LIMIT ? OFFSET ?`, append(args, q.Limit, q.Offset)...)
	if err != nil {
		return out, err
	}
	out.Entries = res.Entries
	for i := range out.Entries {
		out.Entries[i].Refs = s.refs(ctx, out.Entries[i].ID)
	}
	for _, f := range []struct {
		col string
		dst *[]string
	}{{"kind", &out.Facets.Kinds}, {"area", &out.Facets.Areas}, {"project", &out.Facets.Projects}, {"status", &out.Facets.Statuses}, {"source", &out.Facets.Sources}} {
		*f.dst = []string{}
		rs, err := s.db.QueryContext(ctx, `SELECT DISTINCT `+f.col+` FROM entries WHERE owner=? AND `+f.col+` IS NOT NULL AND `+f.col+`<>'' ORDER BY `+f.col+` LIMIT 200`, owner)
		if err != nil {
			return out, err
		}
		for rs.Next() {
			var v string
			if rs.Scan(&v) == nil {
				*f.dst = append(*f.dst, v)
			}
		}
		rs.Close()
	}
	return out, nil
}

// Revisions lists a record's saved versions, newest first. It checks the owner, so another owner's record has none.
func (s *Store) Revisions(ctx context.Context, owner, id string) ([]memory.Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rs, err := s.db.QueryContext(ctx, `SELECT r.rev, r.summary, r.approach, r.outcome, r.issue, r.learning, r.next_steps, r.source, r.created_at
FROM entry_revisions r JOIN entries e ON e.id=r.entry_id WHERE e.owner=? AND e.id=? ORDER BY r.rev DESC`, owner, id)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := []memory.Revision{}
	for rs.Next() {
		var r memory.Revision
		var src sql.NullString
		var at string
		if err := rs.Scan(&r.Rev, &r.Summary, &r.Approach, &r.Outcome, &r.Issue, &r.Learning, &r.NextSteps, &src, &at); err != nil {
			return nil, err
		}
		r.Source = src.String
		r.CreatedAt, _ = time.Parse(time.RFC3339Nano, at)
		r.CreatedAt = r.CreatedAt.In(memory.IST)
		out = append(out, r)
	}
	return out, rs.Err()
}

// SetLocked pins or unpins a record. The text and revision are unchanged.
func (s *Store) SetLocked(ctx context.Context, owner, id string, locked bool) (*memory.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	if locked {
		n = 1
	}
	res, err := s.db.ExecContext(ctx, `UPDATE entries SET locked=? WHERE owner=? AND id=?`, n, owner, id)
	if err != nil {
		return nil, err
	}
	if c, _ := res.RowsAffected(); c == 0 {
		return nil, nil
	}
	return s.one(ctx, owner, id)
}

// Forget deletes every record of the owner's that belongs to one project label or one session.
func (s *Store) Forget(ctx context.Context, owner string, f memory.ForgetInput) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	col, val := "project", f.Project
	if f.SessionRef != "" {
		col, val = "session_ref", f.SessionRef
	} else if f.AgentSessionID != "" {
		col, val = "agent_session_id", f.AgentSessionID
	}
	if val == "" {
		return 0, memory.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rs, err := tx.QueryContext(ctx, `SELECT rowid, id FROM entries WHERE owner=? AND `+col+`=?`, owner, val)
	if err != nil {
		return 0, err
	}
	type row struct {
		rowid int64
		id    string
	}
	var rows []row
	for rs.Next() {
		var r row
		if err := rs.Scan(&r.rowid, &r.id); err != nil {
			rs.Close()
			return 0, err
		}
		rows = append(rows, r)
	}
	rs.Close()
	for _, r := range rows {
		if err := s.deleteRow(ctx, tx, owner, r.id, r.rowid); err != nil {
			return 0, err
		}
	}
	if col == "session_ref" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE owner=? AND session_ref=?`, owner, val); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if len(rows) > 0 {
		s.shrinkWAL(ctx)
	}
	return len(rows), nil
}
