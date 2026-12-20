package cully

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// maxConfigBackups bounds how many timestamped backups of one configuration file are kept.
const maxConfigBackups = 5

// backupFile copies path to a private (0600) timestamped sibling named "<path>.<infix><stamp>". The copy is
// created with O_EXCL, with a numeric suffix on a name collision, so an earlier backup is never overwritten.
// It returns the backup path, or "" when path does not exist. Older backups beyond maxConfigBackups are pruned.
func backupFile(path, infix string) (string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	base := fmt.Sprintf("%s.%s%s", path, infix, time.Now().Format("20060102-150405"))
	dst := base
	for i := 1; ; i++ {
		f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			_, werr := f.Write(data)
			if cerr := f.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				os.Remove(dst)
				return "", werr
			}
			break
		}
		if !os.IsExist(err) || i > 1000 {
			return "", err
		}
		dst = fmt.Sprintf("%s-%d", base, i)
	}
	pruneBackups(path, infix, dst)
	return dst, nil
}

func pruneBackups(path, infix, keep string) {
	matches, err := filepath.Glob(path + "." + infix + "*")
	if err != nil || len(matches) <= maxConfigBackups {
		return
	}
	sort.Slice(matches, func(i, j int) bool {
		a, aerr := os.Stat(matches[i])
		b, berr := os.Stat(matches[j])
		if aerr != nil || berr != nil {
			return matches[i] < matches[j]
		}
		if a.ModTime().Equal(b.ModTime()) {
			return matches[i] < matches[j]
		}
		return a.ModTime().Before(b.ModTime())
	})
	for _, m := range matches[:len(matches)-maxConfigBackups] {
		if m != keep {
			_ = os.Remove(m)
		}
	}
}
