package cully

import (
	"context"
	"sync"
	"time"
)

// The embedded memory service. When `cully start` runs the self-hosted service inside the UI process, the UI's
// own saves (agents, task and session links, workflow records) go to it directly: the same tools an agent
// calls, run in-process, with no model call and no tokens. Hosted mode has no embedded service and keeps the
// older path, where a short headless agent call relays the save.

var (
	embeddedMu   sync.RWMutex
	embeddedCall func(ctx context.Context, tool, argsJSON string) error
)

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
