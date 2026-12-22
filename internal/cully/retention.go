package cully

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// sessionLogMaxAge is how long a session's .log file is kept after its last write.
	sessionLogMaxAge = 30 * 24 * time.Hour
	// historyMaxBytes and historyKeepLines bound history.jsonl: past the size, only the newest lines stay.
	historyMaxBytes  = 256 << 10
	historyKeepLines = 1000
)

// isSessionLog reports whether a file in the state directory is a per-session log. The UI, daemon and debug
// logs have their own lifecycle and are not matched.
func isSessionLog(name string) bool {
	return strings.HasSuffix(name, ".log") && !strings.HasPrefix(name, ".") && name != "ui.log"
}

// pruneSessionData deletes session logs not written for sessionLogMaxAge and trims history.jsonl. Session
// logs hold absolute working directories and debrief text, so they are not kept forever.
func pruneSessionData(now time.Time) {
	dir := cullyDir()
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !isSessionLog(e.Name()) {
				continue
			}
			if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > sessionLogMaxAge {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	trimHistory(historyFile())
}

func trimHistory(path string) {
	info, err := os.Stat(path)
	if err != nil || info.Size() <= historyMaxBytes {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > historyKeepLines {
		lines = lines[len(lines)-historyKeepLines:]
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}

// PurgeSessionData removes every session log and the session history from the state directory.
func PurgeSessionData() error {
	dir := cullyDir()
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && isSessionLog(e.Name()) {
				if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
		}
	}
	if err := os.Remove(historyFile()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
