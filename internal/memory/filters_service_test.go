package memory

import (
	"context"
	"testing"
)

type fixedStore struct{ out Result }

func (f fixedStore) Execute(context.Context, string, Request) (Result, error) { return f.out, nil }

// A remote data API older than the filters ignores them; the service must still narrow the results.
func TestServiceFiltersResultsFromServerThatIgnoredThem(t *testing.T) {
	svc := Service{Store: fixedStore{Result{Entries: []Entry{{ID: "a", Kind: "howto"}, {ID: "b", Kind: "decision"}}}}}
	out, err := svc.Execute(context.Background(), "o", Request{Operation: "search", Search: &SearchInput{Query: "x", Kind: "howto"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Entries) != 1 || out.Entries[0].ID != "a" {
		t.Fatalf("entries = %+v", out.Entries)
	}
}
