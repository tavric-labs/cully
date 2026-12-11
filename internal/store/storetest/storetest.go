// Package storetest is the behaviour suite every memory.Repository must pass, so the SQLite and PostgreSQL
// stores cannot drift apart in capture, revision, lock, ownership and validation behaviour.
package storetest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
)

func ptr[T any](v T) *T { return &v }

// Run executes the suite against stores made by newStore (one fresh store per subtest).
func Run(t *testing.T, newStore func(t *testing.T) memory.Repository) {
	t.Helper()
	ctx := context.Background()
	exec := func(t *testing.T, m memory.Service, owner string, r memory.Request) memory.Result {
		t.Helper()
		out, err := m.Execute(ctx, owner, r)
		if err != nil {
			t.Fatalf("%s: %v", r.Operation, err)
		}
		return out
	}
	capture := func(key, summary, fp string) memory.Request {
		return memory.Request{Operation: "capture", Capture: &memory.CaptureInput{
			LogInput:    memory.LogInput{Key: key, Summary: summary, Assistant: "claude", Kind: "howto", Area: "build", Refs: []string{"Makefile"}},
			Fingerprint: fp,
		}}
	}

	t.Run("capture is idempotent by key and skips an unchanged fingerprint", func(t *testing.T) {
		m := memory.Service{Store: newStore(t)}
		first := exec(t, m, "owner-a", capture("build/howto", "Run make build", "fp1"))
		if first.Outcome != memory.CaptureCreated || first.Entry == nil || first.Entry.Key != "build/howto" || first.Entry.Kind != "howto" || first.Entry.Rev != 1 {
			t.Fatalf("first capture = %+v %+v", first.Outcome, first.Entry)
		}
		if len(first.Entry.Refs) != 1 || first.Entry.Refs[0] != "Makefile" {
			t.Fatalf("refs = %v", first.Entry.Refs)
		}
		again := exec(t, m, "owner-a", capture("build/howto", "Run make build", "fp1"))
		if again.Outcome != memory.CaptureUnchanged || again.Entry.ID != first.Entry.ID || again.Entry.Rev != 1 {
			t.Fatalf("repeat capture = %s rev %d", again.Outcome, again.Entry.Rev)
		}
		changed := exec(t, m, "owner-a", capture("build/howto", "Run make build then make test", "fp2"))
		if changed.Outcome != memory.CaptureUpdated || changed.Entry.ID != first.Entry.ID || changed.Entry.Rev != 2 || changed.Entry.Summary != "Run make build then make test" {
			t.Fatalf("changed capture = %s rev %d %q", changed.Outcome, changed.Entry.Rev, changed.Entry.Summary)
		}
		list := exec(t, m, "owner-a", memory.Request{Operation: "recent", Recent: &memory.RecentInput{Limit: 10}})
		if len(list.Entries) != 1 {
			t.Fatalf("capture left %d records, want 1", len(list.Entries))
		}
	})

	t.Run("a locked record is never overwritten", func(t *testing.T) {
		m := memory.Service{Store: newStore(t)}
		req := capture("policy", "Original", "fp1")
		req.Capture.Locked = ptr(true)
		exec(t, m, "owner-a", req)
		out := exec(t, m, "owner-a", capture("policy", "Overwritten", "fp2"))
		if out.Outcome != memory.CaptureLocked || out.Entry.Summary != "Original" {
			t.Fatalf("locked capture = %s %q", out.Outcome, out.Entry.Summary)
		}
	})

	t.Run("a hand-edited record is never overwritten", func(t *testing.T) {
		m := memory.Service{Store: newStore(t)}
		made := exec(t, m, "owner-a", capture("howto", "Original", "fp1"))
		edited := exec(t, m, "owner-a", memory.Request{Operation: "update", Update: &memory.UpdateInput{EntryID: made.Entry.ID, Summary: ptr("Edited by the user")}})
		if edited.Entry.Rev != 2 {
			t.Fatalf("an edit should be revision 2, got %d", edited.Entry.Rev)
		}
		out := exec(t, m, "owner-a", capture("howto", "Overwritten", "fp2"))
		if out.Outcome != memory.CaptureLocked || out.Entry.Summary != "Edited by the user" {
			t.Fatalf("capture over a user edit = %s %q", out.Outcome, out.Entry.Summary)
		}
	})

	t.Run("owners are isolated, including the same key", func(t *testing.T) {
		m := memory.Service{Store: newStore(t)}
		a := exec(t, m, "owner-a", capture("shared-key", "A's note", "fp"))
		b := exec(t, m, "owner-b", capture("shared-key", "B's note", "fp"))
		if a.Outcome != memory.CaptureCreated || b.Outcome != memory.CaptureCreated || a.Entry.ID == b.Entry.ID {
			t.Fatalf("owners collided: %s %s", a.Outcome, b.Outcome)
		}
		got := exec(t, m, "owner-b", memory.Request{Operation: "get", ID: &memory.IDInput{EntryID: a.Entry.ID}})
		if got.Entry != nil {
			t.Fatal("owner-b read owner-a's record")
		}
		del := exec(t, m, "owner-b", memory.Request{Operation: "delete", ID: &memory.IDInput{EntryID: a.Entry.ID}})
		if del.Deleted {
			t.Fatal("owner-b deleted owner-a's record")
		}
	})

	t.Run("deleting a record removes its revisions and refs, and frees the key", func(t *testing.T) {
		m := memory.Service{Store: newStore(t)}
		made := exec(t, m, "owner-a", capture("k", "First", "fp1"))
		if !exec(t, m, "owner-a", memory.Request{Operation: "delete", ID: &memory.IDInput{EntryID: made.Entry.ID}}).Deleted {
			t.Fatal("delete reported nothing deleted")
		}
		again := exec(t, m, "owner-a", capture("k", "Second", "fp2"))
		if again.Outcome != memory.CaptureCreated || again.Entry.ID == made.Entry.ID || again.Entry.Rev != 1 {
			t.Fatalf("recapture after delete = %s rev %d", again.Outcome, again.Entry.Rev)
		}
	})

	t.Run("log accepts the quality fields and rejects a duplicate active key", func(t *testing.T) {
		m := memory.Service{Store: newStore(t)}
		in := func() memory.Request {
			return memory.Request{Operation: "log", Log: &memory.LogInput{Summary: "Use sqlite-vec", Assistant: "claude", EntryType: "gotcha", Key: "vec", Area: "store", Project: "cully", Refs: []string{"internal/store"}}}
		}
		out := exec(t, m, "owner-a", in())
		e := out.Entry
		if e.Kind != "gotcha" || e.Status != "active" || e.Key != "vec" || e.Area != "store" || e.Project != "cully" || e.Rev != 1 {
			t.Fatalf("logged entry = %+v", e)
		}
		if _, err := m.Execute(ctx, "owner-a", in()); !errors.Is(err, memory.ErrConflict) {
			t.Fatalf("duplicate key error = %v, want ErrConflict", err)
		}
	})

	t.Run("superseding marks the old record superseded and frees its key", func(t *testing.T) {
		m := memory.Service{Store: newStore(t)}
		old := exec(t, m, "owner-a", memory.Request{Operation: "log", Log: &memory.LogInput{Summary: "Old", Assistant: "claude", Key: "dec"}})
		newer := exec(t, m, "owner-a", memory.Request{Operation: "log", Log: &memory.LogInput{Summary: "New", Assistant: "claude", Key: "dec", Supersedes: &old.Entry.ID}})
		got := exec(t, m, "owner-a", memory.Request{Operation: "get", ID: &memory.IDInput{EntryID: old.Entry.ID}})
		if got.Entry.Status != "superseded" || got.Entry.SupersededBy != newer.Entry.ID {
			t.Fatalf("old = %s superseded_by %q", got.Entry.Status, got.Entry.SupersededBy)
		}
	})

	t.Run("old callers are unchanged", func(t *testing.T) {
		m := memory.Service{Store: newStore(t)}
		out := exec(t, m, "owner-a", memory.Request{Operation: "log", Log: &memory.LogInput{Summary: "Plain note", Assistant: "codex"}})
		if out.Entry.EntryType != "work" || out.Entry.Key != "" || out.Entry.Kind != "note" {
			t.Fatalf("plain log = %+v", out.Entry)
		}
		found := exec(t, m, "owner-a", memory.Request{Operation: "search", Search: &memory.SearchInput{Query: "plain"}})
		if len(found.Entries) != 1 {
			t.Fatalf("search found %d", len(found.Entries))
		}
	})

	t.Run("invalid enums list the allowed values", func(t *testing.T) {
		m := memory.Service{Store: newStore(t)}
		for _, c := range []struct {
			log  memory.LogInput
			want string
		}{
			{memory.LogInput{Summary: "x", Assistant: "claude", EntryType: "bogus"}, "gotcha"},
			{memory.LogInput{Summary: "x", Assistant: "claude", Kind: "bogus"}, "howto"},
			{memory.LogInput{Summary: "x", Assistant: "claude", Status: "bogus"}, "superseded"},
		} {
			l := c.log
			_, err := m.Execute(ctx, "owner-a", memory.Request{Operation: "log", Log: &l})
			if !errors.Is(err, memory.ErrInvalid) || !strings.Contains(err.Error(), "allowed:") || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want it to list allowed values including %q", err, c.want)
			}
		}
	})
}
