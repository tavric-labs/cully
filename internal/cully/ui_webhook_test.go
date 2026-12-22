package cully

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestWebhookTask(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	srv, _, repo := uiTestServer(t, false)
	post := func(auth string, body any) *http.Response {
		return uiDo(t, "POST", srv.URL+"/webhook/task", body, func(r *http.Request) {
			if auth != "" {
				r.Header.Set("Authorization", auth)
			}
		})
	}
	if res := post("", map[string]string{"prompt": "hi"}); res.StatusCode != 404 {
		t.Fatalf("disabled webhook = %d, want 404", res.StatusCode)
	}
	tok, err := runUIWebhook(nil)
	if err != nil || len(tok) < 32 {
		t.Fatalf("token %q err %v", tok, err)
	}
	if res := post("Bearer wrong", map[string]string{"prompt": "hi"}); res.StatusCode != 401 {
		t.Fatalf("wrong secret = %d, want 401", res.StatusCode)
	}
	if res := post("Bearer "+uiTestToken, map[string]string{"prompt": "hi"}); res.StatusCode != 401 {
		t.Fatalf("UI sign-in code must not open the webhook, got %d", res.StatusCode)
	}
	if res := post("Bearer "+tok, map[string]string{"prompt": " "}); res.StatusCode != 400 {
		t.Fatalf("empty prompt = %d, want 400", res.StatusCode)
	}
	res := post("Bearer "+tok, map[string]string{"prompt": "summarize the repo", "repo": repo})
	if res.StatusCode != 201 {
		t.Fatalf("valid request = %d", res.StatusCode)
	}
	get := func(auth, id string) *http.Response {
		return uiDo(t, "GET", srv.URL+"/webhook/task/"+id, nil, func(r *http.Request) { r.Header.Set("Authorization", auth) })
	}
	var started struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(res.Body).Decode(&started)
	if r := get("Bearer "+uiTestToken, started.ID); r.StatusCode != 401 {
		t.Fatalf("status with UI code = %d, want 401", r.StatusCode)
	}
	if r := get("Bearer "+tok, "nope"); r.StatusCode != 404 {
		t.Fatalf("unknown task = %d, want 404", r.StatusCode)
	}
	if r := get("Bearer "+tok, started.ID); r.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", r.StatusCode)
	}
	if res := post("Bearer "+tok, map[string]string{"prompt": "x", "mode": "root"}); res.StatusCode != 400 {
		t.Fatalf("bad mode = %d, want 400", res.StatusCode)
	}
	again, _ := runUIWebhook(nil)
	rotated, _ := runUIWebhook([]string{"--rotate"})
	if again != tok || rotated == tok || strings.TrimSpace(rotated) == "" {
		t.Fatal("token should be stable until rotated")
	}
	if res := post("Bearer "+tok, map[string]string{"prompt": "x"}); res.StatusCode != 401 {
		t.Fatalf("old secret after rotate = %d, want 401", res.StatusCode)
	}
}
