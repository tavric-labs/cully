package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/storetest"
)

func TestStoreContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) memory.Repository {
		s, err := Open(filepath.Join(t.TempDir(), "cully.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	})
}

// v1Fixture writes a file exactly as the pre-runner store left it: migration 0001 and schema_version 1.
func v1Fixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "v1.db")
	db, err := sql.Open("sqlite3", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b, err := migrationFiles.ReadFile("migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(b)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO meta(key,value) VALUES('schema_version','1')`); err != nil {
		t.Fatal(err)
	}
	for i, typ := range []string{"decision", "issue", "learning", "work", "task"} {
		if _, err := db.Exec(`INSERT INTO entries(id,owner,entry_type,summary,learning,assistant,occurred_at,created_at,updated_at) VALUES(?,?,?,?,?,'claude','2026-01-01T00:00:00.000000000Z','2026-01-01T00:00:00.000000000Z','2026-01-01T00:00:00.000000000Z')`,
			"id-"+typ, "owner-a", typ, "old "+typ, []any{nil, "a lesson"}[i%2]); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestMigrationFromV1BackfillsAndIsIdempotent(t *testing.T) {
	path := v1Fixture(t)
	for pass := 1; pass <= 2; pass++ { // the second open must change nothing
		s, err := Open(path)
		if err != nil {
			t.Fatalf("pass %d: %v", pass, err)
		}
		var v string
		if err := s.db.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&v); err != nil || v != "3" {
			t.Fatalf("pass %d: schema_version = %q %v", pass, v, err)
		}
		want := map[string]string{"decision": "decision", "issue": "gap", "learning": "reference", "work": "note", "task": "note"}
		for typ, kind := range want {
			var gotKind, status, hash string
			var rev, revisions int
			if err := s.db.QueryRow(`SELECT kind,status,rev,text_hash FROM entries WHERE id=?`, "id-"+typ).Scan(&gotKind, &status, &rev, &hash); err != nil {
				t.Fatal(err)
			}
			if gotKind != kind || status != "active" || rev != 1 || hash == "" {
				t.Fatalf("pass %d %s: kind=%s status=%s rev=%d hash=%q", pass, typ, gotKind, status, rev, hash)
			}
			if err := s.db.QueryRow(`SELECT count(*) FROM entry_revisions WHERE entry_id=?`, "id-"+typ).Scan(&revisions); err != nil || revisions != 1 {
				t.Fatalf("pass %d %s: %d revisions %v", pass, typ, revisions, err)
			}
		}
		// Old records stay readable through the service, and old text search still works.
		m := memory.Service{Store: s}
		out, err := m.Execute(context.Background(), "owner-a", memory.Request{Operation: "search", Search: &memory.SearchInput{Query: "old decision"}})
		if err != nil || len(out.Entries) == 0 {
			t.Fatalf("pass %d: search after migration = %v %v", pass, out.Entries, err)
		}
		s.Close()
	}
}

func TestFreshFileStartsAtLatest(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "new.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var v string
	if err := s.db.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&v); err != nil || v != "3" || SchemaVersion() != 3 {
		t.Fatalf("schema_version = %q (build knows %d) %v", v, SchemaVersion(), err)
	}
}

func TestNewerFileIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE meta SET value='99' WHERE key='schema_version'`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(path); err == nil {
		t.Fatal("a file from a newer build opened without error")
	}
}

func TestCapabilities(t *testing.T) {
	m, s := svc(t)
	c := m.Capabilities()
	if c.Backend != "sqlite" || !c.Upsert || !c.FullText || c.Semantic != "none" {
		t.Fatalf("empty store capabilities = %+v", c)
	}
	if _, err := m.Execute(context.Background(), "o", logReq("log", "vector note", []float32{1, 0, 0})); err != nil {
		t.Fatal(err)
	}
	if c := s.Capabilities(); c.Semantic != "vector" || c.Embedder != "caller" {
		t.Fatalf("after an embedding = %+v", c)
	}
}

func TestCaptureReplacesTheVectorAndRecordsProvenance(t *testing.T) {
	m, s := svc(t)
	req := func(summary, fp string, emb []float32) memory.Request {
		return memory.Request{Operation: "capture", Capture: &memory.CaptureInput{LogInput: memory.LogInput{Key: "k", Summary: summary, Assistant: "claude", Embedding: emb}, Fingerprint: fp}}
	}
	if _, err := m.Execute(context.Background(), "o", req("one", "f1", []float32{1, 0, 0})); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Execute(context.Background(), "o", req("two", "f2", []float32{0, 1, 0})); err != nil {
		t.Fatal(err)
	}
	var n, dims int
	if err := s.db.QueryRow(`SELECT count(*), max(dims) FROM embeddings`).Scan(&n, &dims); err != nil || n != 1 || dims != 3 {
		t.Fatalf("embeddings rows = %d dims %d %v", n, dims, err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM entry_vec`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("vectors = %d %v", n, err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM entry_revisions`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("revisions = %d %v", n, err)
	}
}

// A step that fails part-way must leave the file as it was: no half-applied
// columns and an unchanged schema_version, so the next open can retry.
func TestFailedMigrationStepRollsBackCompletely(t *testing.T) {
	path := v1Fixture(t)
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	// Step 2 adds dedupe_key first and area third; a pre-existing area makes it fail after dedupe_key was added.
	if _, err := db.Exec(`ALTER TABLE entries ADD COLUMN area TEXT`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	if s, err := Open(path); err == nil {
		s.Close()
		t.Fatal("a migration that cannot apply opened without error")
	} else if !strings.Contains(err.Error(), "migration 2") {
		t.Fatalf("error does not name the failing step: %v", err)
	}

	db, err = sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if v, err := readSchemaVersion(context.Background(), db); err != nil || v != 1 {
		t.Fatalf("schema_version after a failed step = %d %v, want 1", v, err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('entries') WHERE name='dedupe_key'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a half-applied step left dedupe_key behind (count %d, err %v)", n, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='entry_revisions'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a half-applied step left entry_revisions behind (count %d, err %v)", n, err)
	}

	// Removing the cause lets the same file migrate cleanly.
	if _, err := db.Exec(`ALTER TABLE entries DROP COLUMN area`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatalf("retry after fixing the cause: %v", err)
	}
	s.Close()
}

func TestClosedStoreReportsUnavailable(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "closed.db"))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	_, err = s.Execute(context.Background(), "owner-a", memory.Request{Operation: "search", Search: &memory.SearchInput{Query: "anything"}})
	if !errors.Is(err, memory.ErrUnavailable) {
		t.Fatalf("a closed store returned %v, want ErrUnavailable", err)
	}
}
