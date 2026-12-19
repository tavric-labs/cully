package cully

import (
	"context"
	"testing"
	"time"

	"github.com/mcp-runtime/cully/internal/embed"
	"github.com/mcp-runtime/cully/internal/memory"
	"github.com/mcp-runtime/cully/internal/store/sqlite"
)

// semanticFixture is the embedded service wired as the UI does it, with the vector administration, and a fake
// embedder in place of the model. It checks the plumbing around the model, not the model's quality.
func semanticFixture(t *testing.T, e embed.Embedder) (m *uiManager, repo string, svc memory.Service, st *sqlite.Store) {
	t.Helper()
	m, repo, _ = uiIndexManager(t)
	svc, _ = uiEmbeddedFixture(t)
	st = svc.Store.(*sqlite.Store)
	setEmbeddedService(&svc) // the embedding worker and capture reach the store and Execute through the embedded service
	t.Cleanup(func() { setEmbeddedService(nil) })
	m.embed.override = e
	return m, repo, svc, st
}

func addAgent(id, name, role, folder string) {
	uiDB().put("agent", id, uiIdentity{ID: id, Name: name, Role: role, Scope: "project", Folder: folder, Approved: true, Created: time.Now()})
}

func TestCaptureReportsSemanticCandidatesAndKeepsBothRecords(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	f := &embed.Fake{Name: embed.DefaultModel}
	m, repo, svc, st := semanticFixture(t, f)
	addAgent("a1", "Reviewer", "Reviews open pull requests and reports the risky changes in them.", repo)
	addAgent("a2", "PR checker", "Reviews the open pull requests and reports risky changes in them.", repo)
	if n := m.captureAgents(); n != 2 {
		t.Fatalf("captured %d", n)
	}
	res, err := svc.Execute(context.Background(), uiMemoryOwner(), memory.Request{Operation: "recent", Recent: &memory.RecentInput{Limit: 10}})
	if err != nil || len(res.Entries) != 2 {
		t.Fatalf("both records must be kept (nothing merges silently): %v %d", err, len(res.Entries))
	}
	vs, _ := st.VectorState(context.Background())
	if vs.Model != embed.DefaultModel || vs.Vectors != 2 {
		t.Fatalf("vectors = %+v", vs)
	}
	dupes := uiDB().all("capture_dupes")
	if len(dupes) != 1 {
		t.Fatalf("the later capture should have reported the earlier one: %d", len(dupes))
	}
	if uiCaptureState()["duplicates"] != 1 {
		t.Fatalf("state = %+v", uiCaptureState())
	}
}

func TestCaptureWithoutAModelOrInMCPModeEmbedsNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	f := &embed.Fake{Name: embed.DefaultModel}
	m, repo, svc, st := semanticFixture(t, f)
	addAgent("a1", "Reviewer", "Reviews pull requests.", repo)

	// Model not set up: no override and no installed model, so the capture is saved plainly.
	m.embed.override = nil
	t.Setenv("CULLY_EMBED_MODEL", "")
	if m.captureAgents() != 1 {
		t.Fatal("capture must still work without the model")
	}
	if vs, _ := st.VectorState(context.Background()); vs.Vectors != 0 {
		t.Fatalf("vectors = %+v", vs)
	}
	if f.Calls.Load() != 0 {
		t.Fatal("the model was used though it was not set up")
	}
	if m.embedMaintain() != 0 {
		t.Fatal("maintenance ran without a model")
	}

	// MCP mode: Mem0 owns embeddings; the UI must not embed even when a model is ready.
	m.embed.override = f
	addAgent("a2", "Other", "Writes release notes.", repo)
	setEmbeddedService(nil)
	setEmbeddedMemory(nil)
	if s, _ := m.embed.semantic(); s != nil {
		t.Fatal("semantic check offered in MCP mode")
	}
	if m.embedMaintain() != 0 || f.Calls.Load() != 0 {
		t.Fatal("the UI embedded in MCP mode")
	}
	if _, err := svc.Execute(context.Background(), uiMemoryOwner(), memory.Request{Operation: "recent", Recent: &memory.RecentInput{}}); err != nil {
		t.Fatal(err)
	}
}

func TestEmbedMaintainBackfillsAndReembedsOnAModelChange(t *testing.T) {
	a := &embed.Fake{Name: embed.DefaultModel, Size: 64}
	m, _, svc, st := semanticFixture(t, a)
	ctx := context.Background()
	for _, s := range []string{"first note about deploys", "second note about calendars"} {
		if _, err := svc.Execute(ctx, uiMemoryOwner(), memory.Request{Operation: "log", Log: &memory.LogInput{Summary: s, Assistant: "claude", EntryType: "work"}}); err != nil {
			t.Fatal(err)
		}
	}
	if n := m.embedMaintain(); n != 2 {
		t.Fatalf("backfilled %d", n)
	}
	if n := m.embedMaintain(); n != 0 {
		t.Fatalf("a second pass must find nothing to do: %d", n)
	}
	if vs, _ := st.VectorState(ctx); vs.Model != embed.DefaultModel || vs.Dims != 64 || vs.Vectors != 2 {
		t.Fatalf("state = %+v", vs)
	}
	// Swap to a model with other dimensions: the index is cleared and rebuilt, records are kept.
	b := &embed.Fake{Name: "sentence-transformers/all-MiniLM-L6-v2", Size: 32}
	m.embed.override = b
	if n := m.embedMaintain(); n != 2 {
		t.Fatalf("re-embedded %d", n)
	}
	vs, _ := st.VectorState(ctx)
	if vs.Model != b.Model() || vs.Dims != 32 || vs.Vectors != 2 {
		t.Fatalf("state after the swap = %+v", vs)
	}
	if res, _ := svc.Execute(ctx, uiMemoryOwner(), memory.Request{Operation: "recent", Recent: &memory.RecentInput{}}); len(res.Entries) != 2 {
		t.Fatalf("records lost in the swap: %d", len(res.Entries))
	}
}

func TestEmbedMaintainLeavesCallerVectorsAlone(t *testing.T) {
	f := &embed.Fake{Name: embed.DefaultModel}
	m, _, svc, st := semanticFixture(t, f)
	ctx := context.Background()
	v := make([]float32, 8)
	v[0] = 1
	if _, err := svc.Execute(ctx, uiMemoryOwner(), memory.Request{Operation: "log", Log: &memory.LogInput{Summary: "agent made", Assistant: "claude", EntryType: "work", Embedding: v}}); err != nil {
		t.Fatal(err)
	}
	if n := m.embedMaintain(); n != 0 {
		t.Fatalf("replaced vectors an agent supplied: %d", n)
	}
	if vs, _ := st.VectorState(ctx); vs.Model != "caller" || vs.Dims != 8 {
		t.Fatalf("state = %+v", vs)
	}
}
