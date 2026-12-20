package cully

import (
	"context"
	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/sqlite"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-runtime/cully/internal/app"
)

func TestEmbeddedMemoryServiceSitsBehindTheSignInCode(t *testing.T) {
	mcp, _, closeDB, err := app.LocalHandler("test", filepath.Join(t.TempDir(), "m.db"), "me")
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	ui := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ui")) })
	srv := httptest.NewServer(uiMountMemory(ui, mcp, "code-123", true))
	defer srv.Close()
	get := func(path, auth string) (int, string) {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b := new(strings.Builder)
		buf := make([]byte, 64)
		n, _ := resp.Body.Read(buf)
		b.Write(buf[:n])
		return resp.StatusCode, b.String()
	}
	req, _ := http.NewRequest("GET", srv.URL+"/mcp", nil)
	req.Header.Set("Authorization", "Bearer code-123")
	req.Header.Set("Origin", "http://evil.example")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 403 {
		t.Fatalf("foreign origin: %v %v", resp, err)
	}
	if c, b := get("/", ""); c != 200 || b != "ui" {
		t.Fatalf("ui: %d %q", c, b)
	}
	if c, _ := get("/mcp", ""); c != 401 {
		t.Fatalf("no code: %d", c)
	}
	if c, _ := get("/mcp", "Bearer wrong"); c != 401 {
		t.Fatalf("wrong code: %d", c)
	}
	if c, _ := get("/healthz", "Bearer code-123"); c != 200 && c != 404 {
		t.Fatalf("other path: %d", c)
	}
	if c, _ := get("/mcp", "Bearer code-123"); c == 401 {
		t.Fatalf("right code refused: %d", c)
	}
}

func TestUISavesGoToTheEmbeddedServiceWithoutAModelAndAreVisibleToOtherProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	_, call, closeDB, err := app.LocalHandler("test", path, "me")
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	setEmbeddedMemory(call)
	defer setEmbeddedMemory(nil)
	if !uiCullyMCPConnected(nil) {
		t.Fatal("the embedded service counts as connected")
	}
	args := `{"agent_id":"agent001","name":"Reviewer","scope":"global","approved":true,"definition":"{\"role\":\"reviews\"}"}`
	if err := uiCullyToolCall(&uiManager{}, t.TempDir(), "cully_agent_save", args); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := uiCullyToolCall(&uiManager{}, t.TempDir(), "cully_agent_save", `{"agent_id":"BAD"}`); err == nil {
		t.Fatal("an invalid save must be refused with the service's message")
	}
	// A second process (an agent's `cully mcp serve`) opens the same file and sees the agent.
	other, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	res, err := memory.Service{Store: other}.Execute(context.Background(), "me", memory.Request{Operation: "agent_list", AgentQuery: &memory.AgentQueryInput{}})
	if err != nil || len(res.Agents) != 1 || res.Agents[0].Name != "Reviewer" {
		t.Fatalf("agents: %v %+v", err, res)
	}
}

func TestQuestionCardReplacesTheGenericQuickReplies(t *testing.T) {
	b, _ := uiStaticFS.ReadFile("ui_static/app.js")
	js := string(b)
	for _, want := range []string{"Write your answer", "Send answer", "ask ? [askCard(a, ask)] : quickReplies(a, sum)"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
}
