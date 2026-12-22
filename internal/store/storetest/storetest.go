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
	t.Run("randomized two-owner lifecycle and filters", func(t *testing.T) { ownerModel(t, newStore(t)) })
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
	t.Run("search filters by kind, area, project and status and shows what tells records apart", func(t *testing.T) {
		m := memory.Service{Store: newStore(t)}
		a := capture("frob/a", "frobnicate widgets", "fp")
		a.Capture.Project = "alpha"
		exec(t, m, "owner-a", a)
		exec(t, m, "owner-a", memory.Request{Operation: "log", Log: &memory.LogInput{Summary: "frobnicate gaskets", Assistant: "claude", Kind: "gotcha", Area: "seals", Status: "closed"}})
		search := func(in memory.SearchInput) []memory.Entry {
			in.Query = "frobnicate"
			return exec(t, m, "owner-a", memory.Request{Operation: "search", Search: &in}).Entries
		}
		if n := len(search(memory.SearchInput{})); n != 2 {
			t.Fatalf("unfiltered = %d, want 2", n)
		}
		for name, in := range map[string]memory.SearchInput{
			"kind": {Kind: "howto"}, "area": {Area: "build"}, "project": {Project: "alpha"},
		} {
			got := search(in)
			if len(got) != 1 || got[0].Key != "frob/a" {
				t.Fatalf("%s filter = %+v", name, got)
			}
		}
		got := search(memory.SearchInput{Status: "closed", Kind: "gotcha"})
		if len(got) != 1 || got[0].Area != "seals" || got[0].Status != "closed" || got[0].Rev != 1 || got[0].UpdatedAt.IsZero() {
			t.Fatalf("status filter = %+v", got)
		}
		if n := len(search(memory.SearchInput{Kind: "howto", Status: "closed"})); n != 0 {
			t.Fatalf("filters combine with AND, got %d", n)
		}
		if n := len(search(memory.SearchInput{Project: "beta"})); n != 0 {
			t.Fatalf("other project = %d", n)
		}
		rec := exec(t, m, "owner-a", memory.Request{Operation: "recent", Recent: &memory.RecentInput{Limit: 10, Kind: "gotcha"}})
		if len(rec.Entries) != 1 {
			t.Fatalf("recent kind filter = %d", len(rec.Entries))
		}
		for _, bad := range []memory.SearchInput{{Query: "x", Kind: "bogus"}, {Query: "x", Status: "bogus"}} {
			in := bad
			_, err := m.Execute(ctx, "owner-a", memory.Request{Operation: "search", Search: &in})
			if !errors.Is(err, memory.ErrInvalid) || !strings.Contains(err.Error(), "allowed:") {
				t.Fatalf("filter error = %v", err)
			}
		}
		if _, err := m.Execute(ctx, "owner-a", memory.Request{Operation: "search", Search: &memory.SearchInput{Query: "x", MaxTokens: -1}}); !errors.Is(err, memory.ErrInvalid) {
			t.Fatalf("negative max_tokens = %v", err)
		}
	})

	t.Run("max_tokens limits the returned text", func(t *testing.T) {
		m := memory.Service{Store: newStore(t)}
		long := "frobnicate " + strings.Repeat("sprocket ", 50)
		for i := 0; i < 3; i++ {
			exec(t, m, "owner-a", memory.Request{Operation: "log", Log: &memory.LogInput{Summary: long + string(rune('a'+i)), Assistant: "claude"}})
		}
		all := exec(t, m, "owner-a", memory.Request{Operation: "search", Search: &memory.SearchInput{Query: "frobnicate"}})
		if len(all.Entries) != 3 || all.Truncated {
			t.Fatalf("no cap = %d truncated=%v", len(all.Entries), all.Truncated)
		}
		capped := exec(t, m, "owner-a", memory.Request{Operation: "search", Search: &memory.SearchInput{Query: "frobnicate", MaxTokens: 150}})
		if len(capped.Entries) != 1 || !capped.Truncated {
			t.Fatalf("capped = %d truncated=%v", len(capped.Entries), capped.Truncated)
		}
		tiny := exec(t, m, "owner-a", memory.Request{Operation: "search", Search: &memory.SearchInput{Query: "frobnicate", MaxTokens: 20}})
		if len(tiny.Entries) != 1 || len([]rune(tiny.Entries[0].Summary)) > 100 {
			t.Fatalf("first record must be clipped to the cap, got %d chars", len([]rune(tiny.Entries[0].Summary)))
		}
	})

	t.Run("dry run reports the outcome and writes nothing", func(t *testing.T) {
		m := memory.Service{Store: newStore(t)}
		count := func() int {
			return len(exec(t, m, "owner-a", memory.Request{Operation: "recent", Recent: &memory.RecentInput{Limit: 50}}).Entries)
		}
		dry := func(r memory.Request) memory.Result {
			if r.Log != nil {
				r.Log.DryRun = true
			} else {
				r.Capture.DryRun = true
			}
			out := exec(t, m, "owner-a", r)
			if !out.DryRun {
				t.Fatalf("result does not say dry run: %+v", out)
			}
			return out
		}
		logReq := func(sum string) memory.Request {
			return memory.Request{Operation: "log", Log: &memory.LogInput{Summary: sum, Assistant: "claude"}}
		}
		if out := dry(logReq("brand new")); out.Outcome != memory.CaptureCreated || count() != 0 {
			t.Fatalf("log dry run = %s, records %d", out.Outcome, count())
		}
		if _, err := m.Execute(ctx, "owner-a", memory.Request{Operation: "log", Log: &memory.LogInput{Summary: "x", Assistant: "claude", Kind: "bogus", DryRun: true}}); !errors.Is(err, memory.ErrInvalid) {
			t.Fatalf("dry run must validate, got %v", err)
		}
		real := exec(t, m, "owner-a", logReq("brand new"))
		if out := dry(logReq("brand new")); out.Outcome != memory.DuplicateCandidate || out.Entry == nil || out.Entry.ID != real.Entry.ID || count() != 1 {
			t.Fatalf("duplicate dry run = %s %+v", out.Outcome, out.Entry)
		}
		if out := dry(capture("dry/key", "v1", "f1")); out.Outcome != memory.CaptureCreated || count() != 1 {
			t.Fatalf("capture dry run create = %s", out.Outcome)
		}
		exec(t, m, "owner-a", capture("dry/key", "v1", "f1"))
		if out := dry(capture("dry/key", "v1", "f1")); out.Outcome != memory.CaptureUnchanged {
			t.Fatalf("unchanged = %s", out.Outcome)
		}
		out := dry(capture("dry/key", "v2", "f2"))
		if out.Outcome != memory.CaptureUpdated || out.Entry.Summary != "v1" || out.Entry.Rev != 1 {
			t.Fatalf("update dry run = %s %+v", out.Outcome, out.Entry)
		}
		locked := capture("lock/key", "L", "f1")
		locked.Capture.Locked = ptr(true)
		exec(t, m, "owner-a", locked)
		if out := dry(capture("lock/key", "changed", "f2")); out.Outcome != memory.CaptureLocked {
			t.Fatalf("locked = %s", out.Outcome)
		}
		if count() != 3 {
			t.Fatalf("dry runs wrote records: %d", count())
		}
		got := exec(t, m, "owner-a", memory.Request{Operation: "search", Search: &memory.SearchInput{Query: "v2"}})
		if len(got.Entries) != 0 {
			t.Fatalf("dry run text was stored")
		}
	})
}
