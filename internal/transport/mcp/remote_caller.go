package mcp

import (
	"context"
	"fmt"
	"net/http"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// RemoteCaller is LocalCaller for a server in another process: it calls the tools of the Streamable HTTP server at
// url with token, so a command that would otherwise open the database itself (such as `cully memory backfill`)
// goes through the running server instead. The returned function ends the connection.
func RemoteCaller(ctx context.Context, url, token, version string) (call func(ctx context.Context, tool, argsJSON string) error, closeFn func(), err error) {
	client := sdk.NewClient(&sdk.Implementation{Name: "cully-cli", Version: version}, nil)
	transport := &sdk.StreamableClientTransport{Endpoint: url, HTTPClient: &http.Client{Transport: bearerRoundTripper{token, http.DefaultTransport}}, DisableStandaloneSSE: true}
	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to Cully MCP at %s: %w", url, err)
	}
	return toolCaller(cs), func() { _ = cs.Close() }, nil
}
