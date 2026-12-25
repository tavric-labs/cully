// Package mcp exposes shared memory through the official Go MCP SDK.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/workspace"
	"github.com/modelcontextprotocol/go-sdk/auth"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

type AuthConfig struct {
	Mode     string
	Owner    string
	Verifier auth.TokenVerifier
	Issuer   string
	Resource string
	// Logs serves cully_logs. Only the local UI server has a log to read, so it is nil elsewhere and the tool
	// then reports that logs are unavailable.
	Logs LogSource
}

func add[I any](server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error), name, description string, write bool, request func(I) memory.Request) {
	sdk.AddTool(server, &sdk.Tool{Name: name, Description: description, Annotations: toolAnnotations(name, write)}, func(ctx context.Context, _ *sdk.CallToolRequest, input I) (*sdk.CallToolResult, memory.Result, error) {
		owner, err := identity(ctx, write)
		if err != nil {
			return nil, memory.Result{}, err
		}
		req := request(input)
		out, err := service.Execute(ctx, owner, req)
		if err == nil && !out.DryRun && (req.Operation == "log" || req.Operation == "update" || req.Operation == "optimization_save" || req.Operation == "optimization_decide") {
			out = acknowledgeWrite(out)
		}
		return nil, out, err
	})
}

// acknowledgeWrite drops the record text a write would echo back. The agent
// just sent it, so returning it again only spends the agent's context; the id
// and timestamps are enough to update or delete the record later, and the
// native agent session ID is kept because it is the link that resumes the work.
func acknowledgeWrite(out memory.Result) memory.Result {
	if out.Entry == nil {
		return out
	}
	e := out.Entry
	out.Entry = &memory.Entry{ID: e.ID, SessionRef: e.SessionRef, AgentSessionID: e.AgentSessionID, EntryType: e.EntryType, OccurredAt: e.OccurredAt, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt}
	if o := e.Optimization; o != nil {
		out.Entry.Optimization = &memory.Optimization{PatternKey: o.PatternKey, Status: o.Status, Version: o.Version, ObservationCount: o.ObservationCount, SessionCount: o.SessionCount, FirstSeen: o.FirstSeen, LastSeen: o.LastSeen}
	}
	return out
}

// toolAnnotations returns the client hints for a tool. Clients assume an unannotated write tool may destroy data
// and reach an open world, so every tool states both. Hints never replace owner scoping, which the handlers enforce.
func toolAnnotations(name string, write bool) *sdk.ToolAnnotations {
	closed := false
	a := &sdk.ToolAnnotations{ReadOnlyHint: !write, OpenWorldHint: &closed}
	if !write {
		return a
	}
	destructive := false
	switch name {
	case "cully_ui_review", "cully_ui_write", "cully_delete", "cully_agent_delete", "cully_update", "cully_capture", "cully_agent_save", "cully_workspace_write":
		destructive = true // removes, clears or overwrites existing data
	}
	a.DestructiveHint = &destructive
	switch name {
	case "cully_delete", "cully_agent_delete", "cully_agent_save", "cully_capture", "cully_update", "cully_optimization_decide":
		a.IdempotentHint = true
	}
	return a
}

// toolRegistration is one MCP tool Cully serves. Handler registers exactly
// this table, so contract tests enumerate the same list clients discover.
type toolRegistration struct {
	name        string
	description string
	write       bool
	register    func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error))
}

// toolRegistrations lists the tools with no deployment-specific sources, as contract tests and the catalog see them.
func toolRegistrations() []toolRegistration { return toolRegistrationsFor(AuthConfig{}) }

func toolRegistrationsFor(cfg AuthConfig) []toolRegistration {
	return []toolRegistration{
		{name: "cully_optimization_save", description: "Save a concise, private observation of repeated work and an optional researched optimization plan. Reuse a stable pattern_key and session/window pair for retry-safe deduplication. Counts track distinct observations and sessions. Never save transcripts or credentials. A background advisor may save evidence and proposals, but cannot accept, dismiss or implement them. Existing user decisions are preserved.", write: true, register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.OptimizationSaveInput) memory.Request {
				return memory.Request{Operation: "optimization_save", OptimizationSave: &v}
			})
		}},
		{name: "cully_optimizations", description: "Retrieve private workflow patterns and saved plans across sessions. Defaults to three active patterns. Use a focused text query, then semantic mode for Mem0 recall if needed, or recent mode without a query. Status all includes accepted, implemented and dismissed plans so the advisor can avoid repeating them. Counts and evidence describe recorded observations, not complete session history or proven savings.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.OptimizationQueryInput) memory.Request {
				return memory.Request{Operation: "optimization_list", OptimizationQuery: &v}
			})
		}},
		{name: "cully_optimization_decide", description: "Record the user's explicit decision about a saved workflow plan: accepted, dismissed, implemented, or observing to reopen. Supply its current version. This records a decision; it does not install a tool or create/edit a skill, workflow or plugin. Background advisors must never call this tool.", write: true, register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.OptimizationDecideInput) memory.Request {
				return memory.Request{Operation: "optimization_decide", OptimizationDecide: &v}
			})
		}},
		{name: "cully_agent_save", description: "Save or update one named agent for the signed-in owner: its id, name, scope (project or global), whether the user approved it, its definition as a JSON object, and its short notes. Use it only for an agent the user approved or changed in the Cully UI. Never include credentials, transcripts or command lines.", write: true, register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.AgentInput) memory.Request {
				return memory.Request{Operation: "agent_save", AgentSave: &v}
			})
		}},
		{name: "cully_agents", description: "List the signed-in owner's named agents (up to 20) with their definitions and notes, so an agent created on one machine can be restored on another.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.AgentQueryInput) memory.Request {
				return memory.Request{Operation: "agent_list", AgentQuery: &v}
			})
		}},
		{name: "cully_agent_delete", description: "Delete one named agent of the signed-in owner by its agent_id. Use it only when the user removes the agent.", write: true, register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.AgentRefInput) memory.Request {
				return memory.Request{Operation: "agent_delete", AgentRef: &v}
			})
		}},
		{name: "cully_workspace_read", description: "Read an authorized team workspace: whoami, projects, board, inbox, task_get (portable checkpoint/review packet), lessons (up to three). Requires OAuth; private memory remains separate.", register: registerWorkspace},
		{name: "cully_workspace_write", description: "Explicit team changes: team_create, team_member, project_create, project_member, task_create, task_claim, task_checkpoint, task_release, task_state, task_submit, task_approve, learning_draft, learning_publish, learning_unshare, learning_edit, learning_delete, playbook_adopt. Requires OAuth and project roles. Supply the current version for task and learning changes. Use manual agent launch; evidence is reported, never an independent attestation. Publishing a lesson is an explicit sharing action.", write: true, register: registerWorkspace},
		{name: "cully_schema", description: "Describe what a memory record may hold: the allowed entry_type, kind, status and source values, the optional fields cully_log accepts (key, kind, area, status, refs, supersedes, locked) and what this backend supports (backend, upsert, fulltext, semantic, embedder, index_lag). Call it before saving when unsure which values are valid.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			type none struct{}
			sdk.AddTool(server, &sdk.Tool{Name: t.name, Description: t.description, Annotations: toolAnnotations(t.name, false)}, func(ctx context.Context, _ *sdk.CallToolRequest, _ none) (*sdk.CallToolResult, memory.SchemaInfo, error) {
				if _, err := identity(ctx, false); err != nil {
					return nil, memory.SchemaInfo{}, err
				}
				return nil, service.Schema(ctx), nil
			})
		}},
		{name: "cully_ui_review", description: "Pin or unpin one memory record or forget a project or session for the signed-in owner. Only on explicit user request.", write: true, register: registerReview},
		{name: "cully_ui_read", description: "Read private encrypted Cully UI rows for the signed-in owner. Used by the UI only.", register: registerUI},
		{name: "cully_ui_write", description: "Save or remove private encrypted Cully UI rows for the signed-in owner. Used by the UI only.", write: true, register: registerUI},
		{name: "cully_verify", description: "Check that the signed-in owner's records, full-text rows, vectors and embedding provenance agree. Returns ok, the database integrity result and one count per check (0 is healthy). Read-only; call it before relying on semantic search or after a crash.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			type none struct{}
			sdk.AddTool(server, &sdk.Tool{Name: t.name, Description: t.description, Annotations: toolAnnotations(t.name, false)}, func(ctx context.Context, _ *sdk.CallToolRequest, _ none) (*sdk.CallToolResult, memory.Health, error) {
				owner, err := identity(ctx, false)
				if err != nil {
					return nil, memory.Health{}, err
				}
				h, err := service.Health(ctx, owner)
				return nil, h, err
			})
		}},
		{name: "cully_stats", description: "Count the signed-in owner's records by kind and status, with the number of sessions, agents and vectors, the embedding model and the oldest and newest record. Read-only.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			type none struct{}
			sdk.AddTool(server, &sdk.Tool{Name: t.name, Description: t.description, Annotations: toolAnnotations(t.name, false)}, func(ctx context.Context, _ *sdk.CallToolRequest, _ none) (*sdk.CallToolResult, memory.Stats, error) {
				owner, err := identity(ctx, false)
				if err != nil {
					return nil, memory.Stats{}, err
				}
				st, err := service.Stats(ctx, owner)
				return nil, st, err
			})
		}},
		{name: "cully_logs", description: "Read the recent lines of the local Cully UI server log and its recent worker runs, optionally only those of one boot id (the boot= value on each log line and the boot field of a worker run). Local mode only; a hosted server reports that logs are unavailable. Read-only.", register: registerLogs(cfg.Logs)},
		{name: "cully_browse", description: "Page through the signed-in owner's records with the Memory page's filters (kind, area, project, status, source, session_ref, q) and see the values present in all of them as facets. Returns whole records, at most 50 a page; use cully_search or cully_recent to find a few. Read-only.", register: registerBrowse},
		{name: "cully_revisions", description: "List the saved versions of one of the owner's records, newest first, by entry_id. A record that is not the owner's has none. Read-only.", register: registerRevisions},
		{name: "cully_log", description: "Save a private, authenticated-owner-scoped work record. Set dry_run to validate and report what would happen (created or duplicate-candidate) without writing.", write: true, register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.LogInput) memory.Request { return memory.Request{Operation: "log", Log: &v} })
		}},
		{name: "cully_capture", description: "Save or update one record by its stable key (for example session/<id>, task/<id> or agent/<id>). The same key updates one record; an unchanged fingerprint writes nothing; a locked or hand-edited record is never overwritten. The outcome is created, updated, unchanged or locked. Set dry_run to report the outcome (also duplicate-candidate for a new record whose text matches an existing one) without writing. Cully's own workers use it to capture what it learned; never save transcripts or credentials.", write: true, register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.CaptureInput) memory.Request { return memory.Request{Operation: "capture", Capture: &v} })
		}},
		{name: "cully_search", description: "Search authoritative source records using full-text search. Optional filters kind, area, project and status narrow the results; max_tokens caps the returned text. Each record shows its kind, key, status, rev, updated_at and confidence.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.SearchInput) memory.Request { return memory.Request{Operation: "search", Search: &v} })
		}},
		{name: "cully_recall", description: "Recall live source records through self-hosted Mem0 semantic memory. Requires configured Mem0 indexing. Accepts the same optional filters and max_tokens as cully_search, applied after retrieval.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.SearchInput) memory.Request { return memory.Request{Operation: "recall", Search: &v} })
		}},
		{name: "cully_recent", description: "List recent owned records, optionally filtered by session, time, kind, area, project or status, with an optional max_tokens cap.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.RecentInput) memory.Request { return memory.Request{Operation: "recent", Recent: &v} })
		}},
		{name: "cully_context", description: "Get up to five concise, owner-scoped prior-work previews for a task. Filter by opaque session_ref when known. Use text or semantic mode with a query, or recent mode without one. Optional filters kind, area, project and status narrow results and max_tokens caps the returned text. Recent mode accepts optional since (inclusive) and until (exclusive) RFC3339 timestamps. Results include timestamp, session links and has_more; previews are not complete activity. Fetch full details with cully_get only when needed.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			sdk.AddTool(server, &sdk.Tool{Name: t.name, Description: t.description, Annotations: toolAnnotations(t.name, false)}, func(ctx context.Context, _ *sdk.CallToolRequest, input memory.ContextInput) (*sdk.CallToolResult, memory.ContextResult, error) {
				owner, err := identity(ctx, false)
				if err != nil {
					return nil, memory.ContextResult{}, err
				}
				out, err := service.Context(ctx, owner, input)
				return nil, out, err
			})
		}},
		{name: "cully_session", description: "Start or update the current agent session with its native agent session ID, branch and an optional task name. A new task name saves one task record linked to the session; the same name again keeps or relinks that record without adding a duplicate. Omit task to keep the current link; pass clear_task to unlink it while keeping the task record.", write: true, register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.SessionInput) memory.Request { return memory.Request{Operation: "session", Session: &v} })
		}},
		{name: "cully_tasks", description: "List the owner's accepted tasks, newest first (optionally since an RFC3339 time or for one session_ref). A task spans many sessions; use cully_session_get with a session_ref for its link. Same in local and hosted mode.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v TasksInput) memory.Request {
				kind := "task"
				return memory.Request{Operation: "recent", Recent: &memory.RecentInput{EntryType: &kind, SessionRef: v.SessionRef, Since: v.Since, Limit: v.Limit}}
			})
		}},
		{name: "cully_sessions", description: "List up to 50 of the signed-in owner's sessions by session_ref. Use the last reference as after for the next page.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, false, func(v memory.SessionPage) memory.Request {
				return memory.Request{Operation: "sessions", SessionPage: &v}
			})
		}},
		{name: "cully_session_get", description: "Get one session by its opaque session_ref, including its task.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.SessionRefInput) memory.Request {
				return memory.Request{Operation: "session_get", SessionGet: &v}
			})
		}},
		{name: "cully_get", description: "Get one owned memory record.", register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.IDInput) memory.Request { return memory.Request{Operation: "get", ID: &v} })
		}},
		{name: "cully_update", description: "Update selected fields. Empty optional text clears a field.", write: true, register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.UpdateInput) memory.Request { return memory.Request{Operation: "update", Update: &v} })
		}},
		{name: "cully_delete", description: "Delete one owned record and queue deletion of its Mem0 projection.", write: true, register: func(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
			add(server, service, identity, t.name, t.description, t.write, func(v memory.IDInput) memory.Request { return memory.Request{Operation: "delete", ID: &v} })
		}},
	}
}

// NewServer builds the MCP server with every Cully tool registered. The streamable HTTP handler and the stdio
// entry point serve this same server, so local and hosted modes expose identical tools.
func NewServer(service memory.Service, cfg AuthConfig, version string) *sdk.Server {
	teamNote := ""
	if cfg.Mode == "oauth" { // the team workspace tools are offered only to a signed-in identity
		teamNote = " Existing Team workspace tools manage explicitly authorized projects, tasks, checkpoints, review and published lessons. Private memory remains separate; never infer sharing from a note or session."
	}
	server := sdk.NewServer(&sdk.Implementation{Name: "Cully", Version: version}, &sdk.ServerOptions{Instructions: "Cully provides Solo for one local owner and IC for signed-in individual contributors using shared infrastructure. Both keep memory private to its authenticated owner." + teamNote + " At the start of substantive work, use cully_context with a focused task query and an opaque session_ref when known to get a few concise prior-work previews. Use semantic mode when text search misses, and cully_get only for a record whose full details matter. Before finishing substantive work, use cully_log to save one concise task summary with approach, outcome, issues or missed steps, and next steps. Include the opaque session_ref and native agent_session_id supplied by an installed Cully hook when available so the conversation can be resumed. When the user accepts a task, call cully_session with that session_ref and the task name. Avoid duplicate records, raw transcripts and credentials. Search before answering history questions. Remember personal context when the user asks. Local session controls use the cully CLI."})
	identity := func(ctx context.Context, write bool) (string, error) {
		if cfg.Mode == "none" {
			return cfg.Owner, nil
		}
		ti := auth.TokenInfoFromContext(ctx)
		if ti == nil || ti.UserID == "" {
			return "", memory.ErrForbidden
		}
		scope := "tools:read"
		if write {
			scope = "tools:write"
		}
		if !slices.Contains(ti.Scopes, scope) {
			return "", memory.ErrForbidden
		}
		return ti.UserID, nil
	}
	for _, t := range toolRegistrationsFor(cfg) {
		if !toolAvailable(t.name, service, cfg) {
			continue // listed only where it can work, so an agent never calls a tool that always refuses
		}
		toolIdentity := identity
		if strings.HasPrefix(t.name, "cully_ui_") && cfg.Mode != "oauth" {
			toolIdentity = func(context.Context, bool) (string, error) { return "", memory.ErrForbidden }
		}
		if strings.HasPrefix(t.name, "cully_workspace_") {
			toolIdentity = func(ctx context.Context, write bool) (string, error) {
				if cfg.Mode != "oauth" || cfg.Issuer == "" {
					return "", memory.ErrForbidden
				}
				subject, err := identity(ctx, write)
				if err != nil {
					return "", err
				}
				return workspace.Principal(cfg.Issuer, subject), nil
			}
		}
		t.register(t, server, service, toolIdentity)
	}
	return server
}

// toolOperation is the memory operation behind a tool whose availability depends on the store.
var toolOperation = map[string]string{
	"cully_workspace_read": "workspace", "cully_workspace_write": "workspace",
	"cully_optimization_save": "optimization_save", "cully_optimizations": "optimization_list", "cully_optimization_decide": "optimization_decide",
}

// toolAvailable reports whether a tool can work here. The team workspace and the private UI rows need a signed-in
// (OAuth) identity, so a local or token server has no use for them; and a store may not support an operation at all
// (the local SQLite store has no optimization plans).
func toolAvailable(name string, service memory.Service, cfg AuthConfig) bool {
	if (strings.HasPrefix(name, "cully_workspace_") || strings.HasPrefix(name, "cully_ui_")) && cfg.Mode != "oauth" {
		return false
	}
	if op, ok := toolOperation[name]; ok {
		if s, ok := service.Store.(interface{ Supports(string) bool }); ok && !s.Supports(op) {
			return false
		}
	}
	return true
}

// ServeStdio serves the tools over stdin/stdout for one local owner (no sign-in: the process runs as that person).
func ServeStdio(ctx context.Context, service memory.Service, owner, version string) error {
	return NewServer(service, AuthConfig{Mode: "none", Owner: owner}, version).Run(ctx, &sdk.StdioTransport{})
}

func Handler(service memory.Service, cfg AuthConfig, path, version string) http.Handler {
	server := NewServer(service, cfg, version)
	mux := http.NewServeMux()
	endpoint := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 256 << 10})
	if cfg.Mode == "oauth" {
		u, _ := url.Parse(cfg.Resource)
		metadataPath := "/.well-known/oauth-protected-resource" + u.Path
		metadata := func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(oauthex.ProtectedResourceMetadata{Resource: cfg.Resource, AuthorizationServers: []string{cfg.Issuer}, ScopesSupported: []string{"tools:read", "tools:write"}, BearerMethodsSupported: []string{"header"}, ResourceName: "Cully"})
		}
		mux.HandleFunc("GET "+metadataPath, metadata)
		if metadataPath != "/.well-known/oauth-protected-resource" {
			mux.HandleFunc("GET /.well-known/oauth-protected-resource", metadata)
		}
		mux.Handle(path, auth.RequireBearerToken(cfg.Verifier, &auth.RequireBearerTokenOptions{ResourceMetadataURL: u.Scheme + "://" + u.Host + metadataPath})(endpoint))
	} else {
		mux.Handle(path, endpoint)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	return mux
}

func registerWorkspace(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
	sdk.AddTool(server, &sdk.Tool{Name: t.name, Description: t.description, Annotations: toolAnnotations(t.name, t.write)}, func(ctx context.Context, _ *sdk.CallToolRequest, v workspace.Input) (*sdk.CallToolResult, memory.Result, error) {
		// Authenticate first so an unauthenticated caller learns nothing about which actions exist.
		actor, err := identity(ctx, t.write)
		if err != nil {
			return nil, memory.Result{}, err
		}
		if v.Write() != t.write {
			other, kind := "cully_workspace_write", "a write"
			if t.write {
				other, kind = "cully_workspace_read", "a read"
			}
			if !workspace.KnownAction(v.Action) {
				return nil, memory.Result{}, fmt.Errorf("%w: unknown workspace action %q", memory.ErrInvalid, v.Action)
			}
			return nil, memory.Result{}, fmt.Errorf("%w: action %q is %s action; use %s", memory.ErrInvalid, v.Action, kind, other)
		}
		out, err := service.Execute(ctx, actor, memory.Request{Operation: "workspace", Workspace: &v})
		return nil, out, err
	})
}

// TasksInput filters cully_tasks.
type TasksInput struct {
	SessionRef *string `json:"session_ref,omitempty" jsonschema:"only tasks of this opaque session"`
	Since      string  `json:"since,omitempty" jsonschema:"only tasks at or after this RFC3339 time with timezone offset"`
	Limit      int     `json:"limit,omitempty" jsonschema:"tasks to return, 1 to 50; default 20; larger values are clamped to 50"`
}

// LocalCaller calls this server's tools in-process, over an in-memory MCP connection, so a program that embeds
// the service (the browser UI) uses exactly the validation, owner scoping and tool behaviour an agent gets, with
// no network and no model call. The returned close function ends the connection.
func LocalCaller(ctx context.Context, service memory.Service, owner, version string) (call func(ctx context.Context, tool, argsJSON string) error, closeFn func(), err error) {
	server := NewServer(service, AuthConfig{Mode: "none", Owner: owner}, version)
	st, ct := sdk.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		return nil, nil, err
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "cully-ui", Version: version}, nil).Connect(ctx, ct, nil)
	if err != nil {
		ss.Close()
		return nil, nil, err
	}
	call = toolCaller(cs)
	return call, func() { cs.Close(); ss.Close() }, nil
}

// toolCaller turns an MCP client session into the call function the UI uses: it sends one tool call and reports
// a tool-level refusal as an error carrying the server's own message.
func toolCaller(cs *sdk.ClientSession) func(ctx context.Context, tool, argsJSON string) error {
	return func(ctx context.Context, tool, argsJSON string) error {
		var args map[string]any
		if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
			return err
		}
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			return err
		}
		if res.IsError {
			msg := "the memory service refused the call"
			for _, c := range res.Content {
				if t, ok := c.(*sdk.TextContent); ok && t.Text != "" {
					msg = t.Text
				}
			}
			return errors.New(msg)
		}
		return nil
	}
}
