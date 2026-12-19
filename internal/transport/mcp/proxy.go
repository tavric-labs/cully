package mcp

import (
	"context"
	"fmt"
	"net/http"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// bearerRoundTripper adds the sign-in token to every request to the upstream server.
type bearerRoundTripper struct {
	token string
	next  http.RoundTripper
}

func (b bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	return b.next.RoundTrip(r)
}

// upstreamClient is the HTTP client for an upstream Cully server. It never follows a redirect, because the round
// tripper would attach the sign-in token to the redirect target, which may be another host.
func upstreamClient(token string) *http.Client {
	return &http.Client{Transport: bearerRoundTripper{token, http.DefaultTransport}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// NewProxy returns an MCP server that offers exactly the tools of the Streamable HTTP server at url and forwards
// every call to it, so a stdio client and the upstream server share one data path: the upstream (the local UI's
// embedded service, or a hosted deployment) owns the database and decides the owner from token. The proxy opens
// no database and keeps no data. Close the returned function when done.
func NewProxy(ctx context.Context, url, token, version string) (*sdk.Server, func(), error) {
	client := sdk.NewClient(&sdk.Implementation{Name: "cully-proxy", Version: version}, nil)
	transport := &sdk.StreamableClientTransport{Endpoint: url, HTTPClient: upstreamClient(token), DisableStandaloneSSE: true}
	up, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to Cully MCP at %s: %w", url, err)
	}
	tools, err := up.ListTools(ctx, nil)
	if err != nil {
		up.Close()
		return nil, nil, fmt.Errorf("list tools from %s: %w", url, err)
	}
	server := sdk.NewServer(&sdk.Implementation{Name: "Cully", Version: version}, nil)
	for _, t := range tools.Tools {
		name := t.Name
		server.AddTool(t, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return up.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: req.Params.Arguments})
		})
	}
	return server, func() { _ = up.Close() }, nil
}

// ServeProxyStdio serves the upstream server's tools over stdin/stdout.
func ServeProxyStdio(ctx context.Context, url, token, version string) error {
	server, closeUp, err := NewProxy(ctx, url, token, version)
	if err != nil {
		return err
	}
	defer closeUp()
	return server.Run(ctx, &sdk.StdioTransport{})
}
