package cully

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// A UI started by hand (`cully ui --addr ...`) never writes ui.json. The stdio MCP server must still find it
// through its per-process record, or it opens memory.db beside the UI.
func TestRunningUIAddrsFindsAForegroundUIThatWroteNoUIJSON(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	addr := ln.Addr().String()
	record := func(name string, pid int, scheme, a string) {
		b, _ := json.Marshal(map[string]any{"scheme": scheme, "addr": a, "pid": pid, "started": time.Now().UTC().Format(time.RFC3339)})
		if err := os.WriteFile(filepath.Join(cullyDir(), name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := runningUIAddrs(); len(got) != 0 {
		t.Fatalf("no UI is running, got %v", got)
	}
	// ui.json points at a UI that is gone (the case that hid a live foreground UI).
	if err := writeUIInfo(uiInfo{Addr: "127.0.0.1:1", PID: 999999, Started: time.Now()}); err != nil {
		t.Fatal(err)
	}
	record("ui-server-"+strconv.Itoa(os.Getpid())+".json", os.Getpid(), "http", addr)
	record("ui-server-999999.json", 999999, "http", addr)          // dead process
	record("ui-server-1.json", os.Getpid(), "https", addr)         // not plain http
	record("ui-server-2.json", os.Getpid(), "http", "127.0.0.1:1") // nothing listens
	record("ui-server-3.json", 1, "http", addr)                    // a live process that is not this user's cully: its port may be reused
	got := runningUIAddrs()
	if len(got) != 1 || got[0] != addr {
		t.Fatalf("got %v, want only %s", got, addr)
	}
}
