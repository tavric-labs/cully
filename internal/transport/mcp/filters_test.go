package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

func TestContextPassesFiltersAndShowsRecordIdentity(t *testing.T) {
	conf := 0.8
	store := &contextStore{entries: []memory.Entry{{ID: "id", Summary: "s", Kind: "howto", Area: "build", Project: "p", Key: "build/howto", Status: "active", Rev: 3, Confidence: &conf, UpdatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}}}
	svc := memory.Service{Store: store}
	out, err := compactContext(context.Background(), svc, "o", ContextInput{Query: "q", Kind: "howto", Area: "build", Project: "p", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	s := store.request.Search
	if s.Kind != "howto" || s.Area != "build" || s.Project != "p" || s.Status != "active" {
		t.Fatalf("filters not passed: %+v", s)
	}
	n := out.Notes[0]
	if n.Kind != "howto" || n.Key != "build/howto" || n.Status != "active" || n.Rev != 3 || n.Confidence == nil || !strings.HasPrefix(n.Updated, "2026-12-01") {
		t.Fatalf("identity fields lost: %+v", n)
	}
	if _, err = compactContext(context.Background(), svc, "o", ContextInput{Query: "q", Kind: "bogus"}); !errors.Is(err, memory.ErrInvalid) || !strings.Contains(err.Error(), "allowed:") {
		t.Fatalf("bad kind error = %v", err)
	}
	if _, err = compactContext(context.Background(), svc, "o", ContextInput{Query: "q", MaxTokens: -5}); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("bad max_tokens = %v", err)
	}
}

func TestContextMaxTokens(t *testing.T) {
	long := strings.Repeat("detail ", 60)
	store := &contextStore{}
	for i := 0; i < 3; i++ {
		store.entries = append(store.entries, memory.Entry{ID: "id", Summary: long, Approach: &long})
	}
	svc := memory.Service{Store: store}
	out, err := compactContext(context.Background(), svc, "o", ContextInput{Query: "q"})
	if err != nil || len(out.Notes) != 3 || out.Truncated {
		t.Fatalf("uncapped = %d %v %v", len(out.Notes), out.Truncated, err)
	}
	out, err = compactContext(context.Background(), svc, "o", ContextInput{Query: "q", MaxTokens: 60})
	if err != nil || len(out.Notes) != 1 || !out.Truncated || !out.HasMore {
		t.Fatalf("capped = %d truncated=%v more=%v %v", len(out.Notes), out.Truncated, out.HasMore, err)
	}
	out, _ = compactContext(context.Background(), svc, "o", ContextInput{Query: "q", MaxTokens: 5})
	n := out.Notes[0]
	text := memory.EstimateTokens(n.Summary) + memory.EstimateTokens(n.Approach)
	if len(out.Notes) != 1 || text > 8 {
		t.Fatalf("first note must shrink to the cap: %d text tokens", text)
	}
}

// The service reports a dry run through the outcome and refuses a server that ignored the flag.
func TestDryRunOutcomeRequired(t *testing.T) {
	out := memory.Result{DryRun: true, Outcome: memory.DuplicateCandidate, Entry: &memory.Entry{ID: "id", Key: "k", Rev: 2, Summary: "kept"}}
	req := memory.Request{Operation: "log", Log: &memory.LogInput{Summary: "x", Assistant: "claude", DryRun: true}}
	svc := memory.Service{Store: dryStore{out}}
	got, err := svc.Execute(context.Background(), "o", req)
	if err != nil || got.Entry.Summary != "kept" || got.Outcome != memory.DuplicateCandidate {
		t.Fatalf("dry run result = %+v %v", got, err)
	}
	// A server that ignores dry_run (no outcome) must be reported, not trusted.
	svc = memory.Service{Store: dryStore{memory.Result{Entry: &memory.Entry{ID: "id"}}}}
	if _, err = svc.Execute(context.Background(), "o", req); !errors.Is(err, memory.ErrUnavailable) {
		t.Fatalf("old server = %v", err)
	}
}

type dryStore struct{ out memory.Result }

func (d dryStore) Execute(context.Context, string, memory.Request) (memory.Result, error) {
	return d.out, nil
}

// TestContextMaxTokensCountsMetadata checks that a note's serialized metadata counts against max_tokens: many
// notes with short text but long keys and refs must not all fit a small cap.
func TestContextMaxTokensCountsMetadata(t *testing.T) {
	store := &contextStore{}
	for i := 0; i < 3; i++ {
		store.entries = append(store.entries, memory.Entry{ID: "id", Summary: "s", Key: strings.Repeat("k", 400)})
	}
	svc := memory.Service{Store: store}
	out, err := compactContext(context.Background(), svc, "o", ContextInput{Query: "q", MaxTokens: 150})
	if err != nil || len(out.Notes) != 1 || !out.Truncated {
		t.Fatalf("metadata ignored: %d notes truncated=%v %v", len(out.Notes), out.Truncated, err)
	}
}
