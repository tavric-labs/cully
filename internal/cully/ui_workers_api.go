package cully

import (
	"net/http"
)

// The Background work API. GET /api/workers is everything the page shows; the rest change one thing each.
//
//	GET  /api/workers                 the overview: global state, the budget, every worker
//	GET  /api/workers/audit           repeated findings and rules that overlap
//	GET  /api/workers/{id}/preview    a dry run: what the worker would do now (costs nothing)
//	POST /api/workers/{id}/pause      pause one worker
//	POST /api/workers/{id}/resume     resume it, and clear a dead letter
//	POST /api/workers/{id}/run        one real run now (asks first while new work is paused)
//	POST /api/workers/pause           {"paused": bool} pause or resume background analysis only
//	PUT  /api/workers/budget          {"id": "", "tokens": n} a worker's daily budget, or the global one with no id

func (s *uiServer) workerRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/workers", s.api(s.workersGet))
	mux.Handle("GET /api/workers/audit", s.api(s.workersAudit))
	mux.Handle("GET /api/workers/{id}/preview", s.api(s.workerPreviewH))
	mux.Handle("POST /api/workers/{id}/pause", s.api(s.workerPauseH(true)))
	mux.Handle("POST /api/workers/{id}/resume", s.api(s.workerPauseH(false)))
	mux.Handle("POST /api/workers/{id}/run", s.api(s.workerRunH))
	mux.Handle("POST /api/workers/pause", s.api(s.workersPauseAll))
	mux.Handle("PUT /api/workers/budget", s.api(s.workersBudget))
}

func (s *uiServer) workersGet(w http.ResponseWriter, r *http.Request) {
	view := s.m.workers().Overview()
	view.DefaultHarness = s.m.advisorHarness(false)
	uiJSON(w, http.StatusOK, view)
}

func (s *uiServer) workersAudit(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.workerAudit())
}

func (s *uiServer) workerPreviewH(w http.ResponseWriter, r *http.Request) {
	p, err := s.m.workers().PreviewOf(r.PathValue("id"))
	if err != nil {
		uiError(w, http.StatusNotFound, err.Error())
		return
	}
	uiJSON(w, http.StatusOK, p)
}

func (s *uiServer) workerPauseH(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := s.m.workers().SetPaused(r.PathValue("id"), on); err != nil {
			uiError(w, http.StatusNotFound, err.Error())
			return
		}
		s.workersGet(w, r)
	}
}

func (s *uiServer) workerRunH(w http.ResponseWriter, r *http.Request) {
	if s.askIfPaused(w, r) {
		return
	}
	reg, id := s.m.workers(), r.PathValue("id")
	if !reg.Has(id) {
		uiError(w, http.StatusNotFound, "no such worker")
		return
	}
	for _, sp := range reg.Specs() {
		if sp.ID == id && sp.Run == nil {
			uiError(w, http.StatusBadRequest, "this worker has no run of its own; it runs when something changes")
			return
		}
	}
	// A real run can take minutes, so it starts here and the page follows it from /api/workers.
	if why := reg.Blocked(id); why == errWorkerBudget.Error() {
		uiError(w, http.StatusConflict, why)
		return
	}
	s.m.bg.Add(1)
	go func() {
		defer s.m.bg.Done()
		_, _ = reg.RunNow(id)
	}()
	uiJSON(w, http.StatusAccepted, map[string]any{"started": true})
}

func (s *uiServer) workersPauseAll(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Paused bool `json:"paused"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	s.m.workers().SetBackgroundPaused(body.Paused)
	s.workersGet(w, r)
}

func (s *uiServer) workersBudget(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		Tokens int64  `json:"tokens"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if err := s.m.workers().SetBudget(body.ID, body.Tokens); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.workersGet(w, r)
}
