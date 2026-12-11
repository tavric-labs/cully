package sqlite

import (
	"context"
	"errors"
	"testing"

	"github.com/mcp-runtime/cully/internal/embed"
	"github.com/mcp-runtime/cully/internal/memory"
)

// The fake embedder stands in for the real model: these tests cover the store's handling of vectors, thresholds,
// locks and model changes, not the quality of any model.
const testModel = "fake-hash-v1"

func vecOf(t *testing.T, e embed.Embedder, text string) []float32 {
	t.Helper()
	v, err := e.Embed(context.Background(), []string{text})
	if err != nil {
		t.Fatal(err)
	}
	return v[0]
}

func capReq(e embed.Embedder, key, text string, mut func(*memory.CaptureInput)) memory.Request {
	c := &memory.CaptureInput{LogInput: memory.LogInput{Summary: text, Assistant: "other", EntryType: "reference", Kind: "reference", Key: key,
		Embedding: mustVec(e, text), EmbeddingModel: e.Model()}, MergeAt: 0.9, RelatedAt: 0.6}
	if mut != nil {
		mut(c)
	}
	return memory.Request{Operation: "capture", Capture: c}
}

func mustVec(e embed.Embedder, text string) []float32 {
	v, _ := e.Embed(context.Background(), []string{text})
	return v[0]
}

const base = "Agent pr-reviewer reviews open pull requests and reports the risky changes in them"

func TestCaptureReportsSemanticCandidatesWithoutMerging(t *testing.T) {
	m, _ := svc(t)
	e := &embed.Fake{}
	ctx := context.Background()
	if _, err := m.Execute(ctx, "me", capReq(e, "agent/a", base, nil)); err != nil {
		t.Fatal(err)
	}
	res, err := m.Execute(ctx, "me", capReq(e, "agent/b", "Agent pr-reviewer reviews the open pull requests and reports risky changes in them", nil))
	if err != nil || res.Outcome != memory.CaptureCreated {
		t.Fatalf("default mode must create a second record: %v %+v", err, res)
	}
	if len(res.Candidates) != 1 || res.Candidates[0].Verdict != "duplicate" || res.Candidates[0].Key != "agent/a" || res.Candidates[0].Merged {
		t.Fatalf("candidates = %+v", res.Candidates)
	}
	far, _ := m.Execute(ctx, "me", capReq(e, "agent/c", "The terminal uses Nerd Font glyphs installed during setup", nil))
	if len(far.Candidates) != 0 {
		t.Fatalf("an unrelated record produced candidates: %+v", far.Candidates)
	}
	other, _ := m.Execute(ctx, "someone-else", capReq(e, "agent/z", base, nil))
	if len(other.Candidates) != 0 {
		t.Fatalf("another owner's records were compared: %+v", other.Candidates)
	}
}

func TestCaptureMergeRules(t *testing.T) {
	m, _ := svc(t)
	e := &embed.Fake{}
	ctx := context.Background()
	if _, err := m.Execute(ctx, "me", capReq(e, "agent/a", base, nil)); err != nil {
		t.Fatal(err)
	}
	merge := func(c *memory.CaptureInput) { c.OnDuplicate = memory.OnDuplicateMerge }
	res, err := m.Execute(ctx, "me", capReq(e, "agent/b", "Agent pr-reviewer reviews the open pull requests and reports risky changes in them", merge))
	if err != nil || res.Outcome != memory.CaptureMerged || len(res.Candidates) != 1 || !res.Candidates[0].Merged || res.Entry.Key != "agent/a" || res.Entry.Rev != 2 {
		t.Fatalf("merge = %v %+v", err, res)
	}
	if rec, _ := m.Execute(ctx, "me", memory.Request{Operation: "recent", Recent: &memory.RecentInput{}}); len(rec.Entries) != 1 {
		t.Fatalf("merge must not add a record: %d", len(rec.Entries))
	}
	// A different kind is reported, not merged.
	diff := func(c *memory.CaptureInput) { merge(c); c.Kind = "gotcha" }
	res, _ = m.Execute(ctx, "me", capReq(e, "agent/c", "Agent pr-reviewer reviews the open pull requests and reports risky changes in them", diff))
	if res.Outcome != memory.CaptureCreated || len(res.Candidates) == 0 || res.Candidates[0].Merged {
		t.Fatalf("different kind must not merge: %+v", res)
	}
}

func TestCaptureNeverMergesLockedOrHandEditedRecords(t *testing.T) {
	m, st := svc(t)
	e := &embed.Fake{}
	ctx := context.Background()
	locked := true
	lock := func(c *memory.CaptureInput) { c.Locked = &locked }
	if _, err := m.Execute(ctx, "me", capReq(e, "agent/a", base, lock)); err != nil {
		t.Fatal(err)
	}
	merge := func(c *memory.CaptureInput) { c.OnDuplicate = memory.OnDuplicateMerge }
	res, _ := m.Execute(ctx, "me", capReq(e, "agent/b", "Agent pr-reviewer reviews the open pull requests and reports risky changes in them", merge))
	if res.Outcome != memory.CaptureCreated || len(res.Candidates) != 1 || !res.Candidates[0].Locked || res.Candidates[0].Merged {
		t.Fatalf("a locked record was merged into: %+v", res)
	}
	// Hand-edited: source becomes user. A fresh store, so no unlocked twin is there to merge into.
	m, st = svc(t)
	if _, err := m.Execute(ctx, "me", capReq(e, "agent/a", base, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE entries SET source='user' WHERE dedupe_key='agent/a'`); err != nil {
		t.Fatal(err)
	}
	res, _ = m.Execute(ctx, "me", capReq(e, "agent/c", "Agent pr-reviewer reviews the open pull requests and reports risky changes in them", merge))
	if res.Outcome != memory.CaptureCreated || res.Candidates[0].Merged {
		t.Fatalf("a hand-edited record was merged into: %+v", res)
	}
}

func TestModelChangeNeedsAnExplicitReset(t *testing.T) {
	m, st := svc(t)
	ctx := context.Background()
	a := &embed.Fake{Name: "model-a", Size: 64}
	b := &embed.Fake{Name: "model-b", Size: 32}
	res, err := m.Execute(ctx, "me", capReq(a, "k/1", base, nil))
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := st.VectorState(ctx); s.Model != "model-a" || s.Dims != 64 || s.Vectors != 1 {
		t.Fatalf("state = %+v", s)
	}
	if c := st.Capabilities(); c.Embedder != "model-a" {
		t.Fatalf("capabilities = %+v", c)
	}
	// Same dimension, other model name: refused rather than mixing scores.
	same := &embed.Fake{Name: "model-c", Size: 64}
	if _, err := m.Execute(ctx, "me", capReq(same, "k/2", "something else entirely", nil)); !errors.Is(err, memory.ErrConflict) {
		t.Fatalf("a vector from another model must be refused, got %v", err)
	}
	if _, err := m.Execute(ctx, "me", capReq(b, "k/2", "something else entirely", nil)); err == nil {
		t.Fatal("a vector with other dimensions must be refused")
	}
	if err := st.ResetVectors(ctx); err != nil {
		t.Fatal(err)
	}
	if s, _ := st.VectorState(ctx); s.Dims != 0 || s.Vectors != 0 || s.Model != "" {
		t.Fatalf("state after reset = %+v", s)
	}
	if e, _ := m.Execute(ctx, "me", memory.Request{Operation: "get", ID: &memory.IDInput{EntryID: res.Entry.ID}}); e.Entry == nil {
		t.Fatal("reset must keep the records")
	}
	todo, err := st.Unembedded(ctx, "me", "model-b", 10)
	if err != nil || len(todo) != 1 || todo[0].ID != res.Entry.ID {
		t.Fatalf("unembedded = %+v %v", todo, err)
	}
	if err := st.SetVector(ctx, "me", todo[0].ID, "model-b", mustVec(b, todo[0].Text)); err != nil {
		t.Fatal(err)
	}
	if s, _ := st.VectorState(ctx); s.Model != "model-b" || s.Dims != 32 || s.Vectors != 1 {
		t.Fatalf("state after re-embed = %+v", s)
	}
	if left, _ := st.Unembedded(ctx, "me", "model-b", 10); len(left) != 0 {
		t.Fatalf("still unembedded: %+v", left)
	}
	if err := st.SetVector(ctx, "other", todo[0].ID, "model-b", mustVec(b, "x")); err == nil {
		t.Fatal("another owner set a vector on this record")
	}
	nb, err := st.Nearest(ctx, "me", mustVec(b, base), 3)
	if err != nil || len(nb) != 1 || nb[0].Score < 0.99 {
		t.Fatalf("nearest = %+v %v", nb, err)
	}
	if nb, _ := st.Nearest(ctx, "other", mustVec(b, base), 3); len(nb) != 0 {
		t.Fatal("nearest crossed owners")
	}
}

func TestStaleVectorIsListedAgainAfterTheTextChanges(t *testing.T) {
	m, st := svc(t)
	e := &embed.Fake{}
	ctx := context.Background()
	res, _ := m.Execute(ctx, "me", capReq(e, "k/1", base, nil))
	if left, _ := st.Unembedded(ctx, "me", e.Model(), 10); len(left) != 0 {
		t.Fatalf("fresh vector listed: %+v", left)
	}
	nv := "pr-reviewer now only checks migrations"
	if _, err := m.Execute(ctx, "me", memory.Request{Operation: "update", Update: &memory.UpdateInput{EntryID: res.Entry.ID, Summary: &nv}}); err != nil {
		t.Fatal(err)
	}
	if left, _ := st.Unembedded(ctx, "me", e.Model(), 10); len(left) != 1 {
		t.Fatalf("a record whose text changed must be embedded again: %+v", left)
	}
}

func TestDuplicateCheckNeedsAnEmbeddingAndThresholds(t *testing.T) {
	m, _ := svc(t)
	e := &embed.Fake{}
	req := capReq(e, "k/1", base, func(c *memory.CaptureInput) { c.MergeAt, c.RelatedAt = 0.5, 0.9 })
	if _, err := m.Execute(context.Background(), "me", req); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("related_at above merge_at must be invalid, got %v", err)
	}
	req = capReq(e, "k/1", base, func(c *memory.CaptureInput) { c.Embedding, c.EmbeddingModel = nil, "" })
	if _, err := m.Execute(context.Background(), "me", req); !errors.Is(err, memory.ErrInvalid) {
		t.Fatalf("thresholds without an embedding must be invalid, got %v", err)
	}
}

// A dry run must say what the real capture would do, and write nothing: the same outcome, the same candidates.
func TestDryRunCaptureAgreesWithTheRealCaptureOnMeaningMatches(t *testing.T) {
	m, _ := svc(t)
	e := &embed.Fake{}
	ctx := context.Background()
	if _, err := m.Execute(ctx, "me", capReq(e, "agent/a", base, nil)); err != nil {
		t.Fatal(err)
	}
	near := "Agent pr-reviewer reviews the open pull requests and reports risky changes in them"
	count := func() int {
		r, _ := m.Execute(ctx, "me", memory.Request{Operation: "recent", Recent: &memory.RecentInput{}})
		return len(r.Entries)
	}
	merge := func(c *memory.CaptureInput) { c.OnDuplicate = memory.OnDuplicateMerge }
	dry := func(mut func(*memory.CaptureInput)) memory.Request {
		r := capReq(e, "agent/b", near, mut)
		r.Capture.DryRun = true
		return r
	}
	// Default mode: a real capture would create a second record and report the candidate.
	d, err := m.Execute(ctx, "me", dry(nil))
	if err != nil || !d.DryRun || d.Outcome != memory.CaptureCreated || len(d.Candidates) != 1 || d.Candidates[0].Merged {
		t.Fatalf("dry run (default) = %v %+v", err, d)
	}
	// Merge mode: it would merge into agent/a, and says so without changing it.
	d, err = m.Execute(ctx, "me", dry(merge))
	if err != nil || d.Outcome != memory.CaptureMerged || len(d.Candidates) != 1 || !d.Candidates[0].Merged || d.Entry == nil || d.Entry.Key != "agent/a" || d.Entry.Rev != 1 {
		t.Fatalf("dry run (merge) = %v %+v", err, d)
	}
	if count() != 1 {
		t.Fatalf("a dry run wrote: %d records", count())
	}
	real, err := m.Execute(ctx, "me", capReq(e, "agent/b", near, merge))
	if err != nil || real.Outcome != d.Outcome || real.Entry.Key != d.Entry.Key {
		t.Fatalf("real capture %v %+v disagrees with the dry run %+v", err, real, d)
	}
}
