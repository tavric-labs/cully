package cully

import (
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mcp-runtime/cully/internal/embed"
)

// conceptEmbedder is a deterministic stand-in with a tiny hand-made "meaning": words in one group share a
// dimension, so paraphrases the word-overlap check cannot see score high. It proves the gate's plumbing and
// decision rules, not the quality of any real model; real-model quality has not been measured here.
type conceptEmbedder struct{ err error }

var concepts = [][]string{
	{"sort", "rank", "order", "prioritise"}, {"incoming", "new", "fresh"}, {"bug", "defect", "fault", "ticket"},
	{"urgency", "severity", "importance"}, {"deploy", "ship", "release"}, {"calendar", "meeting", "schedule"},
}

func (conceptEmbedder) Model() string { return "concept-test-v1" }
func (conceptEmbedder) Dims() int     { return len(concepts) }
func (c conceptEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	if c.err != nil {
		return nil, c.err
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float32, len(concepts))
		for _, w := range strings.Fields(strings.ToLower(t)) {
			w = strings.Trim(w, ".,;:")
			for d, group := range concepts {
				for _, g := range group {
					if w == g {
						v[d]++
					}
				}
			}
		}
		out[i] = embed.Normalize(v)
	}
	return out, nil
}

func semCtx(e embed.Embedder, items ...uiCatItem) uiGateCtx {
	return uiGateCtx{Items: items, Now: gateNow, Sem: &uiSemantic{Matcher: embed.Matcher{E: e}, Th: embed.Thresholds{Model: e.Model(), Merge: 0.9, Related: 0.6}}}
}

var (
	paraProp = gateProp("Triage helper", "Rank new defect reports by severity.", "daily")
	paraItem = uiCatItem{Kind: "agent", ID: "a1", Name: "Bug sorter", Text: "Bug sorter Sort incoming bug tickets by urgency."}
)

func TestGateSemanticCatchesAParaphraseWordingMisses(t *testing.T) {
	text := uiAgentText(paraProp.Name, paraProp.Role, paraProp.Instructions)
	if lx := uiTextSim(text, paraItem.Text); int(lx*100+0.5) >= int(uiGate.Block*100) {
		t.Fatalf("fixture is wrong: word overlap already holds this (%.2f)", lx)
	}
	good := gateRep(gateEv("g", 6, 3, 900))

	// Without the model: not held, and the verdict says it was wording only.
	ctx := gateCtx(paraItem)
	ctx.SemNote = "the embedding model is not set up, so this check is by wording only (run cully embed setup)"
	v := uiGateProposal(paraProp, good, ctx)
	if v.Hold && v.Code == gateDuplicate {
		t.Fatalf("wording alone should not hold this: %+v", v)
	}
	if v.Info.Method != "wording only" || !strings.Contains(v.Info.Note, "not set up") {
		t.Fatalf("the fallback must be stated: %+v", v.Info)
	}

	// With the model: held, by meaning, and the reason says so.
	v = uiGateProposal(paraProp, good, semCtx(conceptEmbedder{}, paraItem))
	if !v.Hold || v.Code != gateDuplicate || v.Match == nil || v.Match.Method != "meaning" {
		t.Fatalf("meaning should hold it: %+v", v)
	}
	if !strings.Contains(v.Reason, "by meaning") || !strings.Contains(v.Reason, "concept-test-v1") {
		t.Fatalf("the reason must name the method and model: %q", v.Reason)
	}
}

func TestGateSemanticRelatedIsShownNotHeld(t *testing.T) {
	item := uiCatItem{Kind: "agent", ID: "a2", Name: "Bug sorter", Text: "Sort incoming bug tickets and schedule meetings."}
	prop := gateProp("Triage helper", "Rank new defect reports.", "daily")
	v := uiGateProposal(prop, gateRep(gateEv("g", 6, 3, 900)), semCtx(conceptEmbedder{}, item))
	if v.Hold && v.Code == gateDuplicate {
		t.Fatalf("a related item must not hold: %+v", v)
	}
	if len(v.Info.Similar) != 1 || v.Info.Similar[0].Method != "meaning" || v.Info.Method != "wording and meaning" {
		t.Fatalf("related must be listed with its method: %+v", v.Info)
	}
}

func TestGateWordingStillHoldsWithTheModelOn(t *testing.T) {
	item := uiCatItem{Kind: "agent", ID: "a3", Name: "Calendar helper", Text: "Calendar helper Checks the OpenAPI spec against the API handlers and reports drift between them."}
	prop := gateProp("API contract checker", "Compares the API handlers with the OpenAPI spec and reports drift between them.", "daily")
	v := uiGateProposal(prop, gateRep(gateEv("g", 6, 3, 900)), semCtx(conceptEmbedder{}, item))
	if !v.Hold || v.Match == nil || v.Match.Method != "wording" || !strings.Contains(v.Reason, "by wording") {
		t.Fatalf("the lexical check must keep deciding what it decided before: %+v", v)
	}
}

func TestGateFallsBackAndSaysSoWhenTheModelFails(t *testing.T) {
	v := uiGateProposal(paraProp, gateRep(gateEv("g", 6, 3, 900)), semCtx(conceptEmbedder{err: errors.New("worker died")}, paraItem))
	if v.Info.Method != "wording only" || !strings.Contains(v.Info.Note, "meaning check failed") {
		t.Fatalf("a failing model must be reported, not hidden: %+v", v.Info)
	}
}

func TestEmbedSemanticAvailability(t *testing.T) {
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Setenv("CULLY_EMBED_MODEL", "")
	e := &uiEmbed{}
	// MCP mode: nothing is embedded here, whatever else is set up.
	if s, why := e.semantic(); s != nil || !strings.Contains(why, "MCP mode") {
		t.Fatalf("MCP mode must not embed: %v %q", s, why)
	}
	if st := e.status(); st.Mode != "mcp" || st.Method != "lexical" || st.Ready {
		t.Fatalf("status = %+v", st)
	}
	setEmbeddedMemory(func(context.Context, string, string) error { return nil })
	defer setEmbeddedMemory(nil)
	if s, why := e.semantic(); s != nil || !strings.Contains(why, "not set up") {
		t.Fatalf("unset model must be said: %v %q", s, why)
	}
	st := e.status()
	if st.Ready || st.Method != "lexical" || st.Model != embed.DefaultModel || !strings.Contains(st.Note, "cully embed setup") || st.Thresholds == nil || st.Thresholds.Measured {
		t.Fatalf("status = %+v", st)
	}
	// A ready marker for another model does not count.
	_ = os.MkdirAll(filepath.Join(uiEmbedDir(), "venv", "bin"), 0o700)
	_ = os.WriteFile(uiEmbedPython(), nil, 0o700)
	_ = os.WriteFile(filepath.Join(uiEmbedDir(), "ready"), []byte("sentence-transformers/all-MiniLM-L6-v2"), 0o600)
	if e.ready() {
		t.Fatal("ready for the wrong model")
	}
	_ = os.WriteFile(filepath.Join(uiEmbedDir(), "ready"), []byte(embed.DefaultModel), 0o600)
	if !e.ready() {
		t.Fatal("not ready")
	}
	t.Setenv("CULLY_EMBED_MODEL", "all-MiniLM-L6-v2") // a model swap needs its own setup
	if e.ready() {
		t.Fatal("a model swap must need its own setup")
	}
	e.override = &embed.Fake{Name: "sentence-transformers/all-MiniLM-L6-v2"}
	if s, why := e.semantic(); s == nil || why != "" || s.Th.Merge != 0.85 || s.Th.Measured {
		t.Fatalf("each model has its own thresholds: %+v %q", s, why)
	}
	e.override = &embed.Fake{} // a model with no thresholds cannot decide anything
	if s, why := e.semantic(); s != nil || !strings.Contains(why, "no thresholds") {
		t.Fatalf("semantic = %+v %q", s, why)
	}
}

func TestEmbedCachesAndBatches(t *testing.T) {
	setEmbeddedMemory(func(context.Context, string, string) error { return nil })
	defer setEmbeddedMemory(nil)
	f := &embed.Fake{}
	e := &uiEmbed{override: f}
	for i := 0; i < 3; i++ {
		vs, err := e.Embed(context.Background(), []string{"alpha beta", "gamma delta"})
		if err != nil || len(vs) != 2 {
			t.Fatal(vs, err)
		}
	}
	if n := f.Calls.Load(); n != 1 {
		t.Fatalf("repeated texts must come from the cache: %d worker calls", n)
	}
}

// A real worker process over the real protocol, with a stand-in script for fastembed, so no model is needed.
func TestEmbedWorkerProtocol(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found")
	}
	t.Setenv("CULLY_STATE_DIR", t.TempDir())
	t.Setenv("CULLY_EMBED_MODEL", "")
	setEmbeddedMemory(func(context.Context, string, string) error { return nil })
	defer setEmbeddedMemory(nil)
	old := uiEmbedScript
	uiEmbedScript = `import json, sys
for line in sys.stdin:
    texts = json.loads(line)["texts"]
    if "boom" in texts:
        print(json.dumps({"error": "bad input"}), flush=True)
        continue
    print(json.dumps({"vectors": [[3.0, 4.0] + [0.0] * 382 for _ in texts]}), flush=True)
`
	defer func() { uiEmbedScript = old }()
	if err := os.MkdirAll(filepath.Join(uiEmbedDir(), "venv", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(py, uiEmbedPython()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiEmbedDir(), "ready"), []byte(embed.DefaultModel), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &uiEmbed{}
	defer e.stop()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	vs, err := e.Embed(ctx, []string{"one", "two"})
	if err != nil || len(vs) != 2 || len(vs[0]) != 384 || math.Abs(float64(vs[0][0])-0.6) > 1e-6 {
		t.Fatalf("vectors must come back normalised: %v %v", vs, err)
	}
	if _, err := e.Embed(ctx, []string{"boom"}); err == nil || !strings.Contains(err.Error(), "bad input") {
		t.Fatalf("a worker error must surface: %v", err)
	}
	if vs, err := e.Embed(ctx, []string{"three"}); err != nil || len(vs) != 1 {
		t.Fatalf("the worker must keep serving after an error: %v %v", vs, err)
	}
	e.stop()
	if vs, err := e.Embed(ctx, []string{"four"}); err != nil || len(vs) != 1 {
		t.Fatalf("a stopped (idle) worker must restart on demand: %v %v", vs, err)
	}
}
