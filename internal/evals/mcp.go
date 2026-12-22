package evals

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCPStore runs the retrieval eval against a live Cully MCP server.
type toolSession interface {
	CallTool(context.Context, *sdk.CallToolParams) (*sdk.CallToolResult, error)
	Close() error
}

type MCPStore struct {
	session                    toolSession
	readyTimeout, pollInterval time.Duration
}

// Connect opens an MCP session to a server that needs no sign-in, such as the
// local stack started by `cully setup --all`. Close it when done.
func Connect(ctx context.Context, endpoint string) (*MCPStore, error) {
	client := sdk.NewClient(&sdk.Implementation{Name: "cully-eval", Version: "1"}, nil)
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{Endpoint: endpoint, DisableStandaloneSSE: true}, nil)
	if err != nil {
		return nil, err
	}
	return &MCPStore{session: session}, nil
}

func (s *MCPStore) Close() error { return s.session.Close() }

func (s *MCPStore) call(ctx context.Context, name string, input any) (memory.Result, error) {
	response, err := s.session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: input})
	if err != nil {
		return memory.Result{}, err
	}
	data, err := json.Marshal(response.StructuredContent)
	if err != nil {
		return memory.Result{}, err
	}
	if response.IsError {
		return memory.Result{}, fmt.Errorf("%s returned a tool error: %s", name, data)
	}
	var result memory.Result
	return result, json.Unmarshal(data, &result)
}

func (s *MCPStore) Log(ctx context.Context, in memory.LogInput) (string, error) {
	result, err := s.call(ctx, "cully_log", in)
	if err != nil {
		return "", fmt.Errorf("log: %w", err)
	}
	if result.Entry == nil || result.Entry.ID == "" {
		return "", fmt.Errorf("log: server returned no entry ID")
	}
	return result.Entry.ID, nil
}

func (s *MCPStore) Delete(ctx context.Context, id string) error {
	_, err := s.call(ctx, "cully_delete", memory.IDInput{EntryID: id})
	return err
}

// Search scores one answer, including an empty answer. Indexing readiness is
// established once in WaitReady, never inferred from a scored result.
func (s *MCPStore) Search(ctx context.Context, mode string, in memory.SearchInput) ([]memory.Entry, error) {
	name := "cully_search"
	if mode == ModeSemantic {
		name = "cully_recall"
	} else if mode != ModeText {
		return nil, fmt.Errorf("unknown retrieval mode %q", mode)
	}
	result, err := s.call(ctx, name, in)
	return result.Entries, err
}

// WaitReady waits for every seeded ID, including the other session's fixtures.
// Finding one indexed record does not make a partial projection complete.
func (s *MCPStore) WaitReady(ctx context.Context, notes []SeededNote) error {
	timeout, interval := s.readyTimeout, s.pollInterval
	if timeout == 0 {
		timeout = time.Minute
	}
	if interval == 0 {
		interval = 200 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	pending := append([]SeededNote(nil), notes...)
	var last error
	for len(pending) > 0 {
		next := make([]SeededNote, 0, len(pending))
		for _, note := range pending {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("%d of %d seeded notes are not indexed: %w", len(pending), len(notes), err)
			}
			ref := note.SessionRef
			result, err := s.call(ctx, "cully_recall", memory.SearchInput{Query: note.Summary, SessionRef: &ref, Limit: 50})
			found := false
			if err != nil {
				last = err
			}
			for _, entry := range result.Entries {
				if entry.ID == note.ID && entry.SessionRef != nil && *entry.SessionRef == ref {
					found = true
					break
				}
			}
			if !found {
				next = append(next, note)
			}
		}
		pending = next
		if len(pending) == 0 {
			return nil
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("%d of %d seeded notes are not indexed (last query error: %v): %w", len(pending), len(notes), last, ctx.Err())
		case <-timer.C:
		}
	}
	return nil
}

// RetrievalThresholds are the gates the text-search eval must clear.
var RetrievalThresholds = Thresholds{Recall: 0.85, Precision: 0.5, MRR: 0.8, Silence: 1, MaxLeaked: 0}

// SemanticThresholds apply by default, including to scheduled live-stack evals.
// With k=5, precision 0.2 requires an average of at least one relevant result.
var SemanticThresholds = Thresholds{Recall: 0.5, Precision: 0.2, MaxLeaked: 0}
