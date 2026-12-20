package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// The allowed values of each enumerated field. These slices are the single source of truth: validation,
// the cully_schema tool, error text and the SQLite and PostgreSQL CHECK constraints (kept in step by a
// drift test) all derive from them.
var (
	EntryTypes = []string{"work", "issue", "learning", "decision", "task", "optimization", "reference", "preference", "gotcha"}
	Kinds      = []string{"note", "reference", "howto", "gotcha", "preference", "decision", "gap"}
	Statuses   = []string{"active", "superseded", "open", "closed"}
	Sources    = []string{"session", "code", "user", "agent"}
)

// enum rejects a value outside allowed and names every allowed value, so an agent can correct itself.
func enum(field string, v *string, allowed []string) error {
	if v == nil || *v == "" {
		return nil
	}
	for _, a := range allowed {
		if *v == a {
			return nil
		}
	}
	return fmt.Errorf("%w: invalid %s %q; allowed: %s", ErrInvalid, field, *v, strings.Join(allowed, ", "))
}

// TextHash fingerprints the six text fields of a record. Nil and empty fields hash the same.
// The PostgreSQL store computes the same value in SQL (sha256 over the fields joined by 0x1f).
func TextHash(summary string, approach, outcome, issue, learning, nextSteps *string) string {
	parts := []string{summary}
	for _, p := range []*string{approach, outcome, issue, learning, nextSteps} {
		if p == nil {
			parts = append(parts, "")
		} else {
			parts = append(parts, *p)
		}
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])
}

// Hash is the change fingerprint of a capture: the caller's source fingerprint when given, else the text hash.
func (c *CaptureInput) Hash() string {
	if c.Fingerprint != "" {
		return c.Fingerprint
	}
	return TextHash(c.Summary, c.Approach, c.Outcome, c.Issue, c.Learning, c.NextSteps)
}

// CaptureInput upserts one record by (owner, key). Repeating a capture whose fingerprint is unchanged writes
// nothing; a locked or user-edited record is never overwritten.
type CaptureInput struct {
	LogInput
	// Project labels the record with the project it belongs to (owner-scoped free text).
	Project string `json:"project,omitempty" jsonschema:"only records of this project label"`
	// Fingerprint identifies the source the record was derived from (for example a file hash); optional.
	Fingerprint string `json:"fingerprint,omitempty" jsonschema:"identifies the source the record was derived from, such as a file hash"`
	// Semantic duplicate check (the self-hosted store, with Embedding and EmbeddingModel set). When a new key is
	// created, existing active records of the same owner whose meaning scores at or above RelatedAt are reported
	// in Result.Candidates. With OnDuplicate "merge", a candidate at or above MergeAt that is not locked, was not
	// hand-edited and has the same kind is rewritten instead of adding a second record. The default "report"
	// never merges. The thresholds belong to the model that made the vectors; the caller supplies them.
	OnDuplicate string  `json:"on_duplicate,omitempty" jsonschema:"report (default) or merge"`
	MergeAt     float64 `json:"merge_at,omitempty" jsonschema:"similarity at or above which a duplicate is merged"`
	RelatedAt   float64 `json:"related_at,omitempty" jsonschema:"similarity at or above which a record is reported as related"`
}

// Candidate is an existing record that a capture resembles by meaning.
type Candidate struct {
	ID      string  `json:"id"`
	Key     string  `json:"key,omitempty"`
	Summary string  `json:"summary"`
	Score   float64 `json:"score"`   // cosine similarity
	Verdict string  `json:"verdict"` // duplicate (at or above MergeAt) or related
	Locked  bool    `json:"locked,omitempty"`
	Merged  bool    `json:"merged,omitempty"` // the capture was written into this record
}

// Duplicate handling modes for CaptureInput.OnDuplicate.
const (
	OnDuplicateReport = "report"
	OnDuplicateMerge  = "merge"
)

func validateEmbeddingModel(v *LogInput) error {
	v.EmbeddingModel = strings.TrimSpace(v.EmbeddingModel)
	if len(v.EmbeddingModel) > 120 || strings.ContainsAny(v.EmbeddingModel, "\x00\n\r") {
		return fmt.Errorf("%w: embedding_model holds at most 120 characters on one line", ErrInvalid)
	}
	if v.EmbeddingModel != "" && len(v.Embedding) == 0 {
		return fmt.Errorf("%w: embedding_model needs an embedding", ErrInvalid)
	}
	return nil
}

func validateDedupe(c *CaptureInput) error {
	if err := enum("on_duplicate", &c.OnDuplicate, []string{OnDuplicateReport, OnDuplicateMerge}); err != nil {
		return err
	}
	if c.MergeAt == 0 && c.RelatedAt == 0 && c.OnDuplicate == "" {
		return nil
	}
	if len(c.Embedding) == 0 {
		return fmt.Errorf("%w: a duplicate check needs an embedding", ErrInvalid)
	}
	if !(c.RelatedAt > 0 && c.RelatedAt < c.MergeAt && c.MergeAt <= 1) {
		return fmt.Errorf("%w: set related_at and merge_at with 0 < related_at < merge_at <= 1", ErrInvalid)
	}
	return nil
}

// EmbedText is the text a record is embedded by: its summary and the lines that say what happened and why,
// clipped so a very long record does not exceed the model's window.
func EmbedText(summary string, approach, outcome, issue, learning, nextSteps *string) string {
	parts := []string{summary}
	for _, p := range []*string{approach, outcome, issue, learning, nextSteps} {
		if p != nil && *p != "" {
			parts = append(parts, *p)
		}
	}
	t := strings.Join(parts, " ")
	if r := []rune(t); len(r) > 1500 {
		t = string(r[:1500])
	}
	return t
}

// VectorState says what the self-hosted store's vector index holds.
type VectorState struct {
	Model   string `json:"model"` // "" when empty, "caller" for vectors saved without a model name
	Dims    int    `json:"dims"`
	Vectors int    `json:"vectors"`
}

// Unembedded is a record whose vector is missing or was made from older text or another model.
type Unembedded struct {
	ID   string
	Text string
}

// Neighbor is a record found by meaning.
type Neighbor struct {
	ID      string
	Key     string
	Summary string
	Score   float64 // cosine similarity, for unit-length vectors
	Locked  bool
	Source  string
	Kind    string
}

// VectorAdmin is what an embedding worker needs from the self-hosted store: the state of the index, a way to
// start over after a model change (sqlite-vec fixes the dimension at first use), the records still to embed, and
// a nearest-neighbour search. The hosted store does not implement it: Mem0 owns embeddings there.
type VectorAdmin interface {
	VectorState(ctx context.Context) (VectorState, error)
	ResetVectors(ctx context.Context) error
	Unembedded(ctx context.Context, owner, model string, limit int) ([]Unembedded, error)
	SetVector(ctx context.Context, owner, id, model string, v []float32) error
	Nearest(ctx context.Context, owner string, v []float32, k int) ([]Neighbor, error)
}

// Capture outcomes.
const (
	CaptureCreated   = "created"
	CaptureUpdated   = "updated"
	CaptureUnchanged = "unchanged"
	CaptureLocked    = "locked"
	CaptureMerged    = "merged" // written into an existing, semantically matching record
)

// Capabilities says what the connected memory backend can do, so a client can pick an honest strategy.
type Capabilities struct {
	Backend  string `json:"backend"`  // sqlite or postgres
	Upsert   bool   `json:"upsert"`   // capture by key
	FullText bool   `json:"fulltext"` // text search
	Semantic string `json:"semantic"` // vector, mem0 or none
	Embedder string `json:"embedder"` // caller, mem0 or none
	IndexLag int    `json:"index_lag"`
}

// CapabilityReporter is implemented by stores that can describe themselves.
type CapabilityReporter interface{ Capabilities() Capabilities }

// Capabilities reports the backend's capabilities, or a conservative default.
func (s Service) Capabilities() Capabilities {
	if r, ok := s.Store.(CapabilityReporter); ok {
		return r.Capabilities()
	}
	return Capabilities{Backend: "unknown", Semantic: "none", Embedder: "none"}
}

// SchemaInfo is the result of cully_schema.
type SchemaInfo struct {
	EntryTypes   []string     `json:"entry_types"`
	Kinds        []string     `json:"kinds"`
	Statuses     []string     `json:"statuses"`
	Sources      []string     `json:"sources"`
	Fields       []string     `json:"fields"`
	Capabilities Capabilities `json:"capabilities"`
}

// Schema describes what a record may hold and what the backend supports.
func (s Service) Schema(_ context.Context) SchemaInfo {
	return SchemaInfo{EntryTypes: EntryTypes, Kinds: Kinds, Statuses: Statuses, Sources: Sources,
		Fields:       []string{"summary", "approach", "outcome", "issue", "learning", "next_steps", "key", "kind", "area", "status", "refs", "supersedes", "locked"},
		Capabilities: s.Capabilities()}
}

// KindFor derives a kind from an entry_type for records saved without one.
func KindFor(entryType string) string {
	switch entryType {
	case "decision":
		return "decision"
	case "issue":
		return "gap"
	case "learning", "reference":
		return "reference"
	case "preference":
		return "preference"
	case "gotcha":
		return "gotcha"
	}
	return "note"
}

// validateQuality checks the optional quality fields shared by log and capture.
func validateQuality(v *LogInput) []error {
	checks := []error{enum("kind", &v.Kind, Kinds), enum("status", &v.Status, Statuses)}
	for _, p := range []*string{&v.Key, &v.Area, &v.Project} {
		*p = strings.TrimSpace(*p)
		if len(*p) > 200 {
			checks = append(checks, fmt.Errorf("%w: key, area and project hold at most 200 characters", ErrInvalid))
		}
	}
	if len(v.Refs) > 50 {
		checks = append(checks, fmt.Errorf("%w: at most 50 refs", ErrInvalid))
	}
	for _, r := range v.Refs {
		if r == "" || len(r) > 500 {
			checks = append(checks, fmt.Errorf("%w: a ref holds 1 to 500 characters", ErrInvalid))
		}
		checks = append(checks, text(&r, false))
	}
	if v.Supersedes != nil {
		checks = append(checks, id(*v.Supersedes))
	}
	return checks
}

// MaxTokensLimit bounds the max_tokens request field.
const MaxTokensLimit = 100000

// validateFilters checks the optional search filters and the token cap shared by search, recall, recent and context.
func validateFilters(kind, area, project, status *string, maxTokens *int) []error {
	checks := []error{enum("kind", kind, Kinds), enum("status", status, Statuses)}
	for _, p := range []*string{area, project} {
		*p = strings.TrimSpace(*p)
		if len(*p) > 200 {
			checks = append(checks, fmt.Errorf("%w: area and project hold at most 200 characters", ErrInvalid))
		}
	}
	if *maxTokens < 0 || *maxTokens > MaxTokensLimit {
		checks = append(checks, fmt.Errorf("%w: max_tokens must be between 0 and %d", ErrInvalid, MaxTokensLimit))
	}
	return checks
}

// Filter is the optional quality-field filter of a search; empty fields match everything.
type Filter struct{ Kind, Area, Project, Status string }

// Filter returns the quality filters of the search.
func (v SearchInput) Filter() Filter { return Filter{v.Kind, v.Area, v.Project, v.Status} }

// Filter returns the quality filters of the recent listing.
func (v RecentInput) Filter() Filter { return Filter{v.Kind, v.Area, v.Project, v.Status} }

// Any reports whether any filter is set.
func (f Filter) Any() bool { return f.Kind != "" || f.Area != "" || f.Project != "" || f.Status != "" }

// Match reports whether the entry satisfies every set filter.
func (f Filter) Match(e *Entry) bool {
	return (f.Kind == "" || e.Kind == f.Kind) && (f.Area == "" || e.Area == f.Area) &&
		(f.Project == "" || e.Project == f.Project) && (f.Status == "" || e.Status == f.Status)
}

// Duplicate-candidate is the dry-run outcome for a new record whose text matches an existing active record.
const DuplicateCandidate = "duplicate-candidate"

// EstimateTokens approximates the token count of s at four characters per token.
func EstimateTokens(s string) int { return (len([]rune(s)) + 3) / 4 }

// entryTokens estimates the tokens of the entry as it is serialized, so metadata (ids, timestamps, kind, key,
// refs) counts against max_tokens along with the text.
func entryTokens(e *Entry) int {
	b, err := json.Marshal(e)
	if err != nil {
		return textTokens(e)
	}
	return EstimateTokens(string(b))
}

// textTokens estimates the tokens of the entry's text fields alone.
func textTokens(e *Entry) int {
	n := EstimateTokens(e.Summary)
	for _, p := range []*string{e.Approach, e.Outcome, e.Issue, e.Learning, e.NextSteps} {
		if p != nil {
			n += EstimateTokens(*p)
		}
	}
	return n
}

// clip shortens the entry's text fields so they fit in budget tokens, keeping the summary first.
func (e *Entry) clip(budget int) {
	budget -= entryTokens(e) - textTokens(e) // the serialized metadata is not clipped
	if budget < 8 {
		budget = 8
	}
	cut := func(s string) string {
		max := budget * 4
		if r := []rune(s); len(r) > max {
			s = string(r[:max-1]) + "…"
		}
		budget -= EstimateTokens(s)
		if budget < 0 {
			budget = 0
		}
		return s
	}
	e.Summary = cut(e.Summary)
	for _, p := range []**string{&e.Approach, &e.Outcome, &e.Issue, &e.Learning, &e.NextSteps} {
		if *p == nil {
			continue
		}
		if budget == 0 {
			*p = nil
			continue
		}
		v := cut(**p)
		*p = &v
	}
}

// LimitTokens keeps whole records while their text fits in max tokens; the first record is always kept, clipped
// if it alone exceeds the cap. Truncated reports that something was dropped or clipped. Zero means no cap.
func (r *Result) LimitTokens(max int) {
	if max <= 0 {
		return
	}
	used := 0
	for i := range r.Entries {
		n := entryTokens(&r.Entries[i])
		if used+n > max {
			if i == 0 {
				r.Entries[0].clip(max)
				r.Entries = r.Entries[:1]
			} else {
				r.Entries = r.Entries[:i]
			}
			r.Truncated = true
			return
		}
		used += n
	}
}

// keep drops entries that do not satisfy the filter.
func (r *Result) keep(f Filter) {
	if !f.Any() {
		return
	}
	kept := r.Entries[:0]
	for i := range r.Entries {
		if f.Match(&r.Entries[i]) {
			kept = append(kept, r.Entries[i])
		}
	}
	r.Entries = kept
}
