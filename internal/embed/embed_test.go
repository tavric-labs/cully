package embed

import (
	"context"
	"path/filepath"
	"testing"
)

func TestCosineAndNormalize(t *testing.T) {
	a := Normalize([]float32{3, 4})
	if c := Cosine(a, a); c < 0.999 || c > 1.001 {
		t.Fatalf("self cosine = %v", c)
	}
	if Cosine([]float32{1, 0}, []float32{0, 1}) != 0 || Cosine([]float32{1}, []float32{1, 2}) != 0 || Cosine(nil, nil) != 0 {
		t.Fatal("orthogonal, mismatched and empty inputs score 0")
	}
}

func TestFakeIsDeterministicAndRanks(t *testing.T) {
	f := &Fake{}
	m := Matcher{E: f}
	got, err := m.Rank(context.Background(), "run the race detector before pushing", []Candidate{
		{ID: "far", Text: "the website is built with npm"},
		{ID: "near", Text: "always run the race detector before pushing"},
	}, 0.1)
	if err != nil || len(got) == 0 || got[0].ID != "near" {
		t.Fatalf("rank = %+v, %v", got, err)
	}
	again, _ := m.Rank(context.Background(), "run the race detector before pushing", []Candidate{{ID: "near", Text: "always run the race detector before pushing"}}, 0)
	if again[0].Score != got[0].Score {
		t.Fatal("the fake embedder is not deterministic")
	}
	if _, err := (Matcher{}).Rank(context.Background(), "x", nil, 0); err != ErrUnavailable {
		t.Fatalf("no embedder must be ErrUnavailable, got %v", err)
	}
}

func TestThresholdsAreKeptPerModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.json")
	d, ok := LoadThresholds(path, DefaultModel)
	if !ok || d.Merge != 0.90 || d.Related != 0.78 || d.Measured {
		t.Fatalf("defaults = %+v", d)
	}
	if err := SaveThresholds(path, Thresholds{Model: DefaultModel, Merge: 0.93, Related: 0.8, Measured: true, Pairs: 36}); err != nil {
		t.Fatal(err)
	}
	if got, _ := LoadThresholds(path, DefaultModel); got.Merge != 0.93 || !got.Measured {
		t.Fatalf("saved = %+v", got)
	}
	other, _ := Lookup("all-MiniLM-L6-v2")
	if got, _ := LoadThresholds(path, other.Name); got.Merge == 0.93 || got.Measured {
		t.Fatalf("thresholds made for one model were used for another: %+v", got)
	}
	if _, ok := LoadThresholds(path, "no-such-model"); ok {
		t.Fatal("an unknown model has no thresholds")
	}
	if m, ok := SelectedModel("nonsense"); ok || m.Name != DefaultModel {
		t.Fatalf("unknown model must fall back and say so: %+v %v", m, ok)
	}
	if m, ok := SelectedModel("all-minilm-l6-v2"); !ok || m.Alias != "all-MiniLM-L6-v2" {
		t.Fatalf("alias lookup: %+v %v", m, ok)
	}
}

func TestVerdict(t *testing.T) {
	th := Thresholds{Merge: 0.9, Related: 0.78}
	for s, want := range map[float64]string{0.95: Duplicate, 0.9: Duplicate, 0.8: Related, 0.5: Distinct} {
		if got := th.Verdict(s); got != want {
			t.Errorf("Verdict(%v) = %s, want %s", s, got, want)
		}
	}
}

// The fixture is for the real model; with the fake this only proves the calibration plumbing runs and yields
// usable thresholds. It says nothing about how well bge-small separates these pairs.
func TestCalibrateRunsOnFixtureWithFake(t *testing.T) {
	pairs, err := LoadPairs("testdata/pairs.json")
	if err != nil || len(pairs) < 30 {
		t.Fatalf("fixture: %d pairs, %v", len(pairs), err)
	}
	rep, err := Calibrate(context.Background(), &Fake{}, pairs)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Thresholds.Valid() || !rep.Thresholds.Measured || rep.Thresholds.Model != "fake-hash-v1" || rep.Thresholds.Pairs != len(pairs) {
		t.Fatalf("thresholds = %+v", rep.Thresholds)
	}
}

func TestCalibrateSeparatesCleanScores(t *testing.T) {
	pairs := []Pair{
		{"alpha beta gamma delta", "alpha beta gamma delta", Duplicate},
		{"one two three four five", "one two three four five", Duplicate},
		{"red green blue yellow", "red green blue yellow", Duplicate},
		{"red green blue yellow", "red green blue orange", Related},
		{"one two three four five", "one two three four six", Related},
		{"alpha beta gamma delta", "alpha beta gamma epsilon", Related},
		{"alpha beta gamma delta", "zulu yankee xray", Distinct},
		{"red green blue yellow", "mango apple pear", Distinct},
		{"one two three four five", "cat dog fish bird", Distinct},
	}
	rep, err := Calibrate(context.Background(), &Fake{}, pairs)
	if err != nil {
		t.Fatal(err)
	}
	if rep.MergePrecision != 1 || rep.MergeRecall != 1 || rep.RelatedPrecision < 0.99 || rep.Thresholds.Merge <= rep.Thresholds.Related {
		t.Fatalf("report = %+v", rep)
	}
	if _, err := Calibrate(context.Background(), &Fake{}, pairs[:3]); err == nil {
		t.Fatal("too few pairs must be refused")
	}
}
