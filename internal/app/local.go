package app

import (
	"fmt"
	"log/slog"
	"strings"
	"unicode"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/sqlite"
	mcpt "github.com/mcp-runtime/cully/internal/transport/mcp"
)

// Local runs the self-hosted Cully service: the same MCP tools as the hosted deployment, over a SQLite file
// instead of PostgreSQL and Mem0. With an empty addr it speaks MCP on stdin/stdout, which is what a coding agent
// launches; with an addr it serves streamable HTTP (for example inside `cully ui`). The caller is the owner, so
// there is no sign-in.
func Local(version, dbPath, owner, addr string) error {
	owner = strings.TrimSpace(owner)
	if owner == "" || len(owner) > 512 || strings.IndexFunc(owner, unicode.IsControl) >= 0 {
		return fmt.Errorf("owner must be 1–512 characters without control characters")
	}
	store, err := sqlite.Open(dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	ctx, cancel := lifetime()
	defer cancel()
	service := memory.Service{Store: store}
	if addr == "" {
		return mcpt.ServeStdio(ctx, service, owner, version)
	}
	slog.Info("Cully local service starting", "addr", addr)
	return serve(ctx, addr, mcpt.Handler(service, mcpt.AuthConfig{Mode: "none", Owner: owner}, "/mcp", version))
}
