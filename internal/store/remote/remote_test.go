package remote

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/testutil"
)

func run(t *testing.T, h http.HandlerFunc) error {
	t.Helper()
	srv := testutil.Server(t, h)
	s, err := New(srv.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Execute(context.Background(), "o", memory.Request{Operation: "stats"})
	return err
}

func TestStatusMapping(t *testing.T) {
	for code, want := range map[int]error{400: memory.ErrInvalid, 401: memory.ErrCredentialsRejected, 403: memory.ErrForbidden, 409: memory.ErrConflict, 413: memory.ErrInvalid, 500: memory.ErrUnavailable, 503: memory.ErrUnavailable} {
		err := run(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) })
		if !errors.Is(err, want) {
			t.Fatalf("%d: got %v, want %v", code, err, want)
		}
	}
	err := run(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) })
	if !errors.Is(err, memory.ErrUnavailable) {
		t.Fatal("401 should stay compatible with ErrUnavailable")
	}
}

func TestSendsBearerToken(t *testing.T) {
	err := run(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte("{}"))
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOversizedResponseIsPayloadTooLarge(t *testing.T) {
	err := run(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"x":"` + strings.Repeat("a", 3<<20) + `"}`))
	})
	if !errors.Is(err, memory.ErrPayloadTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestDecodeErrorIsWrapped(t *testing.T) {
	err := run(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("not json")) })
	if !errors.Is(err, memory.ErrUnavailable) || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("got %v", err)
	}
}

func TestTransportErrorSanitizedAndContextPassesThrough(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	s, _ := New(url, "secret-token")
	_, err := s.Execute(context.Background(), "o", memory.Request{Operation: "stats"})
	if !errors.Is(err, memory.ErrUnavailable) || strings.Contains(err.Error(), url) || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("got %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = s.Execute(ctx, "o", memory.Request{Operation: "stats"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestRejectsCleartextRemoteHost(t *testing.T) {
	t.Setenv(memory.AllowInsecureHTTPEnv, "")
	if _, err := New("http://data.example.com:8083", "t"); err == nil {
		t.Fatal("expected refusal")
	}
	for _, u := range []string{"https://data.example.com", "http://127.0.0.1:1", "http://localhost:1", "http://[::1]:1"} {
		if _, err := New(u, "t"); err != nil {
			t.Fatalf("%s: %v", u, err)
		}
	}
	t.Setenv(memory.AllowInsecureHTTPEnv, "true")
	if _, err := New("http://data-api:8083", "t"); err != nil {
		t.Fatal(err)
	}
}
