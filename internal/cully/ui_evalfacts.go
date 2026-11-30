package cully

import (
	"fmt"
	"net/http"
	"time"
)

// Eval results as plain facts for Session health, the Advisor and the Dashboard. They are counted from stored
// runs: no model is asked and nothing is spent.

type uiEvalFacts struct {
	Cases     int      `json:"cases"`     // active cases
	Graded    int      `json:"graded"`    // active cases with at least one graded run
	Passing   int      `json:"passing"`   // last graded run passed
	Failing   int      `json:"failing"`   // last graded run did not pass
	Regressed int      `json:"regressed"` // passed before, failing now
	Since     string   `json:"since,omitempty"`
	Lines     []string `json:"lines"` // plain sentences, most important first; empty when there is nothing to say
}

func uiEvalSinceWords(t, now time.Time) string {
	days := int(now.Sub(t).Hours() / 24)
	switch {
	case days < 1 && t.Local().Day() == now.Local().Day():
		return "today"
	case days < 2:
		return "yesterday"
	case days < 7:
		return t.Local().Weekday().String()
	}
	return t.Local().Format("Jan 2")
}

func uiEvalFactsFrom(q uiEvalQuality, now time.Time) uiEvalFacts {
	f := uiEvalFacts{Lines: []string{}}
	var earliest time.Time
	always := 0
	for _, c := range q.Cases {
		if c.Retired {
			continue
		}
		f.Cases++
		if c.Graded == 0 {
			continue
		}
		f.Graded++
		switch c.State {
		case "pass":
			f.Passing++
		case "partial", "fail", "flaky":
			f.Failing++
		}
		if c.Regression != nil {
			f.Regressed++
			if earliest.IsZero() || c.Regression.FailedAt.Before(earliest) {
				earliest = c.Regression.FailedAt
			}
		} else if c.has("always-fail") {
			always++
		}
	}
	if f.Regressed > 0 {
		f.Since = uiEvalSinceWords(earliest, now)
		f.Lines = append(f.Lines, fmt.Sprintf("%s regressed since %s: they passed before and fail now.", itoaPlural(f.Regressed, "eval"), f.Since))
	}
	if always > 0 {
		f.Lines = append(f.Lines, itoaPlural(always, "eval")+" never passed in "+uiItoa(uiEvalBrokenRuns)+" or more runs; the goal may be unclear.")
	}
	if f.Graded > 0 && f.Regressed == 0 && always == 0 {
		f.Lines = append(f.Lines, fmt.Sprintf("%d of %d evals passed on their last run.", f.Passing, f.Graded))
	}
	return f
}

func (m *uiManager) evalFacts() uiEvalFacts {
	return uiEvalFactsFrom(m.evalQuality(time.Now()), time.Now())
}

func (s *uiServer) evalFactsGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.evalFacts())
}
