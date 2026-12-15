package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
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
// LocalHandler is the same service as an http.Handler for embedding in another server (the browser UI mounts it
// at /mcp): one process carries the UI and the data service, with SQLite where a database server would be.
// Call the returned function to close the database when the server stops.
//
// The caller runs the same tools in-process (no network, no model), for the UI's own saves.
func LocalHandler(version, dbPath, owner string) (http.Handler, func(context.Context, string, string) error, func(), error) {
	l, err := OpenLocal(version, dbPath, owner)
	if err != nil {
		return nil, nil, nil, err
	}
	return l.Handler, l.Call, l.Close, nil
}

// LocalService is the embedded service with everything a host needs: the MCP handler, the in-process tool caller,
// and the memory service itself (browsable in Local mode, for the browser UI's Memory page).
type LocalService struct {
	Handler http.Handler
	Call    func(context.Context, string, string) error
	Service memory.Service
	Close   func()
}

// OpenLocal opens the SQLite store at dbPath and builds the embedded service for owner.
// logs, when given, serves the cully_logs tool.
func OpenLocal(version, dbPath, owner string, logs ...mcpt.LogSource) (*LocalService, error) {
	owner = strings.TrimSpace(owner)
	if owner == "" || len(owner) > 512 || strings.IndexFunc(owner, unicode.IsControl) >= 0 {
		return nil, fmt.Errorf("owner must be 1–512 characters without control characters")
	}
	store, err := sqlite.Open(dbPath)
	if err != nil {
		return nil, err
	}
	service := memory.Service{Store: store}
	call, closeCall, err := mcpt.LocalCaller(context.Background(), service, owner, version)
	if err != nil {
		store.Close()
		return nil, err
	}
	cfg := mcpt.AuthConfig{Mode: "none", Owner: owner}
	if len(logs) > 0 {
		cfg.Logs = logs[0]
	}
	return &LocalService{
		Handler: mcpt.Handler(service, cfg, "/mcp", version),
		Call:    call, Service: service,
		Close: func() { closeCall(); _ = store.Close() },
	}, nil
}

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

// Proxy serves over stdio the tools of the Cully MCP server at url (the local UI's embedded service or a hosted
// deployment), opening no database of its own.
func Proxy(version, url, token string) error {
	ctx, cancel := lifetime()
	defer cancel()
	return mcpt.ServeProxyStdio(ctx, url, token, version)
}

// OpenLocalRepository opens the SQLite memory file as a repository, for a one-off read or write of its records
// (copying memory between modes). Call the returned function to close it. The file is the same one the embedded
// service uses; SQLite lets both open it.
func OpenLocalRepository(dbPath string) (memory.Repository, func(), error) {
	store, err := sqlite.Open(dbPath)
	if err != nil {
		return nil, nil, err
	}
	return store, func() { _ = store.Close() }, nil
}
