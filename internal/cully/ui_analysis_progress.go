package cully

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// uiAnalysisProgress is a snapshot of the background analysis for the live panel: what it is doing, why it is
// not when it is not, how it has gone hour by hour, and what it has finished lately. It holds titles and counts
// from the library, never transcripts.
type uiAnalysisProgress struct {
	State       string           `json:"state"`  // running, waiting, limited, blocked, paused, off, following or done
	Reason      string           `json:"reason"` // one plain sentence for State
	Role        string           `json:"role"`   // indexer when this process runs the analysis, follower when another one does
	Now         []uiAnaNow       `json:"now"`    // sessions being analysed at this moment
	Hourly      []uiAnaHour      `json:"hourly"` // the last 24 hours, oldest first
	LastHour    int              `json:"lastHour"`
	Rate        float64          `json:"rate"`       // sessions an hour, from the last three hours; 0 when unknown
	ETAMinutes  int              `json:"etaMinutes"` // 0 when the rate is unknown
	ByHarness   []uiAnaHarness   `json:"byHarness"`
	Recent      []uiAnaRecent    `json:"recent"`
	Historical  int              `json:"historical"`
	Failed      int              `json:"failed"`   // tried three times and given up
	Retrying    int              `json:"retrying"` // failed once or twice, will be tried again
	Skipped     int              `json:"skipped"`
	TokensToday int              `json:"tokensToday"`
	DailyBudget int              `json:"dailyBudget"`
	FailReasons []uiAnaFailCount `json:"failReasons,omitempty"`
}

type uiAnaNow struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Agent  string `json:"agent"`
	Folder string `json:"folder"`
}

type uiAnaHour struct {
	Hour time.Time `json:"hour"`
	N    int       `json:"n"`
}

type uiAnaHarness struct {
	Agent    string `json:"agent"`
	Analyzed int    `json:"analyzed"`
	Total    int    `json:"total"`
}

type uiAnaRecent struct {
	Title   string    `json:"title"`
	Agent   string    `json:"agent"`
	Outcome string    `json:"outcome,omitempty"`
	At      time.Time `json:"at"`
}

type uiAnaFailCount struct {
	Reason string `json:"reason"`
	N      int    `json:"n"`
}

// uiAnaTitle is what to call a session in the panel: its title, else its name, else a short id.
func uiAnaTitle(e *uiIndexed) string {
	t := strings.TrimSpace(e.Title)
	if t == "" {
		t = strings.TrimSpace(e.Name)
	}
	if t == "" && len(e.ID) >= 8 {
		t = "Session " + e.ID[:8]
	}
	return uiClip(t, 90)
}

func uiAnaFolder(cwd string) string {
	cwd = strings.TrimRight(cwd, "/")
	if i := strings.LastIndex(cwd, "/"); i >= 0 {
		return cwd[i+1:]
	}
	return cwd
}

func (m *uiManager) analysisProgress() *uiAnalysisProgress {
	paused := m.paused()
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	now := time.Now()
	p := &uiAnalysisProgress{Role: m.indexerRole, Now: []uiAnaNow{}, Recent: []uiAnaRecent{}, ByHarness: []uiAnaHarness{}}
	hourStart := now.Truncate(time.Hour)
	p.Hourly = make([]uiAnaHour, 24)
	for i := range p.Hourly {
		p.Hourly[i].Hour = hourStart.Add(time.Duration(i-23) * time.Hour)
	}
	byAgent := map[string]*uiAnaHarness{}
	fails := map[string]int{}
	var done []*uiIndexed
	pending, last3h := 0, 0
	for _, e := range m.index.Sessions {
		if uiHidden(e.Cwd, m.cfg.HideSessionsIn) || uiIsCullyCall(e) {
			continue
		}
		h := byAgent[e.Agent]
		if h == nil {
			h = &uiAnaHarness{Agent: e.Agent}
			byAgent[e.Agent] = h
		}
		h.Total++
		current := uiAnalysisCurrent(e)
		if current {
			h.Analyzed++
		} else if e.AnaState != "dead" && uiNeedsAnalysis(e) {
			pending++
		}
		if !e.Analyzed.IsZero() && !current {
			p.Historical++
		}
		if current && !e.Analyzed.IsZero() {
			done = append(done, e)
			if age := now.Sub(e.Analyzed); age < 24*time.Hour && age >= 0 {
				idx := 23 - int(hourStart.Sub(e.Analyzed.Truncate(time.Hour))/time.Hour)
				if idx >= 0 && idx < 24 {
					p.Hourly[idx].N++
				}
				if age < time.Hour {
					p.LastHour++
				}
				if age < 3*time.Hour {
					last3h++
				}
			}
		}
		switch e.AnaState {
		case "dead":
			p.Failed++
			fails[uiClip(e.AnaErr, 80)]++
		case "retry":
			p.Retrying++
			fails[uiClip(e.AnaErr, 80)]++
		case "skipped":
			p.Skipped++
		}
	}
	for _, h := range byAgent {
		p.ByHarness = append(p.ByHarness, *h)
	}
	sort.Slice(p.ByHarness, func(i, j int) bool { return p.ByHarness[i].Total > p.ByHarness[j].Total })
	sort.Slice(done, func(i, j int) bool { return done[i].Analyzed.After(done[j].Analyzed) })
	for i := 0; i < len(done) && i < 6; i++ {
		p.Recent = append(p.Recent, uiAnaRecent{Title: uiAnaTitle(done[i]), Agent: done[i].Agent, Outcome: done[i].State, At: done[i].Analyzed})
	}
	for id := range m.anaBusy {
		if e := m.index.Sessions[id]; e != nil {
			p.Now = append(p.Now, uiAnaNow{ID: e.ID, Title: uiAnaTitle(e), Agent: e.Agent, Folder: uiAnaFolder(e.Cwd)})
		}
	}
	sort.Slice(p.Now, func(i, j int) bool { return p.Now[i].ID < p.Now[j].ID })
	for r, n := range fails {
		if r != "" {
			p.FailReasons = append(p.FailReasons, uiAnaFailCount{Reason: r, N: n})
		}
	}
	sort.Slice(p.FailReasons, func(i, j int) bool { return p.FailReasons[i].N > p.FailReasons[j].N })
	if len(p.FailReasons) > 3 {
		p.FailReasons = p.FailReasons[:3]
	}
	p.TokensToday, p.DailyBudget = m.budgetUsedLocked(), uiDailyTokenLimit(m.index)
	switch {
	case p.LastHour > 0:
		p.Rate = float64(p.LastHour)
	case last3h > 0:
		p.Rate = float64(last3h) / 3
	}
	if p.Rate > 0 && pending > 0 {
		p.ETAMinutes = int(float64(pending) / p.Rate * 60)
	}
	hourlyHit := p.LastHour >= uiAnalyzePerHour
	dailyHit := p.TokensToday >= p.DailyBudget
	limited := !m.index.CatchUp && (hourlyHit || dailyHit)
	blocked := len(p.FailReasons) > 0 && p.LastHour == 0 && uiAccountLevelFailure(p.FailReasons[0].Reason)
	switch {
	case !m.index.Analyze:
		p.State, p.Reason = "off", "Analysis is off. Turn it on from the Sessions page or in Setup."
	case paused:
		p.State, p.Reason = "paused", "Background work is paused. Resume it to continue."
	case len(p.Now) > 0:
		p.State, p.Reason = "running", "Analysing "+itoaPlural(len(p.Now), "session")+" now."
	case m.indexerRole == "follower":
		p.State, p.Reason = "following", "Another Cully process runs the analysis. This page shows what it saves."
	case blocked:
		p.State = "blocked"
		p.Reason = "Analysis cannot reach the agent (" + strings.TrimPrefix(p.FailReasons[0].Reason, "the model call failed: ") + "). Sign in or wait for the usage limit to reset; it asks again every 30 minutes on its own."
	case limited && dailyHit:
		p.State, p.Reason = "limited", "Today's analysis budget ("+strconv.Itoa(p.DailyBudget)+" tokens) is used up. It continues tomorrow, or raise the budget in Setup."
	case limited:
		p.State, p.Reason = "limited", "The hourly limit is reached. It continues as the hour rolls over."
	case pending > 0:
		p.State, p.Reason = "waiting", "Waiting for the next check, which runs every two minutes. "+itoaPlural(pending, "session")+" left."
	default:
		p.State, p.Reason = "done", "Every session that can be analysed has been."
	}
	return p
}
