package memory

import "context"

// Review requests cross the private data API with the same owner and validation as embedded calls.
type ReviewInput struct {
	Query   *BrowseQuery `json:"query,omitempty"`
	EntryID string       `json:"entry_id,omitempty"`
	Locked  *bool        `json:"locked,omitempty"`
	Forget  *ForgetInput `json:"forget,omitempty"`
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
