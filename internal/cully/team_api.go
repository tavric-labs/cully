package cully

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Teammate REST endpoints for the browser UI. Definitions live under
// cullyDir()/team (team_store.go). Chat saves nothing; only POST
// /api/team/history writes to owner-scoped memory, on explicit request.

const teamChatTimeout = 5 * time.Minute

// teamRunnerFor builds the runner for a chat. A variable so tests can fake the model.
var teamRunnerFor = func(cwd string) teamRunner { return newTeamRunner(cwd, admitTeamRequestFor) }

func (s *uiServer) teamRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/team", s.api(s.teamGet))
	mux.Handle("POST /api/team", s.api(s.teamPost))
	mux.Handle("POST /api/team/chat", s.api(s.teamChat))
	mux.Handle("POST /api/team/history", s.api(s.teamHistory))
	mux.Handle("PATCH /api/team/{name}", s.api(s.teamPatch))
	mux.Handle("DELETE /api/team/{name}", s.api(s.teamDelete))
	mux.Handle("POST /api/team/{name}/pause", s.api(s.teamPause))
}

func teamFind(roster []Teammate, name string) (Teammate, bool) {
	name = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	for _, t := range roster {
		if t.Name == name {
			return t, true
		}
	}
	return Teammate{}, false
}

func (s *uiServer) teamGet(w http.ResponseWriter, r *http.Request) {
	roster, err := loadTeam()
	if err != nil {
		uiError(w, http.StatusInternalServerError, "could not read the team")
		return
	}
	if roster == nil {
		roster = []Teammate{}
	}
	uiJSON(w, http.StatusOK, map[string]any{"teammates": roster, "overall_limit": teamOverallLimit})
}

func (s *uiServer) teamPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name           string    `json:"name"`
		Responsibility string    `json:"responsibility"`
		Preview        bool      `json:"preview"`
		Teammate       *Teammate `json:"teammate"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if body.Teammate == nil {
		if !body.Preview {
			uiError(w, http.StatusBadRequest, "send preview:true with a name and responsibility, or a teammate to save")
			return
		}
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(body.Name), "@"))
		resp := strings.TrimSpace(body.Responsibility)
		if name == "" || resp == "" {
			uiError(w, http.StatusBadRequest, "a name and a responsibility are required")
			return
		}
		uiJSON(w, http.StatusOK, map[string]any{"draft": draftTeammate(name, resp)})
		return
	}
	t := *body.Teammate
	t.Name = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t.Name), "@"))
	t.BuiltIn = false // a saved definition from the page is never a built-in
	roster, err := loadTeam()
	if err != nil {
		uiError(w, http.StatusInternalServerError, "could not read the team")
		return
	}
	if _, exists := teamFind(roster, t.Name); exists {
		uiError(w, http.StatusConflict, "a teammate with that name exists; edit it instead")
		return
	}
	if len(roster) >= teamMaxTeammates {
		uiError(w, http.StatusBadRequest, fmt.Sprintf("the team is limited to %d teammates", teamMaxTeammates))
		return
	}
	t.Created, t.Updated = time.Time{}, time.Time{}
	if err := validateTeammate(&t); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := saveTeammate(t); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusCreated, map[string]any{"teammate": teamSaved(t)})
}

// teamSaved returns the stored copy (with timestamps the store set), else t.
func teamSaved(t Teammate) Teammate {
	if roster, err := loadTeam(); err == nil {
		if got, ok := teamFind(roster, t.Name); ok {
			return got
		}
	}
	return t
}

func (s *uiServer) teamPatch(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Role           *string   `json:"role"`
		Responsibility *string   `json:"responsibility"`
		Goal           *string   `json:"goal"`
		Watches        *[]string `json:"watches"`
		Memory         *string   `json:"memory"`
		Agent          *string   `json:"agent"`
		Voice          *string   `json:"voice"`
		HourLimit      *int      `json:"hour_limit"`
		CooldownSecs   *int      `json:"cooldown_secs"`
	}
	if !uiDecode(w, r, &p) {
		return
	}
	roster, err := loadTeam()
	if err != nil {
		uiError(w, http.StatusInternalServerError, "could not read the team")
		return
	}
	t, ok := teamFind(roster, r.PathValue("name"))
	if !ok {
		uiError(w, http.StatusNotFound, "no such teammate")
		return
	}
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = strings.TrimSpace(*src)
		}
	}
	set(&t.Role, p.Role)
	set(&t.Responsibility, p.Responsibility)
	set(&t.Goal, p.Goal)
	set(&t.Memory, p.Memory)
	set(&t.Agent, p.Agent)
	set(&t.Voice, p.Voice)
	if p.Watches != nil {
		t.Watches = *p.Watches
	}
	if p.HourLimit != nil {
		t.HourLimit = *p.HourLimit
	}
	if p.CooldownSecs != nil {
		t.CooldownSecs = *p.CooldownSecs
	}
	if err := validateTeammate(&t); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := saveTeammate(t); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, map[string]any{"teammate": teamSaved(t)})
}

func (s *uiServer) teamDelete(w http.ResponseWriter, r *http.Request) {
	roster, err := loadTeam()
	if err != nil {
		uiError(w, http.StatusInternalServerError, "could not read the team")
		return
	}
	t, ok := teamFind(roster, r.PathValue("name"))
	if !ok {
		uiError(w, http.StatusNotFound, "no such teammate")
		return
	}
	if t.BuiltIn {
		uiError(w, http.StatusBadRequest, "built-in teammates cannot be removed; pause them instead")
		return
	}
	if err := removeTeammate(t.Name); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *uiServer) teamPause(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Paused *bool `json:"paused"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if body.Paused == nil {
		uiError(w, http.StatusBadRequest, "paused must be true or false")
		return
	}
	roster, err := loadTeam()
	if err != nil {
		uiError(w, http.StatusInternalServerError, "could not read the team")
		return
	}
	t, ok := teamFind(roster, r.PathValue("name"))
	if !ok {
		uiError(w, http.StatusNotFound, "no such teammate")
		return
	}
	if err := setTeammatePaused(t.Name, *body.Paused); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, map[string]any{"teammate": teamSaved(t)})
}

// teamSignals describes the session for teammates from bounded facts only:
// the accepted task's title and counts. Never prompts, replies or transcripts.
func (a *uiAgent) teamSignals() string {
	s := a.summary()
	var b strings.Builder
	fmt.Fprintf(&b, "Task: %s\n", uiClip(a.title, 200))
	fmt.Fprintf(&b, "Files changed: %d\n", s.FileCount)
	fmt.Fprintf(&b, "Checks: %d passed, %d failed, last result: %s; edits since the last check: %d\n", s.Checks.Passed, s.Checks.Failed, uiClip(s.Checks.Last, 80), s.EditsSinceCheck)
	fmt.Fprintf(&b, "Repeated failing commands: %d\n", s.Loops)
	return b.String()
}

func (s *uiServer) teamChat(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Question string `json:"question"`
		Session  string `json:"session"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	q := strings.TrimSpace(body.Question)
	if q == "" {
		uiError(w, http.StatusBadRequest, "ask a question")
		return
	}
	if len([]rune(q)) > uiMaxPromptRunes {
		uiError(w, http.StatusBadRequest, "message is too long")
		return
	}
	roster, err := loadTeam()
	if err != nil {
		uiError(w, http.StatusInternalServerError, "could not read the team")
		return
	}
	if len(roster) == 0 {
		uiError(w, http.StatusBadRequest, "the team is empty")
		return
	}
	cwd, signals := s.m.syncCwd(), ""
	if body.Session != "" {
		a, ok := s.m.get(body.Session)
		if !ok {
			uiError(w, http.StatusNotFound, "no such session")
			return
		}
		cwd, signals = a.repo, a.teamSignals()
	}
	names, rest := parseMentions(q, roster)
	audience, question := roster, q
	if len(names) > 0 {
		audience = audience[:0:0]
		for _, n := range names {
			if t, ok := teamFind(roster, n); ok {
				audience = append(audience, t)
			}
		}
		if strings.TrimSpace(rest) != "" {
			question = strings.TrimSpace(rest)
		}
	}
	if len(audience) == 0 {
		uiError(w, http.StatusBadRequest, "no such teammate")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), teamChatTimeout)
	defer cancel()
	d := routeTeam(ctx, audience, question, signals, teamRunnerFor(cwd))
	if d.Replies == nil {
		d.Replies = []TeamReply{}
	}
	uiJSON(w, http.StatusOK, d)
}

func (s *uiServer) teamHistory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Discussion TeamDiscussion `json:"discussion"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if err := s.m.teamSaveHistory(body.Discussion); err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "not connected") {
			code = http.StatusConflict
		}
		uiError(w, code, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, map[string]bool{"saved": true})
}
