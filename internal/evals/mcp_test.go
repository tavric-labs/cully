package evals

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type callbackSession struct {
	call func(context.Context, *sdk.CallToolParams) (*sdk.CallToolResult, error)
}

func (s callbackSession) CallTool(ctx context.Context, p *sdk.CallToolParams) (*sdk.CallToolResult, error) {
	return s.call(ctx, p)
}
func (callbackSession) Close() error { return nil }

func result(entries ...memory.Entry) *sdk.CallToolResult {
	return &sdk.CallToolResult{StructuredContent: memory.Result{Entries: entries}}
}

func TestMCPStoreRoundTrip(t *testing.T) {
	t.Parallel()
	server := sdk.NewServer(&sdk.Implementation{Name: "eval-fixture", Version: "1"}, nil)
	var reads, deletes atomic.Int32
	sdk.AddTool(server, &sdk.Tool{Name: "cully_log"}, func(_ context.Context, _ *sdk.CallToolRequest, in memory.LogInput) (*sdk.CallToolResult, memory.Result, error) {
		return nil, memory.Result{Entry: &memory.Entry{ID: "seed", Summary: in.Summary, SessionRef: in.SessionRef}}, nil
	})
	for _, name := range []string{"cully_search", "cully_recall"} {
		sdk.AddTool(server, &sdk.Tool{Name: name}, func(_ context.Context, _ *sdk.CallToolRequest, in memory.SearchInput) (*sdk.CallToolResult, memory.Result, error) {
			reads.Add(1)
			return nil, memory.Result{Entries: []memory.Entry{{ID: "seed", SessionRef: in.SessionRef}}}, nil
		})
	}
	sdk.AddTool(server, &sdk.Tool{Name: "cully_delete"}, func(_ context.Context, _ *sdk.CallToolRequest, in memory.IDInput) (*sdk.CallToolResult, memory.Result, error) {
		if in.EntryID != "seed" {
			return nil, memory.Result{}, fmt.Errorf("wrong entry")
		}
		deletes.Add(1)
		return nil, memory.Result{Deleted: true}, nil
	})
	host := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	t.Cleanup(host.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store, err := Connect(ctx, host.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	ref := "eval-fixture"
	if id, err := store.Log(ctx, memory.LogInput{Summary: "fixture", SessionRef: &ref}); err != nil || id != "seed" {
		t.Fatalf("log: %q %v", id, err)
	}
	for _, mode := range []string{ModeText, ModeSemantic} {
		entries, err := store.Search(ctx, mode, memory.SearchInput{Query: "fixture", SessionRef: &ref, Limit: 5})
		if err != nil || len(entries) != 1 || entries[0].ID != "seed" || entries[0].SessionRef == nil || *entries[0].SessionRef != ref {
			t.Fatalf("%s: %+v %v", mode, entries, err)
		}
	}
	if err := store.Delete(ctx, "seed"); err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 2 || deletes.Load() != 1 {
		t.Fatalf("reads=%d deletes=%d", reads.Load(), deletes.Load())
	}
}

func TestReadinessRequiresEveryIDAndMatchingSession(t *testing.T) {
	t.Parallel()
	counts := map[string]int{}
	store := &MCPStore{pollInterval: time.Millisecond, readyTimeout: time.Second}
	store.session = callbackSession{call: func(_ context.Context, p *sdk.CallToolParams) (*sdk.CallToolResult, error) {
		in := p.Arguments.(memory.SearchInput)
		counts[in.Query]++
		if in.Query == "second" && counts[in.Query] == 1 {
			return result(memory.Entry{ID: "first", SessionRef: in.SessionRef}), nil // nonempty is not complete
		}
		if in.Query == "other" && counts[in.Query] == 1 {
			wrong := "primary"
			return result(memory.Entry{ID: "other", SessionRef: &wrong}), nil
		}
		return result(memory.Entry{ID: in.Query, SessionRef: in.SessionRef}), nil
	}}
	if err := store.WaitReady(context.Background(), []SeededNote{{"first", "first", "primary"}, {"second", "second", "primary"}, {"other", "other", "foreign"}}); err != nil {
		t.Fatal(err)
	}
	if counts["second"] < 2 || counts["other"] < 2 {
		t.Fatalf("accepted partial/wrong-session indexing: %v", counts)
	}
}

func TestReadinessHonorsCancellationDuringPolling(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &MCPStore{pollInterval: time.Hour, session: callbackSession{call: func(context.Context, *sdk.CallToolParams) (*sdk.CallToolResult, error) {
		cancel()
		return result(), nil
	}}}
	if err := store.WaitReady(ctx, []SeededNote{{"one", "one", "primary"}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestSemanticAbstentionIsScoredWithoutRetry(t *testing.T) {
	t.Parallel()
	calls := 0
	store := &MCPStore{session: callbackSession{call: func(context.Context, *sdk.CallToolParams) (*sdk.CallToolResult, error) {
		calls++
		return result(), nil
	}}}
	entries, err := store.Search(context.Background(), ModeSemantic, memory.SearchInput{Query: "unanswered question"})
	if err != nil || len(entries) != 0 || calls != 1 {
		t.Fatalf("abstention: entries=%v err=%v calls=%d", entries, err, calls)
	}
}

func TestMCPStoreReportsProtocolFailures(t *testing.T) {
	t.Parallel()
	for name, response := range map[string]*sdk.CallToolResult{
		"tool error":  {IsError: true, StructuredContent: map[string]string{"error": "fixture failure"}},
		"bad content": {StructuredContent: map[string]string{"entries": "not a list"}},
	} {
		t.Run(name, func(t *testing.T) {
			store := &MCPStore{session: callbackSession{call: func(context.Context, *sdk.CallToolParams) (*sdk.CallToolResult, error) { return response, nil }}}
			if _, err := store.Search(context.Background(), ModeText, memory.SearchInput{Query: "fixture"}); err == nil {
				t.Fatal("invalid response accepted")
			}
		})
	}
	store := &MCPStore{session: callbackSession{call: func(context.Context, *sdk.CallToolParams) (*sdk.CallToolResult, error) { return result(), nil }}}
	if _, err := store.Log(context.Background(), memory.LogInput{Summary: "fixture"}); err == nil || !strings.Contains(err.Error(), "entry ID") {
		t.Fatalf("missing ID: %v", err)
	}
	if _, err := store.Search(context.Background(), "unknown", memory.SearchInput{Query: "fixture"}); err == nil {
		t.Fatal("unknown mode accepted")
	}
}

type readinessFailure struct{ fakeStore }

func (s *readinessFailure) WaitReady(context.Context, []SeededNote) error {
	return fmt.Errorf("index unavailable")
}

func TestReadinessFailureStillCleansAllSeededNotes(t *testing.T) {
	t.Parallel()
	ds, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	store := &readinessFailure{}
	_, err = Run(context.Background(), store, ds, "primary", "other", 5)
	if err == nil || !strings.Contains(err.Error(), "index unavailable") {
		t.Fatalf("readiness failure: %v", err)
	}
	if len(store.deleted) != len(ds.Notes) {
		t.Fatalf("cleaned %d of %d fixtures", len(store.deleted), len(ds.Notes))
	}
}
