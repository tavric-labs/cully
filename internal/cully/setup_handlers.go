package cully

import (
	"errors"
	"net/http"
)

// HTTP skin over the setup engine. Every route goes through s.api, so each one
// needs the UI token and, when it changes anything, the X-Cully-UI header.

func (s *uiServer) setupRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/setup/state", s.api(s.setupStateH))
	mux.Handle("POST /api/setup/mode", s.api(s.setupModeH))
	mux.Handle("GET /api/setup/interview", s.api(s.setupInterviewGet))
	mux.Handle("POST /api/setup/interview", s.api(s.setupInterviewPost))
	mux.Handle("POST /api/setup/interview/analyse", s.api(s.setupInterviewAnalyse))
	mux.Handle("POST /api/setup/rules/approve", s.api(s.setupRulesApprove))
	mux.Handle("POST /api/setup/rules/discard", s.api(s.setupRulesDiscard))
	mux.Handle("GET /api/setup/suggestions", s.api(s.setupSuggestionsH))
	mux.Handle("POST /api/setup/complete", s.api(s.setupCompleteH))
}

func (s *uiServer) setupStateH(w http.ResponseWriter, r *http.Request) {
	uiServeSWR(w, r, &s.m.setupCache, func() ([]byte, error) { return uiEncodeJSON(newSetupEngine(s.m).State()) })
}

func (s *uiServer) setupModeH(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode        string `json:"mode"`
		McpURL      string `json:"mcpUrl"`
		Replace     bool   `json:"replace"`
		HostedState bool   `json:"hostedState"`
		CopyState   bool   `json:"copyState"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	plan := statePlan{}
	if body.HostedState && body.Mode == "mcp" {
		plan.URL = body.McpURL
		if body.CopyState {
			plan.Copy = uiCopyToMCP
		}
	} else if body.CopyState && body.Mode == "local" && savedPlan().URL != "" {
		plan = savedPlan()
		plan.Copy = uiCopyToLocal
	} else if body.CopyState || body.HostedState {
		uiError(w, 400, "select a valid state destination first")
		return
	}
	if plan.URL != "" {
		remote, closeFn, e := openState(plan.URL)
		if e != nil {
			uiError(w, 400, e.Error())
			return
		}
		closeFn()
		if plan.Account != "" && remote.account != plan.Account {
			uiError(w, 400, "the signed-in account changed")
			return
		}
		plan.Account = remote.account
	}
	st, err := newSetupEngine(s.m).SetModeReplace(body.Mode, body.McpURL, body.Replace)
	var conflict *setupConflictError
	if errors.As(err, &conflict) {
		uiJSON(w, http.StatusConflict, map[string]any{"error": conflict.Error(), "conflicts": conflict.Conflicts})
		return
	}
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err = uiLocalDB().putStrict("bootstrap", "state", plan); err != nil {
		uiError(w, 500, "could not save state location")
		return
	}
	st.Storage = setupStorageFor(body.Mode)
	st.HostedState = plan.URL != "" && plan.Copy != uiCopyToLocal
	uiJSON(w, http.StatusOK, st)
}

func (s *uiServer) setupInterviewGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, newSetupEngine(s.m).Interview())
}

func (s *uiServer) setupInterviewPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Answers map[string]*string `json:"answers"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	p, err := newSetupEngine(s.m).Propose(body.Answers)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, map[string]any{"proposal": p})
}

func (s *uiServer) setupInterviewAnalyse(w http.ResponseWriter, r *http.Request) {
	if s.askIfPaused(w, r) {
		return
	}
	iv, err := newSetupEngine(s.m).Analyse()
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, iv)
}

func (s *uiServer) setupRulesApprove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	res, err := newSetupEngine(s.m).Approve(body.ID)
	if err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, res)
}

func (s *uiServer) setupRulesDiscard(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if err := newSetupEngine(s.m).Discard(body.ID); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *uiServer) setupSuggestionsH(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, newSetupEngine(s.m).Suggestions())
}

func (s *uiServer) setupCompleteH(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SkipRules bool `json:"skipRules"`
	}
	if r.ContentLength != 0 && !uiDecode(w, r, &body) {
		return
	}
	uiJSON(w, http.StatusOK, newSetupEngine(s.m).Complete(body.SkipRules))
}
