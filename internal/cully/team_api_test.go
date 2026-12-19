package cully

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type teamAPIEnv struct {
	url   string
	state string
	mu    sync.Mutex
	asked []string // what the fake runner was asked
	saved []string // cully_log arguments
}

func newTeamAPIEnv(t *testing.T) *teamAPIEnv {
	t.Helper()
	state := t.TempDir()
	t.Setenv("CULLY_STATE_DIR", state)
	t.Setenv("CULLY_MEMORY", "mcp")
	srv, _, _ := uiTestServer(t, false)
	e := &teamAPIEnv{url: srv.URL, state: state}
	oldRunner, oldCall := teamRunnerFor, uiCullyToolCall
	teamRunnerFor = func(string) teamRunner {
		return func(ctx context.Context, tm Teammate, q, sig string) TeamReply {
			e.mu.Lock()
			e.asked = append(e.asked, tm.Name+"|"+q+"|"+sig)
			e.mu.Unlock()
			return TeamReply{Teammate: tm.Name, Text: "fake answer from " + tm.Name}
		}
	}
	uiCullyToolCall = func(_ *uiManager, cwd, tool, args string) error {
		e.mu.Lock()
		e.saved = append(e.saved, tool+" "+args)
		e.mu.Unlock()
		return nil
	}
	t.Cleanup(func() { teamRunnerFor, uiCullyToolCall = oldRunner, oldCall })
	return e
}

func (e *teamAPIEnv) do(t *testing.T, method, path string, body any, out any) int {
	t.Helper()
	res := uiDo(t, method, e.url+path, body, uiAuthed)
	if out != nil && res.StatusCode != http.StatusNoContent {
		_ = json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func TestTeamAPICRUD(t *testing.T) {
	e := newTeamAPIEnv(t)
	before := map[string]bool{}
	_ = filepath.WalkDir(e.state, func(p string, d fs.DirEntry, err error) error { before[p] = true; return nil })

	var list struct {
		Teammates    []Teammate `json:"teammates"`
		OverallLimit int        `json:"overall_limit"`
	}
	if c := e.do(t, "GET", "/api/team", nil, &list); c != 200 || len(list.Teammates) < 2 || list.OverallLimit != teamOverallLimit {
		t.Fatalf("list: %d %+v", c, list)
	}
	var draft struct{ Draft Teammate }
	if c := e.do(t, "POST", "/api/team", map[string]any{"name": "pm", "responsibility": "plan the scope", "preview": true}, &draft); c != 200 || draft.Draft.Name != "pm" {
		t.Fatalf("preview: %d %+v", c, draft)
	}
	if roster, _ := loadTeam(); len(roster) != 2 {
		t.Fatal("preview must not save")
	}
	if c := e.do(t, "POST", "/api/team", map[string]any{"teammate": draft.Draft}, nil); c != 201 {
		t.Fatalf("save: %d", c)
	}
	if c := e.do(t, "POST", "/api/team", map[string]any{"teammate": draft.Draft}, nil); c != 409 {
		t.Fatalf("duplicate: %d", c)
	}
	bad := draft.Draft
	bad.Name, bad.Memory = "bad", "everything"
	if c := e.do(t, "POST", "/api/team", map[string]any{"teammate": bad}, nil); c != 400 {
		t.Fatalf("invalid: %d", c)
	}
	var patched struct{ Teammate Teammate }
	if c := e.do(t, "PATCH", "/api/team/pm", map[string]any{"goal": "keep scope small"}, &patched); c != 200 || patched.Teammate.Goal != "keep scope small" || patched.Teammate.Responsibility != "plan the scope" {
		t.Fatalf("patch: %d %+v", c, patched)
	}
	if c := e.do(t, "PATCH", "/api/team/nobody", map[string]any{"goal": "x"}, nil); c != 404 {
		t.Fatalf("patch missing: %d", c)
	}
	if c := e.do(t, "POST", "/api/team/pm/pause", map[string]any{"paused": true}, nil); c != 200 {
		t.Fatalf("pause: %d", c)
	}
	if roster, _ := loadTeam(); !func() bool { x, _ := teamFind(roster, "pm"); return x.Paused }() {
		t.Fatal("pause not stored")
	}
	if c := e.do(t, "POST", "/api/team/pm/pause", map[string]any{}, nil); c != 400 {
		t.Fatalf("pause without value: %d", c)
	}
	if c := e.do(t, "DELETE", "/api/team/reviewer", nil, nil); c != 400 {
		t.Fatalf("built-in removal: %d", c)
	}
	if c := e.do(t, "DELETE", "/api/team/pm", nil, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}
	if c := e.do(t, "DELETE", "/api/team/pm", nil, nil); c != 404 {
		t.Fatalf("delete again: %d", c)
	}
	_ = filepath.WalkDir(e.state, func(p string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(e.state, p)
		if !before[p] && rel != "team" && !strings.HasPrefix(rel, "team"+string(filepath.Separator)) {
			t.Errorf("written outside team dir: %s", rel)
		}
		return nil
	})
}

func TestTeamAPIChatSavesNothingAndRoutesMentions(t *testing.T) {
	e := newTeamAPIEnv(t)
	var d TeamDiscussion
	if c := e.do(t, "POST", "/api/team/chat", map[string]any{"question": "@reviewer is this safe?"}, &d); c != 200 {
		t.Fatalf("chat: %d", c)
	}
	e.mu.Lock()
	asked := append([]string(nil), e.asked...)
	e.mu.Unlock()
	if len(asked) != 1 || !strings.HasPrefix(asked[0], "reviewer|") {
		t.Fatalf("mention should reach only reviewer: %v", asked)
	}
	e.mu.Lock()
	e.asked = nil
	e.mu.Unlock()
	if c := e.do(t, "POST", "/api/team/chat", map[string]any{"question": "should we ship?"}, &d); c != 200 || len(d.Replies) < 2 {
		t.Fatalf("discussion: %d %+v", c, d)
	}
	if c := e.do(t, "POST", "/api/team/chat", map[string]any{"question": "  "}, nil); c != 400 {
		t.Fatalf("empty question: %d", c)
	}
	if c := e.do(t, "POST", "/api/team/chat", map[string]any{"question": "hi", "session": "nope"}, nil); c != 404 {
		t.Fatalf("unknown session: %d", c)
	}
	if len(e.saved) != 0 {
		t.Fatalf("chat must not save memory: %v", e.saved)
	}
}

func TestTeamAPIChatSignalsAreBounded(t *testing.T) {
	e := newTeamAPIEnv(t)
	srv, m, repo := uiTestServer(t, false)
	e.url = srv.URL
	r := uiDo(t, "POST", srv.URL+"/api/agents", map[string]any{"repo": repo, "title": "Fix login", "prompt": "SECRET-RAW-PROMPT do things"}, uiAuthed)
	var v uiAgentView
	_ = json.NewDecoder(r.Body).Decode(&v)
	if v.ID == "" {
		t.Skip("could not start a task")
	}
	_ = m
	if c := e.do(t, "POST", "/api/team/chat", map[string]any{"question": "@security look", "session": v.ID}, nil); c != 200 {
		t.Fatalf("chat: %d", c)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.asked) != 1 || !strings.Contains(e.asked[0], "Task: Fix login") || strings.Contains(e.asked[0], "SECRET-RAW-PROMPT") {
		t.Fatalf("signals: %v", e.asked)
	}
}

func TestTeamAPIHistorySavesOnlyOnRequest(t *testing.T) {
	e := newTeamAPIEnv(t)
	long := strings.Repeat("word ", 400)
	disc := TeamDiscussion{Question: "ship it?", Replies: []TeamReply{
		{Teammate: "reviewer", Text: long},
		{Teammate: "security", Text: "no, tokens leak"},
	}, Disagreements: []TeamConflict{{Topic: "shipping", Names: []string{"reviewer", "security"}}}}
	if c := e.do(t, "POST", "/api/team/history", map[string]any{"discussion": disc}, nil); c != 200 {
		t.Fatalf("history: %d", c)
	}
	if len(e.saved) != 1 || !strings.HasPrefix(e.saved[0], "cully_log ") {
		t.Fatalf("saved: %v", e.saved)
	}
	s := e.saved[0]
	for _, want := range []string{"ship it?", "@security", "Disagreement: shipping"} {
		if !strings.Contains(s, want) {
			t.Errorf("summary missing %q: %s", want, s)
		}
	}
	if strings.Contains(s, long) || len(s) > 4000 {
		t.Errorf("summary is not concise: %d bytes", len(s))
	}
	if c := e.do(t, "POST", "/api/team/history", map[string]any{"discussion": TeamDiscussion{}}, nil); c != 400 {
		t.Fatalf("empty: %d", c)
	}
	t.Setenv("CULLY_MEMORY", "local")
	if c := e.do(t, "POST", "/api/team/history", map[string]any{"discussion": disc}, nil); c != 409 || len(e.saved) != 1 {
		t.Fatalf("local mode must not save: %d %v", c, e.saved)
	}
}

func TestTeamAPIRequiresOwnerSignIn(t *testing.T) {
	e := newTeamAPIEnv(t)
	for _, rq := range [][2]string{{"GET", "/api/team"}, {"POST", "/api/team"}, {"POST", "/api/team/chat"}, {"POST", "/api/team/history"}, {"PATCH", "/api/team/reviewer"}, {"DELETE", "/api/team/x"}, {"POST", "/api/team/reviewer/pause"}} {
		if res := uiDo(t, rq[0], e.url+rq[1], map[string]any{}, nil); res.StatusCode != 401 {
			t.Errorf("%s %s without sign-in: %d", rq[0], rq[1], res.StatusCode)
		}
		noHdr := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+uiTestToken) }
		if rq[0] != "GET" {
			if res := uiDo(t, rq[0], e.url+rq[1], map[string]any{}, noHdr); res.StatusCode != 403 {
				t.Errorf("%s %s without UI header: %d", rq[0], rq[1], res.StatusCode)
			}
		}
	}
	if len(e.saved) != 0 {
		t.Fatalf("unauthenticated calls saved memory: %v", e.saved)
	}
}
