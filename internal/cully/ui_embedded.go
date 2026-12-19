package cully

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mcp-runtime/cully/internal/app"
	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/transport/mcp"
)

// The embedded memory service. When `cully start` runs the self-hosted service inside the UI process, the UI's
// own saves (agents, task and session links, workflow records) go to it directly: the same tools an agent
// calls, run in-process, with no model call and no tokens. Hosted mode has no embedded service and keeps the
// older path, where a short headless agent call relays the save.

var (
	embeddedMu   sync.RWMutex
	embeddedCall func(ctx context.Context, tool, argsJSON string) error
	embeddedSvc  *memory.Service
)

// setEmbeddedService records the embedded memory service itself (not only its tool caller), which the Memory
// page reads and edits through. Nil clears it.
func setEmbeddedService(svc *memory.Service) {
	embeddedMu.Lock()
	embeddedSvc = svc
	embeddedMu.Unlock()
}

func embeddedService() *memory.Service {
	embeddedMu.RLock()
	defer embeddedMu.RUnlock()
	return embeddedSvc
}

func setEmbeddedMemory(call func(ctx context.Context, tool, argsJSON string) error) {
	embeddedMu.Lock()
	embeddedCall = call
	embeddedMu.Unlock()
}

func embeddedMemory() func(ctx context.Context, tool, argsJSON string) error {
	embeddedMu.RLock()
	defer embeddedMu.RUnlock()
	return embeddedCall
}

// uiEmbeddedToolCall runs one tool on the embedded service; ok is false when there is none.
func uiEmbeddedToolCall(tool, argsJSON string) (ok bool, err error) {
	call := embeddedMemory()
	if call == nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return true, call(ctx, tool, argsJSON)
}

// embeddedMemAPI is the in-process service as the embedding worker and capture path use it: the whole request
// call (so a capture's duplicate candidates come back) and the vector index's administration. It is derived from
// the embedded service itself, so there is one way to reach the self-hosted store.
type embeddedMemAPI struct {
	Admin   memory.VectorAdmin
	Execute func(context.Context, memory.Request) (memory.Result, error)
}

// embeddedAPI is the embedded service's request API; Admin and Execute are nil when there is no embedded service
// (MCP mode) or when the store cannot administer vectors.
func embeddedAPI() embeddedMemAPI {
	svc := embeddedService()
	if svc == nil {
		return embeddedMemAPI{}
	}
	api := embeddedMemAPI{Execute: func(ctx context.Context, r memory.Request) (memory.Result, error) {
		return svc.Execute(ctx, uiMemoryOwner(), r)
	}}
	if admin, ok := svc.Store.(memory.VectorAdmin); ok {
		api.Admin = admin
	}
	return api
}

// RunningUIMemory finds the embedded memory service of a Cully UI running on this computer: its MCP URL and the
// UI's sign-in code (the Bearer token). It reports false when no UI answers, it keeps memory elsewhere, or the
// sign-in code is refused. `cully mcp serve` uses it to forward to the UI instead of opening memory.db beside it.
func RunningUIMemory() (url, token string, ok bool) {
	addrs := runningUIAddrs()
	if len(addrs) == 0 {
		return "", "", false
	}
	b, err := os.ReadFile(filepath.Join(cullyDir(), "ui-token"))
	if err != nil {
		return "", "", false
	}
	token = strings.TrimSpace(string(b))
	for _, addr := range addrs {
		url = "http://" + addr + "/mcp"
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		call, closeFn, err := mcp.RemoteCaller(ctx, url, token, "probe")
		if err != nil {
			cancel()
			continue
		}
		// A UI with hosted memory has no /mcp: prove the endpoint answers before relying on it.
		err = call(ctx, "cully_stats", "{}")
		closeFn()
		cancel()
		if err == nil {
			return url, token, true
		}
	}
	return "", "", false
}

// runningLocalMemory connects to that service for a command that would otherwise open the memory file itself.
func runningLocalMemory() (call func(context.Context, string, string) error, closeFn func(), ok bool) {
	url, token, found := RunningUIMemory()
	if !found {
		return nil, nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	call, closeFn, err := mcp.RemoteCaller(ctx, url, token, "cli")
	if err != nil {
		return nil, nil, false
	}
	return call, closeFn, true
}

// uiOpenEmbeddedOrLocalMemory gives the copy a store without opening memory.db a second time in the process
// that already serves it.
func uiOpenEmbeddedOrLocalMemory() (memory.Repository, func(), error) {
	if svc := embeddedService(); svc != nil && svc.Store != nil {
		return *svc, func() {}, nil
	}
	if url, token, ok := RunningUIMemory(); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		call, closeFn, err := mcp.ConnectUI(ctx, url, token)
		if err != nil {
			return nil, nil, err
		}
		return hostedMemory{call}, closeFn, nil
	}
	local, err := app.OpenLocal("copy", MemoryDBPath(), uiMemoryOwner())
	if err != nil {
		return nil, nil, err
	}
	return local.Service, local.Close, nil
}
