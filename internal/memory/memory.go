// Package memory owns the shared Cully memory contract and validation.
package memory

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mcp-runtime/cully/internal/workspace"
)

var ErrInvalid = errors.New("invalid memory input")
var ErrUnavailable = errors.New("memory service unavailable")
var ErrForbidden = errors.New("insufficient permission")
var ErrConflict = errors.New("record version conflict")

// ErrCredentialsRejected means the remote service refused the bearer token.
var ErrCredentialsRejected = errors.New("credentials rejected by the remote service")

// ErrPayloadTooLarge means a remote response exceeded the client's size limit.
var ErrPayloadTooLarge = errors.New("remote response too large")
var IST = time.FixedZone("Asia/Kolkata", 19800)

type Entry struct {
	Optimization   *Optimization `json:"optimization,omitempty"`
	ID             string        `json:"id"`
	SessionRef     *string       `json:"session_ref"`
	AgentSessionID *string       `json:"agent_session_id"`
	EntryType      string        `json:"entry_type"`
	Summary        string        `json:"summary"`
	Approach       *string       `json:"approach"`
	Outcome        *string       `json:"outcome"`
	Issue          *string       `json:"issue"`
	Learning       *string       `json:"learning"`
	NextSteps      *string       `json:"next_steps"`
	Assistant      string        `json:"assistant"`
	OccurredAt     time.Time     `json:"occurred_at"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
	// Optional quality fields; empty on records written before schema v2.
	Key          string   `json:"key,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	Area         string   `json:"area,omitempty"`
	Project      string   `json:"project,omitempty"`
	Status       string   `json:"status,omitempty"`
	Source       string   `json:"source,omitempty"`
	Goal         string   `json:"goal,omitempty"`
	Confidence   *float64 `json:"confidence,omitempty"`
	Rev          int      `json:"rev,omitempty"`
	Locked       bool     `json:"locked,omitempty"`
	Refs         []string `json:"refs,omitempty"`
	SupersedesID string   `json:"supersedes_id,omitempty"`
	SupersededBy string   `json:"superseded_by,omitempty"`
	// Match says how a search or recall result was found in the self-hosted store: "lexical" (keyword ranking),
	// "semantic" (vector ranking) or "both". Empty when the backend does not report it.
	Match string `json:"match,omitempty"`
}

func (e *Entry) NormalizeTimes() {
	e.OccurredAt = e.OccurredAt.In(IST)
	e.CreatedAt = e.CreatedAt.In(IST)
	e.UpdatedAt = e.UpdatedAt.In(IST)
	if o := e.Optimization; o != nil {
		o.FirstSeen, o.LastSeen = o.FirstSeen.In(IST), o.LastSeen.In(IST)
		for i := range o.Evidence {
			o.Evidence[i].ObservedAt = o.Evidence[i].ObservedAt.In(IST)
		}
	}
}

type LogInput struct {
	Summary        string  `json:"summary" jsonschema:"concise task summary, required, at most 8000 characters; no credentials or transcripts"`
	Assistant      string  `json:"assistant" jsonschema:"agent name such as codex, claude, cursor, chatgpt or other"`
	SessionRef     *string `json:"session_ref,omitempty" jsonschema:"opaque session reference, as supplied by the Cully hook"`
	AgentSessionID *string `json:"agent_session_id,omitempty" jsonschema:"the agent's native session ID, used to resume the conversation"`
	EntryType      string  `json:"entry_type,omitempty" jsonschema:"entry type of the new record; allowed values in cully_schema"`
	Approach       *string `json:"approach,omitempty" jsonschema:"how the work was done"`
	Outcome        *string `json:"outcome,omitempty" jsonschema:"what resulted"`
	Issue          *string `json:"issue,omitempty" jsonschema:"problems or missed steps"`
	Learning       *string `json:"learning,omitempty" jsonschema:"what to remember next time"`
	NextSteps      *string `json:"next_steps,omitempty" jsonschema:"what remains to do"`
	OccurredAt     string  `json:"occurred_at,omitempty" jsonschema:"RFC3339 time with timezone offset when the work happened; default now"`
	// Optional quality fields. Key makes the record addressable for capture; Locked protects it from capture.
	Key  string `json:"key,omitempty" jsonschema:"stable key that makes the record addressable"`
	Kind string `json:"kind,omitempty" jsonschema:"kind of the new record; allowed values in cully_schema"`
	Area string `json:"area,omitempty" jsonschema:"area of the new record"`
	// Project is not accepted from cully_log callers (a privacy test forbids caller-chosen project fields there);
	// capture sets it through CaptureInput.Project.
	Project    string   `json:"-"`
	Status     string   `json:"status,omitempty" jsonschema:"status of the new record; allowed values in cully_schema"`
	Refs       []string `json:"refs,omitempty" jsonschema:"references such as URLs or record IDs"`
	Supersedes *string  `json:"supersedes,omitempty" jsonschema:"ID of a record this one replaces"`
	Locked     *bool    `json:"locked,omitempty" jsonschema:"protect the record from capture overwrites"`
	// Embedding is an optional vector for the summary, made by the caller. The self-hosted SQLite store keeps it in
	// sqlite-vec for semantic recall; the hosted store ignores it (Mem0 indexes the text itself).
	Embedding []float32 `json:"embedding,omitempty" jsonschema:"optional vector made by the caller for the text"`
	// DryRun validates and reports what would happen (Result.Outcome) without writing anything.
	DryRun bool `json:"dry_run,omitempty" jsonschema:"validate and report the outcome without writing"`
	// EmbeddingModel names the model that made Embedding (for example BAAI/bge-small-en-v1.5), kept with the
	// vector so a later change of model is noticed and the vectors are made again. Empty means "caller".
	EmbeddingModel string `json:"embedding_model,omitempty" jsonschema:"name of the model that made embedding"`
}
type SearchInput struct {
	Query string `json:"query,omitempty" jsonschema:"full-text query, required"`
	// Embedding is an optional vector for the query, made by the same model as the stored ones; with it, recall
	// ranks by meaning in the self-hosted store.
	Embedding  []float32 `json:"embedding,omitempty" jsonschema:"optional query vector from the same model as the stored ones"`
	SessionRef *string   `json:"session_ref,omitempty" jsonschema:"opaque session reference, as supplied by the Cully hook"`
	EntryType  *string   `json:"entry_type,omitempty" jsonschema:"record entry type; see cully_schema"`
	Since      string    `json:"since,omitempty" jsonschema:"only records at or after this RFC3339 time with timezone offset"`
	Limit      int       `json:"limit,omitempty" jsonschema:"records to return, 1 to 50; default 20; larger values are clamped to 50"`
	// Optional filters on the record's quality fields. Mem0 metadata is never extended for them: SQL stores filter
	// in the query and the Mem0 recall path filters the live source records after retrieval.
	Kind    string `json:"kind,omitempty" jsonschema:"only records of this kind; see cully_schema"`
	Area    string `json:"area,omitempty" jsonschema:"only records of this area"`
	Project string `json:"project,omitempty" jsonschema:"only records of this project label"`
	Status  string `json:"status,omitempty" jsonschema:"only records with this status; see cully_schema"`
	// MaxTokens caps the text the result returns (about four characters per token). Zero means no cap.
	MaxTokens int `json:"max_tokens,omitempty" jsonschema:"cap on the returned text, about four characters per token including record metadata; 0 means no cap, at most 100000"`
}
type RecentInput struct {
	SessionRef *string `json:"session_ref,omitempty" jsonschema:"opaque session reference, as supplied by the Cully hook"`
	EntryType  *string `json:"entry_type,omitempty" jsonschema:"record entry type; see cully_schema"`
	Since      string  `json:"since,omitempty" jsonschema:"only records at or after this RFC3339 time with timezone offset"`
	Until      string  `json:"until,omitempty" jsonschema:"only records before this RFC3339 time with timezone offset"`
	Limit      int     `json:"limit,omitempty" jsonschema:"records to return, 1 to 50; default 20; larger values are clamped to 50"`
	Kind       string  `json:"kind,omitempty" jsonschema:"only records of this kind; see cully_schema"`
	Area       string  `json:"area,omitempty" jsonschema:"only records of this area"`
	Project    string  `json:"project,omitempty" jsonschema:"only records of this project label"`
	Status     string  `json:"status,omitempty" jsonschema:"only records with this status; see cully_schema"`
	MaxTokens  int     `json:"max_tokens,omitempty" jsonschema:"cap on the returned text, about four characters per token including record metadata; 0 means no cap, at most 100000"`
}
type IDInput struct {
	EntryID string `json:"entry_id" jsonschema:"ID of the memory record"`
}
type UpdateInput struct {
	EntryID   string  `json:"entry_id" jsonschema:"ID of the memory record"`
	Summary   *string `json:"summary,omitempty" jsonschema:"new summary; empty clears optional text"`
	Approach  *string `json:"approach,omitempty" jsonschema:"new approach; empty clears it"`
	Outcome   *string `json:"outcome,omitempty" jsonschema:"new outcome; empty clears it"`
	Issue     *string `json:"issue,omitempty" jsonschema:"new issue; empty clears it"`
	Learning  *string `json:"learning,omitempty" jsonschema:"new learning; empty clears it"`
	NextSteps *string `json:"next_steps,omitempty" jsonschema:"new next steps; empty clears it"`
}

// SessionInput starts or updates one agent session. A non-empty Task creates
// the session's task entry once and links it; repeating the same task keeps or relinks that record.
// An omitted Task preserves the current link; ClearTask unlinks it while
// keeping the task record. Task and ClearTask are mutually exclusive.
type SessionInput struct {
	AgentSessionID *string `json:"agent_session_id,omitempty" jsonschema:"the agent's native session ID, used to resume the conversation"`
	SessionRef     string  `json:"session_ref" jsonschema:"opaque session reference, required"`
	Assistant      string  `json:"assistant" jsonschema:"agent name such as codex, claude, cursor, chatgpt or other"`
	Branch         *string `json:"branch,omitempty" jsonschema:"current Git branch"`
	Task           *string `json:"task,omitempty" jsonschema:"task name the user accepted; at most 60 characters"`
	ClearTask      *bool   `json:"clear_task,omitempty" jsonschema:"unlink the current task while keeping its record"`
}
type SessionRefInput struct {
	SessionRef string `json:"session_ref" jsonschema:"opaque session reference"`
}
type Session struct {
	AgentSessionID *string   `json:"agent_session_id,omitempty"`
	SessionRef     string    `json:"session_ref"`
	Assistant      string    `json:"assistant"`
	Branch         *string   `json:"branch"`
	TaskID         *string   `json:"task_id"`
	Task           *string   `json:"task"`
	StartedAt      time.Time `json:"started_at"`
	LastSeenAt     time.Time `json:"last_seen_at"`
}
type SessionPage struct {
	After string `json:"after,omitempty" jsonschema:"last session_ref of the previous page, for the next page"`
}
type Diagnostics struct{}
type Request struct {
	SessionPage        *SessionPage             `json:"session_page,omitempty"`
	Review             *ReviewInput             `json:"review,omitempty"`
	Diagnostics        *Diagnostics             `json:"diagnostics,omitempty"`
	UI                 *UIInput                 `json:"ui,omitempty"`
	OptimizationSave   *OptimizationSaveInput   `json:"optimization_save,omitempty"`
	OptimizationQuery  *OptimizationQueryInput  `json:"optimization_query,omitempty"`
	OptimizationDecide *OptimizationDecideInput `json:"optimization_decide,omitempty"`
	AgentSave          *AgentInput              `json:"agent_save,omitempty"`
	AgentQuery         *AgentQueryInput         `json:"agent_query,omitempty"`
	AgentRef           *AgentRefInput           `json:"agent_ref,omitempty"`
	Workspace          *workspace.Input         `json:"workspace,omitempty"`
	Operation          string                   `json:"operation"`
	Session            *SessionInput            `json:"session,omitempty"`
	SessionGet         *SessionRefInput         `json:"session_get,omitempty"`
	Log                *LogInput                `json:"log,omitempty"`
	Capture            *CaptureInput            `json:"capture,omitempty"`
	Search             *SearchInput             `json:"search,omitempty"`
	Recent             *RecentInput             `json:"recent,omitempty"`
	ID                 *IDInput                 `json:"id,omitempty"`
	Update             *UpdateInput             `json:"update,omitempty"`
}
type Result struct {
	Sessions  []Session         `json:"sessions,omitempty"`
	Review    *ReviewResult     `json:"review,omitempty"`
	Health    *Health           `json:"health,omitempty"`
	Stats     *Stats            `json:"stats,omitempty"`
	UI        *UIResult         `json:"ui,omitempty"`
	Since     string            `json:"since,omitempty"` // verified recent-store bounds
	Until     string            `json:"until,omitempty"`
	Workspace *workspace.Result `json:"workspace,omitempty"`
	Session   *Session          `json:"session,omitempty"`
	Entry     *Entry            `json:"entry,omitempty"`
	Entries   []Entry           `json:"entries,omitempty"`
	Agent     *AgentRecord      `json:"agent,omitempty"`
	Agents    []AgentRecord     `json:"agents,omitempty"`
	Deleted   bool              `json:"deleted,omitempty"`
	Outcome   string            `json:"outcome,omitempty"` // capture: created, updated, merged, unchanged, locked or duplicate-candidate
	DryRun    bool              `json:"dry_run,omitempty"` // the write was only simulated
	Truncated bool              `json:"truncated,omitempty"`
	// Candidates are the existing records a capture resembles by meaning (see CaptureInput.MergeAt), best first.
	Candidates []Candidate `json:"candidates,omitempty"`
}
type Repository interface {
	Execute(context.Context, string, Request) (Result, error)
}
type Service struct{ Store Repository }

func (s Service) Execute(ctx context.Context, owner string, r Request) (Result, error) {
	if strings.TrimSpace(owner) == "" || len(owner) > 512 {
		return Result{}, fmt.Errorf("%w: owner required", ErrInvalid)
	}
	if err := r.Validate(); err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if r.Review != nil {
		return s.review(ctx, owner, *r.Review)
	}
	out, err := s.Store.Execute(ctx, owner, r)
	if err != nil {
		return out, err
	}
	// Re-apply the filters here too: a remote data API older than the filters would ignore them and return
	// unfiltered records.
	if r.Operation == "search" || r.Operation == "recall" {
		if r.Search != nil {
			out.keep(r.Search.Filter())
			out.LimitTokens(r.Search.MaxTokens)
		}
	} else if r.Operation == "recent" && r.Recent != nil {
		out.keep(r.Recent.Filter())
		out.LimitTokens(r.Recent.MaxTokens)
	}
	if (r.Operation == "log" && r.Log != nil && r.Log.DryRun) || (r.Operation == "capture" && r.Capture != nil && r.Capture.DryRun) {
		// A server older than dry_run would ignore the flag and have written the record.
		if out.Outcome == "" || !out.DryRun {
			return Result{}, fmt.Errorf("%w: the memory server does not support dry_run; the record may have been written", ErrUnavailable)
		}
	}
	return out, nil
}

var assistantRE = regexp.MustCompile(`(?i)^(codex|claude|cursor|chatgpt|other)(?:[- ][a-z0-9_.-]{1,40})?$`)
var sessionRefRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}-[0-9a-f]{16}$`)
var secrets = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----`),
	regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`),
	// A key may be quoted (JSON, YAML) and the value may open with a quote: "api_key": "...".
	regexp.MustCompile(`(?i)\b(?:password|secret|api[_-]?key|access[_-]?token)["']?\s*[:=]\s*["']?[^\s,;"']{8,}`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{20,}`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`),
}

func text(v *string, required bool) error {
	if v == nil {
		return nil
	}
	*v = strings.TrimSpace(*v)
	if !utf8.ValidString(*v) || strings.ContainsRune(*v, 0) {
		return fmt.Errorf("%w: text must be valid UTF-8 without NUL bytes", ErrInvalid)
	}
	if required && *v == "" {
		return fmt.Errorf("%w: summary is required", ErrInvalid)
	}
	if utf8.RuneCountInString(*v) > 8000 {
		return fmt.Errorf("%w: text exceeds 8000 characters", ErrInvalid)
	}
	for _, p := range secrets {
		if p.MatchString(*v) {
			return fmt.Errorf("%w: remove credentials before saving", ErrInvalid)
		}
	}
	return nil
}

// taskNameLimit keeps task names short enough for the health panel row.
// The CLI truncates to the same limit in runes.
const taskNameLimit = 60

// MaxEmbeddingDims bounds a caller-supplied vector. Common models use 384 to 3072 dimensions.
const MaxEmbeddingDims = 4096

func embedding(v []float32) error {
	if len(v) > MaxEmbeddingDims {
		return fmt.Errorf("%w: an embedding has at most %d dimensions", ErrInvalid, MaxEmbeddingDims)
	}
	for _, x := range v {
		if x != x || x > 1e30 || x < -1e30 { // NaN or out of range
			return fmt.Errorf("%w: an embedding holds only finite numbers", ErrInvalid)
		}
	}
	return nil
}

func entryType(v *string) error { return enum("entry_type", v, EntryTypes) }
func sessionRef(v *string) error {
	if v == nil {
		return nil
	}
	if !sessionRefRE.MatchString(*v) {
		return fmt.Errorf("%w: invalid session_ref", ErrInvalid)
	}
	return nil
}

var agentSessionIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

func agentSessionID(v *string) error {
	if v != nil && !agentSessionIDRE.MatchString(*v) {
		return fmt.Errorf("%w: invalid agent_session_id", ErrInvalid)
	}
	return nil
}
func stamp(v string) error {
	if v == "" {
		return nil
	}
	_, e := time.Parse(time.RFC3339, v)
	if e != nil {
		return fmt.Errorf("%w: timestamp requires RFC3339 with timezone offset", ErrInvalid)
	}
	return nil
}
func id(v string) error {
	if _, e := uuid.Parse(v); e != nil {
		return fmt.Errorf("%w: invalid entry_id", ErrInvalid)
	}
	return nil
}
func limit(v *int, max int) {
	if *v == 0 {
		*v = 20
	}
	if *v < 1 {
		*v = 1
	}
	if *v > max {
		*v = max
	}
}
func (r *Request) Validate() error {
	n := 0
	for _, b := range []bool{r.SessionPage != nil, r.Review != nil, r.Diagnostics != nil, r.UI != nil, r.Workspace != nil, r.Log != nil, r.Capture != nil, r.Search != nil, r.Recent != nil, r.ID != nil, r.Update != nil, r.Session != nil, r.SessionGet != nil, r.OptimizationSave != nil, r.OptimizationQuery != nil, r.OptimizationDecide != nil, r.AgentSave != nil, r.AgentQuery != nil, r.AgentRef != nil} {
		if b {
			n++
		}
	}
	if n != 1 {
		return fmt.Errorf("%w: provide exactly one operation input", ErrInvalid)
	}
	if r.Operation == "sessions" && r.SessionPage != nil {
		if r.SessionPage.After != "" && !sessionRefRE.MatchString(r.SessionPage.After) {
			return ErrInvalid
		}
		return nil
	}
	if r.Review != nil && r.Operation == "review" {
		v := r.Review
		if v.Query != nil && v.EntryID == "" && v.Locked == nil && v.Forget == nil || v.Forget != nil && v.EntryID == "" && v.Locked == nil && v.Query == nil || v.EntryID != "" && v.Forget == nil && v.Query == nil {
			return nil
		}
		return ErrInvalid
	}
	if r.Diagnostics != nil && (r.Operation == "stats" || r.Operation == "verify") {
		return nil
	}
	if r.Operation == "ui_state" && r.UI != nil {
		return r.UI.Validate()
	}
	if r.Operation == "agent_save" && r.AgentSave != nil {
		return r.AgentSave.Validate()
	}
	if r.Operation == "agent_list" && r.AgentQuery != nil {
		return r.AgentQuery.Validate()
	}
	if r.Operation == "agent_delete" && r.AgentRef != nil {
		return r.AgentRef.Validate()
	}
	if r.Operation == "optimization_save" && r.OptimizationSave != nil {
		return r.OptimizationSave.Validate()
	}
	if r.Operation == "optimization_list" && r.OptimizationQuery != nil {
		return r.OptimizationQuery.Validate()
	}
	if r.Operation == "optimization_decide" && r.OptimizationDecide != nil {
		return r.OptimizationDecide.Validate()
	}
	if r.Workspace != nil {
		if r.Operation != "workspace" {
			return fmt.Errorf("%w: mismatched workspace input", ErrInvalid)
		}
		if err := r.Workspace.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		v := r.Workspace
		if v.SessionRef != "" {
			if err := sessionRef(&v.SessionRef); err != nil {
				return err
			}
		}
		texts := []string{v.Name, v.Principal, v.Repository, v.Agent, v.SessionRef, v.Branch, v.Checkpoint, v.NextStep, v.Revision, v.Artifact, v.Lesson, v.AppliesWhen, v.Limitations, v.Query}
		texts = append(texts, v.Criteria...)
		texts = append(texts, v.Steps...)
		for _, e := range v.Evidence {
			texts = append(texts, e.Check, e.Source, e.Revision)
		}
		for _, s := range texts {
			if err := text(&s, false); err != nil {
				return err
			}
		}
		return nil
	}
	checks := []error{}
	switch r.Operation {
	case "log":
		v := r.Log
		if v == nil {
			break
		}
		if v.EntryType == "" {
			v.EntryType = "work"
		}
		if v.EntryType == "task" {
			return fmt.Errorf("%w: save tasks through cully_session, not cully_log", ErrInvalid)
		}
		if v.EntryType == "optimization" {
			return fmt.Errorf("%w: save workflow patterns through cully_optimization_save", ErrInvalid)
		}
		v.Assistant = strings.ToLower(strings.TrimSpace(v.Assistant))
		if !assistantRE.MatchString(v.Assistant) {
			return fmt.Errorf("%w: invalid assistant", ErrInvalid)
		}
		checks = append(checks, text(&v.Summary, true), entryType(&v.EntryType), sessionRef(v.SessionRef), agentSessionID(v.AgentSessionID), stamp(v.OccurredAt), embedding(v.Embedding), validateEmbeddingModel(v))
		for _, p := range []*string{v.Approach, v.Outcome, v.Issue, v.Learning, v.NextSteps} {
			checks = append(checks, text(p, false))
		}
		checks = append(checks, validateQuality(v)...)
	case "capture":
		c := r.Capture
		if c == nil {
			break
		}
		v := &c.LogInput
		v.Project = c.Project
		if v.EntryType == "" {
			v.EntryType = "reference"
		}
		if v.EntryType == "task" || v.EntryType == "optimization" {
			return fmt.Errorf("%w: capture cannot write %s records", ErrInvalid, v.EntryType)
		}
		v.Key = strings.TrimSpace(v.Key)
		if v.Key == "" {
			return fmt.Errorf("%w: capture requires a key", ErrInvalid)
		}
		v.Assistant = strings.ToLower(strings.TrimSpace(v.Assistant))
		if !assistantRE.MatchString(v.Assistant) {
			return fmt.Errorf("%w: invalid assistant", ErrInvalid)
		}
		checks = append(checks, text(&v.Summary, true), entryType(&v.EntryType), sessionRef(v.SessionRef), agentSessionID(v.AgentSessionID), stamp(v.OccurredAt), embedding(v.Embedding), text(&c.Fingerprint, false), validateEmbeddingModel(v), validateDedupe(c))
		for _, p := range []*string{v.Approach, v.Outcome, v.Issue, v.Learning, v.NextSteps} {
			checks = append(checks, text(p, false))
		}
		checks = append(checks, validateQuality(v)...)
	case "search", "recall":
		v := r.Search
		if v == nil {
			break
		}
		limit(&v.Limit, 50)
		checks = append(checks, text(&v.Query, false), entryType(v.EntryType), sessionRef(v.SessionRef), stamp(v.Since), embedding(v.Embedding))
		checks = append(checks, validateFilters(&v.Kind, &v.Area, &v.Project, &v.Status, &v.MaxTokens)...)
		if v.Query == "" {
			return fmt.Errorf("%w: provide query text", ErrInvalid)
		}
		if r.Operation == "recall" && v.Query == "" {
			return fmt.Errorf("%w: recall requires query text", ErrInvalid)
		}
	case "recent":
		v := r.Recent
		if v == nil {
			break
		}
		limit(&v.Limit, 50)
		checks = append(checks, entryType(v.EntryType), sessionRef(v.SessionRef), stamp(v.Since), stamp(v.Until))
		checks = append(checks, validateFilters(&v.Kind, &v.Area, &v.Project, &v.Status, &v.MaxTokens)...)
		if v.Since != "" && v.Until != "" {
			since, e1 := time.Parse(time.RFC3339, v.Since)
			until, e2 := time.Parse(time.RFC3339, v.Until)
			if e1 == nil && e2 == nil && !since.Before(until) {
				return fmt.Errorf("%w: since must precede until", ErrInvalid)
			}
		}
	case "get", "delete":
		if r.ID == nil {
			break
		}
		checks = append(checks, id(r.ID.EntryID))
	case "update":
		v := r.Update
		if v == nil {
			break
		}
		checks = append(checks, id(v.EntryID), text(v.Summary, true))
		changed := v.Summary != nil
		for _, p := range []*string{v.Approach, v.Outcome, v.Issue, v.Learning, v.NextSteps} {
			checks = append(checks, text(p, false))
			changed = changed || p != nil
		}
		if !changed {
			return fmt.Errorf("%w: provide a field to update", ErrInvalid)
		}
	case "session":
		v := r.Session
		if v == nil {
			break
		}
		v.Assistant = strings.ToLower(strings.TrimSpace(v.Assistant))
		if !assistantRE.MatchString(v.Assistant) {
			return fmt.Errorf("%w: invalid assistant", ErrInvalid)
		}
		checks = append(checks, sessionRef(&v.SessionRef), agentSessionID(v.AgentSessionID), text(v.Branch, false), text(v.Task, false))
		if v.Task != nil && utf8.RuneCountInString(*v.Task) > taskNameLimit {
			return fmt.Errorf("%w: task exceeds 60 characters", ErrInvalid)
		}
		if v.ClearTask != nil && *v.ClearTask && v.Task != nil && *v.Task != "" {
			return fmt.Errorf("%w: task and clear_task are mutually exclusive", ErrInvalid)
		}
		if v.Branch != nil && utf8.RuneCountInString(*v.Branch) > 200 {
			return fmt.Errorf("%w: branch exceeds 200 characters", ErrInvalid)
		}
	case "session_get":
		if r.SessionGet == nil {
			break
		}
		checks = append(checks, sessionRef(&r.SessionGet.SessionRef))
	default:
		return fmt.Errorf("%w: unknown operation", ErrInvalid)
	}
	valid := (r.Operation == "log" && r.Log != nil) || (r.Operation == "capture" && r.Capture != nil) || ((r.Operation == "search" || r.Operation == "recall") && r.Search != nil) || (r.Operation == "recent" && r.Recent != nil) || ((r.Operation == "get" || r.Operation == "delete") && r.ID != nil) || (r.Operation == "update" && r.Update != nil) || (r.Operation == "session" && r.Session != nil) || (r.Operation == "session_get" && r.SessionGet != nil)
	if !valid {
		return fmt.Errorf("%w: mismatched operation input", ErrInvalid)
	}
	for _, e := range checks {
		if e != nil {
			return e
		}
	}
	return nil
}
