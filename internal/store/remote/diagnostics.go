package remote

import (
	"context"
	"github.com/mcp-runtime/cully/internal/memory"
)

func (s *Store) Health(ctx context.Context, owner string) (memory.Health, error) {
	r, e := s.Execute(ctx, owner, memory.Request{Operation: "verify", Diagnostics: &memory.Diagnostics{}})
	if e == nil && r.Health != nil {
		return *r.Health, nil
	}
	return memory.Health{}, memory.ErrNotDiagnosable
}
func (s *Store) Stats(ctx context.Context, owner string) (memory.Stats, error) {
	r, e := s.Execute(ctx, owner, memory.Request{Operation: "stats", Diagnostics: &memory.Diagnostics{}})
	if e == nil && r.Stats != nil {
		return *r.Stats, nil
	}
	return memory.Stats{}, memory.ErrNotDiagnosable
}
