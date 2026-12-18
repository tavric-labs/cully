package sqlite

import (
	"context"
	"testing"

	"github.com/mcp-runtime/cully/internal/memory"
)

// A capture that changes a record's text without sending a vector must not leave the old vector ranking
// the record by words that are gone.
func TestCaptureRewriteWithoutVectorDropsTheOldVector(t *testing.T) {
	m, s := svc(t)
	ctx := context.Background()
	cap := func(text string, emb []float32) {
		t.Helper()
		in := memory.LogInput{Summary: text, EntryType: "reference", Assistant: "claude", Key: "k1", Embedding: emb}
		if emb != nil {
			in.EmbeddingModel = "m1"
		}
		_, err := m.Execute(ctx, "o", memory.Request{Operation: "capture", Capture: &memory.CaptureInput{LogInput: in}})
		if err != nil {
			t.Fatal(err)
		}
	}
	cap("first wording", []float32{1, 0})
	if vecRows(t, s) != 1 {
		t.Fatal("no vector stored")
	}
	cap("second wording", nil)
	if n := vecRows(t, s); n != 0 {
		t.Fatalf("%d vectors left after the captured text changed", n)
	}
	un, err := s.Unembedded(ctx, "o", "m1", 10)
	if err != nil || len(un) != 1 {
		t.Fatalf("unembedded = %+v %v", un, err)
	}
}
