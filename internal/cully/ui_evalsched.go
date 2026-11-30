package cully

import (
	"encoding/json"
	"net/http"
	"time"
)

// An optional recurring eval suite. It is off until the user turns it on, and it runs the same plan as the Run
// suite button: one pass, saturated cases only sampled, the daily and per-suite budget respected. It is a worker
// ("eval-schedule") so the Background work page shows it, can pause it and can preview it without spending.

type uiEvalSchedCfg struct {
	Mode string `json:"mode"` // off (default), weekly or daily
}

type uiEvalSchedLast struct {
	At     time.Time `json:"at"`
	Result string    `json:"result,omitempty"`
}

func uiEvalSchedGet() uiEvalSchedCfg {
	c := uiEvalSchedCfg{Mode: "off"}
	uiDB().get("evalsched", "cfg", &c)
	if c.Mode != "weekly" && c.Mode != "daily" {
		c.Mode = "off"
	}
	return c
}

func uiEvalSchedEvery(mode string) time.Duration {
	switch mode {
	case "weekly":
		return 7 * 24 * time.Hour
	case "daily":
		return 24 * time.Hour
	}
	return 0
}

// evalScheduleDue reports whether the schedule would start a suite now and why not otherwise.
func (m *uiManager) evalScheduleDue(now time.Time) (bool, string) {
	cfg := uiEvalSchedGet()
	every := uiEvalSchedEvery(cfg.Mode)
	if every == 0 {
		return false, "The schedule is off. Turn it on from the Evals page."
	}
	var last uiEvalSchedLast
	if uiDB().get("evalsched", "last", &last) && now.Sub(last.At) < every {
		return false, "It last started " + workerAgo(last.At) + " and starts again after " + every.String() + "."
	}
	return true, ""
}

// evalScheduleIfDue starts one suite run (k=1, saturated cases sampled) when the schedule says it is due.
func (m *uiManager) evalScheduleIfDue() (string, bool) {
	now := time.Now()
	if ok, _ := m.evalScheduleDue(now); !ok {
		return "", false
	}
	if b := uiEvalBudgetGet(); b.DailyCap > 0 && m.evalSpent(now) >= b.DailyCap {
		return "The daily eval cap is reached", false
	}
	plan, err := m.evalSuiteRun(1)
	// The attempt is recorded either way, so a suite with nothing to run is not retried every two minutes.
	last := uiEvalSchedLast{At: now.UTC()}
	if err != nil {
		last.Result = uiClipWords(err.Error(), 120)
		uiDB().put("evalsched", "last", last)
		return last.Result, false
	}
	last.Result = "started " + itoaPlural(plan.Run, "case")
	uiDB().put("evalsched", "last", last)
	return last.Result, true
}

func (m *uiManager) evalSchedulePreview() workerPreview {
	now := time.Now()
	if ok, why := m.evalScheduleDue(now); !ok {
		return noModel("Do nothing: " + why)
	}
	plan := uiEvalMakePlan(m.evalQuality(now), uiEvalBudgetGet(), m.evalSpent(now), 1, now)
	if plan.Run == 0 {
		return noModel("Do nothing: every case is retired, stale, saturated or over budget.")
	}
	return workerPreview{Would: "Start a suite run of " + itoaPlural(plan.Run, "case") + ", one at a time, for about $" + uiDollars(plan.Estimate) + " at list price (saturated cases only sampled). Each case runs a full agent session and a judge.", Items: plan.Run}
}

func uiDollars(n float64) string {
	if n >= 10 {
		return uiItoa(int(n + 0.5))
	}
	return uiFixed2(n)
}

func uiFixed2(n float64) string {
	c := int(n*100 + 0.5)
	s := uiItoa(c % 100)
	if len(s) < 2 {
		s = "0" + s
	}
	return uiItoa(c/100) + "." + s
}

func (s *uiServer) evalScheduleGet(w http.ResponseWriter, r *http.Request) {
	var last uiEvalSchedLast
	uiDB().get("evalsched", "last", &last)
	uiJSON(w, http.StatusOK, struct {
		uiEvalSchedCfg
		Last uiEvalSchedLast `json:"last"`
	}{uiEvalSchedGet(), last})
}

func (s *uiServer) evalScheduleSet(w http.ResponseWriter, r *http.Request) {
	var c uiEvalSchedCfg
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&c); err != nil {
		uiError(w, http.StatusBadRequest, "invalid request")
		return
	}
	switch c.Mode {
	case "off", "weekly", "daily":
	default:
		uiError(w, http.StatusBadRequest, "the schedule is off, weekly or daily")
		return
	}
	uiDB().put("evalsched", "cfg", c)
	uiJSON(w, http.StatusOK, c)
}
