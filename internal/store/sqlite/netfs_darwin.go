package sqlite

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

func onNetworkFS(path string) bool {
	var st unix.Statfs_t
	if err := unix.Statfs(filepath.Dir(path), &st); err != nil {
		return false
	}
	return networkFSName(unix.ByteSliceToString(st.Fstypename[:]))
}

func networkFSName(name string) bool {
	return name == "nfs" || name == "smbfs"
}
