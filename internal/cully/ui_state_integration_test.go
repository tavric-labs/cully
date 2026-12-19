package cully

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/postgres"
	"github.com/mcp-runtime/cully/internal/store/remote"
	"github.com/mcp-runtime/cully/internal/transport/datahttp"
	"github.com/mcp-runtime/cully/internal/transport/mcp"
	"github.com/mcp-runtime/cully/migrations"
	"github.com/modelcontextprotocol/go-sdk/auth"
)

// Exercise the browser's connection across HTTP MCP, the private data API and a disposable schema.
func TestUIStatePostgresRoundTrip(t *testing.T) {
	dsn := os.Getenv("CULLY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Cleanup(uiCloseStores)
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid test database configuration")
	}
	schema := "ui_" + uuid.NewString()[:8]
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err = pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
	if err = migrations.Apply(ctx, pool); err != nil {
		t.Fatal(err)
	}
	data := httptest.NewServer(datahttp.Handler(memory.Service{Store: &postgres.Store{Pool: pool, Mem0Enabled: true}}, "test", nil))
	defer data.Close()
	repo, err := remote.New(data.URL, "test")
	if err != nil {
		t.Fatal(err)
	}
	verify := func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		return &auth.TokenInfo{UserID: token, Scopes: []string{"tools:read", "tools:write"}, Expiration: time.Now().Add(time.Hour)}, nil
	}
	srv := httptest.NewServer(mcp.Handler(memory.Service{Store: repo}, mcp.AuthConfig{Mode: "oauth", Verifier: verify, Issuer: "https://issuer.test", Resource: "https://server.test/mcp"}, "/mcp", "test"))
	defer srv.Close()
	url := srv.URL + "/mcp"
	writeConfig := func(owner string) {
		data, _ := json.Marshal(map[string]string{"url": url, "token": owner, "key": base64.StdEncoding.EncodeToString(make([]byte, 32))})
		if err := os.WriteFile(filepath.Join(cullyDir(), "ui-mcp.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	local := uiLocalDB()
	writeConfig("first")
	s, closeFn, err := openState(url)
	if err != nil {
		t.Fatal(err)
	}
	closeFn()
	local.put("task", "one", "first prompt")
	local.put("bootstrap", "state", statePlan{URL: url, Account: s.account, Copy: uiCopyToMCP})
	newSetupEngine(nil).RecordMode("mcp", url)
	writeConfig("second")
	if closeFn, err := activateState(&url); err == nil {
		closeFn()
		t.Fatal("consent followed another account")
	}
	writeConfig("first")
	end, err := activateState(&url)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer end()
		var text string
		if !uiDB().get("task", "one", &text) || text != "first prompt" {
			t.Fatal("missing uploaded state")
		}
		if err = uiDB().putStrict("task", "two", "next prompt"); err != nil {
			t.Fatal(err)
		}
		h := hostedMemory{hostedState().call}
		result, err := h.Execute(ctx, "ignored", memory.Request{Operation: "capture", Capture: &memory.CaptureInput{Project: "project", LogInput: memory.LogInput{Summary: "note", Key: "session/one", Assistant: "codex"}}})
		if err != nil || result.Entry == nil {
			t.Fatal("capture", err)
		}
		page, err := h.Browse(ctx, "ignored", memory.BrowseQuery{Limit: 50})
		if err != nil || page.Total != 1 {
			t.Fatal("browse", err)
		}
		n, err := h.Forget(ctx, "ignored", memory.ForgetInput{Project: "project"})
		if err != nil || n != 1 {
			t.Fatal("forget", n, err)
		}
	}()
	// Upload this computer's remaining memory and UI rows, then resume an unchanged run.
	src, closeLocal, err := uiOpenLocalMemory()
	if err != nil {
		t.Fatal(err)
	}
	task := "track local upload"
	for _, req := range []memory.Request{
		{Operation: "session", Session: &memory.SessionInput{SessionRef: "codex-1234567890abcdef", Task: &task, Assistant: "codex"}},
		{Operation: "log", Log: &memory.LogInput{Summary: "local note", Assistant: "codex"}},
		{Operation: "agent_save", AgentSave: &memory.AgentInput{AgentID: "testagent", Name: "Test agent", Scope: "global", Definition: "{}"}},
	} {
		if _, err = src.Execute(ctx, uiMemoryOwner(), req); err != nil {
			closeLocal()
			t.Fatal(err)
		}
	}
	closeLocal()
	local.put("task", "three", "from this computer")
	var output bytes.Buffer
	if err = RunUI(&output, []string{"sync"}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM cully_entries e JOIN cully_mem0_jobs j ON e.id=j.entry_id AND e.owner_subject=j.owner_subject WHERE e.owner_subject='first' AND e.summary='local note'").Scan(&count); err != nil || count != 1 {
		t.Fatal("missing Mem0 job", count, err)
	}
	output.Reset()
	if err = RunUI(&output, []string{"sync"}); err != nil || !strings.HasPrefix(output.String(), "0 saved,") {
		t.Fatal("resume", output.String(), err)
	}
	local.put("task", "three", "changed offline")
	if err = RunUI(&output, []string{"sync"}); err != nil {
		t.Fatal(err)
	}
	check, closeCheck, err := openState(url)
	if err != nil {
		t.Fatal(err)
	}
	var value string
	if !check.get("task", "three", &value) || value != "changed offline" {
		t.Fatal("changed UI data was not uploaded")
	}
	var sessions memory.Result
	if err = check.call(ctx, "cully_sessions", memory.SessionPage{}, &sessions); err != nil || len(sessions.Sessions) != 1 || sessions.Sessions[0].Task == nil {
		t.Fatal("session", err)
	}
	closeCheck()
	local.put("bootstrap", "state", statePlan{URL: url, Account: s.account, Copy: uiCopyToLocal})
	newSetupEngine(nil).RecordMode("local", "")
	empty := ""
	end, err = activateState(&empty)
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	var text string
	if !local.get("task", "two", &text) || text != "next prompt" || hostedState() != nil {
		t.Fatal("download failed")
	}
}
