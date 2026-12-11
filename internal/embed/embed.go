// Package embed is Cully's local semantic similarity: an Embedder turns text into a unit vector, and a Matcher
// scores a text against candidates by cosine similarity. The real model (BAAI/bge-small-en-v1.5 by default) runs
// in a private Python worker that the UI manages; this package holds only what does not depend on it, so every
// test can use a deterministic fake and none downloads a model.
package embed

import (
	"context"
	"errors"
	"math"
	"sort"
)

// Embedder turns texts into vectors. Implementations return unit-length vectors of Dims() floats, one per text,
// and are safe for concurrent use.
type Embedder interface {
	Model() string
	Dims() int
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// ErrUnavailable means no model is set up (or it stopped). Callers fall back to the lexical check and say so.
var ErrUnavailable = errors.New("the embedding model is not set up")

// Normalize scales v to unit length in place and returns it. A zero vector stays zero.
func Normalize(v []float32) []float32 {
	var s float64
	for _, x := range v {
		s += float64(x) * float64(x)
	}
	if s == 0 {
		return v
	}
	n := float32(1 / math.Sqrt(s))
	for i := range v {
		v[i] *= n
	}
	return v
}

// Cosine is the cosine similarity of two vectors of the same length, or 0 when they differ or one is zero.
func Cosine(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

// Candidate is one text a query may duplicate.
type Candidate struct {
	ID   string
	Text string
}

// Match is a scored candidate.
type Match struct {
	ID    string
	Score float64 // cosine similarity, -1 to 1
}

// Matcher scores texts against candidates with one Embedder.
type Matcher struct{ E Embedder }

// Rank returns the candidates with a score at or above min, best first. Texts are embedded in one batch.
func (m Matcher) Rank(ctx context.Context, query string, cands []Candidate, min float64) ([]Match, error) {
	if m.E == nil {
		return nil, ErrUnavailable
	}
	texts := make([]string, 0, len(cands)+1)
	texts = append(texts, query)
	for _, c := range cands {
		texts = append(texts, c.Text)
	}
	vs, err := m.E.Embed(ctx, texts)
	if err != nil {
		return nil, err
	}
	if len(vs) != len(texts) {
		return nil, errors.New("the embedder returned the wrong number of vectors")
	}
	var out []Match
	for i, c := range cands {
		if s := Cosine(vs[0], vs[i+1]); s >= min {
			out = append(out, Match{ID: c.ID, Score: s})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out, nil
}

// Verdicts for a score.
const (
	Duplicate = "duplicate" // at or above the merge threshold
	Related   = "related"   // at or above the related threshold
	Distinct  = "distinct"
)

// Thresholds are the two cut points for one model. Scores are not comparable between models, so they are always
// kept with the model name they were chosen for.
type Thresholds struct {
	Model    string  `json:"model"`
	Merge    float64 `json:"merge"`
	Related  float64 `json:"related"`
	Measured bool    `json:"measured"` // true only when Calibrate produced them from labelled pairs
	Pairs    int     `json:"pairs,omitempty"`
}

// Verdict classifies a score.
func (t Thresholds) Verdict(score float64) string {
	switch {
	case score >= t.Merge:
		return Duplicate
	case score >= t.Related:
		return Related
	}
	return Distinct
}

// Valid reports whether the thresholds are usable: 0 < related < merge <= 1.
func (t Thresholds) Valid() bool { return t.Related > 0 && t.Related < t.Merge && t.Merge <= 1 }
