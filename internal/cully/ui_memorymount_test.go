package cully

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-runtime/cully/internal/app"
)

func TestEmbeddedMemoryServiceSitsBehindTheSignInCode(t *testing.T) {
	mcp, closeDB, err := app.LocalHandler("test", filepath.Join(t.TempDir(), "m.db"), "me")
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	ui := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ui")) })
	srv := httptest.NewServer(uiMountMemory(ui, mcp, "code-123"))
	defer srv.Close()
	get := func(path, auth string) (int, string) {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b := new(strings.Builder)
		buf := make([]byte, 64)
		n, _ := resp.Body.Read(buf)
		b.Write(buf[:n])
		return resp.StatusCode, b.String()
	}
	if c, b := get("/", ""); c != 200 || b != "ui" {
		t.Fatalf("ui: %d %q", c, b)
	}
	if c, _ := get("/mcp", ""); c != 401 {
		t.Fatalf("no code: %d", c)
	}
	if c, _ := get("/mcp", "Bearer wrong"); c != 401 {
		t.Fatalf("wrong code: %d", c)
	}
	if c, _ := get("/healthz", "Bearer code-123"); c != 200 && c != 404 {
		t.Fatalf("other path: %d", c)
	}
	if c, _ := get("/mcp", "Bearer code-123"); c == 401 {
		t.Fatalf("right code refused: %d", c)
	}
}
