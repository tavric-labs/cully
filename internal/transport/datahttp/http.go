// Package datahttp implements the private authenticated memory API.
package datahttp

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/transport/authlimit"
)

type Envelope struct {
	Owner   string         `json:"owner"`
	Request memory.Request `json:"request"`
}

func Handler(service memory.Service, token string, ready func(context.Context) error) http.Handler {
	mux := http.NewServeMux()
	limiter := authlimit.New()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { write(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if ready != nil && ready(r.Context()) != nil {
			write(w, 503, map[string]string{"error": "not ready"})
			return
		}
		write(w, 200, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("POST /v1/memory", func(w http.ResponseWriter, r *http.Request) {
		if !limiter.Check(w, r) {
			return
		}
		fields := strings.Fields(r.Header.Get("Authorization"))
		if token == "" || len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || subtle.ConstantTimeCompare([]byte(fields[1]), []byte(token)) != 1 {
			if len(fields) > 0 {
				limiter.Reject(r)
			}
			w.Header().Set("WWW-Authenticate", "Bearer")
			write(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		limiter.Accept(r)
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		defer r.Body.Close()
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		var in Envelope
		if err := d.Decode(&in); err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				write(w, 413, map[string]string{"error": "request too large"})
				return
			}
			write(w, 400, map[string]string{"error": "invalid request"})
			return
		}
		var extra any
		if err := d.Decode(&extra); err != io.EOF {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				write(w, 413, map[string]string{"error": "request too large"})
				return
			}
			write(w, 400, map[string]string{"error": "invalid request"})
			return
		}
		reqID := r.Header.Get("X-Request-Id")
		if len(reqID) > 64 || strings.ContainsAny(reqID, "\r\n") {
			reqID = ""
		}
		result, err := service.Execute(r.Context(), in.Owner, in.Request)
		if err != nil {
			status := 503
			if errors.Is(err, memory.ErrInvalid) {
				status = 400
			} else if errors.Is(err, memory.ErrForbidden) {
				status = 403
			} else if errors.Is(err, memory.ErrConflict) {
				status = 409
			}
			if status >= 500 {
				slog.Error("data API operation failed", "operation", in.Request.Operation, "status", status, "request_id", reqID, "error_type", fmt.Sprintf("%T", err))
			} else {
				slog.Warn("data API request rejected", "operation", in.Request.Operation, "status", status, "request_id", reqID)
			}
			write(w, status, map[string]string{"error": http.StatusText(status)})
			return
		}
		write(w, 200, result)
	})
	return mux
}
func write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
