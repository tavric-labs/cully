package remote

import (
	"context"
	"github.com/mcp-runtime/cully/internal/memory"
)

func (s *Store) review(ctx context.Context, owner string, in memory.ReviewInput) (memory.ReviewResult, error) {
	res, err := s.Execute(ctx, owner, memory.Request{Operation: "review", Review: &in})
	if err != nil {
		return memory.ReviewResult{}, err
	}
	if res.Review == nil {
		return memory.ReviewResult{}, memory.ErrUnavailable
	}
	return *res.Review, nil
}
func (s *Store) Browse(ctx context.Context, owner string, q memory.BrowseQuery) (memory.BrowseResult, error) {
	r, e := s.review(ctx, owner, memory.ReviewInput{Query: &q})
	if e != nil {
		return memory.BrowseResult{}, e
	}
	if r.Page == nil {
		return memory.BrowseResult{}, memory.ErrUnavailable
	}
	return *r.Page, nil
}
func (s *Store) Revisions(ctx context.Context, owner, id string) ([]memory.Revision, error) {
	r, e := s.review(ctx, owner, memory.ReviewInput{EntryID: id})
	return r.History, e
}
func (s *Store) SetLocked(ctx context.Context, owner, id string, locked bool) (*memory.Entry, error) {
	r, e := s.review(ctx, owner, memory.ReviewInput{EntryID: id, Locked: &locked})
	return r.Entry, e
}
func (s *Store) Forget(ctx context.Context, owner string, f memory.ForgetInput) (int, error) {
	r, e := s.review(ctx, owner, memory.ReviewInput{Forget: &f})
	return r.Deleted, e
}
