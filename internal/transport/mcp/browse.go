package mcp

import (
	"context"

	"github.com/mcp-runtime/cully/internal/memory"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// BrowseInput is cully_browse's input: the Memory page's filters. Paging is capped lower than the page's, because
// an agent reads every record it gets in full.
type BrowseInput struct {
	Pinned     *bool  `json:"pinned,omitempty" jsonschema:"true for only pinned records, false for only unpinned"`
	Kind       string `json:"kind,omitempty" jsonschema:"only records of this kind"`
	Area       string `json:"area,omitempty" jsonschema:"only records of this area"`
	Project    string `json:"project,omitempty" jsonschema:"only records of this project (folder) label"`
	Status     string `json:"status,omitempty" jsonschema:"only records with this status"`
	Source     string `json:"source,omitempty" jsonschema:"only records saved by this source"`
	Query      string `json:"q,omitempty" jsonschema:"text to search for in the record text"`
	SessionRef string `json:"session_ref,omitempty" jsonschema:"only records of this session"`
	Limit      int    `json:"limit,omitempty" jsonschema:"records to return, 1 to 50; default 20"`
	Offset     int    `json:"offset,omitempty" jsonschema:"records to skip, for the next page"`
}

// RevisionsInput is cully_revisions's input.
type RevisionsInput struct {
	EntryID string `json:"entry_id" jsonschema:"the record whose saved versions to list"`
}

// RevisionsResult is cully_revisions's answer.
type RevisionsResult struct {
	Revisions []memory.Revision `json:"revisions"`
}

func registerReview(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
	sdk.AddTool(server, &sdk.Tool{Name: t.name, Description: t.description, Annotations: toolAnnotations(t.name, true)}, func(ctx context.Context, _ *sdk.CallToolRequest, in memory.ReviewInput) (*sdk.CallToolResult, memory.ReviewResult, error) {
		owner, err := identity(ctx, true)
		if err != nil {
			return nil, memory.ReviewResult{}, err
		}
		if in.Query != nil || in.Locked == nil && in.Forget == nil {
			return nil, memory.ReviewResult{}, memory.ErrInvalid
		}
		r, err := service.Execute(ctx, owner, memory.Request{Operation: "review", Review: &in})
		if err != nil {
			return nil, memory.ReviewResult{}, err
		}
		return nil, *r.Review, nil
	})
}
func registerBrowse(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
	sdk.AddTool(server, &sdk.Tool{Name: t.name, Description: t.description, Annotations: toolAnnotations(t.name, false)}, func(ctx context.Context, _ *sdk.CallToolRequest, in BrowseInput) (*sdk.CallToolResult, memory.BrowseResult, error) {
		owner, err := identity(ctx, false)
		if err != nil {
			return nil, memory.BrowseResult{}, err
		}
		if in.Limit <= 0 {
			in.Limit = 20
		}
		if in.Limit > 50 {
			in.Limit = 50
		}
		out, err := service.Browse(ctx, owner, memory.BrowseQuery{Pinned: in.Pinned, Kind: in.Kind, Area: in.Area, Project: in.Project, Status: in.Status, Source: in.Source, Query: in.Query, SessionRef: in.SessionRef, Limit: in.Limit, Offset: in.Offset})
		return nil, out, err
	})
}

func registerRevisions(t toolRegistration, server *sdk.Server, service memory.Service, identity func(context.Context, bool) (string, error)) {
	sdk.AddTool(server, &sdk.Tool{Name: t.name, Description: t.description, Annotations: toolAnnotations(t.name, false)}, func(ctx context.Context, _ *sdk.CallToolRequest, in RevisionsInput) (*sdk.CallToolResult, RevisionsResult, error) {
		owner, err := identity(ctx, false)
		if err != nil {
			return nil, RevisionsResult{}, err
		}
		revs, err := service.Revisions(ctx, owner, in.EntryID)
		if revs == nil {
			revs = []memory.Revision{}
		}
		return nil, RevisionsResult{Revisions: revs}, err
	})
}
