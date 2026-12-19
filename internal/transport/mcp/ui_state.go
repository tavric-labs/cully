package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mcp-runtime/cully/internal/memory"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
)

func registerUI(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
	sdk.AddTool(server, &sdk.Tool{Name: t.name, Description: t.description, Annotations: toolAnnotations(t.name, t.write)}, func(ctx context.Context, _ *sdk.CallToolRequest, in memory.UIInput) (*sdk.CallToolResult, memory.UIResult, error) {
		if in.Write() != t.write {
			return nil, memory.UIResult{}, memory.ErrForbidden
		}
		owner, err := identity(ctx, t.write)
		if err != nil {
			return nil, memory.UIResult{}, err
		}
		result, err := service.Execute(ctx, owner, memory.Request{Operation: "ui_state", UI: &in})
		if err != nil {
			return nil, memory.UIResult{}, err
		}
		if result.UI == nil {
			return nil, memory.UIResult{}, memory.ErrUnavailable
		}
		if in.Action == "scan" {
			result.UI.Account = fmt.Sprintf("%x", sha256.Sum256([]byte("ui-state:"+owner)))
		}
		return nil, *result.UI, nil
	})
}

// ConnectUI returns a structured caller. Never follow a redirect with the UI credential.
func ConnectUI(ctx context.Context, url, token string) (func(context.Context, string, any, any) error, func(), error) {
	client := sdk.NewClient(&sdk.Implementation{Name: "cully-ui", Version: "1"}, nil)
	hc := &http.Client{Transport: bearerRoundTripper{token, http.DefaultTransport}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	cs, err := client.Connect(ctx, &sdk.StreamableClientTransport{Endpoint: url, HTTPClient: hc, DisableStandaloneSSE: true}, nil)
	if err != nil {
		return nil, nil, errors.New("cannot connect to the configured MCP server")
	}
	return func(ctx context.Context, name string, in, out any) error {
		result, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: in})
		if err != nil || result.IsError || result.StructuredContent == nil {
			return errors.New("MCP request failed for " + name)
		}
		b, err := json.Marshal(result.StructuredContent)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, out)
	}, func() { _ = cs.Close() }, nil
}
