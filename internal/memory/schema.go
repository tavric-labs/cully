package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	Project string `json:"project,omitempty"`
	// Fingerprint identifies the source the record was derived from (for example a file hash); optional.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// Capture outcomes.
const (
	CaptureCreated   = "created"
	CaptureUpdated   = "updated"
	CaptureUnchanged = "unchanged"
	CaptureLocked    = "locked"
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
