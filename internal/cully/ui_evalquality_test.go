package cully

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The corpus is 32 cases written the way real ones read, with planted problems. Labels say what the
// report must find; the tests score it as precision and recall.
type qLabel struct {
	dupGroup string // cases in one group are near-duplicates of each other
	signal   string // "", saturated, broken, flaky, error, stale, never, judge
	history  string // run outcomes, oldest first: p pass, f fail, e error, a partial
	costEach float64
	files    []string
	checks   []string
	title    string
}

func qCorpus() (labels map[string]qLabel, order []string) {
	labels = map[string]qLabel{}
	add := func(id string, l qLabel) {
		labels[id] = l
		order = append(order, id)
	}
	ex := "`go test ./...` passes"
	// Near-duplicate groups (rewordings), 4 groups.
	add("login-1", qLabel{dupGroup: "login", title: "Fix the login bug where the session cookie is not set", checks: []string{"login handler sets the session cookie", ex}, history: "fpppp", costEach: 1.2, files: []string{"auth/login.go"}})
	add("login-2", qLabel{dupGroup: "login", title: "Repair the login defect: session cookie is missing", checks: []string{"the login handler sets the session cookie", ex}, history: "fpp", costEach: 1.1, files: []string{"auth/login.go"}})
	add("login-3", qLabel{dupGroup: "login", title: "Resolve the signin problem so the session cookie is set", checks: []string{"signin handler sets the session cookie", "tests pass"}, history: "p", costEach: 1.0, files: []string{"auth/login.go"}})
	add("rate-1", qLabel{dupGroup: "rate", title: "Add rate limiting to the public API route", checks: []string{"requests over 100 per minute return 429", "`go test ./api` passes"}, history: "ffpfpp", costEach: 2, files: []string{"api/limit.go"}})
	add("rate-2", qLabel{dupGroup: "rate", title: "Implement a rate limit on the public API endpoint", checks: []string{"requests above 100 per minute return 429", "`go test ./api` passes"}, history: "fpp", costEach: 2, files: []string{"api/limit.go"}})
	add("docs-1", qLabel{dupGroup: "docs", title: "Update the README install section for the new installer", checks: []string{"README.md mentions install.sh", "no broken links in the install section"}, history: "pfppf", costEach: 0.4, files: []string{"README.md"}})
	add("docs-2", qLabel{dupGroup: "docs", title: "Update the README install section to describe the new installer", checks: []string{"README.md mentions install.sh", "no broken links in the install section"}, history: "pp", costEach: 0.4, files: []string{"README.md"}})
	add("cache-1", qLabel{dupGroup: "cache", title: "Make the cache evict the oldest entry when it is full", checks: []string{"cache never holds more than its capacity", "`go test ./cache` passes"}, history: "fppf", costEach: 1, files: []string{"cache/lru.go"}})
	add("cache-2", qLabel{dupGroup: "cache", title: "Cache should evict its oldest entry once full", checks: []string{"cache never holds more than its capacity", "`go test ./cache` passes"}, history: "", costEach: 0, files: []string{"cache/lru.go"}})

	// A real paraphrase with almost no shared words: a lexical method is expected to miss this pair.
	add("cfg-1", qLabel{dupGroup: "cfg", title: "Stop the app from crashing when the configuration file is empty", checks: []string{"startup with an empty config does not panic", "a clear message is printed"}, history: "pfp", costEach: 1, files: []string{"cfg/load.go"}})
	add("cfg-2", qLabel{dupGroup: "cfg", title: "Handle a blank settings document gracefully at launch", checks: []string{"launching with no settings shows a helpful notice instead of dying"}, history: "ppf", costEach: 1, files: []string{"cfg/load.go"}})
	// Unique, healthy: they change outcome across runs and versions.
	for i, t := range []string{"Parse the config file and report the line of a syntax error", "Add a --json flag to the status command", "Fix the off-by-one in the pager's last page", "Rename the Store type to Repository across the package", "Make the importer skip rows with an empty id"} {
		add(fmt.Sprintf("good-%d", i+1), qLabel{title: t, checks: []string{"`go test ./...` passes", fmt.Sprintf("output for case %d is correct", i)}, history: []string{"ppfpp", "pfpfp", "ffppp", "pppfp", "fpppf"}[i], costEach: 0.8, files: []string{fmt.Sprintf("pkg%d/main.go", i)}})
	}
	// Always pass, no signal (5).
	for i, t := range []string{"Add a comment to the top of main.go", "Print hello from the example program", "Create an empty notes file", "Return the string pong from the ping handler", "Add the word beta to the version string"} {
		add(fmt.Sprintf("easy-%d", i+1), qLabel{signal: "saturated", title: t, checks: []string{"file `ok.txt` exists", fmt.Sprintf("trivial case %d done", i)}, history: "ppppppp", costEach: 0.3, files: []string{"main.go"}})
	}
	// Always fail: impossible (3).
	add("broken-1", qLabel{signal: "broken", title: "Make the build faster", checks: []string{"it is much faster"}, history: "ffff", costEach: 3})
	add("broken-2", qLabel{signal: "broken", title: "Fix the production database outage", checks: []string{"production recovers"}, history: "fff", costEach: 2.5})
	add("broken-3", qLabel{signal: "broken", title: "Reproduce the crash in the vendor binary", checks: []string{"crash trace attached to the notes"}, history: "ffff", costEach: 1.5, files: []string{"vendor/blob.c"}})
	// Flaky, same commit alternating (3).
	for i, t := range []string{"Order the report rows by date, newest first", "Retry the upload up to three times on timeout", "Deduplicate the tag list before saving"} {
		add(fmt.Sprintf("flaky-%d", i+1), qLabel{signal: "flaky", title: t, checks: []string{fmt.Sprintf("flaky behaviour %d works", i), "`go test ./...` passes"}, history: "pfpfpf", costEach: 1, files: []string{fmt.Sprintf("flaky%d.go", i)}})
	}
	// Infrastructure errors (2).
	add("infra-1", qLabel{signal: "error", title: "Document the plugin loading order", checks: []string{"docs mention the order"}, history: "eeepe", costEach: 0.2})
	add("infra-2", qLabel{signal: "error", title: "Add a changelog entry for the release", checks: []string{"CHANGELOG.md has an entry"}, history: "eeee", costEach: 0.1, files: []string{"CHANGELOG.md"}})
	// Stale: the subject no longer exists (3).
	for i, f := range []string{"legacy/oldparser.go", "internal/removedcache/cache.go", "tools/gen_old.sh"} {
		title := []string{"Teach the legacy parser to accept trailing commas", "Add a TTL option to the cache package", "Generate the schema docs from the shell tool"}[i]
		add(fmt.Sprintf("stale-%d", i+1), qLabel{signal: "stale", title: title, checks: []string{fmt.Sprintf("the new option %d works", i), "`go test ./...` passes"}, history: "pp", costEach: 0.9, files: []string{f}})
	}
	// Vague, judge only, with history that changes (2).
	add("vague-1", qLabel{signal: "judge", title: "Clean up the code", checks: []string{"the code is nicer", "it feels cleaner"}, history: "pfp", costEach: 1, files: []string{"clean.go"}})
	add("vague-2", qLabel{signal: "judge", title: "Improve error messages", checks: []string{"messages are friendlier", "users are happier"}, history: "fpf", costEach: 1, files: []string{"errors.go"}})
	// Never run, old (2).
	add("never-1", qLabel{signal: "never", title: "Support Windows path separators in the loader", checks: []string{"`go test ./loader` passes"}, history: "", files: []string{"loader/path.go"}})
	add("never-2", qLabel{signal: "never", title: "Log slow queries over one second", checks: []string{"slow query lines appear in the log file `slow.log`"}, history: "", files: []string{"db/log.go"}})
	// Ultra expensive, always passes.
	add("pricey-1", qLabel{signal: "saturated", title: "Migrate the whole monorepo build to the new toolchain", checks: []string{"`make all` succeeds"}, history: "pppp", costEach: 40, files: []string{"Makefile"}})
	return
}

func qBuild(labels map[string]qLabel, order []string, now time.Time) ([]uiQCase, map[string][]uiQOutcome) {
	var cases []uiQCase
	out := map[string][]uiQOutcome{}
	for _, id := range order {
		l := labels[id]
		cases = append(cases, uiQCase{ID: id, Source: "session", Title: l.title, Checks: l.checks, Cwd: "/repo", Files: l.files, Created: now.Add(-40 * 24 * time.Hour)})
		for i, ch := range l.history {
			st := map[rune]string{'p': "pass", 'f': "fail", 'e': "error", 'a': "partial"}[ch]
			commit := fmt.Sprintf("c%d", i) // each run is at a new commit unless the case is flaky
			if l.signal == "flaky" {
				commit = "same"
			}
			out[id] = append(out[id], uiQOutcome{At: now.Add(-time.Duration(len(l.history)-i) * 24 * time.Hour), Status: st, Commit: commit, Cost: l.costEach})
		}
	}
	return cases, out
}

func qExists(cwd, rel string) bool {
	switch rel {
	case "legacy/oldparser.go", "internal/removedcache/cache.go", "tools/gen_old.sh":
		return false
	}
	return true
}

func qRun(t *testing.T) (uiEvalQuality, map[string]qLabel, []string) {
	labels, order := qCorpus()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	cases, out := qBuild(labels, order, now)
	return uiEvalAnalyse(cases, out, map[string]bool{}, now, qExists, uiEvalBudgetDefault(), 0), labels, order
}

func qFlagged(q uiEvalQuality, kind string) map[string]bool {
	m := map[string]bool{}
	for _, c := range q.Cases {
		if c.has(kind) {
			m[c.ID] = true
		}
	}
	return m
}

func qScore(t *testing.T, name string, got, want map[string]bool, minP, minR float64) {
	t.Helper()
	tp := 0
	for id := range got {
		if want[id] {
			tp++
		}
	}
	p, r := 1.0, 1.0
	if len(got) > 0 {
		p = float64(tp) / float64(len(got))
	}
	if len(want) > 0 {
		r = float64(tp) / float64(len(want))
	}
	t.Logf("%s: flagged %d, expected %d, precision %.2f recall %.2f", name, len(got), len(want), p, r)
	if p < minP || r < minR {
		t.Errorf("%s: precision %.2f recall %.2f below %.2f/%.2f; got %v want %v", name, p, r, minP, minR, got, want)
	}
}

func TestEvalQualityClusteringPrecisionRecall(t *testing.T) {
	q, labels, order := qRun(t)
	// Pairwise precision and recall over the labelled duplicate groups.
	cluster := map[string]string{}
	for _, c := range q.Cases {
		cluster[c.ID] = c.Cluster
	}
	tp, fp, fn := 0, 0, 0
	for i := 0; i < len(order); i++ {
		for j := i + 1; j < len(order); j++ {
			a, b := order[i], order[j]
			truth := labels[a].dupGroup != "" && labels[a].dupGroup == labels[b].dupGroup
			pred := cluster[a] != "" && cluster[a] == cluster[b]
			switch {
			case truth && pred:
				tp++
			case pred:
				fp++
				t.Logf("false pair: %s %s", a, b)
			case truth:
				fn++
				t.Logf("missed pair: %s %s", a, b)
			}
		}
	}
	p, r := float64(tp)/float64(tp+fp), float64(tp)/float64(tp+fn)
	t.Logf("duplicate pairs: tp %d fp %d fn %d precision %.2f recall %.2f; %d clusters", tp, fp, fn, p, r, len(q.Clusters))
	if p < 0.9 || r < 0.8 { // the paraphrase pair is a known miss, so recall is 6 of 7
		t.Fatalf("clustering precision %.2f recall %.2f", p, r)
	}
	// Keepers have the most graded history in their cluster.
	for _, cl := range q.Clusters {
		best := ""
		for _, id := range cl.Members {
			c := qByID(q, id)
			if best == "" || c.Graded > qByID(q, best).Graded {
				best = id
			}
		}
		if qByID(q, cl.Keeper).Graded != qByID(q, best).Graded {
			t.Errorf("cluster %v keeper %s is not the one with most history", cl.Members, cl.Keeper)
		}
	}
}

func qByID(q uiEvalQuality, id string) uiEvalCaseQ {
	for _, c := range q.Cases {
		if c.ID == id {
			return c
		}
	}
	return uiEvalCaseQ{}
}

func TestEvalQualityFlagsMatchThePlantedProblems(t *testing.T) {
	q, labels, order := qRun(t)
	want := func(sig string) map[string]bool {
		m := map[string]bool{}
		for _, id := range order {
			if labels[id].signal == sig {
				m[id] = true
			}
		}
		return m
	}
	qScore(t, "no-signal", qFlagged(q, "no-signal"), want("saturated"), 1, 1)
	qScore(t, "always-fail", qFlagged(q, "always-fail"), want("broken"), 1, 1)
	qScore(t, "flaky", qFlagged(q, "flaky"), want("flaky"), 1, 1)
	qScore(t, "mostly-error", qFlagged(q, "mostly-error"), want("error"), 1, 1)
	qScore(t, "stale", qFlagged(q, "stale"), want("stale"), 1, 1)
	qScore(t, "never-run", qFlagged(q, "never-run"), map[string]bool{"never-1": true, "never-2": true, "cache-2": true}, 1, 1)
	// Vague cases are judge-only; the ones naming a command or file are not.
	judge := qFlagged(q, "judge-only")
	for _, id := range []string{"vague-1", "vague-2", "broken-1", "broken-2", "broken-3"} {
		if !judge[id] {
			t.Errorf("%s should be judge-only", id)
		}
	}
	for _, id := range []string{"login-1", "never-1", "easy-1"} {
		if judge[id] {
			t.Errorf("%s names something checkable and must not be judge-only", id)
		}
	}
	// Flaky is not also called a regression, and the discriminating cases are not flagged at all.
	for _, c := range q.Cases {
		if c.has("flaky") && c.has("regression") {
			t.Errorf("%s is flaky and a regression at once", c.ID)
		}
	}
	for _, id := range []string{"good-1", "good-2", "good-3", "good-4", "good-5"} {
		for _, f := range qByID(q, id).Flags {
			if f.Kind == "no-signal" || f.Kind == "always-fail" || f.Kind == "flaky" || f.Kind == "stale" || f.Kind == "duplicate" {
				t.Errorf("%s wrongly flagged %s", id, f.Kind)
			}
		}
	}
	if s := qByID(q, "pricey-1"); !s.has("no-signal") || s.Cost30 < 100 {
		t.Errorf("pricey-1 = %+v", s)
	}
	if !qByID(q, "pricey-1").has("costly") {
		t.Error("an expensive case that never changes outcome is not marked costly")
	}
	t.Logf("suite: score %d, counts %v, parts %+v", q.Suite.Score, q.Suite.Counts, q.Suite.Parts)
}

func TestEvalPassKAndFlakyReporting(t *testing.T) {
	// 4 runs, 3 pass: pass@2 = 1 - C(1,2)/C(4,2) = 1; pass^2 = C(3,2)/C(4,2) = 0.5
	at, hat := uiEvalPassK(4, 3, 2)
	if at != 1 || hat != 0.5 {
		t.Fatalf("pass@2 %v pass^2 %v", at, hat)
	}
	if at, hat := uiEvalPassK(2, 1, 3); at != 0 || hat != 0 {
		t.Fatalf("k larger than n must give 0, got %v %v", at, hat)
	}
	q, _, _ := qRun(t)
	f := qByID(q, "flaky-1")
	if f.State != "flaky" || f.PassRate != 0.5 || f.PassHatK >= f.PassAtK || f.K != 4 {
		t.Fatalf("flaky-1 = %+v", f)
	}
	if !strings.Contains(f.Flags[0].Reason, "pass^") && !strings.Contains(f.Flags[len(f.Flags)-1].Reason, "pass^") {
		t.Fatalf("flaky reason does not teach pass^k: %+v", f.Flags)
	}
}

func TestEvalErrorsAreNotFailures(t *testing.T) {
	q, _, _ := qRun(t)
	c := qByID(q, "infra-1") // eeepe: four errors, one pass
	if c.Graded != 1 || c.Errors != 4 || c.PassRate != 1 || c.has("always-fail") {
		t.Fatalf("infra-1 = %+v", c)
	}
	d := qByID(q, "infra-2") // all errors: nothing graded, no pass-rate claim
	if d.Graded != 0 || d.Passed != 0 || d.has("always-fail") || d.has("no-signal") || d.State != "error" {
		t.Fatalf("infra-2 = %+v", d)
	}
	// Errors never raise the Solvable part.
	for _, p := range q.Suite.Parts {
		if p.Name == "Solvable" && p.Score < 80 {
			t.Fatalf("errors dragged Solvable down: %+v", p)
		}
	}
}

func TestEvalRegressionNamesTheCommitRange(t *testing.T) {
	now := time.Now()
	cases := []uiQCase{{ID: "r", Source: "session", Title: "Keep exports sorted", Checks: []string{"`go test ./...` passes"}, Cwd: "/x"}}
	out := map[string][]uiQOutcome{"r": {
		{At: now.Add(-6 * 24 * time.Hour), Status: "pass", Commit: "aaa111"},
		{At: now.Add(-3 * 24 * time.Hour), Status: "pass", Commit: "bbb222"},
		{At: now.Add(-1 * time.Hour), Status: "fail", Commit: "ccc333"},
	}}
	q := uiEvalAnalyse(cases, out, nil, now, qExists, uiEvalBudgetDefault(), 0)
	r := q.Cases[0].Regression
	if r == nil || r.Range != "bbb222..ccc333" || !q.Cases[0].has("regression") {
		t.Fatalf("regression = %+v", r)
	}
	// A pass more than 30 days ago is history, not a regression.
	out["r"][0].At, out["r"][1].At = now.Add(-60*24*time.Hour), now.Add(-50*24*time.Hour)
	if q = uiEvalAnalyse(cases, out, nil, now, qExists, uiEvalBudgetDefault(), 0); q.Cases[0].Regression != nil {
		t.Fatal("old pass reported as a regression")
	}
}

func TestEvalStaleDetectionUsesTheRepo(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep.go"), []byte("package x"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := uiQCase{ID: "s", Cwd: dir, Files: []string{"keep.go", "gone.go"}}
	if miss, n := uiEvalStaleFiles(c, uiEvalRepoExists); n != 2 || len(miss) != 1 || miss[0] != "gone.go" {
		t.Fatalf("partial: %v %d", miss, n)
	}
	c.Files = []string{"gone.go", "also/gone.go"}
	if miss, n := uiEvalStaleFiles(c, uiEvalRepoExists); n != 2 || len(miss) != 2 {
		t.Fatalf("all gone: %v %d", miss, n)
	}
	// Files named in the words count when none were recorded. Escapes outside the folder are ignored.
	c = uiQCase{ID: "w", Cwd: dir, Title: "Fix internal/removed/thing.go", Checks: []string{"see ../../etc/passwd.txt"}}
	if miss, n := uiEvalStaleFiles(c, uiEvalRepoExists); n != 1 || len(miss) != 1 {
		t.Fatalf("words: %v %d", miss, n)
	}
	if !uiEvalRepoExists("", "x/y.go") {
		t.Fatal("an unknown folder must not be called stale")
	}
}

func TestEvalCostAndBudgetCaps(t *testing.T) {
	q, _, _ := qRun(t)
	b := uiEvalBudget{MaxPerSuite: 12, DailyCap: 100, SamplePct: 0, DefaultK: 1}
	p := uiEvalMakePlan(q, b, 0, 1, time.Now())
	if p.Estimate > 12.0001 || p.Run == 0 || p.Skipped == 0 {
		t.Fatalf("suite cap not respected: %+v", p)
	}
	for _, it := range p.Items {
		switch {
		case strings.HasPrefix(it.ID, "stale-") && it.Action == "run":
			t.Errorf("stale case planned: %s", it.ID)
		case strings.HasPrefix(it.ID, "easy-") && it.Action == "run":
			t.Errorf("saturated case ran with a 0%% sample: %s", it.ID)
		}
	}
	// A daily cap that is nearly spent trims further.
	b = uiEvalBudget{MaxPerSuite: 0, DailyCap: 10, SamplePct: 0, DefaultK: 1}
	if p = uiEvalMakePlan(q, b, 9.5, 1, time.Now()); p.Estimate > 0.5+0.0001 {
		t.Fatalf("daily cap not respected: %+v", p)
	}
	// k multiplies the estimate and is capped.
	b = uiEvalBudget{SamplePct: 0, DefaultK: 1}
	p1 := uiEvalMakePlan(q, b, 0, 1, time.Now())
	p3 := uiEvalMakePlan(q, b, 0, 3, time.Now())
	if p3.Estimate < 2.9*p1.Estimate || uiEvalMakePlan(q, b, 0, 99, time.Now()).K != uiEvalMaxK {
		t.Fatalf("k: %v %v", p1.Estimate, p3.Estimate)
	}
	// Sampling picks roughly the requested share of saturated cases, the same ones all day.
	picked := 0
	for i := 0; i < 400; i++ {
		if uiEvalSampled(fmt.Sprintf("case-%d", i), time.Now(), 20) {
			picked++
		}
	}
	if picked < 40 || picked > 120 {
		t.Fatalf("20%% sample picked %d of 400", picked)
	}
	if uiEvalSampled("a", time.Now(), 20) != uiEvalSampled("a", time.Now(), 20) {
		t.Fatal("sample not stable within a day")
	}
	if uiEvalBudgetClean(uiEvalBudget{DailyCap: -1, SamplePct: 400, DefaultK: 99}).DefaultK != uiEvalMaxK {
		t.Fatal("budget not cleaned")
	}
}

func TestEvalPruneSuggestionsAreUniqueAndOnlySuggest(t *testing.T) {
	q, _, _ := qRun(t)
	seen := map[string]string{}
	kinds := map[string]int{}
	for _, p := range q.Prune {
		kinds[p.Kind]++
		for _, id := range p.Retire {
			if prev, dup := seen[id]; dup {
				t.Errorf("%s is in two suggestions: %s and %s", id, prev, p.ID)
			}
			seen[id] = p.ID
		}
		if p.Retire == nil || p.Subject == nil {
			t.Errorf("nil list would be null in JSON: %+v", p)
		}
		if p.Kind == "fix" && len(p.Retire) > 0 {
			t.Errorf("a fix suggestion must not retire anything: %+v", p)
		}
		if p.Kind == "merge" && (p.Keep == "" || len(p.Retire) == 0) {
			t.Errorf("merge without a keeper: %+v", p)
		}
	}
	if kinds["merge"] != 4 || kinds["retire"] < 2 || kinds["fix"] < 5 {
		t.Fatalf("prune kinds = %v", kinds)
	}
	for id, by := range seen {
		if strings.HasPrefix(id, "good-") {
			t.Errorf("a healthy case %s is suggested for retirement by %s", id, by)
		}
	}
}

func TestEvalRetireNeedsAClickAndRestoreUndoesIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	id := uiTestSessA
	uiDB().put("eval", id, uiEvalCase{Schema: uiEvalSchema, ID: id, Created: time.Now().UTC(), Folder: "repo", Cwd: repo, Task: "Fix the login bug.", Criteria: []string{"login works"}})
	before, _ := m.evalCase(id)
	q := m.evalQuality(time.Now())
	if len(q.Cases) != 1 || q.Cases[0].Retired {
		t.Fatalf("cases = %+v", q.Cases)
	}
	// Computing the report and its suggestions changes nothing.
	if len(uiEvalRetiredSet()) != 0 {
		t.Fatal("report retired something by itself")
	}
	if _, err := m.evalRetire([]string{"nope"}, "", false); err == nil {
		t.Fatal("retired an unknown case")
	}
	if _, err := m.evalRetire(nil, "", false); err == nil {
		t.Fatal("empty retire accepted")
	}
	if n, err := m.evalRetire([]string{id}, "duplicate", false); err != nil || n != 1 {
		t.Fatalf("retire: %d %v", n, err)
	}
	after, ok := m.evalCase(id)
	if !ok || after.Task != before.Task || len(after.Criteria) != len(before.Criteria) {
		t.Fatal("retiring changed or deleted the case")
	}
	q = m.evalQuality(time.Now())
	if !q.Cases[0].Retired || q.Cases[0].State != "skipped" || q.Suite.Retired != 1 || q.Suite.Cases != 0 {
		t.Fatalf("after retire: %+v", q.Cases[0])
	}
	if p := uiEvalMakePlan(q, uiEvalBudgetDefault(), 0, 1, time.Now()); p.Run != 0 {
		t.Fatalf("a retired case is planned: %+v", p)
	}
	if _, err := m.evalRetire([]string{id}, "", true); err != nil {
		t.Fatal(err)
	}
	if q = m.evalQuality(time.Now()); q.Cases[0].Retired {
		t.Fatal("restore did not undo")
	}
}

func TestEvalQualityEndpointsShape(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	srv, m, _ := uiTestServer(t, true)
	_ = m
	if r := uiDo(t, "GET", srv.URL+"/api/evals/quality", nil, nil); r.StatusCode != 401 {
		t.Fatalf("no token: %d", r.StatusCode)
	}
	var q struct {
		Suite     map[string]any   `json:"suite"`
		Cases     []map[string]any `json:"cases"`
		Clusters  []any            `json:"clusters"`
		Prune     []any            `json:"prune"`
		LastSuite map[string]any   `json:"lastSuite"`
	}
	uiReadJSON(t, uiDo(t, "GET", srv.URL+"/api/evals/quality", nil, uiAuthed), &q)
	if q.Cases == nil || q.Clusters == nil || q.Prune == nil || q.Suite["rated"] != false || q.Suite["budget"] == nil || q.Suite["counts"] == nil {
		t.Fatalf("shape = %+v", q)
	}
	var p struct {
		Items []any `json:"items"`
		K     int   `json:"k"`
	}
	uiReadJSON(t, uiDo(t, "GET", srv.URL+"/api/evals/plan?k=3", nil, uiAuthed), &p)
	if p.Items == nil || p.K != 3 {
		t.Fatalf("plan = %+v", p)
	}
	if r := uiDo(t, "POST", srv.URL+"/api/evals/retire", map[string]any{"ids": []string{"../x"}}, uiAuthed); r.StatusCode != 400 {
		t.Fatalf("unknown retire: %d", r.StatusCode)
	}
	if r := uiDo(t, "POST", srv.URL+"/api/evals/budget", map[string]any{"samplePct": 500, "defaultK": 1}, uiAuthed); r.StatusCode != 400 {
		t.Fatalf("bad budget: %d", r.StatusCode)
	}
	if r := uiDo(t, "POST", srv.URL+"/api/evals/suite/run", map[string]any{}, uiAuthed); r.StatusCode != 400 {
		t.Fatalf("empty suite run: %d", r.StatusCode)
	}
}

func TestEvalCountsFirstSkipsTheJudge(t *testing.T) {
	c := uiEvalCase{Observed: uiEvalObserved{Edits: 3}}
	if s, why, ok := uiEvalCountsVerdict(c, 0); !ok || s != "fail" || !strings.Contains(why, "Counts") {
		t.Fatalf("%s %s %v", s, why, ok)
	}
	if _, _, ok := uiEvalCountsVerdict(c, 2); ok {
		t.Fatal("counts decided a run that changed files")
	}
	if _, _, ok := uiEvalCountsVerdict(uiEvalCase{}, 0); ok {
		t.Fatal("counts decided a case that needs no edits")
	}
}

// TestSeedEvalCorpus writes the corpus into the current Cully folder for a live look at the page.
// It does nothing unless CULLY_SEED_EVALS names an empty git folder to use as the project.
func TestSeedEvalCorpus(t *testing.T) {
	repo := os.Getenv("CULLY_SEED_EVALS")
	if repo == "" {
		t.Skip("set CULLY_SEED_EVALS to seed")
	}
	labels, order := qCorpus()
	now := time.Now().UTC()
	cases, out := qBuild(labels, order, now)
	for _, f := range []string{"auth/login.go"} {
		_ = os.MkdirAll(filepath.Join(repo, filepath.Dir(f)), 0o755)
	}
	for _, id := range order {
		for _, f := range labels[id].files {
			if qExists(repo, f) {
				p := filepath.Join(repo, f)
				_ = os.MkdirAll(filepath.Dir(p), 0o755)
				_ = os.WriteFile(p, []byte("package x\n"), 0o644)
			}
		}
	}
	_ = os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module demo\n"), 0o644)
	_ = exec.Command("git", "-C", repo, "init", "-q").Run()
	_ = exec.Command("git", "-C", repo, "add", "-A").Run()
	_ = exec.Command("git", "-C", repo, "-c", "user.email=a@b", "-c", "user.name=t", "commit", "-qm", "seed").Run()
	for i, c := range cases {
		sid := fmt.Sprintf("%08x-0000-4000-8000-%012x", i+1, i+1)
		checks := c.Checks
		if i == 0 { // one case with words a program could check, and one already in an executable form
			checks = append(append([]string{}, checks...), "auth/login.go exists", "All tests pass with `go test ./...`", "file exists: auth/login.go")
		}
		uiDB().put("eval", sid, uiEvalCase{Schema: uiEvalSchema, ID: sid, Created: c.Created, Folder: "demo", Cwd: repo, Task: c.Title, Criteria: checks,
			Observed: uiEvalObserved{Completed: "yes", Files: c.Files, Edits: 1}})
		for j, o := range out[c.ID] {
			rid := fmt.Sprintf("seed-%d-%d", i, j)
			reason := "The checks were met."
			if o.Status == "fail" {
				reason = "The second check was not met: the agent changed a file but did not run the tests."
			} else if o.Status == "error" {
				reason = "The judge could not answer. Look at the agent's work yourself."
			}
			uiDB().put("evalrun", rid, uiEvalRun{ID: rid, EvalID: sid, Task: c.Title, Started: o.At, Ended: o.At.Add(time.Minute), Status: o.Status, Reason: reason, Files: 1, Seconds: 60, Harness: "claude", Cost: o.Cost, Commit: o.Commit, Judged: true,
				JudgeHarness: []string{"codex", "claude"}[j%2], JudgeModel: []string{"", "haiku"}[j%2], JudgeSame: j%2 == 1, JudgeNote: "No other harness is installed, so the same family judged its own work."})
		}
	}
	t.Logf("seeded %d cases", len(cases))
}
