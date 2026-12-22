package sqlite

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

// onNetworkFS reports whether the database at path lives on a network filesystem, where SQLite's WAL mode
// is unsupported: its shared-memory index does not work across hosts and can fail with a disk I/O error.
func onNetworkFS(path string) bool {
	var st unix.Statfs_t
	if unix.Statfs(filepath.Dir(path), &st) != nil {
		return false
	}
	return networkFSType(int64(st.Type))
}

func networkFSType(t int64) bool {
	switch uint32(t) {
	case unix.NFS_SUPER_MAGIC, unix.SMB_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC:
		return true
	}
	return false
}
