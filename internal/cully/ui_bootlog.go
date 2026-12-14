package cully

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// uiBoot identifies one run of this process. It is written on every server log line, in the server record
// (ui-server-<pid>.json) and in each worker run, so a log line can be matched to the run that wrote it.
var uiBoot = func() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(b)
}()

// uiLogMaxBytes is the size at which ui.log is moved aside before a new server starts.
const uiLogMaxBytes = 1 << 20

// stampWriter puts "<time> boot=<id> pid=<pid> " before every line written through it.
type stampWriter struct {
	mu   sync.Mutex
	w    io.Writer
	open bool // the previous write ended in the middle of a line
}

func newStampWriter(w io.Writer) *stampWriter { return &stampWriter{w: w} }

func (s *stampWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out bytes.Buffer
	for rest := p; len(rest) > 0; {
		if !s.open {
			fmt.Fprintf(&out, "%s boot=%s pid=%d ", time.Now().Format(time.RFC3339), uiBoot, os.Getpid())
		}
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			out.Write(rest)
			s.open = true
			break
		}
		out.Write(rest[:i+1])
		rest, s.open = rest[i+1:], false
	}
	if _, err := s.w.Write(out.Bytes()); err != nil {
		return 0, err
	}
	return len(p), nil
}

// useStampedLog sends the standard logger through the same stamp as the startup lines.
func useStampedLog(w io.Writer) {
	log.SetFlags(0)
	log.SetOutput(newStampWriter(w))
}

// rotateUILog moves path to path+".1" once it passes max bytes, replacing any older copy.
func rotateUILog(path string, max int64) {
	if fi, err := os.Stat(path); err == nil && fi.Size() > max {
		_ = os.Rename(path, path+".1")
	}
}

// pruneDeadServerRecords removes ui-server-<pid>.json files whose process no longer exists.
func pruneDeadServerRecords(dir string) {
	paths, _ := filepath.Glob(filepath.Join(dir, "ui-server-*.json"))
	for _, p := range paths {
		var pid int
		if _, err := fmt.Sscanf(filepath.Base(p), "ui-server-%d.json", &pid); err == nil && pid > 0 && pid != os.Getpid() && !processAlive(pid) {
			_ = os.Remove(p)
		}
	}
}
