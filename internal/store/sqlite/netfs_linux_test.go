package sqlite

import (
	"database/sql"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestNetworkFSTypes(t *testing.T) {
	cifsMagic, smb2Magic := uint32(unix.CIFS_SUPER_MAGIC), uint32(unix.SMB2_SUPER_MAGIC)
	for name, magic := range map[string]int64{
		"nfs": unix.NFS_SUPER_MAGIC, "cifs": int64(cifsMagic), "smb2 sign extended": int64(int32(smb2Magic)),
	} {
		if !networkFSType(magic) {
			t.Errorf("%s: not treated as a network filesystem", name)
		}
	}
	if networkFSType(unix.EXT4_SUPER_MAGIC) {
		t.Error("ext4 treated as a network filesystem")
	}
}

func TestLocalDatabaseUsesWAL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "memory.db")
	if onNetworkFS(path) {
		t.Skip("temporary directory is on a network filesystem")
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	var mode string
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal mode = %q, %v; want wal", mode, err)
	}
}

func TestLeaveWALKeepsRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "memory.db")
	if onNetworkFS(path) {
		t.Skip("temporary directory is on a network filesystem")
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("CREATE TABLE probe(v TEXT); INSERT INTO probe VALUES ('kept')"); err != nil {
		t.Fatal(err)
	}
	s.db.Close()
	if !inWALMode(path) {
		t.Fatal("expected a WAL file")
	}
	if err := leaveWAL(path); err != nil {
		t.Fatal(err)
	}
	if inWALMode(path) {
		t.Fatal("still in WAL mode")
	}
	db, err := sql.Open("sqlite3", "file:"+uriPath(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v string
	if err := db.QueryRow("SELECT v FROM probe").Scan(&v); err != nil || v != "kept" {
		t.Fatalf("record = %q, %v", v, err)
	}
}
