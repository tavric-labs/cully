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
