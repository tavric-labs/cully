package cully

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // pure Go, so the single binary still builds everywhere
)

// Local mode keeps everything the browser UI remembers in one SQLite database,
// cully.db in the Cully folder, instead of a pile of JSON files: sessions,
// agents and their notes, evals, research, usage, settings. It is the same
// information the Cully MCP keeps in Postgres and Mem0, held on this machine.
// It is simpler to run and needs no server, but it is less efficient than the
// MCP: there is no semantic recall, so an agent loads recent and matching notes
// rather than only the relevant ones, which can cost more tokens. The page says
// so, and says how to set up the MCP.
//
// The store is a small document store: named collections of JSON documents and
// append-only logs. Writes are serialised through one connection, so a few
// goroutines writing at once never fight over the file.

type uiStore struct {
	db   *sql.DB
	path string
	fts  bool // keyword search is available
	// openErr is why the database could not be opened; the store stays cached so the failure is logged once
	// and callers can read it through health.
	openErr error
}

var (
	uiStoresMu sync.Mutex
	uiStores   = map[string]*uiStore{}
)

const uiStoreSchema = `
CREATE TABLE IF NOT EXISTS docs (ns TEXT NOT NULL, id TEXT NOT NULL, body TEXT NOT NULL, updated INTEGER NOT NULL, PRIMARY KEY (ns, id)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS log (seq INTEGER PRIMARY KEY AUTOINCREMENT, ns TEXT NOT NULL, at INTEGER NOT NULL, body TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS log_ns ON log (ns, seq);
CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);
`

// uiStoreVersion is recorded in meta as schema_version. Bump it when the tables above change.
const uiStoreVersion = "1"

// warn reports a failed write on the server log instead of dropping it.
func (s *uiStore) warn(op string, err error) {
	if err != nil {
		log.Printf("store: %s failed: %v", op, err)
	}
}

// uiURIPath escapes the characters SQLite's URI parser treats specially, so a state folder whose name holds
// '?', '#' or '%' opens its own cully.db and not a truncated or decoded path.
func uiURIPath(p string) string {
	return strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(p)
}

func uiStorePath() string { return filepath.Join(cullyDir(), "cully.db") }

// uiState is everything the UI asks of its store: documents by collection and id, append-only logs, and
// small meta keys. Callers use it through uiDB() and never reach the database behind it, so the store can be
// served by something other than the local SQLite file (an MCP server, see issue #141). Every method is
// best-effort: a failed write is reported on the log, not returned.
type uiState interface {
	ok() bool
	put(ns, id string, v any)
	get(ns, id string, v any) bool
	del(ns, id string)
	all(ns string) []json.RawMessage
	logAdd(ns string, v any, keep int)
	logDel(ns string)
	logAll(ns string) []json.RawMessage
	metaGet(k string) string
	metaSet(k, v string)
	// putStrict is put for a setting the caller must know was saved.
	putStrict(ns, id string, v any) error
	// count is the number of documents in a collection.
	count(ns string) (int, error)
	// hasRecall reports whether keyword recall over named sessions is available; recallReplace rewrites its
	// index from [id, text] rows and recallSearch returns the ids that match an FTS query, best first.
	hasRecall() bool
	recallReplace(rows [][2]string) error
	recallSearch(query string, limit int) []string
}

var _ uiState = (*uiStore)(nil)

// uiStateOverride, when set, replaces the local database for every uiDB() caller. It is the seam a remote
// store plugs into; tests use it to prove callers depend on the interface only.
var (
	uiStateMu       sync.RWMutex
	uiStateOverride uiState
)

func setUIState(s uiState) {
	uiStateMu.Lock()
	defer uiStateMu.Unlock()
	uiStateOverride = s
}

// uiDB returns the UI's store: the override when one is set, otherwise the local database.
func uiDB() uiState {
	uiStateMu.RLock()
	o := uiStateOverride
	uiStateMu.RUnlock()
	if o != nil {
		return o
	}
	return uiLocalDB()
}

// uiLocalDB returns the database in the current Cully folder, creating it (and
// importing any JSON files an earlier version left) the first time.
func uiLocalDB() *uiStore {
	path := uiStorePath()
	uiStoresMu.Lock()
	defer uiStoresMu.Unlock()
	if s, ok := uiStores[path]; ok {
		return s
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); err == nil { // private from the start
		_ = f.Close()
	}
	db, err := sql.Open("sqlite", "file:"+uiURIPath(path)+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return uiOpenFailed(path, err)
	}
	db.SetMaxOpenConns(1)
	s := &uiStore{db: db, path: path}
	if _, err := db.Exec(uiStoreSchema); err != nil {
		_ = db.Close()
		return uiOpenFailed(path, err)
	}
	_, err = db.Exec(`INSERT INTO meta(k,v) VALUES('schema_version',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, uiStoreVersion)
	s.warn("record schema_version", err)
	// Keyword search for local recall. A build without FTS5 simply has no recall.
	if _, err := db.Exec(`CREATE VIRTUAL TABLE IF NOT EXISTS recall USING fts5(id UNINDEXED, text, tokenize='porter unicode61')`); err == nil {
		s.fts = true
	}
	uiStores[path] = s
	s.importLegacy()
	return s
}

// uiOpenFailed caches an unavailable store for path (the caller holds uiStoresMu) so the failure is logged
// once and reported by health, instead of every call reopening and silently dropping writes.
func uiOpenFailed(path string, err error) *uiStore {
	s := &uiStore{path: path, openErr: err}
	log.Printf("store: open %s failed: %v", path, err)
	uiStores[path] = s
	return s
}

// health reports why the store is unavailable, or nil when it is usable.
func (s *uiStore) health() error {
	if s == nil {
		return errors.New("Cully settings database is unavailable")
	}
	if s.openErr != nil {
		return fmt.Errorf("Cully settings database is unavailable: %w", s.openErr)
	}
	if s.db == nil {
		return errors.New("Cully settings database is unavailable")
	}
	return nil
}

// uiCloseStores closes every open database. Tests use it so temporary folders can be removed.
func uiCloseStores() {
	uiStoresMu.Lock()
	defer uiStoresMu.Unlock()
	for p, s := range uiStores {
		if s.db != nil {
			_ = s.db.Close()
		}
		delete(uiStores, p)
	}
}

func (s *uiStore) ok() bool { return s != nil && s.db != nil }

func (s *uiStore) put(ns, id string, v any) {
	s.warn("put "+ns, s.putStrict(ns, id, v))
}

func (s *uiStore) putStrict(ns, id string, v any) error {
	if err := s.health(); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO docs(ns,id,body,updated) VALUES(?,?,?,?) ON CONFLICT(ns,id) DO UPDATE SET body=excluded.body, updated=excluded.updated`, ns, id, string(b), time.Now().UnixNano())
	return err
}

func (s *uiStore) count(ns string) (int, error) {
	if !s.ok() {
		return 0, errors.New("Cully settings database is unavailable")
	}
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM docs WHERE ns = ?`, ns).Scan(&n)
	return n, err
}

func (s *uiStore) hasRecall() bool { return s.ok() && s.fts }

func (s *uiStore) recallReplace(rows [][2]string) error {
	if !s.ok() {
		return errors.New("Cully settings database is unavailable")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Incremental: only rows whose text changed are rewritten, and rows no longer named are removed.
	old := map[string]string{}
	cur, err := tx.Query(`SELECT id, text FROM recall`)
	if err != nil {
		return err
	}
	for cur.Next() {
		var id, text string
		if err := cur.Scan(&id, &text); err != nil {
			_ = cur.Close()
			return err
		}
		old[id] = text
	}
	if err := cur.Close(); err != nil {
		return err
	}
	want := make(map[string]string, len(rows))
	for _, r := range rows {
		want[r[0]] = r[1]
	}
	for id, text := range old {
		if w, ok := want[id]; !ok || w != text {
			if _, err := tx.Exec(`DELETE FROM recall WHERE id = ?`, id); err != nil {
				return err
			}
			delete(old, id)
		}
	}
	for id, text := range want {
		if _, ok := old[id]; ok {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO recall(id, text) VALUES(?, ?)`, id, text); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *uiStore) recallSearch(query string, limit int) []string {
	if !s.hasRecall() {
		return nil
	}
	rows, err := s.db.Query(`SELECT id FROM recall WHERE recall MATCH ? ORDER BY rank LIMIT ?`, query, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func (s *uiStore) get(ns, id string, v any) bool {
	if !s.ok() {
		return false
	}
	var body string
	if s.db.QueryRow(`SELECT body FROM docs WHERE ns=? AND id=?`, ns, id).Scan(&body) != nil {
		return false
	}
	return json.Unmarshal([]byte(body), v) == nil
}

func (s *uiStore) del(ns, id string) {
	if s.ok() {
		_, err := s.db.Exec(`DELETE FROM docs WHERE ns=? AND id=?`, ns, id)
		s.warn("delete "+ns, err)
	}
}

// all returns every document of a collection, oldest first.
func (s *uiStore) all(ns string) []json.RawMessage {
	var out []json.RawMessage
	if !s.ok() {
		return out
	}
	rows, err := s.db.Query(`SELECT body FROM docs WHERE ns=? ORDER BY updated, id`, ns)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var b string
		if rows.Scan(&b) == nil {
			out = append(out, json.RawMessage(b))
		}
	}
	return out
}

// logAdd appends to a log and keeps only the newest keep rows.
func (s *uiStore) logAdd(ns string, v any, keep int) { _ = s.logAddStrict(ns, v, keep) }

func (s *uiStore) logAddStrict(ns string, v any, keep int) error {
	if !s.ok() {
		return errors.New("Cully settings database is unavailable")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO log(ns,at,body) VALUES(?,?,?)`, ns, time.Now().UnixNano(), string(b))
	s.warn("log "+ns, err)
	if err != nil {
		return err
	}
	if keep > 0 {
		_, err = s.db.Exec(`DELETE FROM log WHERE ns=? AND seq <= (SELECT seq FROM log WHERE ns=? ORDER BY seq DESC LIMIT 1 OFFSET ?)`, ns, ns, keep)
		s.warn("trim log "+ns, err)
	}
	return nil
}

// logDel removes a whole log.
func (s *uiStore) logDel(ns string) {
	if s.ok() {
		_, _ = s.db.Exec(`DELETE FROM log WHERE ns=?`, ns)
	}
}

// logAll returns a log, oldest first.
func (s *uiStore) logAll(ns string) []json.RawMessage {
	var out []json.RawMessage
	if !s.ok() {
		return out
	}
	rows, err := s.db.Query(`SELECT body FROM log WHERE ns=? ORDER BY seq`, ns)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var b string
		if rows.Scan(&b) == nil {
			out = append(out, json.RawMessage(b))
		}
	}
	return out
}

func (s *uiStore) metaGet(k string) string {
	var v string
	if s.ok() {
		_ = s.db.QueryRow(`SELECT v FROM meta WHERE k=?`, k).Scan(&v)
	}
	return v
}

func (s *uiStore) metaSet(k, v string) {
	if s.ok() {
		_, err := s.db.Exec(`INSERT INTO meta(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v)
		s.warn("meta "+k, err)
	}
}

// importLegacy moves what earlier versions kept in JSON files into the database,
// once, then sets each file aside with an .imported suffix. A file that cannot be
// read is left alone.
func (s *uiStore) importLegacy() {
	if s.metaGet("imported") != "" {
		return
	}
	dir := filepath.Dir(s.path)
	// A write that fails must not set its file aside or mark the import done: the next start retries.
	failed := false
	put := func(ns, id string, v any) bool {
		if err := s.putStrict(ns, id, v); err != nil {
			s.warn("import "+ns, err)
			failed = true
			return false
		}
		return true
	}
	var importedPaths []string
	setAside := func(p string) { importedPaths = append(importedPaths, p) }
	readJSON := func(name string, v any) (string, bool) {
		p := filepath.Join(dir, name)
		b, err := os.ReadFile(p)
		if err != nil || json.Unmarshal(b, v) != nil {
			return p, false
		}
		return p, true
	}
	if p, ok := readJSON("session-index.json", &struct {
		Meta     map[string]any             `json:"-"`
		Sessions map[string]json.RawMessage `json:"sessions"`
	}{}); ok {
		var raw map[string]json.RawMessage
		b, _ := os.ReadFile(p)
		_ = json.Unmarshal(b, &raw)
		var sessions map[string]json.RawMessage
		_ = json.Unmarshal(raw["sessions"], &sessions)
		for id, body := range sessions {
			put("session", id, json.RawMessage(body))
		}
		delete(raw, "sessions")
		put("index", "meta", raw)
		setAside(p)
	}
	for file, ns := range map[string][2]string{"coach.json": {"coach", "latest"}, "rules-proposal.json": {"rules", "proposal"}, "ui-settings.json": {"settings", "policy"}, "harness-init.json": {"cache", "init"}, "mcp-catalog.json": {"cache", "catalog"}} {
		var v json.RawMessage
		if p, ok := readJSON(file, &v); ok {
			put(ns[0], ns[1], v)
			setAside(p)
		}
	}
	var sugg []json.RawMessage
	if p, ok := readJSON("agent-suggestions.json", &sugg); ok {
		for i, x := range sugg {
			var h struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(x, &h)
			if h.ID == "" {
				h.ID = uiItoa(i)
			}
			put("agentsuggest", h.ID, x)
		}
		setAside(p)
	}
	for file, ns := range map[string]string{"research-log.jsonl": "research", "usage-log.jsonl": "usage"} {
		p := filepath.Join(dir, file)
		if b, err := os.ReadFile(p); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				if strings.TrimSpace(line) != "" && json.Valid([]byte(line)) {
					if err := s.logAddStrict(ns, json.RawMessage(line), 0); err != nil {
						failed = true
					}
				}
			}
			setAside(p)
		}
	}
	// agents: one folder each in the last layout, one file in the first
	if dirs, err := os.ReadDir(filepath.Join(dir, "agents")); err == nil {
		for _, d := range dirs {
			base := filepath.Join(dir, "agents", d.Name())
			b, err := os.ReadFile(filepath.Join(base, "agent.json"))
			if err != nil {
				continue
			}
			var m map[string]any
			if json.Unmarshal(b, &m) != nil {
				continue
			}
			if nb, err := os.ReadFile(filepath.Join(base, "notes.md")); err == nil {
				m["memory"] = uiNotesBody(string(nb))
			}
			if rb, err := os.ReadFile(filepath.Join(base, "runs.json")); err == nil {
				var runs any
				if json.Unmarshal(rb, &runs) == nil {
					m["runs"] = runs
				}
			}
			id, _ := m["id"].(string)
			if id == "" {
				continue
			}
			put("agent", id, m)
			if eb, err := os.ReadFile(filepath.Join(base, "evals.json")); err == nil && json.Valid(eb) {
				put("agenteval", id, json.RawMessage(eb))
			}
			for _, f := range []string{"agent.json", "notes.md", "runs.json", "evals.json"} {
				setAside(filepath.Join(base, f))
			}
		}
	}
	var legacy []json.RawMessage
	if p, ok := readJSON("identities.json", &legacy); ok {
		for _, x := range legacy {
			var h struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(x, &h) == nil && h.ID != "" {
				var m map[string]any
				_ = json.Unmarshal(x, &m)
				m["approved"], m["scope"] = true, "project"
				put("agent", h.ID, m)
			}
		}
		setAside(p)
	}
	if files, err := os.ReadDir(filepath.Join(dir, "evals")); err == nil {
		for _, f := range files {
			p := filepath.Join(dir, "evals", f.Name())
			b, err := os.ReadFile(p)
			if err != nil || !json.Valid(b) {
				continue
			}
			if f.Name() == "runs.json" {
				var runs []json.RawMessage
				_ = json.Unmarshal(b, &runs)
				for i, r := range runs {
					var h struct {
						ID string `json:"id"`
					}
					_ = json.Unmarshal(r, &h)
					if h.ID == "" {
						h.ID = uiItoa(i)
					}
					put("evalrun", h.ID, r)
				}
			} else if strings.HasSuffix(f.Name(), ".json") {
				put("eval", strings.TrimSuffix(f.Name(), ".json"), json.RawMessage(b))
			}
			setAside(p)
		}
	}
	if failed {
		return
	}
	// Retain all source files if any database write failed. In particular, a
	// later failure must not strand files that happened to be processed first.
	for _, p := range importedPaths {
		if err := os.Rename(p, p+".imported"); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.warn("import rename", err)
			return
		}
	}
	s.metaSet("imported", time.Now().UTC().Format(time.RFC3339))
}

// MemoryDBPath is the self-hosted memory database (SQLite with sqlite-vec). It is a separate file from the
// UI's own state in cully.db: the two use different SQLite drivers and must never open the same file.
func MemoryDBPath() string { return filepath.Join(cullyDir(), "memory.db") }
