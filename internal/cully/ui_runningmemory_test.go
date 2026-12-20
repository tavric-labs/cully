package cully

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-runtime/cully/internal/app"
)

// A command run while the UI is up must use the UI's memory service, not open memory.db a second time.
func TestRunningLocalMemoryGoesThroughTheUIsMCPEndpoint(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CULLY_STATE_DIR", dir)
	t.Cleanup(uiCloseStores)
	if _, _, ok := runningLocalMemory(); ok {
		t.Fatal("found a running UI where none runs")
	}
	local, err := app.OpenLocal("test", filepath.Join(dir, "memory.db"), "me")
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	const token = "0123456789abcdef0123456789abcdef"
	srv := httptest.NewServer(uiMountMemory(http.NotFoundHandler(), local.Handler, token, true))
	defer srv.Close()
	if err := os.WriteFile(filepath.Join(dir, "ui-token"), []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeUIInfo(uiInfo{Addr: strings.TrimPrefix(srv.URL, "http://"), PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	if url, tok, ok := RunningUIMemory(); !ok || tok != token || !strings.HasSuffix(url, "/mcp") {
		t.Fatalf("RunningUIMemory = %q, %v", url, ok)
	}
	call, closeMemory, ok := runningLocalMemory()
	if !ok {
		t.Fatal("did not use the running UI's memory service")
	}
	defer closeMemory()
	if err := call(context.Background(), "cully_log", `{"summary":"through the running UI","assistant":"claude"}`); err != nil {
		t.Fatal(err)
	}
	st, err := local.Service.Stats(context.Background(), "me")
	if err != nil || st.Entries != 1 {
		t.Fatalf("the record did not reach the UI's database: %+v, %v", st, err)
	}
	// A wrong sign-in code is refused, so the command falls back instead of writing elsewhere.
	if err := os.WriteFile(filepath.Join(dir, "ui-token"), []byte("wrong-code-wrong-code-wrong-code-00\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := runningLocalMemory(); ok {
		t.Fatal("used the UI's memory with a wrong sign-in code")
	}
}
