package postgres

import (
	"context"
	"github.com/mcp-runtime/cully/internal/memory"
)

func (s *Store) diagnostics(ctx context.Context, owner, op string) (memory.Result, error) {
	if op == "verify" {
		h := memory.Health{Backend: "postgres", Integrity: "ok"}
		// Session tasks and optimization observations have separate histories.
		var missing int
		err := s.Pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE e.entry_type NOT IN ('task','optimization') AND NOT EXISTS(SELECT 1 FROM cully_entry_revisions r WHERE r.entry_id=e.id AND r.rev=e.rev)) FROM cully_entries e WHERE owner_subject=$1`, owner).Scan(&h.Entries, &missing)
		h.Checks = []memory.Check{{Name: "missing_current_revision", Count: missing}}
		h.OK = err == nil && h.Healthy()
		return memory.Result{Health: &h}, err
	}
	st := memory.Stats{Backend: "postgres", ByKind: map[string]int{}, ByStatus: map[string]int{}}
	err := s.Pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM cully_sessions WHERE owner_subject=$1),
 (SELECT count(*) FROM cully_agents WHERE owner_subject=$1),
 coalesce(to_char(min(occurred_at) AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"'),''),
 coalesce(to_char(max(occurred_at) AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"'),'')
 FROM cully_entries WHERE owner_subject=$1`, owner).Scan(&st.Sessions, &st.Agents, &st.Oldest, &st.Newest)
	if err != nil {
		return memory.Result{}, err
	}
	rows, err := s.Pool.Query(ctx, "SELECT kind,status,count(*) FROM cully_entries WHERE owner_subject=$1 GROUP BY kind,status", owner)
	if err != nil {
		return memory.Result{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, status string
		var n int
		if err := rows.Scan(&k, &status, &n); err != nil {
			return memory.Result{}, err
		}
		st.Entries += n
		st.ByKind[k] += n
		st.ByStatus[status] += n
	}
	return memory.Result{Stats: &st}, rows.Err()
}
