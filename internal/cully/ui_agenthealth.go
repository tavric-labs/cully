package cully

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Agent health: a quiet check over the agents you already have. It looks for agents that overlap, never ran,
// keep failing, keep reporting nothing, say the same thing every time, sit idle, or were a one-off task.
// It only suggests. It never pauses, archives or edits anything: each suggestion is a button you press, and
// pausing and archiving can be undone. A suggestion you wave away stays quiet for 30 days.
//
// The thresholds are Cully's own choices. They follow one idea from the agent research: a worker that adds
// cost without a result is a reason to remove it, and the cheapest evidence is what its own runs show.

const (
	uiHealthRuns        = 4  // runs in a row that fail, or find nothing, before an agent is flagged
	uiHealthNeverDays   = 7  // an approved agent that has never run after this long
	uiHealthDraftDays   = 14 // a draft left unapproved this long
	uiHealthDismissDays = 30 // a waved-away suggestion stays quiet this long
	uiHealthMax         = 6  // suggestions shown at once
	uiHealthSameOutput  = 0.8
	uiHealthSim         = 0.45 // two agents this alike in name and role overlap
	uiHealthSimTied     = 0.40 // ...or this alike and the same schedule, or saying the same thing
)

type uiHealthFinding struct {
	Key      string   `json:"key"`
	Kind     string   `json:"kind"`   // redundant, failing, empty, repeating, never-run, idle, one-off
	Action   string   `json:"action"` // merge, pause, archive or edit: the one suggested click
	AgentID  string   `json:"agentId"`
	Agent    string   `json:"agent"`
	TargetID string   `json:"targetId,omitempty"` // merge: the agent to keep
	Target   string   `json:"target,omitempty"`
	Title    string   `json:"title"`
	Detail   string   `json:"detail"`
	Evidence []string `json:"evidence,omitempty"`
	Score    int      `json:"score,omitempty"` // redundant: how alike, percent
	Tokens   int      `json:"tokens,omitempty"`
}

type uiAgentHealth struct {
	CheckedAt time.Time         `json:"checkedAt"`
	Agents    int               `json:"agents"`
	Findings  []uiHealthFinding `json:"findings"`
	More      int               `json:"more"` // suggestions not shown to keep the card short
	Held      []uiHeld          `json:"held"` // ideas the proposal gate held back, with the reason
}

var uiEmptyPhrases = []string{"nothing to report", "no changes", "all clear", "no issues", "nothing found", "no action needed", "nothing new", "nothing to do", "no new", "no findings", "nothing needs", "no problems"}

// uiSummaryEmpty reports whether a run said nothing a person could use: a few words, or a plain "nothing to report".
func uiSummaryEmpty(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(strings.Fields(s)) < 4 {
		return true
	}
	if len(strings.Fields(s)) > 40 {
		return false
	}
	return uiHasAny(s, uiEmptyPhrases...)
}

var uiOneOffWords = []string{"one-off", "one off", "one time", "one-time", "once only", "just once", "migrate ", "migration", "rename ", "this week", "temporary", "for this release", "upgrade to", "bug #", "ticket "}

func uiFinished(a uiIdentity) []uiIdentityRun {
	var out []uiIdentityRun
	for _, r := range a.Runs { // newest first
		if r.Status == "done" || r.Status == "failed" {
			out = append(out, r)
		}
	}
	return out
}

func uiDoneRuns(a uiIdentity) int {
	n := 0
	for _, r := range a.Runs {
		if r.Status == "done" {
			n++
		}
	}
	return n
}

func uiTokenSum(rs []uiIdentityRun) int {
	n := 0
	for _, r := range rs {
		n += r.Tokens
	}
	return n
}

func uiScopeOverlap(a, b uiIdentity) bool {
	return a.Scope == "global" || b.Scope == "global" || a.Folder == "" || b.Folder == "" || filepath.Clean(a.Folder) == filepath.Clean(b.Folder)
}

func healthKeyID(k string) string {
	sum := sha256.Sum256([]byte(k))
	return hex.EncodeToString(sum[:8])
}

func uiLastSummary(a uiIdentity) string {
	for _, r := range a.Runs {
		if r.Status == "done" && strings.TrimSpace(r.Summary) != "" {
			return r.Summary
		}
	}
	return ""
}

func uiAgentMergeOrder(a, b uiIdentity) (weak, keep uiIdentity) {
	switch {
	case a.Pinned != b.Pinned:
		if a.Pinned {
			return b, a
		}
		return a, b
	case uiDoneRuns(a) != uiDoneRuns(b):
		if uiDoneRuns(a) > uiDoneRuns(b) {
			return b, a
		}
		return a, b
	case a.Created.Before(b.Created):
		return b, a
	}
	return a, b
}

// uiBuildHealth checks the agents and returns every suggestion, most important first. It is a pure function
// of the agents and the time, so it can be tested with fixtures.
func uiBuildHealth(agents []uiIdentity, now time.Time) []uiHealthFinding {
	var live []uiIdentity
	for _, a := range agents {
		if !a.Archived {
			live = append(live, a)
		}
	}
	var out []uiHealthFinding
	flagged := map[string]bool{}
	add := func(f uiHealthFinding) {
		f.Key = f.Kind + "|" + f.AgentID + "|" + f.TargetID
		out = append(out, f)
		flagged[f.AgentID+"|"+f.Kind] = true
	}
	for _, a := range live {
		fin := uiFinished(a)
		sched := a.Enabled && a.Schedule != ""
		pauseOr := func(other string) string {
			if sched {
				return "pause"
			}
			return other
		}
		// Always failing.
		if n := uiHealthRuns; len(fin) >= n {
			failed := 0
			for _, r := range fin[:n] {
				if r.Status == "failed" {
					failed++
				}
			}
			if failed == n {
				why := uiClip(strings.TrimSpace(fin[0].Summary), 100)
				ev := []string{"The last " + uiItoa(n) + " runs all failed."}
				if why != "" {
					ev = append(ev, "Latest: "+why)
				}
				tok := uiTokenSum(fin[:n])
				if tok > 0 {
					ev = append(ev, "About "+uiTokensWords(tok)+" tokens went into runs that produced nothing.")
				}
				act, word := pauseOr("edit"), "Pause it until it is fixed."
				if act == "edit" {
					word = "Edit its scope or instructions, or archive it."
				}
				add(uiHealthFinding{Kind: "failing", Action: act, AgentID: a.ID, Agent: a.Name, Title: a.Name + " keeps failing", Detail: word, Evidence: ev, Tokens: tok})
				continue
			}
		}
		// Always says nothing, or says the same thing.
		if n := uiHealthRuns; len(fin) >= n {
			allDone, empty := true, 0
			for _, r := range fin[:n] {
				allDone = allDone && r.Status == "done"
				if uiSummaryEmpty(r.Summary) {
					empty++
				}
			}
			if allDone && empty == n {
				tok := uiTokenSum(fin[:n])
				ev := []string{"The last " + uiItoa(n) + " runs found nothing to report."}
				if tok > 0 {
					ev = append(ev, "Those runs used about "+uiTokensWords(tok)+" tokens.")
				}
				add(uiHealthFinding{Kind: "empty", Action: pauseOr("archive"), AgentID: a.ID, Agent: a.Name, Title: a.Name + " has had nothing to say for " + uiItoa(n) + " runs", Detail: "If the work it watches is quiet, pause it; Cully keeps its notes and history.", Evidence: ev, Tokens: tok})
				continue
			}
		}
		// Says the same thing run after run: a steady check may be fine, so it only ever suggests an edit.
		if n := 2 * uiHealthRuns; len(fin) >= n {
			same := true
			for i := 0; same && i+1 < n; i++ {
				same = fin[i].Status == "done" && fin[i+1].Status == "done" && uiTextSim(fin[i].Summary, fin[i+1].Summary) >= 0.9
			}
			if same {
				add(uiHealthFinding{Kind: "repeating", Action: "edit", AgentID: a.ID, Agent: a.Name, Title: a.Name + " says the same thing every run", Detail: "Its last " + uiItoa(n) + " reports are almost word for word the same. If that is the point, leave it. Otherwise run it less often or change what it looks at.", Evidence: []string{"Its last " + uiItoa(n) + " summaries are over 90% alike."}, Tokens: uiTokenSum(fin[:n])})
				continue
			}
		}
		// Never ran.
		if a.Approved && !a.Pinned && len(a.Runs) == 0 && !a.Created.IsZero() && now.Sub(a.Created) >= uiHealthNeverDays*24*time.Hour {
			d := int(now.Sub(a.Created).Hours() / 24)
			det := "Archive it if you do not need it, or run it once to see what it does."
			if sched {
				det = "Its schedule is on but it has never started. The Cully page server may not have been running. Archive it, or run it once."
			}
			add(uiHealthFinding{Kind: "never-run", Action: "archive", AgentID: a.ID, Agent: a.Name, Title: a.Name + " has never run", Detail: det, Evidence: []string{"Approved " + uiItoa(d) + " days ago, no runs."}})
			continue
		}
		if !a.Approved && !a.Created.IsZero() && now.Sub(a.Created) >= uiHealthDraftDays*24*time.Hour {
			d := int(now.Sub(a.Created).Hours() / 24)
			add(uiHealthFinding{Kind: "never-run", Action: "archive", AgentID: a.ID, Agent: a.Name, Title: a.Name + " is still a draft", Detail: "A draft does not run. Approve it or archive it.", Evidence: []string{"Left as a draft for " + uiItoa(d) + " days."}})
			continue
		}
		// A one-off task dressed as an agent.
		if a.Approved && a.Schedule == "" && uiDoneRuns(a) <= 1 && !a.Pinned && !a.Created.IsZero() && now.Sub(a.Created) >= 3*24*time.Hour && uiHasAny(strings.ToLower(a.Name+" "+a.Role), uiOneOffWords...) {
			add(uiHealthFinding{Kind: "one-off", Action: "archive", AgentID: a.ID, Agent: a.Name, Title: a.Name + " looks like a one-off task", Detail: "A standing agent is for work that comes back. A plain task does a one-off job without an agent to keep.", Evidence: []string{"No schedule, " + uiItoa(uiDoneRuns(a)) + " finished runs, and its role reads as a single job."}})
			continue
		}
		// Idle for a long time.
		if a.lifecycle(now) == "stale" && a.Approved && len(a.Runs) > 0 {
			last := a.LastRun
			d := int(now.Sub(last).Hours() / 24)
			add(uiHealthFinding{Kind: "idle", Action: "archive", AgentID: a.ID, Agent: a.Name, Title: a.Name + " has been idle for " + uiItoa(d) + " days", Detail: "Archive it to keep the list short. Archiving hides it and stops its schedule; you can restore it.", Evidence: []string{"Last ran " + uiItoa(d) + " days ago."}})
		}
	}
	// Overlapping pairs: alike in words and in scope, or alike and on the same schedule, or alike and saying the same thing.
	for i := 0; i < len(live); i++ {
		for j := i + 1; j < len(live); j++ {
			a, b := live[i], live[j]
			if a.Pinned && b.Pinned {
				continue
			}
			sim := uiTextSim(a.Name+" "+a.Role, b.Name+" "+b.Role) // the instructions all end in the same "never merge, read only"
			sameSched := a.Schedule != "" && strings.EqualFold(a.Schedule, b.Schedule)
			sameOut := false
			if sa, sb := uiLastSummary(a), uiLastSummary(b); sa != "" && sb != "" && !uiSummaryEmpty(sa) && !uiSummaryEmpty(sb) {
				sameOut = uiTextSim(sa, sb) >= uiHealthSameOutput
			}
			scope := uiScopeOverlap(a, b)
			if !((sim >= uiHealthSim && scope) || (sim >= uiHealthSimTied && scope && sameSched) || (sim >= uiHealthSimTied && sameOut)) {
				continue
			}
			weak, keep := uiAgentMergeOrder(a, b)
			ev := []string{uiItoa(int(sim*100+0.5)) + "% alike in what they are for."}
			if scope {
				ev = append(ev, "They work in the same place.")
			}
			if sameSched {
				ev = append(ev, "Both run "+a.Schedule+".")
			}
			if sameOut {
				ev = append(ev, "Their latest reports say nearly the same thing.")
			}
			if flagged[weak.ID+"|failing"] || flagged[weak.ID+"|empty"] {
				continue // the stronger reason is already shown
			}
			add(uiHealthFinding{Kind: "redundant", Action: "merge", AgentID: weak.ID, Agent: weak.Name, TargetID: keep.ID, Target: keep.Name, Score: int(sim*100 + 0.5),
				Title: weak.Name + " overlaps " + keep.Name, Detail: "Merge into " + keep.Name + ": add anything you still need to its instructions, then archive " + weak.Name + ". Cully changes nothing until you do.", Evidence: ev})
		}
	}
	rank := map[string]int{"failing": 0, "redundant": 1, "empty": 2, "repeating": 3, "never-run": 4, "one-off": 5, "idle": 6}
	sort.SliceStable(out, func(i, j int) bool {
		if rank[out[i].Kind] != rank[out[j].Kind] {
			return rank[out[i].Kind] < rank[out[j].Kind]
		}
		return out[i].Score > out[j].Score
	})
	return out
}

// agentHealth builds the report, leaving out suggestions waved away in the last 30 days.
func (m *uiManager) agentHealth() uiAgentHealth {
	now := time.Now()
	agents := m.identityList()
	h := uiAgentHealth{CheckedAt: now.UTC(), Findings: []uiHealthFinding{}}
	for _, a := range agents {
		if !a.Archived {
			h.Agents++
		}
	}
	quiet := map[string]time.Time{}
	for _, raw := range uiDB().all("healthdismiss") {
		var d struct {
			Key string    `json:"key"`
			At  time.Time `json:"at"`
		}
		if json.Unmarshal(raw, &d) == nil {
			quiet[d.Key] = d.At
		}
	}
	for _, f := range uiBuildHealth(agents, now) {
		if at, ok := quiet[f.Key]; ok && now.Sub(at) < uiHealthDismissDays*24*time.Hour {
			continue
		}
		h.Findings = append(h.Findings, f)
	}
	if len(h.Findings) > uiHealthMax {
		h.More = len(h.Findings) - uiHealthMax
		h.Findings = h.Findings[:uiHealthMax]
	}
	h.Held = []uiHeld{}
	for _, x := range m.heldList() {
		if now.Sub(x.At) < 30*24*time.Hour && len(h.Held) < 5 {
			h.Held = append(h.Held, x)
		}
	}
	return h
}

func (s *uiServer) agentHealthH(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, s.m.agentHealth())
}

// agentHealthDismissH records that a suggestion was waved away. It changes no agent.
func (s *uiServer) agentHealthDismissH(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key string `json:"key"`
	}
	if !uiDecode(w, r, &body) {
		return
	}
	if len(body.Key) == 0 || len(body.Key) > 200 {
		uiError(w, http.StatusBadRequest, "key is required")
		return
	}
	uiDB().put("healthdismiss", healthKeyID(body.Key), map[string]any{"key": body.Key, "at": time.Now().UTC()})
	w.WriteHeader(http.StatusNoContent)
}
