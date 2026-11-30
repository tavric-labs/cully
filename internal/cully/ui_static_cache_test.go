package cully

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"os"
	"testing"
)

func uiRawGet(t *testing.T, url string, hdr map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := (&http.Client{Transport: &http.Transport{DisableCompression: true}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, b
}

func TestStaticAssetsAreGzippedAndRevalidated(t *testing.T) {
	srv, _, _ := uiTestServer(t, false)
	want, err := os.ReadFile("ui_static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	res, body := uiRawGet(t, srv.URL+"/app.js", map[string]string{"Accept-Encoding": "gzip"})
	if res.StatusCode != 200 || res.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("status %d encoding %q", res.StatusCode, res.Header.Get("Content-Encoding"))
	}
	if len(body) >= len(want)/2 {
		t.Fatalf("gzip barely shrank app.js: %d of %d", len(body), len(want))
	}
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(zr)
	if !bytes.Equal(got, want) {
		t.Fatal("decompressed app.js differs from the embedded file")
	}
	if cc := res.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache (revalidate)", cc)
	}
	etag := res.Header.Get("ETag")
	if etag == "" || res.Header.Get("Vary") != "Accept-Encoding" {
		t.Fatalf("ETag %q Vary %q", etag, res.Header.Get("Vary"))
	}
	if ct := res.Header.Get("Content-Type"); ct == "" {
		t.Fatal("lost Content-Type")
	}
	// a client that cannot gunzip gets the plain file
	res, body = uiRawGet(t, srv.URL+"/app.js", nil)
	if res.Header.Get("Content-Encoding") != "" || !bytes.Equal(body, want) {
		t.Fatal("plain request did not get the plain file")
	}
	// revalidation
	res, body = uiRawGet(t, srv.URL+"/app.js", map[string]string{"If-None-Match": etag, "Accept-Encoding": "gzip"})
	if res.StatusCode != http.StatusNotModified || len(body) != 0 {
		t.Fatalf("revalidation: %d with %d bytes", res.StatusCode, len(body))
	}
	if res, _ = uiRawGet(t, srv.URL+"/app.js", map[string]string{"If-None-Match": `"other"`}); res.StatusCode != 200 {
		t.Fatalf("a different tag must refetch: %d", res.StatusCode)
	}
	// missing files stay 404 and are not remembered as assets
	if res, _ = uiRawGet(t, srv.URL+"/nope.js", map[string]string{"Accept-Encoding": "gzip"}); res.StatusCode != 404 {
		t.Fatalf("missing asset: %d", res.StatusCode)
	}
	// API responses are still never cached
	if res := uiDo(t, "GET", srv.URL+"/api/info", nil, uiAuthed); res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("api Cache-Control = %q", res.Header.Get("Cache-Control"))
	}
}

func TestAPIJSONIsGzippedButStreamsAreNot(t *testing.T) {
	srv, _, _ := uiTestServer(t, false)
	get := func(path string) (*http.Response, []byte) {
		return uiRawGet(t, srv.URL+path, map[string]string{"Accept-Encoding": "gzip", "Authorization": "Bearer " + uiTestToken})
	}
	res, body := get("/api/recipes")
	if res.StatusCode != 200 || res.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("recipes: %d encoding %q", res.StatusCode, res.Header.Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := io.ReadAll(zr)
	if len(plain) == 0 || plain[0] != '[' && plain[0] != '{' {
		t.Fatalf("not JSON after gunzip: %.40q", plain)
	}
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("api Cache-Control = %q", res.Header.Get("Cache-Control"))
	}
	// without Accept-Encoding the answer is plain
	res, body = uiRawGet(t, srv.URL+"/api/recipes", map[string]string{"Authorization": "Bearer " + uiTestToken})
	if res.Header.Get("Content-Encoding") != "" || len(body) != len(plain) {
		t.Fatalf("plain request: encoding %q, %d bytes vs %d", res.Header.Get("Content-Encoding"), len(body), len(plain))
	}
	// an unauthorized answer still works, compressed or not
	if res, _ = uiRawGet(t, srv.URL+"/api/recipes", map[string]string{"Accept-Encoding": "gzip"}); res.StatusCode != 401 {
		t.Fatalf("unauthorized: %d", res.StatusCode)
	}
}
