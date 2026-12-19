package mcp

import (
	"context"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestEveryToolDeclaresAnnotationsAndSchemas fails when a registered tool is
// listed without annotations, a description, or input and output schemas, so
// clients can always tell reads from writes and validate structured results.
func TestEveryToolDeclaresAnnotationsAndSchemas(t *testing.T) {
	ctx := context.Background()
	server := sdk.NewServer(&sdk.Implementation{Name: "Cully", Version: "test"}, nil)
	identity := func(context.Context, bool) (string, error) { return "", memory.ErrForbidden }
	for _, reg := range toolRegistrations() {
		reg.register(reg, server, memory.Service{}, identity)
	}
	st, ct := sdk.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "lint", Version: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) == 0 {
		t.Fatal("no tools listed")
	}
	for _, tool := range res.Tools {
		if tool.Annotations == nil {
			t.Errorf("%s has no annotations", tool.Name)
		}
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
		if tool.InputSchema == nil {
			t.Errorf("%s has no input schema", tool.Name)
		}
		if tool.OutputSchema == nil {
			t.Errorf("%s has no output schema", tool.Name)
		}
	}
}
