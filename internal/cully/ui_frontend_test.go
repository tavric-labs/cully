package cully

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestUIFrontendServesAssetsAndProxiesSignIn(t *testing.T) {
	backend, _, _ := uiTestServer(t, false)
	target, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	frontend := httptest.NewServer(newUIFrontend(target, true))
	t.Cleanup(frontend.Close)

	index := uiDo(t, http.MethodGet, frontend.URL+"/", nil, nil)
	if index.StatusCode != http.StatusOK || index.Header.Get("X-Cully-Build") != uiBuildID {
		t.Fatalf("index returned %d, build %q", index.StatusCode, index.Header.Get("X-Cully-Build"))
	}
	login := uiDo(t, http.MethodPost, frontend.URL+"/api/login", map[string]string{"code": uiTestToken}, func(req *http.Request) {
		req.Header.Set("Origin", frontend.URL)
		req.Header.Set("X-Cully-UI", "1")
	})
	if login.StatusCode != http.StatusNoContent || len(login.Cookies()) != 1 {
		t.Fatalf("sign-in returned %d with %d cookies", login.StatusCode, len(login.Cookies()))
	}
	info := uiDo(t, http.MethodGet, frontend.URL+"/api/info", nil, func(req *http.Request) {
		req.AddCookie(login.Cookies()[0])
	})
	if info.StatusCode != http.StatusOK || !strings.HasPrefix(info.Header.Get("X-Cully-Build"), uiBuildID+".") {
		t.Fatalf("info returned %d, build %q", info.StatusCode, info.Header.Get("X-Cully-Build"))
	}
	backend.Close()
	style := uiDo(t, http.MethodGet, frontend.URL+"/style.css", nil, nil)
	if style.StatusCode != http.StatusOK {
		t.Fatalf("stylesheet without backend returned %d", style.StatusCode)
	}
}
