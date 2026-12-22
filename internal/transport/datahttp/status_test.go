package datahttp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
)

type errStore struct{ err error }

func (e errStore) Execute(context.Context, string, memory.Request) (memory.Result, error) {
	return memory.Result{}, e.err
}

func post(h http.Handler, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/v1/memory", strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

const searchBody = `{"owner":"o","request":{"operation":"search","search":{"query":"x"}}}`

func TestServiceErrorsMapToStatuses(t *testing.T) {
	for want, err := range map[int]error{
		400: fmt.Errorf("%w: bad", memory.ErrInvalid),
		403: fmt.Errorf("%w: no", memory.ErrForbidden),
		409: fmt.Errorf("%w: clash", memory.ErrConflict),
		503: fmt.Errorf("%w: down", memory.ErrUnavailable),
	} {
		h := Handler(memory.Service{Store: errStore{err}}, "tok", nil)
		w := post(h, "tok", searchBody)
		if w.Code != want {
			t.Errorf("%v: status %d, want %d", err, w.Code, want)
		}
		if strings.Contains(w.Body.String(), "bad") || strings.Contains(w.Body.String(), "clash") {
			t.Errorf("%v: the error detail reached the client: %s", err, w.Body.String())
		}
	}
	// An error the service does not classify is a server failure, never a 200 or a 4xx.
	h := Handler(memory.Service{Store: errStore{errors.New("disk exploded")}}, "tok", nil)
	if w := post(h, "tok", searchBody); w.Code != 503 || strings.Contains(w.Body.String(), "disk") {
		t.Fatalf("unclassified error: status %d body %s", w.Code, w.Body.String())
	}
}

func TestMalformedBodiesAre400(t *testing.T) {
	h := Handler(memory.Service{Store: errStore{errors.New("unreachable")}}, "tok", nil)
	for name, body := range map[string]string{
		"not json":       "nope",
		"unknown field":  `{"owner":"o","request":{"operation":"stats"},"extra":1}`,
		"trailing value": searchBody + ` {}`,
		"empty":          "",
	} {
		if w := post(h, "tok", body); w.Code != 400 {
			t.Errorf("%s: status %d, want 400", name, w.Code)
		}
	}
}

func TestAnEmptyServerTokenRejectsEveryRequest(t *testing.T) {
	h := Handler(memory.Service{Store: errStore{errors.New("unreachable")}}, "", nil)
	for _, token := range []string{"", "x"} {
		if w := post(h, token, searchBody); w.Code != 401 || w.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("token %q: status %d", token, w.Code)
		}
	}
}

func TestOnlyPostReachesTheMemoryRoute(t *testing.T) {
	h := Handler(memory.Service{}, "tok", nil)
	r := httptest.NewRequest("GET", "/v1/memory", nil)
	r.Header.Set("Authorization", "Bearer tok")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status %d, want 405", w.Code)
	}
}

func TestReadinessFollowsTheCheck(t *testing.T) {
	for want, check := range map[int]func(context.Context) error{
		200: nil,
		503: func(context.Context) error { return errors.New("db down") },
	} {
		w := httptest.NewRecorder()
		Handler(memory.Service{}, "tok", check).ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
		if w.Code != want || strings.Contains(w.Body.String(), "db down") {
			t.Errorf("status %d body %s, want %d", w.Code, w.Body.String(), want)
		}
	}
}
