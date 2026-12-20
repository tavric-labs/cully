package storetest

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/sqlite"
	"github.com/mcp-runtime/cully/migrations"
)

// The SQLite and PostgreSQL stores each carry their own migrations. This test keeps the two in lockstep:
// the same quality columns, side tables, enum values and unique key, and migration numbering that matches
// what the code requires. It needs no database.

const (
	sqliteQuality = "../sqlite/migrations/0002_entry_quality.sql"
	pgQuality     = "../../../migrations/012_entry_quality.sql"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func sorted(v []string) []string { v = slices.Clone(v); sort.Strings(v); return v }

func addedColumns(sql string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`(?i)ADD COLUMN (\w+)`).FindAllStringSubmatch(sql, -1) {
		out = append(out, m[1])
	}
	return sorted(out)
}

// tableColumns maps each CREATE TABLE name (with the pg "cully_" prefix removed) to its column names.
func tableColumns(sql string) map[string][]string {
	out := map[string][]string{}
	for _, m := range regexp.MustCompile(`(?is)CREATE TABLE (?:IF NOT EXISTS )?(\w+) \((.*?)\n\);`).FindAllStringSubmatch(sql, -1) {
		name := strings.TrimPrefix(m[1], "cully_")
		var cols []string
		for _, line := range strings.Split(m[2], "\n") {
			f := strings.Fields(strings.TrimSpace(line))
			if len(f) == 0 || strings.HasPrefix(strings.ToUpper(f[0]), "PRIMARY") {
				continue
			}
			// a line may hold several columns: "approach text, outcome text, ..."
			for _, part := range strings.Split(line, ",") {
				if g := strings.Fields(part); len(g) >= 2 && !strings.EqualFold(g[0], "PRIMARY") {
					cols = append(cols, g[0])
				}
			}
		}
		out[name] = sorted(cols)
	}
	return out
}

func enumValues(sql, column string) []string {
	m := regexp.MustCompile(`(?i)\b` + column + ` IN \(([^)]*)\)`).FindStringSubmatch(sql)
	if m == nil {
		return nil
	}
	var out []string
	for _, v := range strings.Split(m[1], ",") {
		out = append(out, strings.Trim(strings.TrimSpace(v), "'"))
	}
	return sorted(out)
}

func TestQualityColumnsMatch(t *testing.T) {
	lite, pg := addedColumns(read(t, sqliteQuality)), addedColumns(read(t, pgQuality))
	if len(lite) < 15 {
		t.Fatalf("parsed only %d SQLite columns: %v", len(lite), lite)
	}
	if !slices.Equal(lite, pg) {
		t.Fatalf("entry columns differ\nsqlite:   %v\npostgres: %v", lite, pg)
	}
}

func TestQualityTablesMatch(t *testing.T) {
	lite, pg := tableColumns(read(t, sqliteQuality)), tableColumns(read(t, pgQuality))
	// SQLite names the table "embeddings" and PostgreSQL "cully_embeddings"; the prefix is stripped above.
	// PostgreSQL names the side tables "cully_entry_*", and so does stripping; SQLite uses "entry_*".
	for _, name := range []string{"entry_revisions", "entry_refs", "entry_links", "embeddings"} {
		l, p := lite[name], pg[name]
		if len(l) == 0 || !slices.Equal(l, p) {
			t.Errorf("table %s differs\nsqlite:   %v\npostgres: %v", name, l, p)
		}
	}
}

func TestEnumsMatchTheCodeInBothStores(t *testing.T) {
	lite, pg := read(t, sqliteQuality), read(t, pgQuality)
	for _, c := range []struct {
		column string
		want   []string
		both   bool // SQLite has no entry_type constraint
	}{{"kind", memory.Kinds, true}, {"status", memory.Statuses, true}, {"source", memory.Sources, true}, {"entry_type", memory.EntryTypes, false}} {
		want := sorted(c.want)
		if got := enumValues(pg, c.column); !slices.Equal(got, want) {
			t.Errorf("postgres %s check = %v, code = %v", c.column, got, want)
		}
		if c.both {
			if got := enumValues(lite, c.column); !slices.Equal(got, want) {
				t.Errorf("sqlite %s check = %v, code = %v", c.column, got, want)
			}
		}
	}
}

func TestUniqueKeyIndexMatches(t *testing.T) {
	re := regexp.MustCompile(`(?is)CREATE UNIQUE INDEX[^;]*?ON (?:cully_)?entries\((\w+), dedupe_key\)\s*WHERE dedupe_key IS NOT NULL AND status = 'active'`)
	for name, sql := range map[string]string{"sqlite": read(t, sqliteQuality), "postgres": read(t, pgQuality)} {
		if !re.MatchString(sql) {
			t.Errorf("%s lacks the partial unique index on (owner, dedupe_key) for active records", name)
		}
	}
}

func TestMigrationNumbering(t *testing.T) {
	// SQLite: consecutive files, and the build reports how many there are.
	files, _ := filepath.Glob("../sqlite/migrations/*.sql")
	if sqlite.SchemaVersion() != len(files) || len(files) < 2 {
		t.Fatalf("sqlite runner knows %d steps for %d files", sqlite.SchemaVersion(), len(files))
	}
	// PostgreSQL: RequiredVersion is the newest numbered file, and the quality step is 12.
	pgFiles, _ := filepath.Glob("../../../migrations/[0-9][0-9][0-9]_*.sql")
	newest := 0
	for _, f := range pgFiles {
		n, err := strconv.Atoi(filepath.Base(f)[:3])
		if err != nil {
			t.Fatal(err)
		}
		newest = max(newest, n)
	}
	if migrations.RequiredVersion != newest {
		t.Fatalf("RequiredVersion = %d but the newest migration file is %d", migrations.RequiredVersion, newest)
	}
	if _, err := os.Stat(pgQuality); err != nil {
		t.Fatal("the PostgreSQL quality migration must stay at version 12:", err)
	}
}

// TestDocsStateRequiredSchemaVersion keeps the operator docs in step with the code.
func TestDocsStateRequiredSchemaVersion(t *testing.T) {
	want := "schema version " + strconv.Itoa(migrations.RequiredVersion)
	if doc := read(t, "../../../docs/memory.md"); !strings.Contains(doc, "requires "+want) {
		t.Fatalf("docs/memory.md must say it requires %q", want)
	}
	stale := regexp.MustCompile(`(?i)(?:schema is version|\(version) (\d+)`)
	for _, f := range []string{"../../../docs/memory.md", "../../../docs/team-deployment.md"} {
		doc := read(t, f)
		for _, m := range stale.FindAllStringSubmatch(doc, -1) {
			if m[1] != strconv.Itoa(migrations.RequiredVersion) {
				t.Errorf("%s names schema version %s, code requires %d", f, m[1], migrations.RequiredVersion)
			}
		}
	}
	if doc := read(t, "../../../docs/team-deployment.md"); !strings.Contains(doc, "current schema is version "+strconv.Itoa(migrations.RequiredVersion)) {
		t.Fatalf("docs/team-deployment.md must state the current schema is version %d", migrations.RequiredVersion)
	}
}
