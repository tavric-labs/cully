package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type migration struct {
	version  int
	sql      string
	backfill func(context.Context, *sql.Tx) error // Go step run in the same transaction after the SQL
}

// loadMigrations reads the numbered files (0001_name.sql ...) in order.
func loadMigrations() ([]migration, error) {
	names, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []migration
	for _, n := range names {
		base := n[strings.LastIndex(n, "/")+1:]
		v, err := strconv.Atoi(strings.SplitN(base, "_", 2)[0])
		if err != nil {
			return nil, fmt.Errorf("sqlite migration %s: name must start with a number", base)
		}
		if v != len(out)+1 {
			return nil, fmt.Errorf("sqlite migration %s: versions must be consecutive from 1", base)
		}
		b, err := migrationFiles.ReadFile(n)
		if err != nil {
			return nil, err
		}
		m := migration{version: v, sql: string(b)}
		if v == 2 {
			m.backfill = backfillQuality
		}
		out = append(out, m)
	}
	return out, nil
}

// SchemaVersion is the newest migration this build carries.
func SchemaVersion() int {
	ms, err := loadMigrations()
	if err != nil {
		return 0
	}
	return len(ms)
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// readSchemaVersion returns 0 when the file has no meta table or no version row yet (a fresh file), and an
// error for anything else, so a locked or damaged file is not mistaken for an empty one.
func readSchemaVersion(ctx context.Context, q rowQuerier) (int, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='schema_version'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) || (err != nil && strings.Contains(err.Error(), "no such table")) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("sqlite store: read schema version: %w", err)
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("sqlite store: schema_version %q is not a number", v)
	}
	return n, nil
}

// migrate brings the file to the latest version, one transaction per step. A fresh file starts at 0 and runs
// every step; a file made before the runner existed holds schema_version 1 and runs from step 2.
func migrate(ctx context.Context, db *sql.DB) error {
	ms, err := loadMigrations()
	if err != nil {
		return err
	}
	cur, err := readSchemaVersion(ctx, db)
	if err != nil {
		return err
	}
	if cur > len(ms) {
		return fmt.Errorf("sqlite store: the file has schema version %d but this build knows %d; upgrade cully", cur, len(ms))
	}
	for _, m := range ms[cur:] {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		// Another process may have applied this step while this one waited for the write lock (the transaction
		// is immediate), so read the version again under the lock and skip a step that is already done.
		n, err := readSchemaVersion(ctx, tx)
		if err != nil {
			tx.Rollback()
			return err
		}
		if n >= m.version {
			tx.Rollback()
			continue
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", m.version, err)
		}
		if m.backfill != nil {
			if err := m.backfill(ctx, tx); err != nil {
				tx.Rollback()
				return fmt.Errorf("migration %d backfill: %w", m.version, err)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key,value) VALUES('schema_version',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, fmt.Sprint(m.version)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// backfillQuality gives each existing record a kind from its entry_type, revision 1 and a text hash,
// and records revision 1 in entry_revisions. Existing vectors are noted with model 'unknown'.
func backfillQuality(ctx context.Context, tx *sql.Tx) error {
	type row struct {
		id, summary, created string
		a, o, i, l, n        *string
	}
	rs, err := tx.QueryContext(ctx, `SELECT id, summary, approach, outcome, issue, learning, next_steps, created_at FROM entries`)
	if err != nil {
		return err
	}
	var rows []row
	for rs.Next() {
		var r row
		if err := rs.Scan(&r.id, &r.summary, &r.a, &r.o, &r.i, &r.l, &r.n, &r.created); err != nil {
			rs.Close()
			return err
		}
		rows = append(rows, r)
	}
	rs.Close()
	if err := rs.Err(); err != nil {
		return err
	}
	for _, r := range rows {
		h := memory.TextHash(r.summary, r.a, r.o, r.i, r.l, r.n)
		if _, err := tx.ExecContext(ctx, `UPDATE entries SET text_hash=?, rev=1, status='active', kind=CASE entry_type WHEN 'decision' THEN 'decision' WHEN 'issue' THEN 'gap' WHEN 'learning' THEN 'reference' ELSE 'note' END WHERE id=?`, h, r.id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO entry_revisions(entry_id,rev,summary,approach,outcome,issue,learning,next_steps,text_hash,created_at) VALUES(?,1,?,?,?,?,?,?,?,?)`,
			r.id, r.summary, r.a, r.o, r.i, r.l, r.n, h, r.created); err != nil {
			return err
		}
	}
	// The vector table exists only once an embedding has been stored; note each vector's provenance.
	var dims string
	if tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='embedding_dims'`).Scan(&dims) == nil {
		d, _ := strconv.Atoi(dims)
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO embeddings(entry_id,model,dims,text_hash,created_at) SELECT e.id,'unknown',?,e.text_hash,? FROM entries e WHERE e.rowid IN (SELECT rowid FROM entry_vec)`, d, time.Now().UTC().Format(tsLayout)); err != nil {
			return err
		}
	}
	return nil
}
