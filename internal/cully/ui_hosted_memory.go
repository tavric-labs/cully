package cully

import (
	"context"
	"github.com/mcp-runtime/cully/internal/memory"
)

// The authenticated MCP connection supplies the owner, never a request argument.
type hostedMemory struct{ call uiCall }

func (h hostedMemory) Execute(ctx context.Context, _ string, r memory.Request) (memory.Result, error) {
	var in any
	switch r.Operation {
	case "get", "delete":
		in = r.ID
	case "update":
		in = r.Update
	case "sessions":
		in = r.SessionPage
	case "agent_list":
		in = r.AgentQuery
		r.Operation = "agents"
	case "recent":
		in = r.Recent
	case "capture":
		in = r.Capture
	default:
		return memory.Result{}, memory.ErrInvalid
	}
	var out memory.Result
	err := h.call(ctx, "cully_"+r.Operation, in, &out)
	return out, err
}
func (h hostedMemory) Browse(ctx context.Context, _ string, q memory.BrowseQuery) (memory.BrowseResult, error) {
	var out memory.BrowseResult
	limit := q.Limit
	for len(out.Entries) < limit {
		q.Limit = min(50, limit-len(out.Entries))
		var page memory.BrowseResult
		if err := h.call(ctx, "cully_browse", q, &page); err != nil {
			return out, err
		}
		out.All, out.Total, out.Facets = page.All, page.Total, page.Facets
		out.Entries = append(out.Entries, page.Entries...)
		q.Offset += len(page.Entries)
		if len(page.Entries) == 0 || q.Offset >= page.Total {
			break
		}
	}
	if out.Entries == nil {
		out.Entries = []memory.Entry{}
	}
	return out, nil
}
func (h hostedMemory) Revisions(ctx context.Context, _, id string) ([]memory.Revision, error) {
	var out struct {
		Revisions []memory.Revision `json:"revisions"`
	}
	err := h.call(ctx, "cully_revisions", memory.IDInput{EntryID: id}, &out)
	return out.Revisions, err
}
func (h hostedMemory) SetLocked(ctx context.Context, _, id string, locked bool) (*memory.Entry, error) {
	var out memory.ReviewResult
	err := h.call(ctx, "cully_ui_review", memory.ReviewInput{EntryID: id, Locked: &locked}, &out)
	return out.Entry, err
}
func (h hostedMemory) Forget(ctx context.Context, _ string, f memory.ForgetInput) (int, error) {
	var out memory.ReviewResult
	err := h.call(ctx, "cully_ui_review", memory.ReviewInput{Forget: &f}, &out)
	return out.Deleted, err
}
