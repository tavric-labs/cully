package datahttp

import (
	"github.com/mcp-runtime/cully/internal/memory"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResponsesAreNotCacheable(t *testing.T) {
	h := Handler(memory.Service{}, "tok", nil)
	for _, r := range []*http.Request{
		httptest.NewRequest("POST", "/v1/memory", strings.NewReader("{}")),
		httptest.NewRequest("GET", "/readyz", nil),
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s %s: Cache-Control %q", r.Method, r.URL.Path, got)
		}
	}
}

func TestOversizedBodyIs413(t *testing.T) {
	h := Handler(memory.Service{}, "tok", nil)
	body := `{"owner":"` + strings.Repeat("a", 300<<10) + `"}`
	r := httptest.NewRequest("POST", "/v1/memory", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer tok")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 413 {
		t.Fatalf("status %d, want 413", w.Code)
	}
}

func TestBearerSchemeHandling(t *testing.T) {
	h := Handler(memory.Service{}, "tok", nil)
	for auth, want401 := range map[string]bool{
		"bearer tok": false, "BEARER tok": false, "Bearer  tok": false,
		"Bearer": true, "Bearer tok extra": true, "Basic tok": true, "Bearer wrong": true, "tok": true, "": true,
	} {
		r := httptest.NewRequest("POST", "/v1/memory", strings.NewReader("{}"))
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if (w.Code == 401) != want401 {
			t.Fatalf("%q: status %d", auth, w.Code)
		}
	}
}
