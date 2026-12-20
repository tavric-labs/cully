package mem0

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

func TestProjectionLifecycleAndScope(t *testing.T) {
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "test-secret" {
			t.Error("missing service authentication")
		}
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch r.Method + " " + r.URL.Path {
		case "GET /memories":
			if r.URL.Query().Get("user_id") != UserID("owner-a") || r.URL.Query().Get("run_id") != "entry-a" {
				t.Error("unscoped projection read")
			}
			_ = json.NewEncoder(w).Encode(hits{Results: []Hit{{ID: "memory-a", UserID: UserID("owner-a"), RunID: "entry-a"}}})
		case "DELETE /memories/memory-a":
			_, _ = w.Write([]byte(`{}`))
		case "POST /memories":
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in["infer"] != false || in["user_id"] != UserID("owner-a") || in["run_id"] != "entry-a" {
				t.Error("incorrect projection identity or inference")
			}
			meta := in["metadata"].(map[string]any)
			if meta["session_ref"] != "codex-0123456789abcdef" || meta["agent_session_id"] != "native-session-123" || meta["assistant"] != "codex" {
				t.Error("factual session provenance missing from projection")
			}
			for _, key := range []string{"project", "project_url", "section", "theme", "category", "tags"} {
				if _, exists := meta[key]; exists {
					t.Errorf("obsolete metadata %s projected", key)
				}
			}
			_, _ = w.Write([]byte(`{}`))
		case "POST /search":
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			f := in["filters"].(map[string]any)
			if f["user_id"] != UserID("owner-a") || f["session_ref"] != "codex-0123456789abcdef" {
				t.Error("unscoped search")
			}
			_, _ = w.Write([]byte(`{"results":[]}`))
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
	}))
	defer server.Close()
	c, err := New(server.URL, "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	projectionRef, nativeID := "codex-0123456789abcdef", "native-session-123"
	e := &memory.Entry{ID: "entry-a", Summary: "Fixed OAuth", Assistant: "codex", SessionRef: &projectionRef, AgentSessionID: &nativeID, UpdatedAt: time.Now()}
	if err = c.Reconcile(context.Background(), "owner-a", "entry-a", e); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || calls[0] != "GET /memories" || calls[1] != "POST /memories" || calls[2] != "DELETE /memories/memory-a" {
		t.Fatalf("incorrect lifecycle %v", calls)
	}
	calls = nil
	if err = c.Reconcile(context.Background(), "owner-a", "entry-a", nil); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatal("deletion recreated a projection")
	}
	ref := "codex-0123456789abcdef"
	if _, err = c.Search(context.Background(), "owner-a", memory.SearchInput{Query: "oauth", SessionRef: &ref, Limit: 5}); err != nil {
		t.Fatal(err)
	}
	if UserID("owner-a") == UserID("owner-b") {
		t.Fatal("owners collide")
	}
}
func TestUpstreamFailureAndRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		_, _ = w.Write([]byte("private upstream error"))
	}))
	defer server.Close()
	c, _ := New(server.URL, "secret")
	if _, err := c.Search(context.Background(), "owner", memory.SearchInput{Query: "test", Limit: 3}); !errors.Is(err, memory.ErrUnavailable) {
		t.Fatalf("upstream error escaped: %v", err)
	}
}

func TestNewRequiresHTTPSForRemoteHosts(t *testing.T) {
	t.Setenv(memory.AllowInsecureHTTPEnv, "")
	if _, err := New("http://mem0.example.com", "k"); err == nil {
		t.Fatal("expected refusal")
	}
	if _, err := New("http://127.0.0.1:8000", "k"); err != nil {
		t.Fatal(err)
	}
	t.Setenv(memory.AllowInsecureHTTPEnv, "1")
	if _, err := New("http://mem0:8000", "k"); err != nil {
		t.Fatal(err)
	}
}

func TestStatusAndSizeErrors(t *testing.T) {
	code, big := 401, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if big {
			w.Write([]byte(`{"results":[],"x":"` + strings.Repeat("a", 3<<20) + `"}`))
			return
		}
		w.WriteHeader(code)
	}))
	defer server.Close()
	c, _ := New(server.URL, "k")
	var out hits
	if err := c.request(context.Background(), "GET", "/x", nil, &out); !errors.Is(err, memory.ErrCredentialsRejected) {
		t.Fatalf("got %v", err)
	}
	code = 500
	if err := c.request(context.Background(), "GET", "/x", nil, &out); !errors.Is(err, memory.ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
	big = true
	if err := c.request(context.Background(), "GET", "/x", nil, &out); !errors.Is(err, memory.ErrPayloadTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestReconcileKeepsOldProjectionWhenWriteFails(t *testing.T) {
	var deletes int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			_ = json.NewEncoder(w).Encode(hits{Results: []Hit{{ID: "old", UserID: UserID("o"), RunID: "e"}}})
		case "DELETE":
			deletes++
		case "POST":
			w.WriteHeader(503)
		}
	}))
	defer server.Close()
	c, _ := New(server.URL, "k")
	if err := c.Reconcile(context.Background(), "o", "e", &memory.Entry{Summary: "x", UpdatedAt: time.Now()}); err == nil {
		t.Fatal("expected write failure")
	}
	if deletes != 0 {
		t.Fatal("old projection deleted before replacement was written")
	}
}

func TestReconcileDrainsTruncatedProjections(t *testing.T) {
	uid := UserID("o")
	stamp := time.Now()
	fresh := stamp.Format(time.RFC3339Nano)
	live := map[string]bool{}
	for i := 0; i < projectionPage+5; i++ {
		live[fmt.Sprintf("old-%d", i)] = true
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "GET":
			var out []Hit
			for id := range live {
				if len(out) < projectionPage {
					md := map[string]any{"cully_updated_at": "old"}
					if id == "new" {
						md["cully_updated_at"] = fresh
					}
					out = append(out, Hit{ID: id, UserID: uid, RunID: "e", Metadata: md})
				}
			}
			_ = json.NewEncoder(w).Encode(hits{Results: out})
		case "DELETE":
			delete(live, strings.TrimPrefix(r.URL.Path, "/memories/"))
		case "POST":
			live["new"] = true
		}
	}))
	defer server.Close()
	c, _ := New(server.URL, "k")
	if err := c.Reconcile(context.Background(), "o", "e", &memory.Entry{Summary: "x", UpdatedAt: stamp}); err != nil {
		t.Fatal(err)
	}
	if len(live) != 1 || !live["new"] {
		t.Fatalf("stale projections remain: %d", len(live))
	}
}
