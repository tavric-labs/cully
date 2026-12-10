package cully

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// The saved default belongs to this Cully installation, not to a browser or
// foreground session. Read it for each new run so the daemon sees changes too.
type defaultHarnessConfig struct {
	Harness string `json:"harness"`
}

func defaultHarness() string {
	var c defaultHarnessConfig
	uiDB().get("settings", "harness", &c)
	switch c.Harness {
	case "claude", "codex", "cursor":
		return c.Harness
	}
	return ""
}

// backgroundHarness changes execution only. The originating session keeps its
// harness identity, signals and report ownership.
func backgroundHarness(origin string) string {
	if h := defaultHarness(); h != "" {
		return h
	}
	return origin
}

func (m *uiManager) defaultTaskHarness() string {
	if h := defaultHarness(); h != "" {
		return h
	}
	// Subscription tokens only sign in Claude Code, so a server started with a
	// token file defaults to Claude until a default is chosen explicitly.
	if m.cfg.Tokens.count() > 0 {
		return "claude"
	}
	if len(m.launchAgents) == 0 && m.cfg.ClaudeBin != "" {
		return "claude"
	}
	return m.advisorHarness(false)
}

func (s *uiServer) defaultHarnessGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, map[string]any{
		"harness": defaultHarness(), "effective": s.m.defaultTaskHarness(),
		"background": s.m.advisorHarness(false),
	})
}

func (s *uiServer) defaultHarnessSet(w http.ResponseWriter, r *http.Request) {
	var c defaultHarnessConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&c); err != nil {
		uiError(w, http.StatusBadRequest, "invalid request")
		return
	}
	switch c.Harness {
	case "":
	case "claude", "codex", "cursor":
		installed := uiJudgeInstalled(c.Harness)
		if c.Harness == "claude" && s.m.cfg.ClaudeBin != "" {
			installed = true
		}
		if c.Harness == "cursor" && s.m.cfg.CursorBin != "" {
			installed = true
		}
		if c.Harness == "codex" && s.m.cfg.CodexBin != "" {
			installed = true
		}
		if !installed {
			uiError(w, http.StatusBadRequest, "the selected harness is not installed here")
			return
		}
	default:
		uiError(w, http.StatusBadRequest, "choose auto, claude, codex or cursor")
		return
	}
	if err := saveDefaultHarness(c); err != nil {
		uiError(w, http.StatusInternalServerError, "could not save the default harness")
		return
	}
	s.defaultHarnessGet(w, r)
}

func saveDefaultHarness(c defaultHarnessConfig) error {
	db := uiDB()
	if !db.ok() {
		return errors.New("Cully settings database is unavailable")
	}
	body, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = db.db.Exec(`INSERT INTO docs(ns,id,body,updated) VALUES('settings','harness',?,?) ON CONFLICT(ns,id) DO UPDATE SET body=excluded.body, updated=excluded.updated`, string(body), time.Now().UnixNano())
	return err
}
