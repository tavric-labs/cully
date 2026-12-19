package cully

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestUIStatusListsOnlyRespondingUIServers(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir()) // Isolate this check from other running Cully UIs.
	ui := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.String() != "/" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected status probe: %s %s", r.Method, r.URL)
		}
		w.Header().Set("X-Cully-Build", "test")
	}))
	defer ui.Close()
	removeRecord := recordUIServer(uiServerAddress{Scheme: "http", Addr: strings.TrimPrefix(ui.URL, "http://")})
	defer removeRecord()

	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer other.Close()
	if err := writeUIInfo(uiInfo{Addr: strings.TrimPrefix(other.URL, "http://"), PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}

	var got bytes.Buffer
	if err := RunUI(&got, []string{"status"}); err != nil {
		t.Fatal(err)
	}
	if want := ui.URL + "/\n"; got.String() != want {
		t.Fatalf("status = %q, want %q", got.String(), want)
	}
	ui.Close()
	got.Reset()
	if err := RunUI(&got, []string{"status"}); err == nil || got.Len() != 0 {
		t.Fatalf("status after shutdown = %q, %v", got.String(), err)
	}
}

func TestLegacyUIServer(t *testing.T) {
	got, ok := legacyUIServer(" 42 /usr/local/bin/cully-ui ui --quiet --addr=10.162.0.20:7778 --tls-cert cert.pem", "42")
	if want := (uiServerAddress{Scheme: "https", Addr: "10.162.0.20:7778"}); !ok || got != want {
		t.Fatalf("legacy server = %+v, %v, want %+v", got, ok, want)
	}
	for _, line := range []string{
		" 43 /usr/local/bin/cully-ui ui --addr 10.162.0.20:7778",
		" 42 /usr/local/bin/cully ui status",
		" 42 /bin/bash -c cully ui",
	} {
		if _, ok := legacyUIServer(line, "42"); ok {
			t.Errorf("accepted %q", line)
		}
	}
}
