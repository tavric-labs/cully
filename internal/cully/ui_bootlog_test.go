package cully

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestStampWriterStampsEachLineOnce(t *testing.T) {
	var buf bytes.Buffer
	w := newStampWriter(&buf)
	fmt.Fprint(w, "first\nsec")
	fmt.Fprint(w, "ond\nthird\n")
	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %q", lines)
	}
	re := regexp.MustCompile(`^\d{4}-\d\d-\d\dT\S+ boot=` + uiBoot + ` pid=\d+ (first|second|third)$`)
	for _, l := range lines {
		if !re.MatchString(l) {
			t.Fatalf("line is not stamped once: %q", l)
		}
	}
}

func TestRotateUILogKeepsOnePreviousCopy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ui.log")
	os.WriteFile(p, []byte("0123456789"), 0o600)
	rotateUILog(p, 100)
	if _, err := os.Stat(p + ".1"); err == nil {
		t.Fatal("a small log was rotated")
	}
	rotateUILog(p, 5)
	if b, err := os.ReadFile(p + ".1"); err != nil || string(b) != "0123456789" {
		t.Fatalf("rotated copy = %q, %v", b, err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("the full log was left in place")
	}
}

func TestRecordUIServerDropsDeadRecordsAndNamesTheBoot(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CULLY_STATE_DIR", dir)
	dead := filepath.Join(dir, "ui-server-999999.json") // far above any live pid
	os.WriteFile(dead, []byte(`{"scheme":"http","addr":"127.0.0.1:1"}`), 0o600)
	done := recordUIServer(uiServerAddress{Scheme: "http", Addr: "127.0.0.1:2"})
	if _, err := os.Stat(dead); err == nil {
		t.Fatal("the record of a dead server was kept")
	}
	b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("ui-server-%d.json", os.Getpid())))
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Addr string
		Boot string
		PID  int
	}
	if json.Unmarshal(b, &rec) != nil || rec.Boot != uiBoot || rec.PID != os.Getpid() || rec.Addr != "127.0.0.1:2" {
		t.Fatalf("record = %s", b)
	}
	done()
}

func TestUIStoreRecordsItsSchemaVersion(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	var v string
	if err := uiLocalDB().db.QueryRow(`SELECT v FROM meta WHERE k='schema_version'`).Scan(&v); err != nil || v != uiStoreVersion {
		t.Fatalf("schema_version = %q, %v", v, err)
	}
}
