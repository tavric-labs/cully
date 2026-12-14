package cully

import "time"

// Teammates are advisory, read-only personas that run on the existing advisor
// worker adapters (claude print mode, codex exec, cursor-agent). Definitions
// are user-level, under cullyDir()/team, never in a project directory.

const (
	teamMaxTeammates  = 8
	teamMaxName       = 24
	teamMaxResp       = 500
	teamOverallLimit  = 12 // overall cap: model requests per rolling hour, all teammates
	teamDefaultLimit  = 4  // per-teammate requests per rolling hour
	teamDefaultCool   = 5 * time.Minute
	teamMaxReplyChars = 1200
)

// teamEvents are the bounded session signals a teammate may watch.
var teamEvents = []string{"task", "edit", "verify", "stop", "release", "error"}

// teamMemoryScopes: "none" reads no memory; "task" recalls through the
// owner-scoped cully_context for the accepted task only.
var teamMemoryScopes = []string{"none", "task"}

// Teammate is one saved definition. Name is the lowercase @handle.
type Teammate struct {
	Name           string    `json:"name"`
	Role           string    `json:"role"`
	Responsibility string    `json:"responsibility"` // the user's plain words
	Goal           string    `json:"goal"`
	Watches        []string  `json:"watches"` // subset of teamEvents
	Memory         string    `json:"memory"`  // one of teamMemoryScopes
	Agent          string    `json:"agent,omitempty"`
	Voice          string    `json:"voice,omitempty"` // "" = text only
	Paused         bool      `json:"paused"`
	BuiltIn        bool      `json:"built_in,omitempty"`
	HourLimit      int       `json:"hour_limit"`
	CooldownSecs   int       `json:"cooldown_secs"`
	Created        time.Time `json:"created"`
	Updated        time.Time `json:"updated"`
}

// TeamReply is one teammate's answer. Declined means the question was outside
// its scope; Owner then names the teammate who owns it, if known.
type TeamReply struct {
	Teammate string `json:"teammate"`
	Text     string `json:"text"`
	Declined bool   `json:"declined,omitempty"`
	Owner    string `json:"owner,omitempty"`
	Error    string `json:"error,omitempty"`   // category only, never stderr
	Skipped  string `json:"skipped,omitempty"` // budget/cooldown/paused reason
}

// TeamDiscussion groups replies to one question and the disagreements found
// between them, so the UI can show who said what side by side.
type TeamDiscussion struct {
	Question      string         `json:"question"`
	Replies       []TeamReply    `json:"replies"`
	Disagreements []TeamConflict `json:"disagreements,omitempty"`
}

// TeamConflict lists teammates whose replies took different positions.
type TeamConflict struct {
	Topic string   `json:"topic"`
	Names []string `json:"names"`
}
