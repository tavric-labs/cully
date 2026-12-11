package cully

import (
	"context"
	"sync"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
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
