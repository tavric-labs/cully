package memory

import (
	"context"
	"testing"
)

type limitBrowser struct{ got int }

func (l *limitBrowser) Execute(context.Context, string, Request) (Result, error) {
	return Result{}, nil
}
func (l *limitBrowser) Browse(_ context.Context, _ string, q BrowseQuery) (BrowseResult, error) {
	l.got = q.Limit
	return BrowseResult{}, nil
}

func TestBrowseLimitClamps(t *testing.T) {
	for in, want := range map[int]int{0: 50, -3: 50, 7: 7, 200: 200, 5000: 200} {
		b := &limitBrowser{}
		if _, err := (Service{Store: b}).Browse(context.Background(), "o", BrowseQuery{Limit: in}); err != nil || b.got != want {
			t.Errorf("limit %d -> %d, want %d (%v)", in, b.got, want, err)
		}
	}
}

func (l *limitBrowser) Revisions(context.Context, string, string) ([]Revision, error) {
	return nil, nil
}
func (l *limitBrowser) SetLocked(context.Context, string, string, bool) (*Entry, error) {
	return nil, nil
}
func (l *limitBrowser) Forget(context.Context, string, ForgetInput) (int, error) { return 0, nil }
