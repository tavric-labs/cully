package cully

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Eval quality. A suite of tests only helps while each test tells you something. This file reads the
// cases and their run history and reports, per case and for the whole suite: near-duplicates, cases that
// never change outcome (no signal), cases that always fail (usually broken), flaky cases, errors that are
// the infrastructure's fault and not the agent's, cases whose subject is gone from the repository, cases a
// judge alone decides, cost against value, and regressions. It only reports and suggests. Nothing is ever
// deleted or edited: retiring a case hides it from runs, and one click restores it.
//
// Grounding (see docs/research.md for strength of evidence): Anthropic, "Demystifying evals for AI agents"
// (saturated evals give no improvement signal; a 0% pass rate over many trials usually means a broken
// task; prefer deterministic graders; pass@k versus pass^k); tau-bench, arXiv 2406.12045 (pass^k measures
// consistency across trials); Zheng et al., arXiv 2306.05685 (LLM judges show position, verbosity and
// self-enhancement bias); Agentless, arXiv 2407.01489 (benchmark problems with leaked or misleading
// content were removed to make a stricter set).

const (
	uiEvalSaturatedRuns = 4    // this many graded runs, all passing, and the case adds no signal
	uiEvalBrokenRuns    = 3    // this many graded runs, all failing, and the case is probably broken
	uiEvalFlakyMinRuns  = 2    // two runs at the same commit that disagree
	uiEvalValueDays     = 30   // the window "value" and cost are measured over
	uiEvalDupJaccard    = 0.55 // goal and checks overlap this much: duplicates
	uiEvalDupContain    = 0.85 // the smaller one is almost wholly inside the larger one
	uiEvalMaxK          = 5
)

// uiEvalCaseQ is the one shape both kinds of case (from a session, or drafted for an agent) take here.
type uiQCase struct {
	ID, Source, AgentID, Title string
	Checks                     []string
	Folder, Cwd                string
	Files                      []string // files the source session touched, relative to Cwd
	Created                    time.Time
}

type uiQOutcome struct {
	At      time.Time
	Status  string // pass, partial, fail, error
	Commit  string // the repo commit, or for agents the agent's definition version
	Cost    float64
	Judged  bool
	Batch   string
	Attempt int
}

type uiEvalBudget struct {
	MaxPerSuite float64 `json:"maxPerSuite"` // most one suite run may cost (estimated), dollars; 0 means no cap
	DailyCap    float64 `json:"dailyCap"`    // most all eval runs may cost in 24 hours; 0 means no cap
	SamplePct   int     `json:"samplePct"`   // share of saturated cases still run to watch for regressions
	DefaultK    int     `json:"defaultK"`    // repeats per case in a suite run
}

func uiEvalBudgetDefault() uiEvalBudget {
	return uiEvalBudget{MaxPerSuite: 10, DailyCap: 25, SamplePct: 20, DefaultK: 1}
}

type uiEvalFlag struct {
	Kind   string `json:"kind"` // duplicate, no-signal, always-fail, flaky, stale, judge-only, mostly-error, never-run, regression, costly
	Label  string `json:"label"`
	Reason string `json:"reason"`
}

type uiEvalRegression struct {
	PassedAt   time.Time `json:"passedAt"`
	FailedAt   time.Time `json:"failedAt"`
	CommitFrom string    `json:"commitFrom,omitempty"`
	CommitTo   string    `json:"commitTo,omitempty"`
	Range      string    `json:"range,omitempty"` // from..to, when both are known and differ
}

type uiEvalCaseQ struct {
	ID         string            `json:"id"`
	Source     string            `json:"source"` // session or agent
	AgentID    string            `json:"agentId,omitempty"`
	Title      string            `json:"title"`
	Checks     []string          `json:"checks"`
	State      string            `json:"state"` // pass, partial, fail, error, flaky, skipped, never
	Retired    bool              `json:"retired"`
	Runs       int               `json:"runs"`   // all runs
	Graded     int               `json:"graded"` // runs that are not errors
	Passed     int               `json:"passed"` // graded runs that passed
	Errors     int               `json:"errors"` // infrastructure errors: not counted as failures
	PassRate   float64           `json:"passRate"`
	K          int               `json:"k"`         // the k below
	PassAtK    float64           `json:"passAtK"`   // chance at least one of k runs passes
	PassHatK   float64           `json:"passHatK"`  // chance all k runs pass (tau-bench's pass^k)
	Changes    int               `json:"changes"`   // times the outcome flipped between consecutive graded runs
	AvgCost    float64           `json:"avgCost"`   // dollars per run, 0 when never measured
	Cost30     float64           `json:"cost30"`    // dollars spent on it in the last 30 days
	CostKnown  bool              `json:"costKnown"` // false when no run recorded a cost
	Value30    int               `json:"value30"`   // outcome changes and regressions in the last 30 days
	LastRun    time.Time         `json:"lastRun,omitempty"`
	Flags      []uiEvalFlag      `json:"flags"`
	Cluster    string            `json:"cluster,omitempty"`
	Keeper     bool              `json:"keeper,omitempty"`
	Regression *uiEvalRegression `json:"regression,omitempty"`
	Stale      []string          `json:"staleFiles,omitempty"`
	Executable int               `json:"executable"`        // checks in a fixed form that Cully runs itself
	Suggest    []uiEvalSuggest   `json:"suggest,omitempty"` // checks that could be made executable
}

// uiEvalSuggest is a check written in words that has a fixed executable form. Applying it is a click.
type uiEvalSuggest struct {
	Index     int    `json:"index"`
	Check     string `json:"check"`
	Suggested string `json:"suggested"`
}

type uiEvalCluster struct {
	ID         string   `json:"id"`
	Keeper     string   `json:"keeper"`
	Members    []string `json:"members"`
	Similarity float64  `json:"similarity"` // the lowest pairwise score that joined the cluster
}

type uiEvalPart struct {
	Name   string `json:"name"`
	Score  int    `json:"score"` // 0 to 100
	Weight int    `json:"weight"`
	Detail string `json:"detail"`
}

type uiEvalSuite struct {
	Rated     bool           `json:"rated"` // false with too few cases to say
	Score     int            `json:"score"`
	Cases     int            `json:"cases"` // active cases
	Retired   int            `json:"retired"`
	Counts    map[string]int `json:"counts"`
	Parts     []uiEvalPart   `json:"parts"`
	Cost30    float64        `json:"cost30"`
	SpentDay  float64        `json:"spentDay"`
	Budget    uiEvalBudget   `json:"budget"`
	Saturated int            `json:"saturated"`
	Note      string         `json:"note"`
}

type uiEvalPrune struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"` // merge, retire, fix
	Title   string   `json:"title"`
	Reason  string   `json:"reason"`
	Keep    string   `json:"keep,omitempty"` // for merge: the case that stays
	Retire  []string `json:"retire"`         // what a click would retire; empty for fix
	Subject []string `json:"subject"`        // the cases the suggestion is about
}

type uiEvalQuality struct {
	Generated time.Time       `json:"generated"`
	Suite     uiEvalSuite     `json:"suite"`
	Cases     []uiEvalCaseQ   `json:"cases"`
	Clusters  []uiEvalCluster `json:"clusters"`
	Prune     []uiEvalPrune   `json:"prune"`
}

// ---- similarity ----

var uiEvalStop = map[string]bool{"a": true, "an": true, "the": true, "to": true, "of": true, "in": true, "on": true, "for": true, "and": true, "or": true, "is": true, "are": true, "it": true, "that": true, "this": true, "with": true, "be": true, "as": true, "at": true, "by": true, "when": true, "then": true, "should": true, "must": true, "all": true, "any": true, "make": true, "sure": true, "ensure": true, "so": true, "your": true, "you": true, "i": true, "we": true, "please": true, "can": true, "do": true, "does": true, "not": true, "no": true, "from": true, "into": true, "after": true, "before": true}

// A few words that mean the same thing in a task, so rewording alone does not hide a duplicate.
var uiEvalSyn = map[string]string{"repair": "fix", "resolve": "fix", "correct": "fix", "patch": "fix", "defect": "bug", "issue": "bug", "problem": "bug", "error": "bug", "crash": "bug", "failure": "bug",
	"verify": "check", "validate": "check", "confirm": "check", "assert": "check", "test": "check", "tests": "check", "tested": "check", "run": "run", "execute": "run",
	"add": "create", "implement": "create", "write": "create", "build": "create", "introduce": "create", "remove": "delete", "drop": "delete", "erase": "delete",
	"rename": "rename", "login": "login", "signin": "login", "authentication": "login", "auth": "login", "sign-in": "login",
	"docs": "doc", "documentation": "doc", "readme": "doc", "function": "func", "method": "func", "endpoint": "route", "api": "route", "handler": "route"}

var uiEvalWord = regexp.MustCompile(`[a-z0-9][a-z0-9_./-]*`)

func uiEvalTokens(s string) []string {
	var out []string
	for _, w := range uiEvalWord.FindAllString(strings.ToLower(s), -1) {
		w = strings.Trim(w, "./-_")
		if w == "" || uiEvalStop[w] {
			continue
		}
		if syn, ok := uiEvalSyn[w]; ok {
			w = syn
		} else {
			for _, suf := range []string{"ing", "ed", "es", "s"} {
				if len(w) > len(suf)+3 && strings.HasSuffix(w, suf) {
					w = strings.TrimSuffix(w, suf)
					break
				}
			}
		}
		out = append(out, w)
	}
	return out
}

// uiEvalShingles is the set of normalised words and word pairs of a text.
func uiEvalShingles(s string) map[string]bool {
	toks := uiEvalTokens(s)
	set := map[string]bool{}
	for i, t := range toks {
		set[t] = true
		if i+1 < len(toks) {
			set[t+" "+toks[i+1]] = true
		}
	}
	return set
}

// uiEvalSimilarity returns Jaccard and containment (the share of the smaller set inside the other).
func uiEvalSimilarity(a, b map[string]bool) (jaccard, contain float64) {
	if len(a) == 0 || len(b) == 0 {
		return 0, 0
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	small := len(a)
	if len(b) < small {
		small = len(b)
	}
	return float64(inter) / float64(union), float64(inter) / float64(small)
}

func uiEvalIsDuplicate(a, b map[string]bool) (bool, float64) {
	j, c := uiEvalSimilarity(a, b)
	small := len(a)
	if len(b) < small {
		small = len(b)
	}
	return j >= uiEvalDupJaccard || (c >= uiEvalDupContain && small >= 6), math.Max(j, c*uiEvalDupContain)
}

// ---- run statistics ----

func uiEvalChoose(n, k int) float64 {
	if k < 0 || k > n {
		return 0
	}
	r := 1.0
	for i := 1; i <= k; i++ {
		r = r * float64(n-k+i) / float64(i)
	}
	return r
}

// uiEvalPassK gives pass@k and pass^k from n graded runs of which c passed, using the unbiased estimators
// 1 - C(n-c,k)/C(n,k) and C(c,k)/C(n,k) (the tau-bench definition of pass^k, taken over all n runs).
func uiEvalPassK(n, c, k int) (atK, hatK float64) {
	if n == 0 || k < 1 || k > n {
		return 0, 0
	}
	return 1 - uiEvalChoose(n-c, k)/uiEvalChoose(n, k), uiEvalChoose(c, k) / uiEvalChoose(n, k)
}

func uiEvalGroupLabel(kind string) string {
	return map[string]string{"duplicate": "Duplicate", "no-signal": "No signal", "always-fail": "Always fails", "flaky": "Flaky", "stale": "Subject gone",
		"judge-only": "Judge only", "mostly-error": "Mostly errors", "never-run": "Never run", "regression": "Regression", "costly": "Costly"}[kind]
}

func uiEvalAddFlag(q *uiEvalCaseQ, kind, reason string) {
	q.Flags = append(q.Flags, uiEvalFlag{Kind: kind, Label: uiEvalGroupLabel(kind), Reason: reason})
}

func (q uiEvalCaseQ) has(kind string) bool {
	for _, f := range q.Flags {
		if f.Kind == kind {
			return true
		}
	}
	return false
}

// A check "could be executable" when it names something a program can verify. Only checks in one of the fixed
// executable forms (ui_evalcheck.go) run without a model; this separates the ones worth turning into a
// command from the ones that are only opinions.
var uiEvalVerifiable = regexp.MustCompile("(?i)(`[^`]+`|\\b(tests? pass|test suite|go test|pytest|npm (run|test)|make \\w+|build (passes|succeeds)|compiles?|lint|exit code|status code|returns? \\d{3}|file .{1,40} (exists|contains)|output (is|equals|contains)|no (errors?|warnings?)|\\d+ (rows|files|lines)))")

func uiEvalHasVerifiable(checks []string) bool {
	for _, c := range checks {
		if _, isExec, err := uiParseCheck(c); isExec && err == nil {
			return true
		}
		if uiEvalVerifiable.MatchString(c) {
			return true
		}
	}
	return false
}

// A task or check that names a project file lets us tell when the subject is gone.
var uiEvalPathRef = regexp.MustCompile("[A-Za-z0-9_./-]+/[A-Za-z0-9_.-]+\\.[A-Za-z0-9]{1,6}\\b|\\b[A-Za-z0-9_-]+\\.(go|js|ts|tsx|py|rs|java|rb|c|cc|cpp|h|css|html|md|json|yaml|yml|sh)\\b")

func uiEvalStaleFiles(c uiQCase, exists func(cwd, rel string) bool) (missing []string, checked int) {
	seen := map[string]bool{}
	var refs []string
	for _, f := range c.Files {
		refs = append(refs, f)
	}
	if len(refs) == 0 { // no recorded files: fall back to files named in the words
		refs = uiEvalPathRef.FindAllString(c.Title+" "+strings.Join(c.Checks, " "), -1)
	}
	for _, r := range refs {
		r = strings.TrimPrefix(r, "./")
		if r == "" || seen[r] || strings.Contains(r, "..") || strings.HasPrefix(r, "/") || strings.Contains(r, "://") {
			continue
		}
		seen[r] = true
		checked++
		if !exists(c.Cwd, r) {
			missing = append(missing, r)
		}
	}
	return missing, checked
}

func uiEvalRepoExists(cwd, rel string) bool {
	if cwd == "" {
		return true // unknown folder: do not claim staleness
	}
	_, err := os.Stat(filepath.Join(cwd, filepath.FromSlash(rel)))
	return err == nil
}

// uiEvalAnalyse is the whole report. It is pure: tests feed it cases and outcomes directly.
func uiEvalAnalyse(cases []uiQCase, outcomes map[string][]uiQOutcome, retired map[string]bool, now time.Time, exists func(cwd, rel string) bool, budget uiEvalBudget, spentDay float64) uiEvalQuality {
	if exists == nil {
		exists = uiEvalRepoExists
	}
	q := uiEvalQuality{Generated: now, Cases: []uiEvalCaseQ{}, Clusters: []uiEvalCluster{}, Prune: []uiEvalPrune{}}
	window := now.Add(-uiEvalValueDays * 24 * time.Hour)
	byID := map[string]*uiEvalCaseQ{}
	shingles := map[string]map[string]bool{}
	for _, c := range cases {
		cq := uiEvalCaseQ{ID: c.ID, Source: c.Source, AgentID: c.AgentID, Title: c.Title, Checks: append([]string{}, c.Checks...), Retired: retired[c.ID], Flags: []uiEvalFlag{}}
		runs := append([]uiQOutcome{}, outcomes[c.ID]...)
		sort.SliceStable(runs, func(i, j int) bool { return runs[i].At.Before(runs[j].At) })
		cq.Runs = len(runs)
		var graded []uiQOutcome
		costSum, costN := 0.0, 0
		for _, r := range runs {
			if r.Status == "error" {
				cq.Errors++
			} else {
				graded = append(graded, r)
				if r.Status == "pass" {
					cq.Passed++
				}
			}
			if r.Cost > 0 {
				costSum += r.Cost
				costN++
				cq.CostKnown = true
				if r.At.After(window) {
					cq.Cost30 += r.Cost
				}
			}
		}
		cq.Graded = len(graded)
		if costN > 0 {
			cq.AvgCost = costSum / float64(costN)
		}
		if cq.Graded > 0 {
			cq.PassRate = float64(cq.Passed) / float64(cq.Graded)
			cq.K = cq.Graded
			if cq.K > 4 {
				cq.K = 4
			}
			cq.PassAtK, cq.PassHatK = uiEvalPassK(cq.Graded, cq.Passed, cq.K)
		}
		for i := 1; i < len(graded); i++ {
			if (graded[i].Status == "pass") != (graded[i-1].Status == "pass") {
				cq.Changes++
				if graded[i].At.After(window) {
					cq.Value30++
				}
			}
		}
		if len(runs) > 0 {
			last := runs[len(runs)-1]
			cq.LastRun = last.At
			cq.State = last.Status
		} else {
			cq.State = "never"
		}
		// Flaky: runs at the same commit (or agent version) that disagree. A change across commits is a
		// regression or a fix, not flakiness.
		groups := map[string][]uiQOutcome{}
		for _, r := range graded {
			groups[r.Commit] = append(groups[r.Commit], r)
		}
		flakyRate := ""
		for commit, g := range groups {
			if len(g) < uiEvalFlakyMinRuns {
				continue
			}
			p := 0
			for _, r := range g {
				if r.Status == "pass" {
					p++
				}
			}
			if p > 0 && p < len(g) {
				where := "at one commit"
				if commit == "" {
					where = "with no commit recorded"
				}
				flakyRate = fmt.Sprintf("passed %d of %d runs %s, so one run cannot be trusted. Report pass^%d (all %d pass), not a single run.", p, len(g), where, len(g), len(g))
				break
			}
		}
		if flakyRate != "" && !retired[c.ID] {
			uiEvalAddFlag(&cq, "flaky", flakyRate)
			cq.State = "flaky"
		}
		if retired[c.ID] {
			cq.State = "skipped"
		}
		if cq.Errors > 0 && cq.Runs >= 3 && cq.Errors*2 >= cq.Runs {
			uiEvalAddFlag(&cq, "mostly-error", fmt.Sprintf("%d of %d runs ended in an infrastructure error (no result, judge unreachable or timeout). These are not counted as failures; fix the setup before trusting this case.", cq.Errors, cq.Runs))
		}
		if cq.Graded >= uiEvalSaturatedRuns && cq.Passed == cq.Graded && !retired[c.ID] {
			uiEvalAddFlag(&cq, "no-signal", fmt.Sprintf("Passed all %d graded runs. It has never changed outcome, so it cannot tell a better setup from a worse one. Keep a sample as a regression watch or retire it.", cq.Graded))
		}
		if cq.Graded >= uiEvalBrokenRuns && cq.Passed == 0 && !retired[c.ID] {
			cq.Flags = append(cq.Flags, uiEvalFlag{Kind: "always-fail", Label: uiEvalGroupLabel("always-fail"), Reason: fmt.Sprintf("Failed all %d graded runs. A task that no run can pass usually has an impossible or unclear goal, not a weak agent. Check the goal, then fix or retire it.", cq.Graded)})
		}
		if len(runs) == 0 && !c.Created.IsZero() && now.Sub(c.Created) > 14*24*time.Hour && !retired[c.ID] {
			uiEvalAddFlag(&cq, "never-run", "Created "+fmt.Sprint(int(now.Sub(c.Created).Hours()/24))+" days ago and never run, so it gives no baseline.")
		}
		if !retired[c.ID] {
			if !uiEvalHasVerifiable(c.Checks) {
				uiEvalAddFlag(&cq, "judge-only", "Nothing here names a test, command, file or number a program could check. A model judge decides from the agent's own words, and judges can favour longer or self-similar answers (Zheng et al., arXiv 2306.05685). Add one check in a fixed form Cully can run itself: file exists, file contains, or command passes.")
			}
			if missing, n := uiEvalStaleFiles(c, exists); n > 0 && len(missing) == n {
				cq.Stale = missing
				uiEvalAddFlag(&cq, "stale", fmt.Sprintf("Its subject is gone: none of the %d files it names exist in the folder now (%s).", n, strings.Join(uiEvalFirst(missing, 3), ", ")))
			}
		}
		// Regression: last graded run does not pass, and an earlier one in the window did. Not when flaky.
		if len(graded) >= 2 && !cq.has("flaky") && !retired[c.ID] {
			lastG := graded[len(graded)-1]
			if lastG.Status != "pass" {
				for i := len(graded) - 2; i >= 0; i-- {
					if graded[i].Status == "pass" && graded[i].At.After(window) {
						reg := &uiEvalRegression{PassedAt: graded[i].At, FailedAt: lastG.At, CommitFrom: graded[i].Commit, CommitTo: lastG.Commit}
						if reg.CommitFrom != "" && reg.CommitTo != "" && reg.CommitFrom != reg.CommitTo {
							reg.Range = reg.CommitFrom + ".." + reg.CommitTo
						}
						cq.Regression = reg
						cq.Value30++
						msg := "Passed " + graded[i].At.Format("Jan 2") + " and fails now."
						if reg.Range != "" {
							msg += " Commits " + reg.Range + "."
						}
						uiEvalAddFlag(&cq, "regression", msg)
						break
					}
				}
			}
		}
		q.Cases = append(q.Cases, cq)
		shingles[c.ID] = uiEvalShingles(c.Title + " " + strings.Join(c.Checks, " "))
	}
	for i := range q.Cases {
		byID[q.Cases[i].ID] = &q.Cases[i]
	}

	// Duplicate clusters over active cases, by union-find on pairwise similarity.
	var active []string
	for _, c := range q.Cases {
		if !c.Retired {
			active = append(active, c.ID)
		}
	}
	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		if parent[x] == "" || parent[x] == x {
			parent[x] = x
			return x
		}
		parent[x] = find(parent[x])
		return parent[x]
	}
	pairSim := map[[2]string]float64{}
	for i := 0; i < len(active); i++ {
		for j := i + 1; j < len(active); j++ {
			if dup, s := uiEvalIsDuplicate(shingles[active[i]], shingles[active[j]]); dup {
				pairSim[[2]string{active[i], active[j]}] = s
				parent[find(active[i])] = find(active[j])
			}
		}
	}
	members := map[string][]string{}
	for _, id := range active {
		members[find(id)] = append(members[find(id)], id)
	}
	var roots []string
	for r, m := range members {
		if len(m) > 1 {
			roots = append(roots, r)
		}
	}
	sort.Strings(roots)
	for n, r := range roots {
		m := members[r]
		keeper := m[0]
		for _, id := range m[1:] {
			if uiEvalKeeperBetter(byID[id], byID[keeper]) {
				keeper = id
			}
		}
		low := 1.0
		for pair, s := range pairSim {
			if find(pair[0]) == r && s < low {
				low = s
			}
		}
		cl := uiEvalCluster{ID: fmt.Sprintf("c%d", n+1), Keeper: keeper, Members: m, Similarity: math.Round(low*100) / 100}
		q.Clusters = append(q.Clusters, cl)
		for _, id := range m {
			c := byID[id]
			c.Cluster = cl.ID
			if id == keeper {
				c.Keeper = true
				continue
			}
			uiEvalAddFlag(c, "duplicate", "Says nearly the same as \""+uiClipWords(byID[keeper].Title, 60)+"\", which has more history. Keep that one and retire this.")
		}
	}

	// Cost against value.
	known := []float64{}
	for _, c := range q.Cases {
		if c.AvgCost > 0 {
			known = append(known, c.AvgCost)
		}
	}
	sort.Float64s(known)
	for i := range q.Cases {
		c := &q.Cases[i]
		if c.Retired || !c.CostKnown {
			continue
		}
		if c.Cost30 > 0 && c.Value30 == 0 && (c.has("no-signal") || c.has("always-fail")) {
			uiEvalAddFlag(c, "costly", fmt.Sprintf("Cost $%.2f in the last %d days and changed no outcome.", c.Cost30, uiEvalValueDays))
		}
	}

	q.Suite = uiEvalScore(q.Cases, len(q.Clusters), known, budget, spentDay)
	q.Prune = uiEvalPruneList(q.Cases, q.Clusters, byID)
	return q
}

func uiEvalFirst(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// uiEvalKeeperBetter prefers the case with more graded history, then more checks, then the newer ID.
func uiEvalKeeperBetter(a, b *uiEvalCaseQ) bool {
	if a.Graded != b.Graded {
		return a.Graded > b.Graded
	}
	if len(a.Checks) != len(b.Checks) {
		return len(a.Checks) > len(b.Checks)
	}
	return a.ID > b.ID
}

func uiEvalScore(cases []uiEvalCaseQ, dupClusters int, knownCosts []float64, budget uiEvalBudget, spentDay float64) uiEvalSuite {
	s := uiEvalSuite{Counts: map[string]int{}, Parts: []uiEvalPart{}, Budget: budget, SpentDay: spentDay}
	n := 0
	var dupExtra, noSig, flaky, errs, stale, vague, broken, never int
	for _, c := range cases {
		s.Cost30 += c.Cost30
		if c.Retired {
			s.Retired++
			s.Counts["skipped"]++
			continue
		}
		n++
		s.Counts[c.State]++
		switch {
		case c.has("duplicate"):
			dupExtra++
		}
		if c.has("no-signal") {
			noSig++
		}
		if c.has("flaky") {
			flaky++
		}
		if c.has("mostly-error") {
			errs++
		}
		if c.has("stale") {
			stale++
		}
		if c.has("judge-only") {
			vague++
		}
		if c.has("always-fail") {
			broken++
		}
		if c.has("never-run") || c.State == "never" {
			never++
		}
	}
	s.Cases = n
	s.Saturated = noSig
	pct := func(bad int) int {
		if n == 0 {
			return 100
		}
		return int(math.Round(100 * float64(n-bad) / float64(n)))
	}
	add := func(name string, w, bad int, detail string) {
		s.Parts = append(s.Parts, uiEvalPart{Name: name, Score: pct(bad), Weight: w, Detail: detail})
	}
	add("Distinct", 20, dupExtra, fmt.Sprintf("%d of %d cases repeat another", dupExtra, n))
	add("Informative", 20, noSig, fmt.Sprintf("%d of %d have passed every run and tell you nothing new", noSig, n))
	add("Trustworthy", 20, flaky+errs, fmt.Sprintf("%d flaky, %d mostly infrastructure errors", flaky, errs))
	add("Solvable", 10, broken, fmt.Sprintf("%d of %d fail every run", broken, n))
	add("Current", 15, stale+never, fmt.Sprintf("%d point at files that are gone, %d never ran", stale, never))
	add("Checkable", 15, vague, fmt.Sprintf("%d of %d have no check a program could verify", vague, n))
	total, wsum := 0, 0
	for _, p := range s.Parts {
		total += p.Score * p.Weight
		wsum += p.Weight
	}
	s.Rated = n >= 3
	if s.Rated {
		s.Score = int(math.Round(float64(total) / float64(wsum)))
		s.Note = "Score is a weighted average of the parts below. It rates the suite as a measuring tool, not the agent."
	} else {
		s.Note = "Fewer than 3 active cases: too few to rate."
	}
	if n > 0 && noSig == n {
		s.Note = "Every active case passes every run. This suite is saturated: running it all again mostly spends money. Run a sample, and add harder cases."
	}
	return s
}

func uiEvalPruneList(cases []uiEvalCaseQ, clusters []uiEvalCluster, byID map[string]*uiEvalCaseQ) []uiEvalPrune {
	out := []uiEvalPrune{}
	claimed := map[string]bool{}
	var gone []string
	for _, c := range cases {
		if !c.Retired && c.has("stale") {
			gone = append(gone, c.ID)
			claimed[c.ID] = true
		}
	}
	if len(gone) > 0 {
		out = append(out, uiEvalPrune{ID: "stale", Kind: "retire", Title: fmt.Sprintf("Retire %d cases whose subject is gone", len(gone)), Reason: "The files they are about no longer exist in the folder, so a run cannot test what they were made to test.", Retire: gone, Subject: gone})
	}
	for _, cl := range clusters {
		var drop []string
		for _, id := range cl.Members {
			if id != cl.Keeper && !claimed[id] {
				drop = append(drop, id)
				claimed[id] = true
			}
		}
		if len(drop) > 0 {
			out = append(out, uiEvalPrune{ID: "merge-" + cl.ID + "-" + cl.Keeper, Kind: "merge", Title: fmt.Sprintf("Merge %d near-duplicate%s into \"%s\"", len(drop), map[bool]string{true: "", false: "s"}[len(drop) == 1], uiClipWords(byID[cl.Keeper].Title, 60)), Reason: fmt.Sprintf("They say nearly the same thing (similarity %.2f). The kept case has the most history; the others are retired, not deleted.", cl.Similarity), Keep: cl.Keeper, Retire: drop, Subject: append([]string{cl.Keeper}, drop...)})
		}
	}
	var sat []string
	for _, c := range cases {
		if !c.Retired && c.has("no-signal") && !claimed[c.ID] {
			sat = append(sat, c.ID)
			claimed[c.ID] = true
		}
	}
	if len(sat) > 0 {
		out = append(out, uiEvalPrune{ID: "saturated", Kind: "retire", Title: fmt.Sprintf("Retire %d saturated cases", len(sat)), Reason: "Each has passed every graded run. Retiring stops their cost; a restore brings them back. Or leave them: suite runs already sample only 20% of saturated cases.", Retire: sat, Subject: sat})
	}
	for _, c := range cases {
		if c.Retired || claimed[c.ID] {
			continue
		}
		switch {
		case c.has("always-fail"):
			out = append(out, uiEvalPrune{ID: "fix-" + c.ID, Kind: "fix", Title: "Fix or rewrite: " + uiClipWords(c.Title, 70), Reason: "It has failed every run. Read the last reason, check the goal is possible, and edit the checks. Nothing changes until you do.", Subject: []string{c.ID}})
		case c.has("mostly-error"):
			out = append(out, uiEvalPrune{ID: "infra-" + c.ID, Kind: "fix", Title: "Fix the setup: " + uiClipWords(c.Title, 70), Reason: "Most runs ended in an infrastructure error, not an agent failure. The folder, harness or judge needs attention.", Subject: []string{c.ID}})
		case c.has("flaky"):
			out = append(out, uiEvalPrune{ID: "flaky-" + c.ID, Kind: "fix", Title: "Tighten: " + uiClipWords(c.Title, 70), Reason: "Same code, different verdicts. Make the goal and checks more exact, or run it several times and read pass^k.", Subject: []string{c.ID}})
		}
	}
	for i := range out { // the page reads these as lists, so they are never null
		if out[i].Retire == nil {
			out[i].Retire = []string{}
		}
		if out[i].Subject == nil {
			out[i].Subject = []string{}
		}
	}
	return out
}

// ---- running a suite: plan and budget ----

type uiEvalPlanItem struct {
	ID     string  `json:"id"`
	Title  string  `json:"title"`
	Action string  `json:"action"` // run or skip
	Reason string  `json:"reason"`
	Est    float64 `json:"est"` // estimated dollars for all repeats
	K      int     `json:"k"`
}

type uiEvalPlan struct {
	Items     []uiEvalPlanItem `json:"items"`
	Run       int              `json:"run"`
	Skipped   int              `json:"skipped"`
	Estimate  float64          `json:"estimate"`
	Estimated bool             `json:"estimated"` // some costs are a guess for lack of history
	K         int              `json:"k"`
	Budget    uiEvalBudget     `json:"budget"`
	SpentDay  float64          `json:"spentDay"`
}

func uiEvalSampled(id string, day time.Time, pct int) bool {
	if pct <= 0 {
		return false
	}
	h := uiTextHash(id + day.Format("2006-01-02"))
	n := 0
	for _, ch := range h {
		n = (n*31 + int(ch)) % 100
	}
	return n < pct
}

const uiEvalFallbackCost = 1.0 // dollars per run when nothing was measured

// uiEvalMakePlan decides what a suite run does. Only session cases are runnable as a suite (agent cases run
// per agent). Retired and stale cases are skipped, saturated ones are sampled, and the budget trims the rest.
func uiEvalMakePlan(q uiEvalQuality, budget uiEvalBudget, spentDay float64, k int, now time.Time) uiEvalPlan {
	if k < 1 {
		k = budget.DefaultK
	}
	if k < 1 {
		k = 1
	}
	if k > uiEvalMaxK {
		k = uiEvalMaxK
	}
	var costs []float64
	for _, c := range q.Cases {
		if c.AvgCost > 0 {
			costs = append(costs, c.AvgCost)
		}
	}
	sort.Float64s(costs)
	median := uiEvalFallbackCost
	if len(costs) > 0 {
		median = costs[len(costs)/2]
	}
	p := uiEvalPlan{Items: []uiEvalPlanItem{}, K: k, Budget: budget, SpentDay: spentDay}
	spent := 0.0
	for _, c := range q.Cases {
		if c.Source != "session" {
			continue
		}
		it := uiEvalPlanItem{ID: c.ID, Title: c.Title, Action: "skip", K: k}
		est, known := c.AvgCost, c.CostKnown
		if !known {
			est = median
		}
		it.Est = est * float64(k)
		switch {
		case c.Retired:
			it.Reason = "Retired"
		case c.has("stale"):
			it.Reason = "Skipped: its subject files are gone"
		case c.has("no-signal") && !uiEvalSampled(c.ID, now, budget.SamplePct):
			it.Reason = fmt.Sprintf("Skipped: saturated (the %d%% sample did not pick it today)", budget.SamplePct)
		case budget.MaxPerSuite > 0 && spent+it.Est > budget.MaxPerSuite:
			it.Reason = fmt.Sprintf("Skipped: would pass the $%.2f cap for one suite run", budget.MaxPerSuite)
		case budget.DailyCap > 0 && spentDay+spent+it.Est > budget.DailyCap:
			it.Reason = fmt.Sprintf("Skipped: would pass the $%.2f daily cap", budget.DailyCap)
		default:
			it.Action = "run"
			it.Reason = "Runs"
			if c.has("no-signal") {
				it.Reason = "Runs: saturated, picked as a regression sample"
			}
			spent += it.Est
			p.Run++
			if !known {
				p.Estimated = true
			}
		}
		if it.Action == "skip" {
			p.Skipped++
		}
		p.Items = append(p.Items, it)
	}
	p.Estimate = math.Round(spent*100) / 100
	return p
}
