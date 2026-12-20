package memory

import "context"

// Review requests cross the private data API with the same owner and validation as embedded calls.
type ReviewInput struct {
	Query   *BrowseQuery `json:"query,omitempty" jsonschema:"not accepted; use cully_browse to read records"`
	EntryID string       `json:"entry_id,omitempty" jsonschema:"ID of the record to pin or unpin"`
	Locked  *bool        `json:"locked,omitempty" jsonschema:"true to pin the record, false to unpin"`
	Forget  *ForgetInput `json:"forget,omitempty" jsonschema:"project or session whose records to delete"`
}
type ReviewResult struct {
	Page    *BrowseResult `json:"page,omitempty"`
	History []Revision    `json:"history,omitempty"`
	Entry   *Entry        `json:"entry,omitempty"`
	Deleted int           `json:"deleted,omitempty"`
}

func (s Service) review(ctx context.Context, owner string, v ReviewInput) (Result, error) {
	var err error
	out := &ReviewResult{}
	switch {
	case v.Query != nil:
		page, e := s.Browse(ctx, owner, *v.Query)
		out.Page, err = &page, e
	case v.Forget != nil:
		out.Deleted, err = s.Forget(ctx, owner, *v.Forget)
	case v.Locked != nil:
		out.Entry, err = s.SetLocked(ctx, owner, v.EntryID, *v.Locked)
	default:
		out.History, err = s.Revisions(ctx, owner, v.EntryID)
	}
	return Result{Review: out}, err
}
