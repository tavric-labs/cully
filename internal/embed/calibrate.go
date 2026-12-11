package embed

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
)

// DefaultPairs is the small labelled set shipped with Cully (36 pairs of agent roles, rules and session notes).
// It is a starting point for `cully embed calibrate`, not a benchmark: the pairs were written by hand, by the
// same people who chose the starting thresholds.
//
//go:embed testdata/pairs.json
var DefaultPairs []byte

// ParsePairs reads and checks a JSON list of labelled pairs.
func ParsePairs(b []byte) ([]Pair, error) {
	var ps []Pair
	if err := json.Unmarshal(b, &ps); err != nil {
		return nil, err
	}
	for i, p := range ps {
		if p.A == "" || p.B == "" || (p.Label != Duplicate && p.Label != Related && p.Label != Distinct) {
			return nil, fmt.Errorf("pair %d needs a, b and a label of duplicate, related or distinct", i+1)
		}
	}
	return ps, nil
}

// Pair is a labelled pair of texts: duplicate (the same thing worded differently), related (about the same
// subject, not the same record) or distinct.
type Pair struct {
	A     string `json:"a"`
	B     string `json:"b"`
	Label string `json:"label"`
}

// LoadPairs reads a JSON file of labelled pairs.
func LoadPairs(path string) ([]Pair, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParsePairs(b)
}

// Report is the outcome of a calibration: the chosen thresholds and how they perform on the pairs they came from.
// Precision and recall are measured on the same pairs the thresholds were chosen on, so they are optimistic; the
// number to trust is one measured on pairs that were not used to choose.
type Report struct {
	Thresholds       Thresholds
	Scores           map[string][]float64 // by label
	MergePrecision   float64
	MergeRecall      float64
	RelatedPrecision float64 // duplicate or related, against distinct
	RelatedRecall    float64
}

// Calibrate scores every pair with e and chooses the thresholds. The merge threshold favours precision (a false
// merge loses information; a missed one costs only a flagged candidate): it is the lowest cut that keeps
// precision at 0.95 or better for duplicates against everything else, or the highest scored duplicate when no cut
// reaches that. The related threshold is the cut that maximises F1 for duplicate-or-related against distinct,
// kept below the merge threshold.
func Calibrate(ctx context.Context, e Embedder, pairs []Pair) (Report, error) {
	if len(pairs) < 6 {
		return Report{}, errors.New("calibration needs at least 6 labelled pairs")
	}
	texts := make([]string, 0, 2*len(pairs))
	for _, p := range pairs {
		texts = append(texts, p.A, p.B)
	}
	vs, err := e.Embed(ctx, texts)
	if err != nil {
		return Report{}, err
	}
	type sc struct {
		s     float64
		label string
	}
	var all []sc
	rep := Report{Scores: map[string][]float64{}}
	for i, p := range pairs {
		s := Cosine(vs[2*i], vs[2*i+1])
		all = append(all, sc{s, p.Label})
		rep.Scores[p.Label] = append(rep.Scores[p.Label], s)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].s < all[j].s })
	eval := func(cut float64, positive func(string) bool) (prec, rec float64) {
		var tp, fp, fn float64
		for _, a := range all {
			switch {
			case a.s >= cut && positive(a.label):
				tp++
			case a.s >= cut:
				fp++
			case positive(a.label):
				fn++
			}
		}
		if tp+fp > 0 {
			prec = tp / (tp + fp)
		}
		if tp+fn > 0 {
			rec = tp / (tp + fn)
		}
		return
	}
	isDup := func(l string) bool { return l == Duplicate }
	isAny := func(l string) bool { return l != Distinct }
	cuts := make([]float64, 0, len(all))
	for _, a := range all {
		cuts = append(cuts, a.s)
	}
	merge, found := 0.0, false
	for _, c := range cuts { // ascending: the first cut with enough precision is the lowest
		if p, r := eval(c, isDup); p >= 0.95 && r > 0 {
			merge, found = c, true
			break
		}
	}
	if !found {
		for i := len(all) - 1; i >= 0; i-- {
			if all[i].label == Duplicate {
				merge = all[i].s
				break
			}
		}
	}
	related, best := 0.0, -1.0
	for _, c := range cuts {
		if c >= merge {
			continue
		}
		p, r := eval(c, isAny)
		if p+r == 0 {
			continue
		}
		if f := 2 * p * r / (p + r); f > best {
			best, related = f, c
		}
	}
	if related == 0 || related >= merge {
		related = merge - 0.05
	}
	rep.Thresholds = Thresholds{Model: e.Model(), Merge: round3(merge), Related: round3(related), Measured: true, Pairs: len(pairs)}
	if !rep.Thresholds.Valid() {
		return Report{}, errors.New("the pairs did not separate duplicates from the rest; add more labelled pairs")
	}
	rep.MergePrecision, rep.MergeRecall = eval(merge, isDup)
	rep.RelatedPrecision, rep.RelatedRecall = eval(related, isAny)
	return rep, nil
}

func round3(f float64) float64 { return float64(int(f*1000+0.5)) / 1000 }
