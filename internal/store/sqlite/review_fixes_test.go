package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

func logFull(t *testing.T, m memory.Service, owner string, in memory.LogInput) string {
	t.Helper()
	res, err := m.Execute(context.Background(), owner, memory.Request{Operation: "log", Log: &in})
	if err != nil {
		t.Fatal(err)
	}
	return res.Entry.ID
}

func TestFtsQueryBuildsPhrasesForQuotedSpansAndIdentifiers(t *testing.T) {
	cases := map[string]string{
		`how do I fix this`:          `"how" OR "do" OR "fix" OR "this"`,
		`"index out of range" panic`: `"index out of range" OR "panic"`,
		"`go test` fails":            `"go test" OR "fails"`,
		`ERR_CODE_77 happened`:       `"err code 77" OR "err" OR "code" OR "77" OR "happened"`,
		`"open a file" now`:          `"open a file" OR "now"`,
		`unclosed "quote here`:       `"unclosed" OR "quote" OR "here"`,
	}
	for in, want := range cases {
		if got := ftsQuery(in); got != want {
			t.Errorf("ftsQuery(%q)\n got %s\nwant %s", in, got, want)
		}
	}
}

// A quoted query must rank the record holding the words adjacent and in order above one that only shares them.
func TestQuotedQueryRanksTheExactPhraseFirst(t *testing.T) {
	m, _ := svc(t)
	scattered := logFull(t, m, "o", memory.LogInput{Summary: "range index out", EntryType: "work", Assistant: "claude"})
	exact := logFull(t, m, "o", memory.LogInput{Summary: "the parser stopped with a panic after a long run of input because of an index out of range for the buffer it was reading", EntryType: "work", Assistant: "claude"})
	r := find(t, m, "search", "o", memory.SearchInput{Query: `"index out of range"`})
	if len(r.Entries) == 0 || r.Entries[0].ID != exact {
		t.Fatalf("order = %v, want the exact phrase %s before %s", ids(r), exact, scattered)
	}
}

// A one-letter word inside a quoted phrase must stay in the phrase, or the phrase no longer matches the text.
func TestQuotedPhraseKeepsOneLetterWords(t *testing.T) {
	m, _ := svc(t)
	id := logFull(t, m, "o", memory.LogInput{Summary: "failed to open a file on startup", EntryType: "work", Assistant: "claude"})
	r := find(t, m, "search", "o", memory.SearchInput{Query: `"open a file"`})
	if len(r.Entries) != 1 || r.Entries[0].ID != id {
		t.Fatalf("results = %v, want %s", ids(r), id)
	}
}

func TestBareYearIsNotAnIdentifier(t *testing.T) {
	for _, tok := range []string{"2024", "plan"} {
		if identifierToken(tok) {
			t.Errorf("%q counted as an identifier", tok)
		}
	}
	for _, tok := range []string{"502", "E1234", "sha256", "127.0.0.1:8080"} {
		if !identifierToken(tok) {
			t.Errorf("%q should be an identifier", tok)
		}
	}
}

// Filters used to be applied to only the 1000 nearest neighbours, so a rare record far from the query was missed.
func TestFilteredSemanticSearchFindsARareRecordBeyondTheNearestThousand(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds 1,300 records")
	}
	m, _ := svc(t)
	for i := 0; i < 1300; i++ {
		logFull(t, m, "o", memory.LogInput{Summary: fmt.Sprintf("common note %d", i), EntryType: "work", Assistant: "claude", Kind: "note",
			Embedding: []float32{1, float32(i) * 1e-4}})
	}
	rare := logFull(t, m, "o", memory.LogInput{Summary: "the rare gotcha", EntryType: "work", Assistant: "claude", Kind: "gotcha", Embedding: []float32{0, 1}})
	r := find(t, m, "recall", "o", memory.SearchInput{Query: "zzqq unmatched", Embedding: []float32{1, 0}, Kind: "gotcha"})
	if len(r.Entries) != 1 || r.Entries[0].ID != rare {
		t.Fatalf("filtered semantic search = %v, want only %s", ids(r), rare)
	}
}

func TestOpeningAnOldFileFromTwoProcessesAtOnceSucceeds(t *testing.T) {
	path := v1Fixture(t)
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s, err := Open(path)
			if err == nil {
				s.Close()
			}
			errs[i] = err
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
	}
}

func TestFileStoreUsesWAL(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var mode string
	if err := s.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q %v", mode, err)
	}
}

// Editing a record's text leaves its old vector describing words that are gone: drop it so the record is
// embedded again, instead of ranking by the old text.
func TestEditingTextDropsTheOldVector(t *testing.T) {
	m, s := svc(t)
	ctx := context.Background()
	id := logFull(t, m, "o", memory.LogInput{Summary: "first wording", EntryType: "work", Assistant: "claude", Embedding: []float32{1, 0}, EmbeddingModel: "m1"})
	if vecRows(t, s) != 1 {
		t.Fatal("no vector stored")
	}
	if _, err := m.Execute(ctx, "o", memory.Request{Operation: "update", Update: &memory.UpdateInput{EntryID: id, Summary: strp("second wording")}}); err != nil {
		t.Fatal(err)
	}
	if n := vecRows(t, s); n != 0 {
		t.Fatalf("%d vectors left after the text changed", n)
	}
	un, err := s.Unembedded(ctx, "o", "m1", 10)
	if err != nil || len(un) != 1 || un[0].ID != id {
		t.Fatalf("unembedded = %+v %v", un, err)
	}
}

func TestHealthNoticesAMissingFullTextIndex(t *testing.T) {
	m, s := svc(t)
	logFull(t, m, "o", memory.LogInput{Summary: "indexed record", EntryType: "work", Assistant: "claude"})
	h, err := s.Health(context.Background(), "o")
	if err != nil || !h.Healthy() {
		t.Fatalf("fresh store unhealthy: %+v %v", h, err)
	}
	if _, err := s.db.Exec(`INSERT INTO entries_fts(entries_fts) VALUES('delete-all')`); err != nil {
		t.Fatal(err)
	}
	h, err = s.Health(context.Background(), "o")
	if err != nil || h.Healthy() {
		t.Fatalf("an emptied full-text index went unnoticed: %+v %v", h, err)
	}
}

func TestLexicalOnlyOrderIsStable(t *testing.T) {
	m, s := svc(t)
	var want []string
	for i := 0; i < 4; i++ {
		want = append(want, logFull(t, m, "o", memory.LogInput{Summary: "identical words here", EntryType: "work", Assistant: "claude"}))
	}
	// Equal text and equal timestamps leave only the record order to decide.
	if _, err := s.db.Exec(`UPDATE entries SET occurred_at='2026-01-01T00:00:00.000000000Z'`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if got := ids(find(t, m, "search", "o", memory.SearchInput{Query: "identical words"})); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("order = %v, want record order %v", got, want)
		}
	}
}

func strp(s string) *string { return &s }

// A vector orphaned by a deletion that bypassed the store must not clash with, or attach to, a record that
// later reuses its rowid.
func TestAnOrphanVectorDoesNotBlockOrAttachToAReusedRowid(t *testing.T) {
	m, s := svc(t)
	id := logFull(t, m, "o", memory.LogInput{Summary: "to be deleted raw", EntryType: "work", Assistant: "claude", Embedding: []float32{1, 0}, EmbeddingModel: "m1"})
	if _, err := s.db.Exec(`DELETE FROM entries WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if vecRows(t, s) != 1 {
		t.Fatal("expected the raw delete to leave an orphan (setup)")
	}
	logFull(t, m, "o", memory.LogInput{Summary: "reuses the rowid", EntryType: "work", Assistant: "claude", Embedding: []float32{0, 1}, EmbeddingModel: "m1"})
	if n := vecRows(t, s); n != 1 {
		t.Fatalf("%d vectors, want 1: the orphan was not replaced", n)
	}
}

func TestAnUnnamedVectorNeverCostsTheRecordInANamedIndex(t *testing.T) {
	m, s := svc(t)
	ctx := context.Background()
	logFull(t, m, "o", memory.LogInput{Summary: "named", EntryType: "work", Assistant: "claude", Embedding: []float32{1, 0}, EmbeddingModel: "m1"})
	if _, err := m.Execute(ctx, "o", logReq("log", "kept without its vector", []float32{0, 1})); err != nil {
		t.Fatalf("the write failed instead of saving the record: %v", err)
	}
	if vecRows(t, s) != 1 {
		t.Fatal("the unnamed vector was stored in a named index")
	}
	if r := find(t, m, "search", "o", memory.SearchInput{Query: "kept without its vector"}); len(r.Entries) != 1 {
		t.Fatalf("the record was lost: %v", ids(r))
	}
	if un, err := s.Unembedded(ctx, "o", "m1", 10); err != nil || len(un) != 1 {
		t.Fatalf("the record should be listed as unembedded: %+v %v", un, err)
	}
	// The other direction stays allowed: an index of unnamed vectors can move to a named model.
	m2, _ := svc(t)
	if _, err := m2.Execute(ctx, "o", logReq("log", "unnamed first", []float32{1, 0})); err != nil {
		t.Fatal(err)
	}
	if _, err := m2.Execute(ctx, "o", memory.Request{Operation: "log", Log: &memory.LogInput{Summary: "then named", EntryType: "work", Assistant: "claude", Embedding: []float32{0, 1}, EmbeddingModel: "m1"}}); err != nil {
		t.Fatalf("named after unnamed: %v", err)
	}
}

// A long-lived reader must not stall a delete's best-effort WAL truncation for the full busy timeout.
func TestShrinkWALDoesNotBlockOnReaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	other, err := Open(path) // another process holding a read transaction
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS wal_probe(x)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO wal_probe VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	rows, err := other.db.Query(`SELECT x FROM wal_probe`) // an unfinished read pins a WAL snapshot
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("no probe row")
	}
	if _, err := s.db.Exec(`INSERT INTO wal_probe VALUES (2)`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	s.shrinkWAL(context.Background())
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("shrinkWAL blocked %v behind a reader", d)
	}
	var bt int
	if err := s.db.QueryRow(`PRAGMA busy_timeout`).Scan(&bt); err != nil || bt != 20000 {
		t.Fatalf("busy_timeout = %d %v", bt, err)
	}
}
