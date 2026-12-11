package cully

import (
	"net/http"
)

// HTTP skin over memory backfill and copy-memory. Every route goes through s.api: the UI token, and for a POST
// the X-Cully-UI header. A run and a copy need "confirm": true in the body, so nothing is written by a stray call;
// the dry runs write nothing.

func (s *uiServer) backfillRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/memory-backfill", s.api(s.backfillGet))
	mux.Handle("POST /api/memory-backfill/dry-run", s.api(s.backfillDryRun))
	mux.Handle("POST /api/memory-backfill/run", s.api(s.backfillRunH))
	mux.Handle("POST /api/memory-backfill/stop", s.api(s.backfillStopH))
	mux.Handle("GET /api/memory-copy", s.api(s.copyGet))
	mux.Handle("POST /api/memory-copy", s.api(s.copyPost))
	mux.Handle("POST /api/memory-copy/stop", s.api(s.copyStopH))
}

func (s *uiServer) backfillGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, map[string]any{
		"state":      s.m.backfillRT().snapshot(),
		"defaultCap": uiBackfillDefaultCap,
		"paused":     uiCaptureSettingsGet().Mode == uiCapturePaused,
		"hosted":     embeddedMemory() == nil,
	})
}

type backfillBody struct {
	Cap     int  `json:"cap"`
	Confirm bool `json:"confirm"`
}

func (s *uiServer) backfillDryRun(w http.ResponseWriter, r *http.Request) {
	var body backfillBody
	if !uiDecode(w, r, &body) {
		return
	}
	uiJSON(w, http.StatusOK, s.m.backfillPlan(body.Cap))
}

func (s *uiServer) backfillRunH(w http.ResponseWriter, r *http.Request) {
	var body backfillBody
	if !uiDecode(w, r, &body) {
		return
	}
	if !body.Confirm {
		uiError(w, http.StatusBadRequest, "preview first, then confirm the run")
		return
	}
	if err := s.m.backfillStart(body.Cap); err != nil {
		code := http.StatusBadRequest
		if err == errBackfillBusy {
			code = http.StatusConflict
		}
		uiError(w, code, err.Error())
		return
	}
	uiJSON(w, http.StatusAccepted, s.m.backfillRT().snapshot())
}

func (s *uiServer) backfillStopH(w http.ResponseWriter, r *http.Request) {
	s.m.backfillStop()
	uiJSON(w, http.StatusOK, s.m.backfillRT().snapshot())
}

func (s *uiServer) copyGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, map[string]any{"state": s.m.copyRT().snapshot(), "hosted": embeddedMemory() == nil, "defaultCap": uiBackfillDefaultCap})
}

func (s *uiServer) copyPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Direction string `json:"direction"`
		DryRun    bool   `json:"dryRun"`
		Cap       int    `json:"cap"`
		Confirm   bool   `json:"confirm"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if !body.DryRun && !body.Confirm {
		uiError(w, http.StatusBadRequest, "copying memory needs your confirmation")
		return
	}
	if err := s.m.copyStart(body.Direction, body.DryRun, body.Cap); err != nil {
		uiError(w, http.StatusBadRequest, err.Error())
		return
	}
	uiJSON(w, http.StatusAccepted, s.m.copyRT().snapshot())
}

func (s *uiServer) copyStopH(w http.ResponseWriter, r *http.Request) {
	s.m.copyStop()
	uiJSON(w, http.StatusOK, s.m.copyRT().snapshot())
}
