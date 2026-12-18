package sqlite

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

func svc(t *testing.T) (memory.Service, *Store) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "cully.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return memory.Service{Store: s}, s
}

func logReq(op, summary string, emb []float32) memory.Request {
	return memory.Request{Operation: op, Log: &memory.LogInput{Summary: summary, EntryType: "work", Assistant: "claude", Embedding: emb}}
}

func TestLogGetUpdateDeleteAndTextSearch(t *testing.T) {
	m, _ := svc(t)
	ctx := context.Background()
	res, err := m.Execute(ctx, "alice", logReq("log", "fixed the login redirect loop", nil))
	if err != nil || res.Entry == nil {
		t.Fatalf("log: %v %+v", err, res)
	}
	id := res.Entry.ID
	got, err := m.Execute(ctx, "alice", memory.Request{Operation: "search", Search: &memory.SearchInput{Query: "login redirect"}})
	if err != nil || len(got.Entries) != 1 {
		t.Fatalf("search: %v %+v", err, got)
	}
	if other, _ := m.Execute(ctx, "bob", memory.Request{Operation: "search", Search: &memory.SearchInput{Query: "login"}}); len(other.Entries) != 0 {
		t.Fatal("another owner saw the entry")
	}
	nv := "fixed the logout loop"
	if _, err := m.Execute(ctx, "alice", memory.Request{Operation: "update", Update: &memory.UpdateInput{EntryID: id, Summary: &nv}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Execute(ctx, "alice", memory.Request{Operation: "search", Search: &memory.SearchInput{Query: "login"}}); len(got.Entries) != 0 {
		t.Fatal("search index still has the old text")
	}
	if got, _ := m.Execute(ctx, "alice", memory.Request{Operation: "recent", Recent: &memory.RecentInput{}}); len(got.Entries) != 1 {
		t.Fatalf("recent: %+v", got)
	}
	if d, err := m.Execute(ctx, "bob", memory.Request{Operation: "delete", ID: &memory.IDInput{EntryID: id}}); err != nil || d.Deleted {
		t.Fatalf("another owner deleted it: %v %+v", err, d)
	}
	if d, err := m.Execute(ctx, "alice", memory.Request{Operation: "delete", ID: &memory.IDInput{EntryID: id}}); err != nil || !d.Deleted {
		t.Fatalf("delete: %v %+v", err, d)
	}
}

func TestRecallByMeaningUsesTheCallersVectorsAndOwnerPartition(t *testing.T) {
	m, _ := svc(t)
	ctx := context.Background()
	for _, e := range []struct {
		owner, text string
		v           []float32
	}{{"alice", "database migration", []float32{1, 0, 0}}, {"alice", "button colour", []float32{0, 1, 0}}, {"bob", "bob's near match", []float32{1, 0.1, 0}}} {
		if _, err := m.Execute(ctx, e.owner, logReq("log", e.text, e.v)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := m.Execute(ctx, "alice", memory.Request{Operation: "recall", Search: &memory.SearchInput{Query: "schema change", Embedding: []float32{0.9, 0.1, 0}, Limit: 5}})
	if err != nil || len(got.Entries) != 2 || got.Entries[0].Summary != "database migration" {
		t.Fatalf("recall: %v %+v", err, got)
	}
	if _, err := m.Execute(ctx, "alice", memory.Request{Operation: "recall", Search: &memory.SearchInput{Query: "x", Embedding: []float32{1, 0}}}); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("wrong dimensions: %v", err)
	}
	if _, err := m.Execute(ctx, "alice", logReq("log", "wrong size", []float32{1, 2})); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("wrong size on log: %v", err)
	}
	// No embedding: the same call falls back to text.
	if got, _ := m.Execute(ctx, "alice", memory.Request{Operation: "recall", Search: &memory.SearchInput{Query: "colour"}}); len(got.Entries) != 1 {
		t.Fatalf("fallback: %+v", got)
	}
}

func TestDimensionsSurviveReopenAndDeleteRemovesVector(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.db")
	s, _ := Open(path)
	m := memory.Service{Store: s}
	r, err := m.Execute(context.Background(), "a", logReq("log", "one", []float32{1, 0}))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil || s.dims(context.Background(), s.db) != 2 {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()
	m = memory.Service{Store: s}
	if _, err := m.Execute(context.Background(), "a", memory.Request{Operation: "delete", ID: &memory.IDInput{EntryID: r.Entry.ID}}); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Execute(context.Background(), "a", memory.Request{Operation: "recall", Search: &memory.SearchInput{Query: "one", Embedding: []float32{1, 0}}})
	if len(got.Entries) != 0 {
		t.Fatalf("deleted entry still recalled: %+v", got)
	}
}

func TestSessionsTasksAndAgents(t *testing.T) {
	m, _ := svc(t)
	ctx := context.Background()
	task := "Fix login"
	ref := "claude-0123456789abcdef"
	res, err := m.Execute(ctx, "a", memory.Request{Operation: "session", Session: &memory.SessionInput{SessionRef: ref, Assistant: "claude", Task: &task}})
	if err != nil || res.Session == nil || res.Session.Task == nil || *res.Session.Task != task {
		t.Fatalf("session: %v %+v", err, res)
	}
	again, _ := m.Execute(ctx, "a", memory.Request{Operation: "session", Session: &memory.SessionInput{SessionRef: ref, Assistant: "claude", Task: &task}})
	if again.Entry == nil || again.Entry.ID != res.Entry.ID {
		t.Fatal("repeating the task added a second record")
	}
	if g, _ := m.Execute(ctx, "b", memory.Request{Operation: "session_get", SessionGet: &memory.SessionRefInput{SessionRef: ref}}); g.Session != nil {
		t.Fatal("another owner read the session")
	}
	save := func(id, name string) error {
		_, err := m.Execute(ctx, "a", memory.Request{Operation: "agent_save", AgentSave: &memory.AgentInput{AgentID: id, Name: name, Scope: "global", Definition: "{}"}})
		return err
	}
	if err := save("agent001", "Reviewer"); err != nil {
		t.Fatal(err)
	}
	if err := save("agent002", "reviewer"); !errors.Is(err, memory.ErrConflict) {
		t.Fatalf("duplicate name: %v", err)
	}
	l, _ := m.Execute(ctx, "a", memory.Request{Operation: "agent_list", AgentQuery: &memory.AgentQueryInput{}})
	if len(l.Agents) != 1 {
		t.Fatalf("agents: %+v", l.Agents)
	}
	if d, _ := m.Execute(ctx, "a", memory.Request{Operation: "agent_delete", AgentRef: &memory.AgentRefInput{AgentID: "agent001"}}); !d.Deleted {
		t.Fatal("agent not deleted")
	}
}

// Two processes (the UI's embedded service and an agent's stdio server) share one file. Writers must wait for
// each other instead of failing with "database is locked", including a transaction that reads and then writes.
func TestTwoStoresOnOneFileWriteWithoutLockErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.db")
	var stores []memory.Service
	for i := 0; i < 2; i++ {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		stores = append(stores, memory.Service{Store: s})
	}
	errs := make(chan error, 200)
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			m := stores[w%2]
			task := fmt.Sprintf("task %d", w)
			ref := fmt.Sprintf("claude-%016x", w+1)
			for i := 0; i < 15; i++ {
				if _, err := m.Execute(context.Background(), "a", logReq("log", fmt.Sprintf("w%d n%d", w, i), nil)); err != nil {
					errs <- err
				}
				if _, err := m.Execute(context.Background(), "a", memory.Request{Operation: "session", Session: &memory.SessionInput{SessionRef: ref, Assistant: "claude", Task: &task}}); err != nil {
					errs <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("a concurrent write failed: %v", err)
	}
}

func TestTimestampsSortChronologicallyWithinOneSecond(t *testing.T) {
	// RFC3339Nano trims trailing zeros, so ".5Z" would sort after ".25Z" as text.
	a := time.Date(2026, 1, 1, 0, 0, 0, 250_000_000, time.UTC).Format(tsLayout)
	b := time.Date(2026, 1, 1, 0, 0, 0, 500_000_000, time.UTC).Format(tsLayout)
	c := time.Date(2026, 1, 1, 0, 0, 1, 0, time.UTC).Format(tsLayout)
	if !(a < b && b < c) || len(a) != len(c) {
		t.Fatalf("timestamps must be fixed width and sort chronologically: %q %q %q", a, b, c)
	}
}

func TestOpenPathWithURICharacters(t *testing.T) {
	for _, name := range []string{"a?b", "c#d", "e%20f", "g h"} {
		p := filepath.Join(t.TempDir(), name+".db")
		s, err := Open(p)
		if err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		s.Close()
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%q: the store was not created at the requested path: %v", name, err)
		}
	}
}

// Writes are validated before they reach the file: oversized text and credentials are refused and leave
// nothing behind, and repeating a keyed capture writes nothing new.
func TestWriteValidationLeavesNothingBehind(t *testing.T) {
	ctx := context.Background()
	m, st := svc(t)
	for name, summary := range map[string]string{
		"oversized":  strings.Repeat("x", 8001),
		"credential": "deploy note api_key=abcdefgh12345678",
	} {
		if _, err := m.Execute(ctx, "me", logReq("log", summary, nil)); !errors.Is(err, memory.ErrInvalid) {
			t.Fatalf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	var n int
	if err := st.db.QueryRow(`SELECT count(*) FROM entries`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("refused writes left %d rows, err = %v", n, err)
	}
	capture := memory.Request{Operation: "capture", Capture: &memory.CaptureInput{LogInput: memory.LogInput{Summary: "the build needs go 1.22", Assistant: "other", EntryType: "reference", Key: "build/go"}}}
	first, err := m.Execute(ctx, "me", capture)
	if err != nil || first.Outcome != memory.CaptureCreated {
		t.Fatalf("first capture: %v %+v", err, first)
	}
	again, err := m.Execute(ctx, "me", capture)
	if err != nil || again.Outcome != memory.CaptureUnchanged || again.Entry.ID != first.Entry.ID {
		t.Fatalf("repeat capture: %v %+v", err, again)
	}
	if err := st.db.QueryRow(`SELECT count(*) FROM entries`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("repeat capture left %d rows, err = %v", n, err)
	}
}

func TestOpenCorruptDatabaseExplainsRestore(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cully.db")
	if err := os.WriteFile(p, []byte(strings.Repeat("this is not a sqlite database ", 400)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Open(p)
	if err == nil {
		t.Fatal("corrupt database opened")
	}
	if strings.Contains(err.Error(), "_pragma") || !strings.Contains(err.Error(), "corrupt") || !strings.Contains(err.Error(), "restore") {
		t.Fatalf("unclear error: %v", err)
	}
}
