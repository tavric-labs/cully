package storetest

import (
	"context"
	"fmt"
	"math/rand"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
)

// ownerModel checks interleaved creation, filtering, unauthorized reads/deletes,
// and authorized deletion against an independent two-owner in-memory model.
func ownerModel(t *testing.T, repository memory.Repository) {
	t.Helper()
	service := memory.Service{Store: repository}
	type note struct{ owner, project, summary string }
	model := map[string]note{}
	random := rand.New(rand.NewSource(169))
	execute := func(owner string, request memory.Request) memory.Result {
		t.Helper()
		result, err := service.Execute(context.Background(), owner, request)
		if err != nil {
			t.Fatalf("%s: %v", request.Operation, err)
		}
		return result
	}
	for step := 0; step < 100; step++ {
		owner := fmt.Sprintf("model-owner-%d", random.Intn(2))
		project := fmt.Sprintf("model-project-%d", random.Intn(2))
		summary := fmt.Sprintf("Model fixture note number %d", step)
		result := execute(owner, memory.Request{Operation: "log", Log: &memory.LogInput{Assistant: "Codex", Summary: summary, Project: project}})
		if result.Entry == nil {
			t.Fatal("log returned no entry")
		}
		model[result.Entry.ID] = note{owner, project, summary}
		other := "model-owner-0"
		if owner == other {
			other = "model-owner-1"
		}
		if execute(other, memory.Request{Operation: "get", ID: &memory.IDInput{EntryID: result.Entry.ID}}).Entry != nil {
			t.Fatal("cross-owner get")
		}
		if execute(other, memory.Request{Operation: "delete", ID: &memory.IDInput{EntryID: result.Entry.ID}}).Deleted {
			t.Fatal("cross-owner delete")
		}
		if random.Intn(3) == 0 {
			if !execute(owner, memory.Request{Operation: "delete", ID: &memory.IDInput{EntryID: result.Entry.ID}}).Deleted {
				t.Fatal("own delete failed")
			}
			delete(model, result.Entry.ID)
		}
		// Bound each owner/project group below the public result limit.
		got := execute(owner, memory.Request{Operation: "recent", Recent: &memory.RecentInput{Project: project, Limit: 50}})
		expected := map[string]note{}
		for id, n := range model {
			if n.owner == owner && n.project == project {
				expected[id] = n
			}
		}
		if len(got.Entries) != len(expected) {
			t.Fatalf("step %d: got %d notes, want %d", step, len(got.Entries), len(expected))
		}
		for _, entry := range got.Entries {
			want, ok := expected[entry.ID]
			if !ok || entry.Summary != want.summary {
				t.Fatalf("step %d: unexpected note %s", step, entry.ID)
			}
			delete(expected, entry.ID)
		}
		if len(expected) != 0 {
			t.Fatalf("step %d: duplicate or missing entries", step)
		}
	}
}
