package sqlite

// Hybrid search. The store ranks a query twice, by keywords (FTS5 BM25) and by meaning (sqlite-vec nearest
// neighbours over the stored vectors), and fuses the two orderings with reciprocal rank fusion: a record's score
// is the sum over the rankings of weight/(60+rank), so a record both rankings like beats one only a single ranking
// likes, and neither ranking's raw scores (which are not comparable) are used. This is the first half of what
// a 2026 benchmark found best; a cross-encoder reranker is the documented next step once measured.
//
// The semantic side is used only when the query has a vector (supplied by the caller, or made here by the
// optional query embedder) made by the model that made the stored ones. Without one, search is the keyword
// search it always was. Nothing here touches Mem0 or MCP-mode retrieval.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	vec "github.com/asg017/sqlite-vec-go-bindings/ncruces"
	"github.com/mcp-runtime/cully/internal/embed"
	"github.com/mcp-runtime/cully/internal/memory"
)

const (
	rrfK                   = 60   // the usual reciprocal-rank-fusion constant
	hybridCandidates       = 50   // candidates taken from each ranking before fusion
	filteredVectorK        = 4096 // neighbours examined when a very broad filter is applied after the search (sqlite-vec allows at most 4096)
	prefilterMax           = 5000 // up to this many matching records, the filter is applied inside the nearest-neighbour search
	identifierVectorWeight = 0.5  // the semantic ranking's weight for identifier-like queries (keywords weigh 1)
	queryEmbedTimeout      = 3 * time.Second
)

// Match values reported on each result.
const (
	matchLexical  = "lexical"
	matchSemantic = "semantic"
	matchBoth     = "both"
)

type searchMode int

const (
	modeAuto    searchMode = iota // hybrid when the query has a usable vector, keywords otherwise
	modeLexical                   // keywords only (also what the evaluation test measures)
	modeVector                    // meaning only (evaluation test)
)

type autoVecKey struct{}

// SetQueryEmbedder lets the store embed search and recall queries that arrive without a vector. f returns the
// ready embedder, or nil when no model is set up; it is called for every query, so a model installed later is
// picked up. The embedder is used only when its model made the stored vectors; otherwise, and on any error or
// after three seconds, the query is answered by keywords alone.
func (s *Store) SetQueryEmbedder(f func() embed.Embedder) {
	if f == nil {
		s.queryEmbedder.Store(nil)
		return
	}
	s.queryEmbedder.Store(&f)
}

// withQueryVector gives a vector-less search or recall request a query vector from the query embedder. It runs
// before the writer lock is taken, because embedding may take a while.
func (s *Store) withQueryVector(ctx context.Context, r memory.Request) (context.Context, memory.Request) {
	if (r.Operation != "search" && r.Operation != "recall") || r.Search == nil || len(r.Search.Embedding) > 0 {
		return ctx, r
	}
	q := strings.TrimSpace(r.Search.Query)
	fp := s.queryEmbedder.Load()
	if q == "" || fp == nil || queryShape(q).quoted {
		return ctx, r
	}
	emb := (*fp)()
	if emb == nil {
		return ctx, r
	}
	s.mu.Lock()
	dim, model := s.dims(ctx, s.db), s.vecModel(ctx, s.db)
	s.mu.Unlock()
	if dim == 0 || emb.Dims() != dim || (model != "" && model != "caller" && model != emb.Model()) {
		return ctx, r
	}
	ectx, cancel := context.WithTimeout(ctx, queryEmbedTimeout)
	defer cancel()
	vs, err := emb.Embed(ectx, []string{q})
	if err != nil || len(vs) != 1 || len(vs[0]) != dim {
		return ctx, r
	}
	in := *r.Search
	in.Embedding = vs[0]
	r.Search = &in
	return context.WithValue(ctx, autoVecKey{}, true), r
}

// find answers search and recall. strict makes a caller-supplied vector of the wrong size an error (recall's
// long-standing behaviour); a size mismatch on a vector this store made itself just drops the semantic side.
func (s *Store) find(ctx context.Context, owner string, v *memory.SearchInput, mode searchMode, strict bool) (memory.Result, error) {
	auto := ctx.Value(autoVecKey{}) != nil
	lexQ := ftsQuery(v.Query)
	dim := s.dims(ctx, s.db)
	useVec := mode != modeLexical && len(v.Embedding) > 0 && dim > 0 && !allZero(v.Embedding)
	if useVec && len(v.Embedding) != dim {
		if strict && !auto {
			return memory.Result{}, fmt.Errorf("%w: the query embedding has %d dimensions but this store uses %d", memory.ErrInvalid, len(v.Embedding), dim)
		}
		useVec = false
	}
	weight := 1.0
	if useVec && mode == modeAuto {
		switch sh := queryShape(v.Query); {
		case sh.quoted: // an exact string: meaning would only add noise
			useVec = false
		case sh.identifier:
			weight = identifierVectorWeight
		}
	}
	if mode == modeLexical || !useVec {
		if mode == modeVector {
			return memory.Result{Entries: []memory.Entry{}}, nil
		}
		return s.lexicalOnly(ctx, owner, v, lexQ)
	}

	w, args := where(owner, v.SessionRef, v.EntryType, v.Since, v.Filter())
	var lex, sem []int64
	if mode != modeVector && lexQ != "" {
		rs, err := s.db.QueryContext(ctx, `SELECT e.rowid FROM entries_fts f JOIN entries e ON e.rowid=f.rowid WHERE entries_fts MATCH ? AND `+w+` ORDER BY bm25(entries_fts), e.occurred_at DESC, e.rowid LIMIT ?`,
			append(append([]any{lexQ}, args...), hybridCandidates)...)
		if err != nil {
			return memory.Result{}, err
		}
		if lex, err = scanRowids(rs); err != nil {
			return memory.Result{}, err
		}
	}
	filtered := v.Filter().Any() || v.SessionRef != nil || v.EntryType != nil || v.Since != ""
	sem, err := s.vectorCandidates(ctx, owner, v.Embedding, filtered, w, args)
	if err != nil {
		return memory.Result{}, err
	}
	if mode == modeVector {
		lex = nil
	}
	order := fuse(lex, sem, weight)
	if len(order) > v.Limit {
		order = order[:v.Limit]
	}
	return s.loadFused(ctx, owner, order)
}

// lexicalOnly is the keyword search the store always had, with each result marked "lexical".
func (s *Store) lexicalOnly(ctx context.Context, owner string, v *memory.SearchInput, q string) (memory.Result, error) {
	if q == "" {
		return memory.Result{Entries: []memory.Entry{}}, nil
	}
	w, args := where(owner, v.SessionRef, v.EntryType, v.Since, v.Filter())
	args = append([]any{q}, args...)
	args = append(args, v.Limit)
	res, err := s.entries(ctx, `SELECT `+cols+` FROM entries_fts f JOIN entries e ON e.rowid=f.rowid WHERE entries_fts MATCH ? AND `+w+` ORDER BY bm25(entries_fts), e.occurred_at DESC, e.rowid LIMIT ?`, args...)
	for i := range res.Entries {
		res.Entries[i].Match = matchLexical
	}
	return res, err
}

func scanRowids(rs interface {
	Next() bool
	Scan(...any) error
	Err() error
	Close() error
}) ([]int64, error) {
	defer rs.Close()
	var out []int64
	for rs.Next() {
		var id int64
		if err := rs.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rs.Err()
}

// vectorCandidates returns up to hybridCandidates rowids of the owner's records nearest to q that also pass the
// filters (w, args from where), nearest first. The vector table is partitioned by owner, so another owner's
// vectors are never compared; the filter query repeats the owner check on the records themselves.
func (s *Store) vectorCandidates(ctx context.Context, owner string, q []float32, filtered bool, w string, args []any) ([]int64, error) {
	blob, err := vec.SerializeFloat32(q)
	if err != nil {
		return nil, err
	}
	k := hybridCandidates
	if filtered {
		// Select the records that pass the filters first, then search only those. The result is exact however
		// narrow the filter is; examining a fixed number of neighbours and filtering afterwards missed matches
		// that were far from the query. sqlite-vec accepts `rowid IN (...)` inside the nearest-neighbour query.
		rs, err := s.db.QueryContext(ctx, `SELECT e.rowid FROM entries e WHERE `+w+` LIMIT ?`, append(append([]any{}, args...), prefilterMax+1)...)
		if err != nil {
			return nil, err
		}
		ids, err := scanRowids(rs)
		if err != nil || len(ids) == 0 {
			return nil, err
		}
		if len(ids) <= prefilterMax {
			js, _ := json.Marshal(ids)
			rs, err := s.db.QueryContext(ctx, `SELECT rowid FROM entry_vec WHERE embedding MATCH ? AND owner=? AND k=? AND rowid IN (SELECT value FROM json_each(?))`, blob, owner, k, string(js))
			if err != nil {
				return nil, err
			}
			return scanRowids(rs)
		}
		// So many records pass that the nearest ones will include plenty of them: filter after the search.
		k = filteredVectorK
	}
	rs, err := s.db.QueryContext(ctx, `SELECT rowid FROM entry_vec WHERE embedding MATCH ? AND owner=? AND k=?`, blob, owner, k)
	if err != nil {
		return nil, err
	}
	near, err := scanRowids(rs)
	if err != nil || len(near) == 0 {
		return nil, err
	}
	js, _ := json.Marshal(near)
	rs, err = s.db.QueryContext(ctx, `SELECT e.rowid FROM entries e WHERE e.rowid IN (SELECT value FROM json_each(?)) AND `+w, append([]any{string(js)}, args...)...)
	if err != nil {
		return nil, err
	}
	ok, err := scanRowids(rs)
	if err != nil {
		return nil, err
	}
	pass := make(map[int64]bool, len(ok))
	for _, id := range ok {
		pass[id] = true
	}
	var out []int64
	for _, id := range near {
		if pass[id] {
			if out = append(out, id); len(out) >= hybridCandidates {
				break
			}
		}
	}
	return out, nil
}

type fusedHit struct {
	rowid    int64
	score    float64
	best     int // the better (smaller) of the ranks it holds, for tie-breaking
	lex, sem bool
}

// fuse merges two best-first rowid rankings by reciprocal rank fusion (k=60); the semantic ranking counts
// semWeight times as much as the keyword one. Ties on score go to the record ranked higher in either list, then
// to the lower rowid, so the order never depends on map iteration. An empty side leaves the other unchanged.
func fuse(lex, sem []int64, semWeight float64) []fusedHit {
	hits := map[int64]*fusedHit{}
	add := func(list []int64, weight float64, isLex bool) {
		for i, id := range list {
			h := hits[id]
			if h == nil {
				h = &fusedHit{rowid: id, best: i + 1}
				hits[id] = h
			}
			h.score += weight / float64(rrfK+i+1)
			if i+1 < h.best {
				h.best = i + 1
			}
			if isLex {
				h.lex = true
			} else {
				h.sem = true
			}
		}
	}
	add(lex, 1, true)
	add(sem, semWeight, false)
	out := make([]fusedHit, 0, len(hits))
	for _, h := range hits {
		out = append(out, *h)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if a.best != b.best {
			return a.best < b.best
		}
		return a.rowid < b.rowid
	})
	return out
}

// loadFused reads the fused records in one query and returns them in fused order, marked with how they matched.
func (s *Store) loadFused(ctx context.Context, owner string, order []fusedHit) (memory.Result, error) {
	out := memory.Result{Entries: []memory.Entry{}}
	if len(order) == 0 {
		return out, nil
	}
	ids := make([]int64, len(order))
	for i, h := range order {
		ids[i] = h.rowid
	}
	js, _ := json.Marshal(ids)
	rs, err := s.db.QueryContext(ctx, `SELECT `+cols+` FROM entries e WHERE e.owner=? AND e.rowid IN (SELECT value FROM json_each(?))`, owner, string(js))
	if err != nil {
		return out, err
	}
	defer rs.Close()
	byRow := map[int64]*memory.Entry{}
	for rs.Next() {
		e, rowid, err := scanEntry(rs)
		if err != nil {
			return out, err
		}
		byRow[rowid] = e
	}
	if err := rs.Err(); err != nil {
		return out, err
	}
	for _, h := range order {
		e := byRow[h.rowid]
		if e == nil {
			continue
		}
		switch {
		case h.lex && h.sem:
			e.Match = matchBoth
		case h.sem:
			e.Match = matchSemantic
		default:
			e.Match = matchLexical
		}
		out.Entries = append(out.Entries, *e)
	}
	return out, nil
}

func allZero(v []float32) bool {
	for _, x := range v {
		if x != 0 {
			return false
		}
	}
	return true
}

type queryKind struct{ quoted, identifier bool }

// queryShape spots queries where exact words matter more than meaning: a quoted or backticked string, and
// identifiers, error codes, paths, flags and numbers. Quoted queries skip the semantic side; identifier-like
// ones give it a small weight, so it can still rescue a query the keywords miss but never outvote them.
func queryShape(q string) queryKind {
	if strings.Count(q, `"`) >= 2 || strings.Count(q, "`") >= 2 {
		return queryKind{quoted: true}
	}
	for _, t := range strings.Fields(q) {
		if identifierToken(t) {
			return queryKind{identifier: true}
		}
	}
	return queryKind{}
}

func identifierToken(t string) bool {
	t = strings.Trim(t, `.,;:!?()[]{}'"`)
	if len(t) < 3 {
		return false
	}
	if strings.ContainsAny(t, `/\`) || strings.Contains(t, "::") || strings.Contains(t, "_") || strings.HasPrefix(t, "--") {
		return true
	}
	var letters, digits, upper int
	prevLower := false
	for _, r := range t {
		switch {
		case unicode.IsLetter(r):
			letters++
			if unicode.IsUpper(r) {
				upper++
				if prevLower {
					return true // camelCase or PascalCase inside one word
				}
			}
			prevLower = unicode.IsLower(r)
		case unicode.IsDigit(r):
			digits++
			prevLower = false
		default:
			prevLower = false
		}
	}
	if digits > 0 && !(letters == 0 && digits == 4) {
		return true // E1234, sha256, 502, 127.0.0.1:8080; not a bare four-digit number such as a year
	}
	if letters >= 4 && upper == letters {
		return true // ECONNREFUSED
	}
	if i := strings.Index(t, "."); i >= 2 && len(t)-i-1 >= 2 && !strings.ContainsAny(t, " ") {
		return true // file.go, config.toml
	}
	return false
}
