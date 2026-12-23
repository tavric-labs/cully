package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/sqlite"
	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	isoMarker     = "ALPHA-PRIVATE-7731"
	isoSessionRef = "codex-0123456789abcdef"
	isoAgentID    = "alphaagent1"
)

// isoFixture is one sqlite store holding owner-a's records of every kind a tool can reach: a logged record, a
// captured record, a session with its task and a named agent. Every string carries isoMarker.
type isoFixture struct {
	svc       memory.Service
	entryID   string
	captureID string
	taskID    string
}

func newIsoFixture(t *testing.T) *isoFixture {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	f := &isoFixture{svc: memory.Service{Store: store}}
	ctx := context.Background()
	run := func(r memory.Request) memory.Result {
		t.Helper()
		out, err := f.svc.Execute(ctx, "owner-a", r)
		if err != nil {
			t.Fatalf("seed %s: %v", r.Operation, err)
		}
		return out
	}
	ref := isoSessionRef
	task := isoMarker + " task"
	logged := run(memory.Request{Operation: "log", Log: &memory.LogInput{Summary: isoMarker + " logged", Assistant: "codex", Key: "alpha/logged", SessionRef: &ref}})
	f.entryID = logged.Entry.ID
	captured := run(memory.Request{Operation: "capture", Capture: &memory.CaptureInput{LogInput: memory.LogInput{Summary: isoMarker + " captured", Assistant: "codex", Key: "alpha/captured"}}})
	f.captureID = captured.Entry.ID
	sess := run(memory.Request{Operation: "session", Session: &memory.SessionInput{SessionRef: ref, Assistant: "codex", Task: &task}})
	if sess.Session == nil || sess.Session.TaskID == nil {
		t.Fatalf("seed session has no task: %+v", sess)
	}
	f.taskID = *sess.Session.TaskID
	run(memory.Request{Operation: "agent_save", AgentSave: &memory.AgentInput{AgentID: isoAgentID, Name: isoMarker + " agent", Scope: "global", Approved: true, Definition: `{"note":"` + isoMarker + `"}`, Notes: isoMarker}})
	return f
}

// snapshot is everything owner-a holds, read straight from the service, for before/after comparison.
func (f *isoFixture) snapshot(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	browse, err := f.svc.Browse(ctx, "owner-a", memory.BrowseQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	agents, err := f.svc.Execute(ctx, "owner-a", memory.Request{Operation: "agent_list", AgentQuery: &memory.AgentQueryInput{}})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := f.svc.Execute(ctx, "owner-a", memory.Request{Operation: "session_get", SessionGet: &memory.SessionRefInput{SessionRef: isoSessionRef}})
	if err != nil {
		t.Fatal(err)
	}
	var revs [][]memory.Revision
	for _, id := range []string{f.entryID, f.captureID, f.taskID} {
		r, err := f.svc.Revisions(ctx, "owner-a", id)
		if err != nil {
			t.Fatal(err)
		}
		revs = append(revs, r)
	}
	raw, err := json.Marshal([]any{browse, agents, sess, revs})
	if err != nil {
		t.Fatal(err)
	}
	if browse.All != 3 || !strings.Contains(string(raw), isoMarker) {
		t.Fatalf("fixture lost owner-a records: all=%d", browse.All)
	}
	return string(raw)
}

type isoOwners struct {
	a, b *sdk.ClientSession
}

// localOwners serves two in-process, unauthenticated servers on one store, one per fixed owner, as the local
// stdio and UI callers do.
func localOwners(t *testing.T, ctx context.Context, svc memory.Service) isoOwners {
	t.Helper()
	connect := func(owner string) *sdk.ClientSession {
		server := NewServer(svc, AuthConfig{Mode: "none", Owner: owner}, "test")
		st, ct := sdk.NewInMemoryTransports()
		if _, err := server.Connect(ctx, st, nil); err != nil {
			t.Fatal(err)
		}
		cs, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	return isoOwners{a: connect("owner-a"), b: connect("owner-b")}
}

// hostedOwners serves one OAuth server over HTTP; the bearer token picks the owner and carries full scopes.
func hostedOwners(t *testing.T, ctx context.Context, svc memory.Service) isoOwners {
	t.Helper()
	verify := func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		if token != "owner-a" && token != "owner-b" {
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{UserID: token, Scopes: []string{"tools:read", "tools:write"}, Expiration: time.Now().Add(time.Hour)}, nil
	}
	srv := httptest.NewServer(Handler(svc, AuthConfig{Mode: "oauth", Verifier: verify, Issuer: "https://issuer.test", Resource: "https://public.test/mcp"}, "/mcp", "test"))
	t.Cleanup(srv.Close)
	connect := func(token string) *sdk.ClientSession {
		cs, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, &sdk.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	return isoOwners{a: connect("owner-a"), b: connect("owner-b")}
}

// crossOwnerCalls aims every registered tool at owner-a's record ids, keys, session and agent. Tool errors are
// acceptable (several backends refuse some tools); a leak or a change to owner-a's data is not.
func crossOwnerCalls(f *isoFixture) map[string]map[string]any {
	ref := isoSessionRef
	return map[string]map[string]any{
		"cully_optimization_save":   {"pattern_key": "alpha-pattern", "summary": "s", "evidence": "e", "session_ref": ref, "window_id": "w1", "assistant": "codex"},
		"cully_optimizations":       {"query": isoMarker, "status": "all"},
		"cully_optimization_decide": {"entry_id": f.entryID, "version": 1, "status": "dismissed"},
		"cully_agent_save":          {"agent_id": isoAgentID, "name": "B agent", "scope": "global", "approved": true, "definition": `{"b":true}`},
		"cully_agents":              {},
		"cully_agent_delete":        {"agent_id": isoAgentID},
		"cully_workspace_read":      {"action": "whoami"},
		"cully_workspace_write":     {"action": "team_create", "name": "Example"},
		"cully_schema":              {},
		"cully_verify":              {},
		"cully_stats":               {},
		"cully_ui_review":           {"entry_id": f.entryID, "locked": true},
		"cully_ui_read":             {"action": "scan"},
		"cully_ui_write":            {"action": "clear", "bucket": "a"},
		"cully_logs":                {},
		"cully_browse":              {"q": isoMarker},
		"cully_revisions":           {"entry_id": f.entryID},
		"cully_log":                 {"summary": "B logged", "assistant": "codex", "key": "alpha/logged", "session_ref": ref},
		"cully_capture":             {"summary": "B captured", "assistant": "codex", "key": "alpha/captured"},
		"cully_search":              {"query": isoMarker},
		"cully_recall":              {"query": isoMarker},
		"cully_recent":              {"session_ref": ref},
		"cully_context":             {"mode": "text", "query": isoMarker, "session_ref": ref},
		"cully_session":             {"session_ref": ref, "assistant": "codex", "task": "B task", "clear_task": nil},
		"cully_tasks":               {"session_ref": ref},
		"cully_sessions":            {},
		"cully_session_get":         {"session_ref": ref},
		"cully_get":                 {"entry_id": f.entryID},
		"cully_update":              {"entry_id": f.entryID, "summary": "B overwrote"},
		"cully_delete":              {"entry_id": f.entryID},
	}
}

// TestEveryToolIsOwnerScopedAgainstAnotherOwner calls each registered tool as owner-b with owner-a's ids, keys and
// session, locally and hosted-style, and proves owner-b reads none of owner-a's text and changes or deletes none
// of owner-a's records.
func TestEveryToolIsOwnerScopedAgainstAnotherOwner(t *testing.T) {
	for _, mode := range []struct {
		name   string
		owners func(*testing.T, context.Context, memory.Service) isoOwners
	}{{"local", localOwners}, {"hosted", hostedOwners}} {
		t.Run(mode.name, func(t *testing.T) {
			f := newIsoFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			owners := mode.owners(t, ctx, f.svc)
			calls := crossOwnerCalls(f)
			var registered []string
			for _, tool := range toolRegistrations() {
				registered = append(registered, tool.name)
			}
			for name := range calls {
				if !slices.Contains(registered, name) {
					t.Errorf("table names unregistered tool %s", name)
				}
			}
			for _, name := range registered {
				args, ok := calls[name]
				if !ok {
					t.Fatalf("tool %s has no cross-owner case; add one", name)
				}
				t.Run(name, func(t *testing.T) {
					before := f.snapshot(t)
					if args["clear_task"] == nil {
						delete(args, "clear_task")
					}
					res, err := owners.b.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
					var seen strings.Builder
					if err != nil {
						seen.WriteString(err.Error())
					}
					if res != nil {
						raw, _ := json.Marshal(res)
						seen.Write(raw)
					}
					if strings.Contains(seen.String(), isoMarker) {
						t.Fatalf("owner-b saw owner-a data: %s", seen.String())
					}
					if strings.Contains(seen.String(), f.entryID) || strings.Contains(seen.String(), f.captureID) || strings.Contains(seen.String(), f.taskID) {
						t.Fatalf("owner-b saw an owner-a record id: %s", seen.String())
					}
					if after := f.snapshot(t); after != before {
						t.Fatalf("owner-b changed owner-a's data\nbefore: %s\nafter:  %s", before, after)
					}
				})
			}
			// The calls above must not have been mere refusals: owner-a can still read and use its own data.
			res, err := owners.a.CallTool(ctx, &sdk.CallToolParams{Name: "cully_get", Arguments: map[string]any{"entry_id": f.entryID}})
			if err != nil || res.IsError || !strings.Contains(toJSON(res), isoMarker) {
				t.Fatalf("owner-a lost its record: %v %s", err, toJSON(res))
			}
		})
	}
}

func toJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

// TestEveryToolResultMatchesItsOutputSchema validates each tool's structured result against the outputSchema it
// advertises. Tools the sqlite backend refuses cannot succeed here; their schema must still exist and accept the
// empty result they return elsewhere.
func TestEveryToolResultMatchesItsOutputSchema(t *testing.T) {
	f := newIsoFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	logSource := func(context.Context, string, int) (LogsResult, error) {
		return LogsResult{Boot: "b1", Lines: []string{"line"}, Runs: []json.RawMessage{json.RawMessage(`{"boot":"b1"}`)}}, nil
	}
	server := NewServer(f.svc, AuthConfig{Mode: "none", Owner: "owner-a", Logs: logSource}, "test")
	st, ct := sdk.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Owner-a's own ids: the same table, so every tool gets arguments that name real records. Destructive calls
	// run last so the reads see the records.
	calls := crossOwnerCalls(f)
	calls["cully_agent_save"]["name"] = "A agent"
	calls["cully_session"]["task"] = isoMarker + " task"
	calls["cully_log"]["key"] = "alpha/other"
	calls["cully_capture"]["key"] = "alpha/other-capture"
	calls["cully_update"]["summary"] = isoMarker + " updated"
	unsupported := map[string]bool{"cully_optimization_save": true, "cully_optimizations": true, "cully_optimization_decide": true, "cully_workspace_read": true, "cully_workspace_write": true}
	destructive := []string{"cully_agent_delete", "cully_delete"}
	order := func(n string) int {
		if slices.Contains(destructive, n) {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(tools.Tools, func(a, b *sdk.Tool) int { return order(a.Name) - order(b.Name) })
	if want := localToolCount(); len(tools.Tools) != want {
		t.Fatalf("listed %d tools, want the %d that work on the local store", len(tools.Tools), want)
	}
	for _, tool := range tools.Tools {
		if unsupported[tool.Name] || strings.HasPrefix(tool.Name, "cully_ui_") {
			t.Errorf("%s is listed although it cannot work on the local store", tool.Name)
		}
	}
	for _, tool := range tools.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			if tool.OutputSchema == nil {
				t.Fatal("tool declares no outputSchema")
			}
			var schema jsonschema.Schema
			if err := json.Unmarshal([]byte(toJSON(tool.OutputSchema)), &schema); err != nil {
				t.Fatal(err)
			}
			resolved, err := schema.Resolve(nil)
			if err != nil {
				t.Fatalf("outputSchema does not resolve: %v", err)
			}
			validate := func(label string, instance any) {
				t.Helper()
				var generic any
				if err := json.Unmarshal([]byte(toJSON(instance)), &generic); err != nil {
					t.Fatal(err)
				}
				if err := resolved.Validate(generic); err != nil {
					t.Fatalf("%s violates outputSchema: %v\n%s", label, err, toJSON(instance))
				}
			}
			if tool.Name == "cully_ui_review" || tool.Name == "cully_ui_read" || tool.Name == "cully_ui_write" {
				validate("empty result", memory.UIResult{})
				res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: tool.Name, Arguments: calls[tool.Name]})
				if err != nil || !res.IsError {
					t.Fatal("UI state must require OAuth", err)
				}
				return
			}
			if unsupported[tool.Name] {
				validate("empty result", memory.Result{})
				return
			}
			args, ok := calls[tool.Name]
			if !ok {
				t.Fatalf("no call for %s", tool.Name)
			}
			res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: tool.Name, Arguments: args})
			if err != nil || res.IsError {
				t.Fatalf("call failed: %v %s", err, toJSON(res))
			}
			if res.StructuredContent == nil {
				t.Fatal("no structured content")
			}
			validate("result", res.StructuredContent)
		})
	}
}

// localToolCount is the number of tools a local (SQLite, no sign-in) server offers: every tool except the team
// workspace, the signed-in UI rows and the optimization plans, which need the hosted service.
func localToolCount() int {
	n := 0
	for _, t := range toolRegistrations() {
		if toolAvailable(t.name, memory.Service{Store: &sqlite.Store{}}, AuthConfig{Mode: "none"}) {
			n++
		}
	}
	return n
}
