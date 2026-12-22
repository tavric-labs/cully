package cully

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// The webhook lets another device (an iPhone Shortcut, a CI job) start a task on the
// machine that runs Cully. It has its own secret, separate from the UI sign-in code, and
// can only start a task: it cannot read tasks, memory or settings. Tasks it starts are
// read-only planning tasks unless the caller asks for "edit" explicitly.

func uiWebhookTokenPath() string { return filepath.Join(cullyDir(), "webhook-token") }

// loadWebhookToken returns the webhook secret, or "" when the webhook was never enabled.
func loadWebhookToken() string {
	b, err := os.ReadFile(uiWebhookTokenPath())
	if err != nil {
		return ""
	}
	if tok := strings.TrimSpace(string(b)); len(tok) >= 32 {
		return tok
	}
	return ""
}

// createWebhookToken enables the webhook, or rotates its secret when rotate is true.
func createWebhookToken(rotate bool) (string, error) {
	if tok := loadWebhookToken(); tok != "" && !rotate {
		return tok, nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(raw)
	path := uiWebhookTokenPath()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".webhook-token-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(tok + "\n")
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	return tok, nil
}

// runUIWebhook implements `cully ui webhook [--rotate]`.
func runUIWebhook(args []string) (string, error) {
	rotate := false
	switch {
	case len(args) == 0:
	case len(args) == 1 && args[0] == "--rotate":
		rotate = true
	default:
		return "", errors.New(uiUsage)
	}
	return createWebhookToken(rotate)
}

// webhookAuth checks the webhook secret, read on each request so enabling or rotating it
// needs no restart. With no secret file the endpoints do not exist.
func (s *uiServer) webhookAuth(w http.ResponseWriter, r *http.Request) bool {
	want := loadWebhookToken()
	if want == "" {
		http.NotFound(w, r)
		return false
	}
	if !s.limiter.Check(w, r) {
		return false
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		if ok {
			s.limiter.Reject(r)
		}
		uiError(w, http.StatusUnauthorized, "send the Cully webhook secret as a Bearer token")
		return false
	}
	s.limiter.Accept(r)
	return true
}

// webhookStatus answers GET /webhook/task/{id} with the task's state and its latest activity
// line, so the caller can follow a task it started. It carries no transcript or settings.
func (s *uiServer) webhookStatus(w http.ResponseWriter, r *http.Request) {
	if !s.webhookAuth(w, r) {
		return
	}
	a, ok := s.m.get(r.PathValue("id"))
	if !ok {
		uiError(w, http.StatusNotFound, "no such task")
		return
	}
	v := a.snapshot()
	uiJSON(w, http.StatusOK, map[string]any{"id": v.ID, "title": v.Title, "state": v.State, "last": v.Last})
}

// webhookTask starts a task from POST /webhook/task.
func (s *uiServer) webhookTask(w http.ResponseWriter, r *http.Request) {
	if !s.webhookAuth(w, r) {
		return
	}
	if s.askIfPaused(w, r) {
		return
	}
	var req struct {
		Prompt  string `json:"prompt"`
		Repo    string `json:"repo"`
		Title   string `json:"title"`
		Harness string `json:"harness"`
		Mode    string `json:"mode"`
	}
	if !uiDecode(w, r, &req) {
		return
	}
	if req.Mode == "" {
		req.Mode = "plan"
	}
	a, err := s.m.start(uiStartRequest{Prompt: req.Prompt, Repo: req.Repo, Title: req.Title, Harness: req.Harness, Mode: req.Mode})
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	v := a.snapshot()
	uiJSON(w, http.StatusCreated, map[string]any{"id": v.ID, "title": v.Title, "mode": req.Mode})
}
