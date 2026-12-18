package mcp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProxyClientDoesNotSendTokenToRedirectTarget(t *testing.T) {
	var leaked string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("Authorization")
	}))
	defer other.Close()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer up.Close()
	resp, err := proxyHTTPClient("secret-token").Post(up.URL, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if leaked != "" {
		t.Fatalf("redirect target received Authorization %q", leaked)
	}
}
