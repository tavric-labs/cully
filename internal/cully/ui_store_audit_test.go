package cully

import (
	"errors"
	"github.com/mcp-runtime/cully/internal/testutil"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUIStorePathWithURISpecialChars(t *testing.T) {
	uiCloseStores()
	dir := filepath.Join(t.TempDir(), "a#b%41?c")
	t.Setenv("CULLY_STATE_DIR", dir)
	t.Cleanup(uiCloseStores)
	s := uiLocalDB()
	if !s.ok() {
		t.Fatal("store unavailable")
	}
	if err := s.putStrict("x", "1", map[string]string{"a": "b"}); err != nil {
		t.Fatal(err)
	}
	uiCloseStores()
	if fi, err := os.Stat(filepath.Join(dir, "cully.db")); err != nil || fi.Size() == 0 {
		t.Fatalf("cully.db missing or empty in %s: %v", dir, err)
	}
	entries, _ := os.ReadDir(filepath.Dir(dir))
	if len(entries) != 1 {
		t.Fatalf("stray files next to state dir: %v", entries)
	}
}

func TestUIImportLegacyKeepsFilesWhenWriteFails(t *testing.T) {
	uiCloseStores()
	home := testutil.Home(t)
	dir := filepath.Join(home, ".cully")
	t.Cleanup(uiCloseStores)
	s := uiLocalDB()
	p := filepath.Join(dir, "coach.json")
	if err := os.WriteFile(p, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s.metaSet("imported", "")
	_, _ = s.db.Exec(`DELETE FROM meta WHERE k='imported'`)
	_, _ = s.db.Exec(`DROP TABLE docs`) // every put now fails
	s.importLegacy()
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("legacy file set aside although it was not imported: %v", err)
	}
	if s.metaGet("imported") != "" {
		t.Fatal("marked imported although a write failed")
	}
}

func TestUIImportLegacyEvalRunsWithoutID(t *testing.T) {
	uiCloseStores()
	home := testutil.Home(t)
	dir := filepath.Join(home, ".cully")
	t.Cleanup(uiCloseStores)
	_ = os.MkdirAll(filepath.Join(dir, "evals"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "evals", "runs.json"), []byte(`[{"n":1},{"n":2},{"n":3}]`), 0o600)
	s := uiLocalDB()
	if n, _ := s.count("evalrun"); n != 3 {
		t.Fatalf("imported %d eval runs, want 3", n)
	}
}

func TestUIRecallReplaceUnavailableStore(t *testing.T) {
	s := &uiStore{}
	if err := s.recallReplace([][2]string{{"a", "b"}}); err == nil {
		t.Fatal("want error")
	}
}

func TestUILocalDBCachesFailedOpen(t *testing.T) {
	uiCloseStores()
	testutil.Home(t)
	t.Cleanup(uiCloseStores)
	path := uiStorePath()
	uiStoresMu.Lock()
	s := uiOpenFailed(path, errors.New("boom"))
	uiStoresMu.Unlock()
	if got := uiLocalDB(); got != s {
		t.Fatal("failed open was not cached")
	}
	if err := s.health(); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("health = %v, want the open error", err)
	}
	if err := s.putStrict("a", "b", 1); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("putStrict = %v, want the open error", err)
	}
	var nilStore *uiStore
	if nilStore.health() == nil {
		t.Fatal("nil store reported healthy")
	}
}

func TestUIImportLegacyLateFailureRetainsEarlierFiles(t *testing.T) {
	uiCloseStores()
	home := testutil.Home(t)
	t.Cleanup(uiCloseStores)
	store := uiLocalDB()
	_, err := store.db.Exec(`DELETE FROM meta WHERE k='imported'; CREATE TRIGGER reject_coach BEFORE INSERT ON docs WHEN new.ns='coach' BEGIN SELECT RAISE(ABORT,'fixture failure'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"session-index.json": `{"sessions":{"s-1":{"title":"fixture"}}}`, "coach.json": `{"a":1}`} {
		if err := os.WriteFile(filepath.Join(home, ".cully", name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store.importLegacy()
	for _, name := range []string{"session-index.json", "coach.json"} {
		if _, err := os.Stat(filepath.Join(home, ".cully", name)); err != nil {
			t.Fatalf("source %s removed after later write failure: %v", name, err)
		}
	}
	if store.metaGet("imported") != "" {
		t.Fatal("failed import marked complete")
	}
}
