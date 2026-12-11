package embed

import (
	"context"
	"hash/fnv"
	"strings"
	"sync/atomic"
)

// Fake is a deterministic embedder for tests: a hashed bag of words, so texts that share words score high and
// texts that share none score near zero. It needs no model and no network. It knows no synonyms, so it cannot
// say anything about the quality of a real model, and the tests that use it say only what the plumbing does.
type Fake struct {
	Name  string
	Size  int
	Calls atomic.Int64
	Err   error // returned by Embed when set
}

func (f *Fake) Model() string {
	if f.Name == "" {
		return "fake-hash-v1"
	}
	return f.Name
}

func (f *Fake) Dims() int {
	if f.Size <= 0 {
		return 64
	}
	return f.Size
}

func (f *Fake) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.Calls.Add(1)
	if f.Err != nil {
		return nil, f.Err
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float32, f.Dims())
		for _, w := range strings.FieldsFunc(strings.ToLower(t), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }) {
			if len(w) > 4 {
				w = strings.TrimSuffix(strings.TrimSuffix(w, "s"), "ing")
			}
			h := fnv.New32a()
			h.Write([]byte(w))
			v[int(h.Sum32())%len(v)]++
		}
		out[i] = Normalize(v)
	}
	return out, nil
}
