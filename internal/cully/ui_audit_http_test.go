package cully

import (
	"net/http"
	"sync"
	"testing"
)

// Two processes starting together must agree on one sign-in code.
func TestUITokenConcurrentCreateAgrees(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	const n = 16
	toks := make([]string, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			toks[i], _ = loadOrCreateUIToken()
		}(i)
	}
	close(start)
	wg.Wait()
	final, err := loadOrCreateUIToken()
	if err != nil {
		t.Fatal(err)
	}
	for i, tok := range toks {
		if tok != final {
			t.Fatalf("caller %d got %q, file holds %q", i, tok, final)
		}
	}
}

func TestUIDiagramPageIsCacheable(t *testing.T) {
	h := http.Header{}
	uiPageHeaders(h, "/diagram/abc")
	if got := h.Get("Cache-Control"); got != "public, max-age=3600" {
		t.Fatalf("diagram Cache-Control = %q", got)
	}
	h = http.Header{}
	uiPageHeaders(h, "/api/info")
	if got := h.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("api Cache-Control = %q", got)
	}
}

func TestUIBearerSchemeCaseInsensitive(t *testing.T) {
	srv, _, _ := uiTestServer(t, false)
	for _, scheme := range []string{"bearer", "BEARER"} {
		res := uiDo(t, "GET", srv.URL+"/api/info", nil, func(r *http.Request) { r.Header.Set("Authorization", scheme+" "+uiTestToken) })
		if res.StatusCode != 200 {
			t.Fatalf("%s scheme: %d", scheme, res.StatusCode)
		}
	}
}
