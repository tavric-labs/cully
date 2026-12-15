package memory

import (
	"context"
	"fmt"
	"strings"
)

// Check is one consistency check: Count is how many of the owner's rows broke it, so 0 is healthy.
type Check struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Health is the result of cully_verify. It describes the signed-in owner's records and their vectors; Integrity
// is the database's own integrity check, which covers the whole file but names no one's data.
type Health struct {
	Backend       string  `json:"backend"`
	SchemaVersion string  `json:"schema_version,omitempty"`
	OK            bool    `json:"ok"`
	Integrity     string  `json:"integrity"`
	Entries       int     `json:"entries"`
	Vectors       int     `json:"vectors"`
	Dims          int     `json:"dims"`
	Model         string  `json:"model,omitempty"`
	Checks        []Check `json:"checks"`
}

// Healthy reports whether the database and every check passed.
func (h Health) Healthy() bool {
	if h.Integrity != "ok" {
		return false
	}
	for _, c := range h.Checks {
		if c.Count != 0 {
			return false
		}
	}
	return true
}

// Stats is the result of cully_stats: counts of the signed-in owner's records.
type Stats struct {
	Backend       string         `json:"backend"`
	SchemaVersion string         `json:"schema_version,omitempty"`
	Entries       int            `json:"entries"`
	ByKind        map[string]int `json:"by_kind"`
	ByStatus      map[string]int `json:"by_status"`
	Sessions      int            `json:"sessions"`
	Agents        int            `json:"agents"`
	Vectors       int            `json:"vectors"`
	Dims          int            `json:"dims"`
	Model         string         `json:"model,omitempty"`
	Oldest        string         `json:"oldest,omitempty"`
	Newest        string         `json:"newest,omitempty"`
}

// Diagnoser is implemented by stores that can check and describe themselves. Both methods are scoped to the owner.
type Diagnoser interface {
	Health(ctx context.Context, owner string) (Health, error)
	Stats(ctx context.Context, owner string) (Stats, error)
}

// ErrNotDiagnosable is returned when the backend has no health or statistics report.
var ErrNotDiagnosable = fmt.Errorf("%w: this memory store cannot report its health from here", ErrUnavailable)

func (s Service) diagnoser(owner string) (Diagnoser, error) {
	if strings.TrimSpace(owner) == "" || len(owner) > 512 {
		return nil, fmt.Errorf("%w: owner required", ErrInvalid)
	}
	d, ok := s.Store.(Diagnoser)
	if !ok {
		return nil, ErrNotDiagnosable
	}
	return d, nil
}

// Health checks that the owner's records, full-text rows, vectors and provenance agree.
func (s Service) Health(ctx context.Context, owner string) (Health, error) {
	d, err := s.diagnoser(owner)
	if err != nil {
		return Health{}, err
	}
	return d.Health(ctx, owner)
}

// Stats counts the owner's records.
func (s Service) Stats(ctx context.Context, owner string) (Stats, error) {
	d, err := s.diagnoser(owner)
	if err != nil {
		return Stats{}, err
	}
	return d.Stats(ctx, owner)
}
