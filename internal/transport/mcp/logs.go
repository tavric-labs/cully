package mcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/mcp-runtime/cully/internal/memory"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// LogsInput selects what cully_logs returns.
type LogsInput struct {
	Boot  string `json:"boot,omitempty" jsonschema:"only the log lines and worker runs of this boot id"`
	Limit int    `json:"limit,omitempty" jsonschema:"newest entries to return, 1 to 500; default 100"`
}

// LogsResult is the answer of cully_logs: the newest log lines and worker runs, oldest first.
type LogsResult struct {
	Boot  string            `json:"boot,omitempty"`
	Lines []string          `json:"lines"`
	Runs  []json.RawMessage `json:"runs"`
}

// LogSource reads the server log. It is supplied by the local UI server.
type LogSource func(ctx context.Context, boot string, limit int) (LogsResult, error)

// ErrNoLogs is returned by cully_logs when the server has no log to read, as on a hosted deployment.
var ErrNoLogs = errors.New("this server keeps no readable log; cully_logs works with the local Cully UI server")

// logsOutputSchema describes LogsResult. A json.RawMessage is a byte slice to schema inference, which would
// declare every run an array of numbers and make the SDK reject any result that has a run; each run is a JSON object.
func logsOutputSchema() *jsonschema.Schema {
	schema, err := jsonschema.For[LogsResult](nil)
	if err != nil {
		panic(err)
	}
	schema.Properties["runs"] = &jsonschema.Schema{Types: []string{"null", "array"}, Items: &jsonschema.Schema{Type: "object"}}
	return schema
}

func registerLogs(src LogSource) func(toolRegistration, *sdk.Server, memory.Service, func(context.Context, bool) (string, error)) {
	return func(t toolRegistration, server *sdk.Server, _ memory.Service, identity func(context.Context, bool) (string, error)) {
		sdk.AddTool(server, &sdk.Tool{Name: t.name, Description: t.description, Annotations: toolAnnotations(t.name, false), OutputSchema: logsOutputSchema()}, func(ctx context.Context, _ *sdk.CallToolRequest, in LogsInput) (*sdk.CallToolResult, LogsResult, error) {
			if _, err := identity(ctx, false); err != nil {
				return nil, LogsResult{}, err
			}
			if src == nil {
				return nil, LogsResult{}, ErrNoLogs
			}
			if in.Limit <= 0 {
				in.Limit = 100
			}
			if in.Limit > 500 {
				in.Limit = 500
			}
			if len(in.Boot) > 64 {
				return nil, LogsResult{}, memory.ErrInvalid
			}
			out, err := src(ctx, in.Boot, in.Limit)
			if out.Lines == nil {
				out.Lines = []string{}
			}
			if out.Runs == nil {
				out.Runs = []json.RawMessage{}
			}
			return nil, out, err
		})
	}
}
