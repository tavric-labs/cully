package memory

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Browsing is what a person needs to review their own memory in the browser: filter and page through records,
// see how a record changed, pin it, and forget one record or everything from one session or folder. It is not
// a team operation. Hosted UI changes require OAuth write access.
// Local mode uses the same validation against the embedded service.
// A store without this interface cannot be browsed.

// Browser is implemented by stores that can be browsed. Every method is scoped to the owner.
type Browser interface {
	Browse(ctx context.Context, owner string, q BrowseQuery) (BrowseResult, error)
	Revisions(ctx context.Context, owner, id string) ([]Revision, error)
	SetLocked(ctx context.Context, owner, id string, locked bool) (*Entry, error)
	Forget(ctx context.Context, owner string, f ForgetInput) (int, error)
}

// BrowseQuery filters records. Empty fields do not filter. Query is a text search over the record's text.
type BrowseQuery struct {
	Kind       string `json:"kind,omitempty"`
	Area       string `json:"area,omitempty"`
	Project    string `json:"project,omitempty"`
	Status     string `json:"status,omitempty"`
	Source     string `json:"source,omitempty"`
	Pinned     *bool  `json:"pinned,omitempty"`
	Query      string `json:"q,omitempty"`
	SessionRef string `json:"session_ref,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	Offset     int    `json:"offset,omitempty"`
}

// Facets lists the values present in the owner's records, for the filter menus.
type Facets struct {
	Kinds    []string `json:"kinds"`
	Areas    []string `json:"areas"`
	Projects []string `json:"projects"`
	Statuses []string `json:"statuses"`
	Sources  []string `json:"sources"`
}

// BrowseResult is one page of records, how many match in all, and the facets of everything the owner holds.
type BrowseResult struct {
	Entries []Entry `json:"entries"`
	Total   int     `json:"total"`
	All     int     `json:"all"` // every record the owner holds, whatever the filter
	Facets  Facets  `json:"facets"`
}

// Revision is one saved version of a record's text.
type Revision struct {
	Rev       int       `json:"rev"`
	Summary   string    `json:"summary"`
	Approach  *string   `json:"approach"`
	Outcome   *string   `json:"outcome"`
	Issue     *string   `json:"issue"`
	Learning  *string   `json:"learning"`
	NextSteps *string   `json:"next_steps"`
	Source    string    `json:"source,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ForgetInput names what to delete: every record of one project (folder) label, or of one session. Exactly one.
type ForgetInput struct {
	Project        string `json:"project,omitempty" jsonschema:"forget every record of this project label"`
	SessionRef     string `json:"session_ref,omitempty" jsonschema:"forget every record of this opaque session"`
	AgentSessionID string `json:"agent_session_id,omitempty" jsonschema:"forget every record of this native agent session"`
}

// ErrNotBrowsable says the connected store cannot be browsed.
var ErrNotBrowsable = fmt.Errorf("%w: this memory store cannot be browsed from here", ErrUnavailable)

// Browsable reports whether the service's store can be browsed.
func (s Service) Browsable() bool { _, ok := s.Store.(Browser); return ok }

func (s Service) browser(owner string) (Browser, error) {
	if strings.TrimSpace(owner) == "" || len(owner) > 512 {
		return nil, fmt.Errorf("%w: owner required", ErrInvalid)
	}
	b, ok := s.Store.(Browser)
	if !ok {
		return nil, ErrNotBrowsable
	}
	return b, nil
}

// Browse returns one page of the owner's records.
func (s Service) Browse(ctx context.Context, owner string, q BrowseQuery) (BrowseResult, error) {
	b, err := s.browser(owner)
	if err != nil {
		return BrowseResult{}, err
	}
	for _, f := range []*string{&q.Kind, &q.Area, &q.Project, &q.Status, &q.Source, &q.SessionRef} {
		*f = strings.TrimSpace(*f)
		if len(*f) > 200 {
			return BrowseResult{}, fmt.Errorf("%w: a filter holds at most 200 characters", ErrInvalid)
		}
	}
	if len(q.Query) > 500 {
		return BrowseResult{}, fmt.Errorf("%w: the search text holds at most 500 characters", ErrInvalid)
	}
	if q.Limit <= 0 {
		q.Limit = 50
	}
	if q.Limit > 200 {
		q.Limit = 200
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return b.Browse(ctx, owner, q)
}

// Revisions lists a record's saved versions, newest first. A record that is not the owner's has none.
func (s Service) Revisions(ctx context.Context, owner, id string) ([]Revision, error) {
	b, err := s.browser(owner)
	if err != nil {
		return nil, err
	}
	if err := idCheck(id); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return b.Revisions(ctx, owner, id)
}

// SetLocked pins or unpins a record. A pinned record is never overwritten by capture. Nil means no such record.
func (s Service) SetLocked(ctx context.Context, owner, id string, locked bool) (*Entry, error) {
	b, err := s.browser(owner)
	if err != nil {
		return nil, err
	}
	if err := idCheck(id); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return b.SetLocked(ctx, owner, id, locked)
}

// Forget deletes every record of one project label or one session and returns how many went.
func (s Service) Forget(ctx context.Context, owner string, f ForgetInput) (int, error) {
	b, err := s.browser(owner)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, v := range []string{f.Project, f.SessionRef, f.AgentSessionID} {
		if strings.TrimSpace(v) != "" {
			n++
		}
	}
	if n != 1 {
		return 0, fmt.Errorf("%w: name exactly one of project, session_ref or agent_session_id", ErrInvalid)
	}
	f.Project, f.SessionRef, f.AgentSessionID = strings.TrimSpace(f.Project), strings.TrimSpace(f.SessionRef), strings.TrimSpace(f.AgentSessionID)
	if len(f.Project) > 200 || len(f.SessionRef) > 200 || len(f.AgentSessionID) > 200 {
		return 0, fmt.Errorf("%w: a name holds at most 200 characters", ErrInvalid)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return b.Forget(ctx, owner, f)
}

func idCheck(v string) error { return id(v) }
