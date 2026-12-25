package cully

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/sqlite"
)

const localMemoryUsage = `usage: cully memory COMMAND < input.json

Local SQLite memory commands take one JSON object on stdin and emit JSON on stdout.
  mode                       Show the saved agent transport (cli or mcp)
  context                    Bounded previews: query, mode, limit, session_ref, max_tokens
  search | recall | recent    Find records; supports filters and limit
  get | delete               Select by entry_id (delete requires user direction)
  log | capture | update     Save or change a private record
  session | session-get      Link a task to a session or look up a session
  sessions                   List sessions, optionally after a session_ref
  schema | stats | verify    Describe fields, count records or check database health

Use {} for default options. schema, stats, verify and mode take no input.
Use cully memory backfill --help for batch capture.`

type memoryCLIAction func(context.Context, memory.Service, string) (any, error)

func prepareMemoryAction[T any](data []byte, run func(context.Context, memory.Service, string, T) (any, error)) (memoryCLIAction, error) {
	var input T
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&input); err != nil {
		return nil, fmt.Errorf("invalid memory command input: %w", err)
	}
	if err := d.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, errors.New("memory commands accept one JSON object")
	}
	return func(ctx context.Context, service memory.Service, owner string) (any, error) {
		return run(ctx, service, owner, input)
	}, nil
}

func prepareMemoryRequest[T any](data []byte, request func(*T) memory.Request) (memoryCLIAction, error) {
	return prepareMemoryAction(data, func(ctx context.Context, service memory.Service, owner string, input T) (any, error) {
		return service.Execute(ctx, owner, request(&input))
	})
}

func localMemoryAction(command string, data []byte) (memoryCLIAction, error) {
	switch command {
	case "context":
		return prepareMemoryAction(data, func(ctx context.Context, service memory.Service, owner string, input memory.ContextInput) (any, error) {
			return service.Context(ctx, owner, input)
		})
	case "search", "recall":
		return prepareMemoryRequest(data, func(v *memory.SearchInput) memory.Request { return memory.Request{Operation: command, Search: v} })
	case "recent":
		return prepareMemoryRequest(data, func(v *memory.RecentInput) memory.Request { return memory.Request{Operation: command, Recent: v} })
	case "get", "delete":
		return prepareMemoryRequest(data, func(v *memory.IDInput) memory.Request { return memory.Request{Operation: command, ID: v} })
	case "log":
		return prepareMemoryRequest(data, func(v *memory.LogInput) memory.Request { return memory.Request{Operation: command, Log: v} })
	case "capture":
		return prepareMemoryRequest(data, func(v *memory.CaptureInput) memory.Request { return memory.Request{Operation: command, Capture: v} })
	case "update":
		return prepareMemoryRequest(data, func(v *memory.UpdateInput) memory.Request { return memory.Request{Operation: command, Update: v} })
	case "session":
		return prepareMemoryRequest(data, func(v *memory.SessionInput) memory.Request { return memory.Request{Operation: command, Session: v} })
	case "session-get":
		return prepareMemoryRequest(data, func(v *memory.SessionRefInput) memory.Request {
			return memory.Request{Operation: "session_get", SessionGet: v}
		})
	case "sessions":
		return prepareMemoryRequest(data, func(v *memory.SessionPage) memory.Request { return memory.Request{Operation: command, SessionPage: v} })
	case "schema":
		return func(ctx context.Context, service memory.Service, _ string) (any, error) {
			return service.Schema(ctx), nil
		}, nil
	case "stats":
		return func(ctx context.Context, service memory.Service, owner string) (any, error) {
			return service.Stats(ctx, owner)
		}, nil
	case "verify":
		return func(ctx context.Context, service memory.Service, owner string) (any, error) {
			return service.Health(ctx, owner)
		}, nil
	default:
		return nil, fmt.Errorf("unknown memory command %q; run cully memory --help", command)
	}
}

func runLocalMemory(w io.Writer, in io.Reader, args []string) error {
	if len(args) == 0 {
		return errors.New(localMemoryUsage)
	}
	if args[0] == "--help" || args[0] == "-h" || len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
		_, err := fmt.Fprintln(w, localMemoryUsage)
		return err
	}
	if len(args) != 1 {
		return errors.New("memory commands accept JSON on stdin; run cully memory --help")
	}
	command := args[0]
	var data []byte
	switch command {
	case "mode":
		mode := "mcp"
		if LocalMemoryCLIEnabled() {
			mode = "cli"
		}
		_, err := fmt.Fprintln(w, mode)
		return err
	case "schema", "stats", "verify":
	case "context", "search", "recall", "recent", "get", "delete", "log", "capture", "update", "session", "session-get", "sessions":
		const maxInput = 1 << 20
		var err error
		data, err = io.ReadAll(io.LimitReader(in, maxInput+1))
		if err != nil {
			return err
		}
		if len(data) > maxInput {
			return errors.New("memory command input exceeds 1 MiB")
		}
		data = bytes.TrimSpace(data)
		if len(data) == 0 || data[0] != '{' {
			return errors.New("memory commands require one JSON object of at most 1 MiB on stdin")
		}
	}
	action, err := localMemoryAction(command, data)
	if err != nil {
		return err
	}
	store, err := sqlite.Open(MemoryDBPath())
	if err != nil {
		return fmt.Errorf("open local memory: %w", err)
	}
	defer store.Close()
	result, err := action(context.Background(), memory.Service{Store: store}, uiMemoryOwner())
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(result)
}

func localMemoryCLIMarker() string { return filepath.Join(cullyDir(), "memory-cli") }

// LocalMemoryCLIEnabled reports the saved transport preference for agent memory.
func LocalMemoryCLIEnabled() bool { return fileExists(localMemoryCLIMarker()) }

func setLocalMemoryCLI(on bool) error {
	path := localMemoryCLIMarker()
	if on {
		return writeMCPConfig(path, nil)
	}
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// InstallLocalMemoryCLI changes only the selected agents' managed integration.
func InstallLocalMemoryCLI(native *bool, targets ...string) error {
	if len(targets) == 0 {
		targets = installedAgents()
		if len(targets) == 0 {
			return errors.New("no coding agents detected; select --agent claude, codex, cursor or all")
		}
	}
	targets = expandInstallTargets(targets)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	endpoints := []string{StdioEndpoint(exe)}
	for _, agent := range targets {
		if err := preflightInstall(agent, ""); err != nil {
			return err
		}
		spec, _ := lookupAgentSpec(agent)
		path, entry, present, err := cullyMCPEntry(spec)
		if err != nil {
			return err
		}
		if !present {
			continue
		}
		if !mcpEntryMatches(entry, endpoints) || !onlyKeys(entry, "command", "args", "type") || (entry["type"] != nil && entry["type"] != "stdio") {
			return fmt.Errorf("%s has a different Cully MCP registration in %s; remove it in the agent settings before choosing --no-mcp", agent, path)
		}
	}
	if err := installAgents("", false, targets...); err != nil {
		return err
	}
	for _, agent := range targets {
		if err := RemoveMCPIfMatching(agent, endpoints); err != nil {
			return err
		}
		spec, _ := lookupAgentSpec(agent)
		_, _, present, err := cullyMCPEntry(spec)
		if err != nil {
			return err
		}
		if present {
			return fmt.Errorf("%s still has a Cully MCP registration; inspect its settings and retry", agent)
		}
	}
	if native != nil {
		if err := SetNativeMemory(*native); err != nil {
			return err
		}
	}
	return setLocalMemoryCLI(true)
}
