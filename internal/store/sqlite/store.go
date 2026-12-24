// Package sqlite is the self-hosted Cully data service: the same memory.Repository the hosted service
// implements on PostgreSQL and Mem0, kept in one SQLite file. Text search uses FTS5; semantic recall uses
// sqlite-vec over vectors the caller supplies. The hosted and local services answer the same requests, so the
// MCP tools, the CLI and the browser UI work unchanged in either mode (the k3s idea: one binary carries the
// control plane, and a SQLite file stands where a database server would).
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	_ "github.com/luist18/sqlite-vec-go"
	"github.com/mcp-runtime/cully/internal/embed"
	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/ncruces/go-sqlite3"
	_ "github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

func init() {
	// Newer drivers load FTS5 separately, just like the vec0 extension.
	sqlite3.AutoExtension(fts5.Register)
}

// Store is a memory.Repository on a SQLite file.
type Store struct {
	db *sql.DB
	mu sync.Mutex // one writer at a time; the vector table is created lazily under it
	// queryEmbedder, when set, supplies the embedder used to embed a search or recall query that arrived
	// without a vector, so the two rankings can be fused. It may return nil (no model set up).
	queryEmbedder atomic.Pointer[func() embed.Embedder]
}

// Open opens (creating if needed) the store at path. ":memory:" gives a private in-memory store for tests.
func Open(path string) (*Store, error) {
	dsn := "file:" + uriPath(path) + "?_txlock=immediate&_pragma=busy_timeout(20000)&_pragma=foreign_keys(1)&_pragma=secure_delete(1)"
	network := path != ":memory:" && onNetworkFS(path)
	if path != ":memory:" && !network {
		// WAL lets the UI and an `mcp serve` process share the file without readers and writers blocking each other.
		dsn += "&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}
	if network {
		if err := leaveWAL(path); err != nil {
			return nil, fmt.Errorf("sqlite store: %s is in WAL mode, which a network filesystem cannot use; close the other programs using it and retry: %w", path, err)
		}
	}
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // a single connection keeps the vector table, the triggers and ":memory:" coherent
	s := &Store{db: db}
	if err := migrateWhenUnlocked(context.Background(), db); err != nil {
		db.Close()
		if msg := err.Error(); strings.Contains(msg, "not a database") || strings.Contains(msg, "malformed") || strings.Contains(msg, "SQLITE_CORRUPT") {
			return nil, fmt.Errorf("sqlite store: the database file %s is corrupt or not a SQLite database; restore it from a backup or move it aside to start a new one", path)
		}
		return nil, fmt.Errorf("sqlite store: %w", err)
	}
	if err := s.checkVec(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// migrateWhenUnlocked runs migrate, retrying while the file is locked. Switching a file made before WAL
// mode to WAL needs a moment with no other connection reading it, and SQLite reports that as "database is
// locked" without waiting for the busy timeout, so two processes opening the same old file at once could
// fail. Anything but a lock error is returned at once, and the wait is bounded.
func migrateWhenUnlocked(ctx context.Context, db *sql.DB) error {
	deadline := time.Now().Add(20 * time.Second)
	for wait := 5 * time.Millisecond; ; wait = min(wait*2, 250*time.Millisecond) {
		err := migrate(ctx, db)
		if err == nil || !strings.Contains(err.Error(), "database is locked") || time.Now().After(deadline) {
			return err
		}
		time.Sleep(wait)
	}
}

// leaveWAL switches a WAL file to a rollback journal. Exclusive locking lets SQLite read the WAL without
// the shared-memory file, which is what fails on a network filesystem. Any other file is left alone.
func leaveWAL(path string) error {
	if !inWALMode(path) {
		return nil
	}
	db, err := sql.Open("sqlite3", "file:"+uriPath(path)+"?_pragma=busy_timeout(20000)&_pragma=locking_mode(EXCLUSIVE)")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		return err
	}
	if mode != "delete" {
		return fmt.Errorf("journal mode stayed %q", mode)
	}
	return nil
}

// inWALMode reads the write version byte of the SQLite file header; 2 means WAL.
func inWALMode(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	header := make([]byte, 19)
	_, err = io.ReadFull(f, header)
	return err == nil && header[18] == 2
}

// uriPath escapes the characters that a SQLite file: URI would read as a query, a fragment or a percent
// escape, so a path holding "?", "#" or "%" opens that file instead of another one.
func uriPath(p string) string {
	return strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(p)
}

// checkVec fails early when the SQLite build has no sqlite-vec, instead of at the first semantic query.
func (s *Store) checkVec() error {
	var v string
	if err := s.db.QueryRow(`SELECT vec_version()`).Scan(&v); err != nil {
		return fmt.Errorf("sqlite store: sqlite-vec is not available: %w", err)
	}
	return nil
}

// Supports reports whether this store can run an operation. The local SQLite store has no team workspace and no
// optimization plans; those need the hosted service, so the MCP server leaves their tools out.
func (s *Store) Supports(op string) bool {
	switch op {
	case "workspace", "optimization_save", "optimization_list", "optimization_decide":
		return false
	}
	return true
}

func (s *Store) Close() error { return s.db.Close() }

var errUnsupported = errors.New("this needs the hosted Cully service")

// tsLayout is a fixed-width UTC layout (always nine fractional digits). Stored
// timestamps are compared and sorted as text, which is only chronological when
// every value has the same width; RFC3339Nano trims trailing zeros.
const tsLayout = "2006-01-02T15:04:05.000000000Z"

func now() string { return time.Now().UTC().Format(tsLayout) }

// Execute implements memory.Repository.
func (s *Store) Execute(ctx context.Context, owner string, r memory.Request) (memory.Result, error) {
	ctx, r = s.withQueryVector(ctx, r) // embeds the query before the writer lock is taken
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.execute(ctx, owner, r)
	if err != nil && !errors.Is(err, memory.ErrInvalid) && !errors.Is(err, memory.ErrConflict) && !errors.Is(err, memory.ErrForbidden) {
		return memory.Result{}, fmt.Errorf("%w: %v", memory.ErrUnavailable, err)
	}
	return res, err
}

func (s *Store) execute(ctx context.Context, owner string, r memory.Request) (memory.Result, error) {
	switch r.Operation {
	case "log":
		if r.Log.DryRun {
			return s.dryRun(ctx, owner, r.Log, memory.TextHash(r.Log.Summary, r.Log.Approach, r.Log.Outcome, r.Log.Issue, r.Log.Learning, r.Log.NextSteps), nil)
		}
		return s.log(ctx, owner, r.Log)
	case "capture":
		if r.Capture.DryRun {
			return s.dryRun(ctx, owner, &r.Capture.LogInput, r.Capture.Hash(), r.Capture)
		}
		return s.capture(ctx, owner, r.Capture)
	case "session":
		return s.session(ctx, owner, r.Session)
	case "sessions":
		var out memory.Result
		rows, err := s.db.QueryContext(ctx, "SELECT session_ref FROM sessions WHERE owner=? AND session_ref>? ORDER BY session_ref LIMIT 50", owner, r.SessionPage.After)
		if err != nil {
			return out, err
		}
		var refs []string
		for rows.Next() {
			var ref string
			if err = rows.Scan(&ref); err != nil {
				rows.Close()
				return out, err
			}
			refs = append(refs, ref)
		}
		if err = rows.Err(); err != nil {
			return out, err
		}
		for _, ref := range refs {
			v, err := s.loadSession(ctx, owner, ref)
			if err != nil {
				return out, err
			}
			if v != nil {
				out.Sessions = append(out.Sessions, *v)
			}
		}
		return out, nil
	case "session_get":
		sess, err := s.loadSession(ctx, owner, r.SessionGet.SessionRef)
		return memory.Result{Session: sess}, err
	case "get":
		e, err := s.one(ctx, owner, r.ID.EntryID)
		return memory.Result{Entry: e}, err
	case "delete":
		return s.delete(ctx, owner, r.ID.EntryID)
	case "update":
		return s.update(ctx, owner, r.Update)
	case "recent":
		return s.recent(ctx, owner, r.Recent)
	case "search":
		return s.search(ctx, owner, r.Search)
	case "recall":
		return s.recall(ctx, owner, r.Search)
	case "agent_save":
		return s.agentSave(ctx, owner, *r.AgentSave)
	case "agent_list":
		return s.agentList(ctx, owner, *r.AgentQuery)
	case "agent_delete":
		return s.agentDelete(ctx, owner, *r.AgentRef)
	case "workspace", "optimization_save", "optimization_list", "optimization_decide":
		return memory.Result{}, fmt.Errorf("%w: %v", memory.ErrInvalid, errUnsupported)
	}
	return memory.Result{}, memory.ErrInvalid
}

const cols = `e.rowid, e.id, e.session_ref, e.agent_session_id, e.entry_type, e.summary, e.approach, e.outcome, e.issue, e.learning, e.next_steps, e.assistant, e.occurred_at, e.created_at, e.updated_at, e.dedupe_key, e.kind, e.area, e.project, e.status, e.source, e.goal, e.confidence, e.rev, e.locked, e.supersedes_id, e.superseded_by`

type scanner interface{ Scan(...any) error }

func scanEntry(sc scanner) (*memory.Entry, int64, error) {
	var e memory.Entry
	var rowid int64
	var occ, cre, upd string
	var key, area, project, source, goal, sup, supBy sql.NullString
	var locked int
	if err := sc.Scan(&rowid, &e.ID, &e.SessionRef, &e.AgentSessionID, &e.EntryType, &e.Summary, &e.Approach, &e.Outcome, &e.Issue, &e.Learning, &e.NextSteps, &e.Assistant, &occ, &cre, &upd,
		&key, &e.Kind, &area, &project, &e.Status, &source, &goal, &e.Confidence, &e.Rev, &locked, &sup, &supBy); err != nil {
		return nil, 0, err
	}
	e.Key, e.Area, e.Project, e.Source, e.Goal, e.SupersedesID, e.SupersededBy = key.String, area.String, project.String, source.String, goal.String, sup.String, supBy.String
	e.Locked = locked == 1
	e.OccurredAt, _ = time.Parse(time.RFC3339Nano, occ)
	e.CreatedAt, _ = time.Parse(time.RFC3339Nano, cre)
	e.UpdatedAt, _ = time.Parse(time.RFC3339Nano, upd)
	e.NormalizeTimes()
	return &e, rowid, nil
}

func (s *Store) one(ctx context.Context, owner, id string) (*memory.Entry, error) {
	e, _, err := scanEntry(s.db.QueryRowContext(ctx, `SELECT `+cols+` FROM entries e WHERE e.owner=? AND e.id=?`, owner, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		e.Refs = s.refs(ctx, e.ID)
	}
	return e, err
}

func (s *Store) refs(ctx context.Context, id string) []string {
	rs, err := s.db.QueryContext(ctx, `SELECT ref FROM entry_refs WHERE entry_id=? ORDER BY ref`, id)
	if err != nil {
		return nil
	}
	defer rs.Close()
	var out []string
	for rs.Next() {
		var r string
		if rs.Scan(&r) == nil {
			out = append(out, r)
		}
	}
	return out
}

func (s *Store) log(ctx context.Context, owner string, v *memory.LogInput) (memory.Result, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return memory.Result{}, err
	}
	defer tx.Rollback()
	id, err := s.insertEntry(ctx, tx, owner, v, "agent", memory.TextHash(v.Summary, v.Approach, v.Outcome, v.Issue, v.Learning, v.NextSteps))
	if err != nil {
		return memory.Result{}, err
	}
	if err := tx.Commit(); err != nil {
		return memory.Result{}, err
	}
	e, err := s.one(ctx, owner, id)
	return memory.Result{Entry: e}, err
}

func (s *Store) delete(ctx context.Context, owner, id string) (memory.Result, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return memory.Result{}, err
	}
	defer tx.Rollback()
	var rowid int64
	if err := tx.QueryRowContext(ctx, `SELECT rowid FROM entries WHERE owner=? AND id=?`, owner, id).Scan(&rowid); errors.Is(err, sql.ErrNoRows) {
		return memory.Result{}, nil
	} else if err != nil {
		return memory.Result{}, err
	}
	if err := s.deleteRow(ctx, tx, owner, id, rowid); err != nil {
		return memory.Result{}, err
	}
	if err := tx.Commit(); err != nil {
		return memory.Result{}, err
	}
	s.shrinkWAL(ctx)
	return memory.Result{Deleted: true}, nil
}

// shrinkWAL folds the write-ahead log into the main file and truncates it, so a deleted record's text does
// not linger in the log. Best effort: TRUNCATE waits on readers through the busy handler, so it runs on a
// dedicated connection with a short busy timeout and gives up quickly, leaving the log for the next checkpoint.
func (s *Store) shrinkWAL(ctx context.Context) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA busy_timeout=250`); err != nil {
		return
	}
	_, _ = conn.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	_, _ = conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA busy_timeout=20000`)
}

// deleteRow removes one record, its vector and any session link to it, inside tx.
//
// Decision: deleting a record never leaves dangling references on the owner's other records. Their
// superseded_by / supersedes_id pointers to it are set to NULL and entry_links rows that point at it are
// removed (rows owned by the record itself go with it). A record that was superseded by the deleted one keeps
// its status: the replacement decision was made, and silently reviving old text would be a surprise.
func (s *Store) deleteRow(ctx context.Context, tx *sql.Tx, owner, id string, rowid int64) error {
	if s.dims(ctx, tx) > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM entry_vec WHERE rowid=?`, rowid); err != nil {
			return err
		}
	}
	for _, q := range []string{
		`UPDATE entries SET superseded_by=NULL WHERE owner=? AND superseded_by=?`,
		`UPDATE entries SET supersedes_id=NULL WHERE owner=? AND supersedes_id=?`,
		`DELETE FROM entry_links WHERE (entry_id=? OR to_id=?) AND entry_id IN (SELECT id FROM entries WHERE owner=?)`,
	} {
		args := []any{owner, id}
		if strings.HasPrefix(q, "DELETE") {
			args = []any{id, id, owner}
		}
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM entries WHERE rowid=?`, rowid); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE sessions SET task_id=NULL WHERE owner=? AND task_id=?`, owner, id)
	return err
}

func (s *Store) update(ctx context.Context, owner string, v *memory.UpdateInput) (memory.Result, error) {
	set, args := []string{}, []any{}
	for _, f := range []struct {
		name  string
		value *string
	}{{"summary", v.Summary}, {"approach", v.Approach}, {"outcome", v.Outcome}, {"issue", v.Issue}, {"learning", v.Learning}, {"next_steps", v.NextSteps}} {
		if f.value == nil {
			continue
		}
		if *f.value == "" && f.name != "summary" {
			set = append(set, f.name+"=NULL")
		} else {
			set, args = append(set, f.name+"=?"), append(args, *f.value)
		}
	}
	set, args = append(set, "updated_at=?", "rev=rev+1", "source='user'"), append(args, now())
	args = append(args, owner, v.EntryID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return memory.Result{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE entries SET `+strings.Join(set, ",")+` WHERE owner=? AND id=?`, args...)
	if err != nil {
		return memory.Result{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return memory.Result{}, nil
	}
	if err := s.afterUpdate(ctx, tx, owner, v.EntryID); err != nil {
		return memory.Result{}, err
	}
	if err := tx.Commit(); err != nil {
		return memory.Result{}, err
	}
	e, err := s.one(ctx, owner, v.EntryID)
	return memory.Result{Entry: e}, err
}

func where(owner string, session, kind *string, since string, f memory.Filter) (string, []any) {
	parts, args := []string{"e.owner=?"}, []any{owner}
	if session != nil {
		parts, args = append(parts, "e.session_ref=?"), append(args, *session)
	}
	if kind != nil {
		parts, args = append(parts, "e.entry_type=?"), append(args, *kind)
	}
	if since != "" {
		if t, err := time.Parse(time.RFC3339, since); err == nil {
			parts, args = append(parts, "e.occurred_at>=?"), append(args, t.UTC().Format(tsLayout))
		}
	}
	for _, c := range []struct{ col, val string }{{"kind", f.Kind}, {"area", f.Area}, {"project", f.Project}, {"status", f.Status}} {
		if c.val != "" {
			parts, args = append(parts, "e."+c.col+"=?"), append(args, c.val)
		}
	}
	return strings.Join(parts, " AND "), args
}

func (s *Store) entries(ctx context.Context, q string, args ...any) (memory.Result, error) {
	out := memory.Result{Entries: []memory.Entry{}}
	rs, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return out, err
	}
	defer rs.Close()
	for rs.Next() {
		e, _, err := scanEntry(rs)
		if err != nil {
			return out, err
		}
		out.Entries = append(out.Entries, *e)
	}
	return out, rs.Err()
}

func (s *Store) recent(ctx context.Context, owner string, v *memory.RecentInput) (memory.Result, error) {
	w, args := where(owner, v.SessionRef, v.EntryType, v.Since, v.Filter())
	if v.Until != "" {
		if t, err := time.Parse(time.RFC3339, v.Until); err == nil {
			w, args = w+" AND e.occurred_at<?", append(args, t.UTC().Format(tsLayout))
		}
	}
	args = append(args, v.Limit)
	res, err := s.entries(ctx, `SELECT `+cols+` FROM entries e WHERE `+w+` ORDER BY e.occurred_at DESC, e.id LIMIT ?`, args...)
	if err == nil {
		res.Since, res.Until = v.Since, v.Until
	}
	return res, err
}

// quotedSpan matches a double-quoted or backticked span.
var quotedSpan = regexp.MustCompile("\"[^\"]+\"|`[^`]+`")

// ftsWords splits text into the lower-case words FTS5's tokenizer would see (letters, digits, non-ASCII). One-letter
// words are dropped unless keepShort is set: they add only noise to an OR of loose words, but a phrase must keep
// them or it no longer matches the text ("open a file" is indexed with its "a").
func ftsWords(q string, keepShort bool) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127) }) {
		if keepShort || len(w) > 1 {
			out = append(out, w)
		}
	}
	return out
}

// ftsQuery turns free text into a safe FTS5 query. Each word is quoted and the words are joined with OR so a long
// question still matches. A quoted or backticked span becomes an FTS5 phrase alone (its words must be adjacent and
// in order, so it is an exact string), and an identifier-like token (ERR_CODE_77, internal/cully/app.js) also adds its words as a phrase, so an
// exact string ranks above records that only share some of its words.
func ftsQuery(q string) string {
	var terms []string
	seen := map[string]bool{}
	add := func(t string) {
		if !seen[t] {
			seen[t] = true
			terms = append(terms, t)
		}
	}
	phrase := func(ws []string) {
		if len(ws) > 1 {
			add(`"` + strings.Join(ws, " ") + `"`)
		}
	}
	rest := quotedSpan.ReplaceAllStringFunc(q, func(m string) string {
		// Inside quotes only the exact phrase counts, not its words on their own.
		ws := ftsWords(m[1:len(m)-1], true)
		if len(ws) == 1 {
			add(`"` + ws[0] + `"`)
		} else {
			phrase(ws)
		}
		return " "
	})
	for _, f := range strings.Fields(rest) {
		if identifierToken(f) {
			phrase(ftsWords(f, true))
		}
	}
	for _, w := range ftsWords(rest, false) {
		add(`"` + w + `"`)
	}
	return strings.Join(terms, " OR ")
}

// search is full-text search; when the query has a vector (supplied by the caller, or made by the query embedder)
// it is hybrid search, see hybrid.go.
func (s *Store) search(ctx context.Context, owner string, v *memory.SearchInput) (memory.Result, error) {
	return s.find(ctx, owner, v, modeAuto, false)
}

// recall is search that fails loudly when the caller's own query vector does not fit the index.
func (s *Store) recall(ctx context.Context, owner string, v *memory.SearchInput) (memory.Result, error) {
	return s.find(ctx, owner, v, modeAuto, true)
}

// vecModel is the model that made the vectors in the index, from the meta table; "" until a vector arrives.
// queryer is a *sql.DB or a *sql.Tx.
type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// querier returns tx, or the database when tx is nil.
func (s *Store) querier(tx *sql.Tx) queryer {
	if tx == nil {
		return s.db
	}
	return tx
}

// dims reports the dimensions of the vector table, 0 when there is none. It is read from the database each
// time, inside the caller's transaction, never cached: the table and this value are created and dropped
// together, so a rollback undoes both, and another process sharing the file (the UI and an MCP stdio server)
// that creates or resets the table is seen at once.
func (s *Store) dims(ctx context.Context, q queryer) int {
	var v string
	if q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='embedding_dims'`).Scan(&v) != nil {
		return 0
	}
	var d int
	fmt.Sscan(v, &d)
	return d
}

func (s *Store) vecModel(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) string {
	var m string
	_ = q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='embedding_model'`).Scan(&m)
	return m
}

// putVector stores one embedding, creating the vector table with its dimension on first use. The index holds
// one model at a time: sqlite-vec fixes the dimension when the table is created, and scores from two models
// cannot be compared, so a vector from another named model is refused until ResetVectors clears the index.
func (s *Store) putVector(ctx context.Context, tx *sql.Tx, owner string, rowid int64, model string, v []float32) error {
	if model == "" {
		model = "caller"
	}
	if err := checkVector(v); err != nil {
		return err
	}
	dim := s.dims(ctx, tx)
	if have := s.vecModel(ctx, tx); dim > 0 && have != "" && have != "caller" && model != "caller" && have != model {
		return fmt.Errorf("%w: the vectors here were made by %s but this one is from %s; clear them with ResetVectors and embed again", memory.ErrConflict, have, model)
	}
	if have := s.vecModel(ctx, tx); dim > 0 && have != "" && have != "caller" && model == "caller" {
		return fmt.Errorf("%w: the vectors here were made by %s but this one names no model; send its embedding_model, or clear the vectors with ResetVectors and embed again", memory.ErrConflict, have)
	}
	if dim == 0 {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`CREATE VIRTUAL TABLE IF NOT EXISTS entry_vec USING vec0(owner TEXT PARTITION KEY, embedding float[%d])`, len(v))); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key,value) VALUES('embedding_dims',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, fmt.Sprint(len(v))); err != nil {
			return err
		}
		dim = len(v)
	}
	if len(v) != dim {
		return fmt.Errorf("%w: the embedding has %d dimensions but this store uses %d", memory.ErrInvalid, len(v), dim)
	}
	if model != "caller" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key,value) VALUES('embedding_model',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, model); err != nil {
			return err
		}
	}
	blob, err := serializeFloat32(v)
	if err != nil {
		return err
	}
	// SQLite reuses the rowid of a deleted newest record. A vector left behind by a deletion that bypassed the
	// store would otherwise clash with, or attach to, the new record, so clear the slot first.
	if _, err := tx.ExecContext(ctx, `DELETE FROM entry_vec WHERE rowid=?`, rowid); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO entry_vec(rowid, owner, embedding) VALUES(?,?,?)`, rowid, owner, blob)
	return err
}

func (s *Store) session(ctx context.Context, owner string, v *memory.SessionInput) (memory.Result, error) {
	out := memory.Result{}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var taskID *string
	if v.Task != nil && *v.Task != "" {
		// Compare with the session's latest task record, not the current link, so repeating a name after
		// clear_task relinks it instead of adding a duplicate.
		var latestID, latest string
		err := tx.QueryRowContext(ctx, `SELECT id, summary FROM entries WHERE owner=? AND session_ref=? AND entry_type='task' ORDER BY created_at DESC, id DESC LIMIT 1`, owner, v.SessionRef).Scan(&latestID, &latest)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		if err == nil && latest == *v.Task {
			taskID = &latestID
		} else {
			id, stamp := uuid.NewString(), now()
			if _, err := tx.ExecContext(ctx, `INSERT INTO entries(id,owner,session_ref,agent_session_id,entry_type,summary,assistant,occurred_at,created_at,updated_at) VALUES(?,?,?,?, 'task',?,?,?,?,?)`,
				id, owner, v.SessionRef, v.AgentSessionID, *v.Task, v.Assistant, stamp, stamp, stamp); err != nil {
				return out, err
			}
			taskID = &id
		}
	}
	clearTask := v.ClearTask != nil && *v.ClearTask
	stamp := now()
	if _, err := tx.ExecContext(ctx, `INSERT INTO sessions(owner,session_ref,agent_session_id,assistant,branch,task_id,started_at,last_seen_at) VALUES(?,?,?,?,?,?,?,?)
ON CONFLICT(owner,session_ref) DO UPDATE SET agent_session_id=COALESCE(excluded.agent_session_id,sessions.agent_session_id), branch=COALESCE(excluded.branch,sessions.branch),
 task_id=CASE WHEN ? THEN NULL ELSE COALESCE(excluded.task_id,sessions.task_id) END, assistant=excluded.assistant, last_seen_at=excluded.last_seen_at`,
		owner, v.SessionRef, v.AgentSessionID, v.Assistant, v.Branch, taskID, stamp, stamp, clearTask); err != nil {
		return out, err
	}
	if err := tx.Commit(); err != nil {
		return out, err
	}
	out.Session, err = s.loadSession(ctx, owner, v.SessionRef)
	if taskID != nil && err == nil {
		out.Entry, _ = s.one(ctx, owner, *taskID)
	}
	return out, err
}

func (s *Store) loadSession(ctx context.Context, owner, ref string) (*memory.Session, error) {
	var sess memory.Session
	var started, seen string
	err := s.db.QueryRowContext(ctx, `SELECT s.agent_session_id, s.session_ref, s.assistant, s.branch, s.task_id, e.summary, s.started_at, s.last_seen_at FROM sessions s LEFT JOIN entries e ON e.id=s.task_id AND e.owner=s.owner WHERE s.owner=? AND s.session_ref=?`, owner, ref).
		Scan(&sess.AgentSessionID, &sess.SessionRef, &sess.Assistant, &sess.Branch, &sess.TaskID, &sess.Task, &started, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sess.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
	sess.LastSeenAt, _ = time.Parse(time.RFC3339Nano, seen)
	sess.StartedAt, sess.LastSeenAt = sess.StartedAt.In(memory.IST), sess.LastSeenAt.In(memory.IST)
	return &sess, nil
}

func (s *Store) agentSave(ctx context.Context, owner string, v memory.AgentInput) (memory.Result, error) {
	stamp := now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO agents(owner,agent_id,name,scope,approved,definition,notes,updated_at) VALUES(?,?,?,?,?,?,?,?)
ON CONFLICT(owner,agent_id) DO UPDATE SET name=excluded.name, scope=excluded.scope, approved=excluded.approved, definition=excluded.definition, notes=excluded.notes, updated_at=excluded.updated_at`,
		owner, v.AgentID, v.Name, v.Scope, v.Approved, v.Definition, v.Notes, stamp)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return memory.Result{}, memory.ErrConflict // another agent of this owner already has that name
		}
		return memory.Result{}, err
	}
	t, _ := time.Parse(time.RFC3339Nano, stamp)
	return memory.Result{Agent: &memory.AgentRecord{AgentID: v.AgentID, Name: v.Name, Scope: v.Scope, Approved: v.Approved, Definition: v.Definition, Notes: v.Notes, UpdatedAt: t}}, nil
}

func (s *Store) agentList(ctx context.Context, owner string, v memory.AgentQueryInput) (memory.Result, error) {
	rs, err := s.db.QueryContext(ctx, `SELECT agent_id,name,scope,approved,definition,notes,updated_at FROM agents WHERE owner=? ORDER BY lower(name),agent_id LIMIT ? OFFSET ?`, owner, v.Limit, v.Offset)
	if err != nil {
		return memory.Result{}, err
	}
	defer rs.Close()
	out := memory.Result{Agents: []memory.AgentRecord{}}
	for rs.Next() {
		var rec memory.AgentRecord
		var at string
		if err := rs.Scan(&rec.AgentID, &rec.Name, &rec.Scope, &rec.Approved, &rec.Definition, &rec.Notes, &at); err != nil {
			return memory.Result{}, err
		}
		rec.UpdatedAt, _ = time.Parse(time.RFC3339Nano, at)
		out.Agents = append(out.Agents, rec)
	}
	return out, rs.Err()
}

func (s *Store) agentDelete(ctx context.Context, owner string, v memory.AgentRefInput) (memory.Result, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agents WHERE owner=? AND agent_id=?`, owner, v.AgentID)
	if err != nil {
		return memory.Result{}, err
	}
	n, _ := res.RowsAffected()
	return memory.Result{Deleted: n > 0}, nil
}

var _ memory.Repository = (*Store)(nil)
