package cully

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

var gateNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// gateEv makes n sessions over `days` distinct days ending a day before gateNow, each lasting sec seconds.
func gateEv(prefix string, n, days, sec int) []uiEvidence {
	var out []uiEvidence
	harness := []string{"claude", "codex", "cursor"}
	for i := 0; i < n; i++ {
		out = append(out, uiEvidence{ID: prefix + strconv.Itoa(i), Agent: harness[i%3], Title: "Fix the flaky login " + strconv.Itoa(i), At: gateNow.Add(-time.Duration(24*(1+i%days)) * time.Hour), Sec: sec})
	}
	return out
}

func gateRep(ev []uiEvidence) uiRepeat {
	return uiRepeat{Kind: "goal", Folder: "app", Path: "/w/app", Count: len(ev), Days: 3, Evidence: ev, Examples: []string{"Fix the flaky login test"}}
}

func gateProp(name, role, sched string, groups ...string) uiAgentSuggestion {
	g := map[string]bool{}
	for _, x := range groups {
		g[x] = true
	}
	if len(g) == 0 {
		g["read"] = true
	}
	return uiAgentSuggestion{Name: name, Role: role, Instructions: "Read only. Never merge or push.", Groups: g, Schedule: sched, Folder: "/w/app"}
}

// ---- similarity

type simPair struct {
	a, b string
	dup  bool
}

// Labelled by hand, before the thresholds were chosen: pairs a person would call the same job, and pairs that
// share words but are different jobs.
var simPairs = []simPair{
	{"PR status watcher. Reports open pull requests and what blocks them.", "Pull request monitor. Watches open PRs and summarizes their status.", true},
	{"Test guardian. Runs the test suite after changes and reports failures.", "Test suite guard. Runs all tests after a change and tells me what failed.", true},
	{"Release notes writer. Drafts release notes from merged changes.", "Release note drafter. Writes release notes out of the merged changes.", true},
	{"Dependency checker. Lists outdated dependencies and flags security fixes.", "Outdated package reporter. Reports outdated packages and flags security fixes.", true},
	{"Secret scanner. Scans commits for leaked credentials and keys.", "Credential leak guard. Looks for secrets and credentials in new commits.", true},
	{"CI failure triager. Looks at failing pipeline runs and explains why they broke.", "Failing build explainer. Explains why the pipeline broke for failing builds.", true},
	{"Docs freshness. Checks README and docs for outdated commands.", "Docs drift checker. Finds docs that no longer match the code.", true},
	{"Independent reviewer. Looks at a finished change with fresh eyes, runs the project's own checks, and says what is proven.", "Second-opinion reviewer. Reviews finished work independently, runs the checks, reports what is proven and what is only claimed.", true},
	{"Handoff keeper. Writes a short progress note and next step at a milestone.", "Progress note writer. At milestones writes a progress note with the next step.", true},
	{"Always run go vet before committing.", "Vet before commit. Always run go vet before every commit.", true},
	{"Standup digest. Summarizes yesterday's commits for the daily standup.", "Daily summary. Recaps yesterday's commits for standup.", true},
	{"Flaky test hunter. Finds tests that fail intermittently and lists them.", "Flaky test finder. Finds intermittently failing tests and reports them.", true},

	{"PR status watcher. Reports open pull requests and what blocks them.", "Release notes writer. Drafts release notes from merged changes.", false},
	{"Test guardian. Runs the test suite after changes and reports failures.", "Test data generator. Generates realistic fixtures for the test suite.", false},
	{"Dependency checker. Lists outdated dependencies and flags security fixes.", "Docs freshness. Checks README and docs for outdated commands.", false},
	{"Secret scanner. Scans commits for leaked credentials and keys.", "Commit message coach. Rewrites commit messages to the imperative mood.", false},
	{"CI failure triager. Looks at failing pipeline runs and explains why they broke.", "Pipeline cost reviewer. Reviews how long pipeline runs take and what they cost.", false},
	{"Independent reviewer. Looks at a finished change with fresh eyes and says what is proven.", "Terraform plan reviewer. Reads a terraform plan and flags destructive changes.", false},
	{"Handoff keeper. Writes a short progress note and next step at a milestone.", "Incident postmortem drafter. Drafts a postmortem from the incident sessions.", false},
	{"Always run go vet before committing.", "Never force push to main.", false},
	{"Release notes writer. Drafts release notes from merged changes.", "Changelog gardener. Removes duplicate lines from the changelog.", false},
	{"Flaky test hunter. Finds tests that fail intermittently and lists them.", "Test guardian. Runs the test suite after changes and reports failures.", false},
	{"Schema migration reviewer. Reviews database migrations for locking and data loss.", "Billing migration helper. Migrates the billing module to the v2 API.", false},
	{"Accessibility audit. Checks pages for missing labels and contrast problems.", "Security review. Checks code for injection and authorization problems.", false},
	// held out: written after the thresholds were set, and not used to change them
	{"Lint fixer. Applies the formatter and fixes lint warnings in changed files.", "Style cleaner. Runs the formatter and corrects lint warnings in the files that changed.", true},
	{"Log reader. Reads the staging logs each morning and reports new error patterns.", "Error log summarizer. Summarizes new error patterns found in the staging logs every morning.", true},
	{"Onboarding guide. Answers questions from new teammates about how to set up the repo.", "New hire helper. Helps new teammates with questions about setting up the repository.", true},
	{"Schema diff reporter. Reports changes between the database schema and the models.", "Model drift checker. Compares ORM models with the live database schema and lists differences.", true},
	{"Lint fixer. Applies the formatter and fixes lint warnings in changed files.", "Lint config auditor. Reviews the linter configuration for rules that are disabled.", false},
	{"Log reader. Reads the staging logs each morning and reports new error patterns.", "Log retention manager. Deletes staging logs older than thirty days.", false},
	{"Onboarding guide. Answers questions from new teammates about how to set up the repo.", "Offboarding checker. Lists the access that a departing teammate still has.", false},
	{"Schema diff reporter. Reports changes between the database schema and the models.", "Schema backup runner. Takes a nightly backup of the database schema.", false},
	// same subject, a different job: the hard negatives
	{"PR status watcher. Reports open pull requests and what blocks them.", "PR description writer. Writes the description of a pull request from its diff.", false},
	{"Dependency checker. Lists outdated dependencies and flags security fixes.", "Dependency upgrader. Applies dependency upgrades and runs the tests.", false},
	{"Secret scanner. Scans commits for leaked credentials and keys.", "Credential rotation reminder. Reminds me when a key is due to be rotated.", false},
	{"Docs freshness. Checks README and docs for outdated commands.", "Docs translator. Translates the docs into Spanish.", false},
	{"Test guardian. Runs the test suite after changes and reports failures.", "Test coverage reporter. Reports which packages have no tests.", false},
	{"Release notes writer. Drafts release notes from merged changes.", "Release tagger. Creates the release tag and pushes it after the checks pass.", false},
	{"CI failure triager. Looks at failing pipeline runs and explains why they broke.", "CI cache cleaner. Deletes old pipeline caches to save space.", false},
}

func TestSimilarityPrecisionAndRecallOnLabelledPairs(t *testing.T) {
	tp, fp, fn, tn := 0, 0, 0, 0
	for _, p := range simPairs {
		sc := uiTextSim(p.a, p.b)
		t.Logf("%.2f dup=%v  %.40s / %.40s", sc, p.dup, p.a, p.b)
		got := sc >= uiGate.Block
		switch {
		case got && p.dup:
			tp++
		case got && !p.dup:
			fp++
			t.Logf("false positive %.2f: %q / %q", sc, p.a, p.b)
		case !got && p.dup:
			fn++
			t.Logf("missed duplicate %.2f: %q / %q", sc, p.a, p.b)
		default:
			tn++
		}
	}
	prec, rec := float64(tp)/float64(tp+fp), float64(tp)/float64(tp+fn)
	t.Logf("similarity at %.2f: tp=%d fp=%d fn=%d tn=%d precision=%.2f recall=%.2f", uiGate.Block, tp, fp, fn, tn, prec, rec)
	if prec < 0.95 || rec < 0.8 {
		t.Fatalf("precision %.2f recall %.2f", prec, rec)
	}
	// Identical text is 1, nothing shared is 0, and the order does not matter.
	if uiTextSim("Test guardian runs tests", "Test guardian runs tests") < 0.99 || uiTextSim("kubernetes ingress cluster", "spreadsheet invoice billing") > 0.05 {
		t.Fatal("bounds")
	}
	if a, b := uiTextSim(simPairs[0].a, simPairs[0].b), uiTextSim(simPairs[0].b, simPairs[0].a); a != b {
		t.Fatalf("not symmetric: %v %v", a, b)
	}
}

func TestEvidenceOverlap(t *testing.T) {
	a, b := gateEv("a", 6, 3, 60), gateEv("a", 4, 3, 60)
	if uiEvidenceOverlap(a, b) != 1 || uiEvidenceOverlap(a, gateEv("z", 6, 3, 60)) != 0 || uiEvidenceOverlap(nil, a) != 0 {
		t.Fatal("overlap")
	}
}

// ---- the gate, one rule at a time

func gateCtx(items ...uiCatItem) uiGateCtx { return uiGateCtx{Items: items, Now: gateNow} }

func TestGateRules(t *testing.T) {
	good := gateEv("g", 6, 3, 900)
	cases := []struct {
		name string
		prop uiAgentSuggestion
		rep  uiRepeat
		ctx  uiGateCtx
		hold string // the expected reason, or "" to pass
	}{
		{"passes with enough evidence and nothing similar", gateProp("API contract checker", "Compares the API handlers with the OpenAPI spec and reports drift between them.", "daily"), gateRep(good), gateCtx(), ""},
		{"two sessions on one day is not a pattern", gateProp("API contract checker", "Compares the API handlers with the OpenAPI spec and reports drift between them.", "daily"), gateRep(gateEv("t", 2, 1, 900)), gateCtx(), gateEvidence},
		{"three sessions on one day is not a pattern", gateProp("API contract checker", "Compares the API handlers with the OpenAPI spec and reports drift between them.", "daily"), gateRep(gateEv("t", 3, 1, 900)), gateCtx(), gateEvidence},
		{"three sessions over two days is the floor", gateProp("API contract checker", "Compares the API handlers with the OpenAPI spec and reports drift between them.", "daily"), gateRep(gateEv("t", 3, 2, 900)), gateCtx(), ""},
		{"an agent's own runs do not count as repeated work", gateProp("API contract checker", "Compares the API handlers with the OpenAPI spec and reports drift between them.", "daily"),
			gateRep(func() []uiEvidence {
				e := gateEv("s", 6, 3, 900)
				for i := range e {
					e[i].Title = "Standup digest"
				}
				return e
			}()), uiGateCtx{Now: gateNow, Agents: []uiIdentity{{Name: "Standup digest"}}}, gateEvidence},
		{"a stale habit expires", gateProp("API contract checker", "Compares the API handlers with the OpenAPI spec and reports drift between them.", "daily"),
			gateRep(func() []uiEvidence {
				e := gateEv("s", 6, 3, 900)
				for i := range e {
					e[i].At = gateNow.Add(-45 * 24 * time.Hour)
				}
				return e
			}()), gateCtx(), gateEvidence},
		{"duplicate of an existing agent", gateProp("Pull request monitor", "Watches open PRs and summarizes their status.", "hourly"), gateRep(good),
			gateCtx(uiCatItem{Kind: "agent", ID: "a1", Name: "PR status watcher", Text: uiAgentText("PR status watcher", "Reports open pull requests and what blocks them.", "Read only. Never merge or push.")}), gateDuplicate},
		{"updating an existing agent is not a duplicate of it", func() uiAgentSuggestion {
			p := gateProp("PR status watcher", "Reports open pull requests and what blocks them, with review age.", "hourly")
			p.Replaces = "a1"
			return p
		}(), gateRep(good), gateCtx(uiCatItem{Kind: "agent", ID: "a1", Name: "PR status watcher", Text: uiAgentText("PR status watcher", "Reports open pull requests and what blocks them.", "Read only. Never merge or push.")}), ""},
		{"duplicate of a workflow rule", gateProp("Vet before commit", "Always run go vet before every commit to catch mistakes early.", ""), gateRep(good),
			gateCtx(uiCatItem{Kind: "rule", Name: "vet", Text: "Always run go vet before committing."}), gateDuplicate},
		{"duplicate of a background job", gateProp("Remote fetcher", "Fetches all git remotes and prunes deleted branches.", "daily", "read", "commands"), gateRep(good),
			gateCtx(uiCatItem{Kind: "job", Name: "fetch-all", Text: "fetch all git fetch --all --prune"}), gateDuplicate},
		{"duplicate of a skill", gateProp("Release checklist runner", "Walks through the checklist for cutting a release of the app.", ""), gateRep(good),
			gateCtx(uiCatItem{Kind: "skill", Name: "release-checklist", Text: "release-checklist Checklist for cutting a release of the app"}), gateDuplicate},
		{"duplicate of a proposal already waiting", gateProp("Flaky test finder", "Finds intermittently failing tests and reports them.", "daily"), gateRep(good),
			gateCtx(uiCatItem{Kind: "proposal", ID: "p1", Name: "Flaky test hunter", Text: uiAgentText("Flaky test hunter", "Finds tests that fail intermittently and lists them.", "")}), gateDuplicate},
		{"same sessions as a waiting proposal, however worded", gateProp("Login stabiliser", "Keeps the sign in flow steady across changes in auth code.", "daily"), gateRep(good),
			gateCtx(uiCatItem{Kind: "proposal", ID: "p1", Name: "Something else", Text: "unrelated words", Evidence: good}), gateSame},
		{"dismissed yesterday stays quiet", gateProp("Migration progress tracker", "Tracks how far each database migration has progressed.", "daily"), gateRep(good),
			gateCtx(uiCatItem{Kind: "dismissed", ID: "d1", Name: "Migration tracker", Text: uiAgentText("Migration tracker", "Tracks the progress of every database migration.", ""), Decided: gateNow.Add(-12 * time.Hour)}), gateDismissed},
		{"dismissed with the same sessions stays quiet", gateProp("Login stabiliser", "Keeps the sign in flow steady across changes in auth code.", "daily"), gateRep(good),
			gateCtx(uiCatItem{Kind: "dismissed", ID: "d1", Name: "Other", Text: "unrelated words", Evidence: good, Decided: gateNow.Add(-5 * 24 * time.Hour)}), gateDismissed},
		{"dismissed 45 days ago may return", gateProp("Migration progress tracker", "Tracks how far each database migration has progressed.", "daily"), gateRep(good),
			gateCtx(uiCatItem{Kind: "dismissed", ID: "d1", Name: "Migration tracker", Text: uiAgentText("Migration tracker", "Tracks the progress of every database migration.", ""), Decided: gateNow.Add(-45 * 24 * time.Hour)}), ""},
		{"dismissed 3 days ago returns with three new sessions", gateProp("Migration progress tracker", "Tracks how far each database migration has progressed.", "daily"), gateRep(good),
			gateCtx(uiCatItem{Kind: "dismissed", ID: "d1", Name: "Migration tracker", Text: uiAgentText("Migration tracker", "Tracks the progress of every database migration.", ""), Evidence: gateEv("old", 6, 3, 60), Decided: gateNow.Add(-80 * time.Hour)}), ""},
		{"one command on a timer is a job", gateProp("Nightly test runner", "Runs the test suite every night and reports failures.", "daily", "read", "commands"), gateRep(good), gateCtx(), gateSimpler},
		{"guidance is a rule", gateProp("Naming convention keeper", "Make sure new files follow the project naming convention.", ""), gateRep(good), gateCtx(), gateSimpler},
		{"a procedure is a skill", gateProp("Bug report template", "A template to file bug reports step by step.", ""), gateRep(good), gateCtx(), gateSimpler},
		{"judgement keeps it an agent", gateProp("CI failure triager", "Looks at failing pipeline runs, explains why they broke and which change caused it.", "daily", "read", "commands"), gateRep(good), gateCtx(), ""},
		{"hourly editing agent for a few minutes of work is not worth it", gateProp("Typo fixer", "Corrects spelling mistakes in comments throughout the codebase.", "hourly", "read", "edit"), gateRep(gateEv("t", 6, 3, 40)), gateCtx(), gateWorth},
		{"a vague role is held", gateProp("Helper", "Helps with various things.", "daily"), gateRep(good), gateCtx(), gateVague},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.prop.Evidence = c.rep.Evidence
			v := uiGateProposal(c.prop, c.rep, c.ctx)
			switch {
			case c.hold == "" && v.Hold:
				t.Fatalf("held (%s): %s", v.Code, v.Reason)
			case c.hold != "" && (!v.Hold || v.Code != c.hold):
				t.Fatalf("hold = %v %q (%s), want %q", v.Hold, v.Code, v.Reason, c.hold)
			}
			if v.Hold && v.Reason == "" {
				t.Fatal("a held proposal has no reason")
			}
			if !v.Hold && (v.Info.EV == nil || v.Info.Kill == "" || v.Info.EV.Line == "" || v.Info.EV.Verdict == "") {
				t.Fatalf("a proposal that passes carries no expected value or kill criteria: %+v", v.Info)
			}
		})
	}
}

func TestGateCapOnWaitingProposals(t *testing.T) {
	rep := gateRep(gateEv("g", 6, 3, 900))
	ctx := gateCtx()
	ctx.Pending = uiGate.PendingMax - 1
	if v := uiGatePattern(rep, ctx); v != nil {
		t.Fatalf("held below the cap: %+v", v)
	}
	ctx.Pending = uiGate.PendingMax
	if v := uiGatePattern(rep, ctx); v == nil || v.Code != gateCap {
		t.Fatalf("not capped: %+v", v)
	}
}

func TestGateSimilarMatchNamesTheItemAndScore(t *testing.T) {
	p := gateProp("Pull request monitor", "Watches open PRs and summarizes their status.", "hourly")
	ctx := gateCtx(uiCatItem{Kind: "agent", ID: "a1", Name: "PR status watcher", Text: uiAgentText("PR status watcher", "Reports open pull requests and what blocks them.", "Read only. Never merge or push.")})
	v := uiGateProposal(p, gateRep(gateEv("g", 6, 3, 900)), ctx)
	if !v.Hold || v.Match == nil || v.Match.Name != "PR status watcher" || v.Match.Kind != "agent" || v.Match.Score < 58 || !strings.Contains(v.Reason, "PR status watcher") || !strings.Contains(v.Reason, "%") {
		t.Fatalf("verdict = %+v", v)
	}
}

func TestExpectedValueUsesSimilarRunsAndSaysWhereTheNumberCameFrom(t *testing.T) {
	agents := []uiIdentity{{Name: "CI failure triager", Role: "Looks at failing pipeline runs and explains why they broke.", Runs: []uiIdentityRun{{Status: "done", Tokens: 60000}, {Status: "done", Tokens: 80000}, {Status: "done", Tokens: 100000}, {Status: "failed", Tokens: 900000}}}}
	p := gateProp("Pipeline failure explainer", "Explains why failing pipeline runs broke.", "daily")
	ev := uiEstimateValue(p, gateRep(gateEv("g", 6, 3, 1200)), uiGateCtx{Agents: agents, Now: gateNow})
	if ev.RunsPerWeek != 7 || ev.TokensPerRun != 80000 || !strings.Contains(ev.TokensFrom, "CI failure triager") || ev.TokensPerWeek != 560000 {
		t.Fatalf("ev = %+v", ev)
	}
	none := uiEstimateValue(p, gateRep(gateEv("g", 6, 3, 1200)), gateCtx())
	if !strings.Contains(none.TokensFrom, "default guess") || none.TokensPerRun != 40000 {
		t.Fatalf("default = %+v", none)
	}
	if ev.Basis != "measured" || !strings.HasPrefix(ev.Line, "Measured from recorded runs: ") || none.Basis != "default" || !strings.HasPrefix(none.Line, "Estimate from defaults, not measured: ") {
		t.Fatalf("basis = %q / %q, lines %q / %q", ev.Basis, none.Basis, ev.Line, none.Line)
	}
	// Two measured runs are not enough yet: the guess stays until the third.
	two := []uiIdentity{{Name: "CI failure triager", Role: "Looks at failing pipeline runs and explains why they broke.", Runs: []uiIdentityRun{{Status: "done", Tokens: 60000}, {Status: "done", Tokens: 80000}}}}
	if ev2 := uiEstimateValue(p, gateRep(gateEv("g", 6, 3, 1200)), uiGateCtx{Agents: two, Now: gateNow}); ev2.Basis != "default" || ev2.TokensPerRun != 40000 {
		t.Fatalf("two runs = %+v", ev2)
	}
	// On demand, runs follow how often the work happened: 6 sessions over a week or so is about 6 a week.
	od := uiEstimateValue(gateProp("X agent", "does the thing well", ""), gateRep(gateEv("g", 6, 3, 1200)), gateCtx())
	if od.RunsPerWeek < 5 || od.RunsPerWeek > 7 {
		t.Fatalf("on demand runs = %v", od.RunsPerWeek)
	}
}

func TestSchedulesGiveRunsPerWeek(t *testing.T) {
	for s, want := range map[string]float64{"hourly": 168, "daily": 7, "weekdays": 5, "every 6h": 28} {
		if got := uiRunsPerWeek(s, gateRep(nil)); got != want {
			t.Errorf("%s: %v want %v", s, got, want)
		}
	}
}

// ---- the whole corpus: how many proposals were redundant before and after the gate

type gateCand struct {
	p      uiAgentSuggestion
	rep    uiRepeat
	label  string // good, or the reason it is unneeded: duplicate, dismissed, simpler, weak
	folder string
}

func gateCorpus() (agents []uiIdentity, ctx uiGateCtx, cands []gateCand) {
	mk := func(id, name, role, sched string, enabled bool, created int, runs ...uiIdentityRun) uiIdentity {
		a := uiIdentity{ID: id, Name: name, Role: role, Instructions: "Read only. Never merge or push.", Approved: true, Scope: "project", Folder: "/w/app", Groups: map[string]bool{"read": true}, Schedule: sched, Enabled: enabled, Created: gateNow.Add(-time.Duration(created) * 24 * time.Hour), Runs: runs}
		if len(runs) > 0 {
			a.LastRun = runs[0].Started
		}
		return a
	}
	run := func(daysAgo int, status, sum string, tok int) uiIdentityRun {
		return uiIdentityRun{ID: "r" + strconv.Itoa(daysAgo) + status, Started: gateNow.Add(-time.Duration(daysAgo) * 24 * time.Hour), Status: status, Summary: sum, Tokens: tok}
	}
	var ok = func(n int, sum string, tok int) []uiIdentityRun {
		var rs []uiIdentityRun
		for i := 0; i < n; i++ {
			rs = append(rs, run(i+1, "done", sum+" run "+strconv.Itoa(i)+" found item "+strconv.Itoa(i*7), tok))
		}
		return rs
	}
	agents = []uiIdentity{
		mk("a1", "PR status watcher", "Reports open pull requests and what blocks them.", "hourly", true, 40, ok(5, "Three open pull requests, one blocked on review by the platform team", 52000)...),
		mk("a2", "Test guardian", "Runs the test suite after changes and reports failures.", "daily", true, 40, ok(5, "Test suite passed except the billing package which timed out twice", 70000)...),
		mk("a3", "Release notes writer", "Drafts release notes from merged changes.", "", false, 40, ok(2, "Drafted notes covering fourteen merged changes since the last tag", 90000)...),
		mk("a4", "Dependency checker", "Lists outdated dependencies and flags security fixes.", "weekdays", true, 40, ok(5, "Two outdated modules and one security advisory for the yaml parser", 45000)...),
		mk("a5", "Independent reviewer", "Looks at a finished change with fresh eyes, runs the project's own checks, and says what is proven and what is only claimed.", "", false, 40, ok(3, "Proven: tests pass. Claimed but unproven: the migration is reversible", 110000)...),
		mk("a6", "Handoff keeper", "At a milestone, writes a short progress note and a next step so a fresh session starts from the real state of the work.", "", false, 40, ok(2, "Wrote the progress note listing the half done parser and the next step", 30000)...),
		mk("a7", "Loop breaker", "Reads sessions where the same call failed three or more times and writes the one change that would have stopped it.", "", false, 40),
		// near-duplicates of the above, as a person ends up with when each idea was approved on its own
		mk("a8", "Pull request monitor", "Watches open PRs and summarizes their status.", "hourly", true, 30, ok(5, "Three open pull requests, one blocked on review by the platform team", 50000)...),
		mk("a9", "CI failure triager", "Looks at failing pipeline runs and explains why they broke.", "daily", true, 30, ok(4, "The lint stage broke on a missing import in the auth package", 65000)...),
		mk("a10", "Failing build explainer", "Explains why the pipeline broke, for failing builds.", "daily", true, 30, ok(4, "Build broke because the lint stage found a missing import in auth", 66000)...),
		mk("a11", "Docs freshness", "Checks README and docs for outdated commands.", "weekdays", true, 25, ok(4, "README mentions make dev but the target was renamed to make run", 40000)...),
		mk("a12", "Docs drift checker", "Finds docs that no longer match the code.", "weekdays", true, 25, ok(4, "Docs describe the old config flag that the code no longer reads", 41000)...),
		mk("a13", "Secret scanner", "Scans commits for leaked credentials and keys.", "daily", true, 20, ok(5, "No secrets found in the six new commits reviewed today", 30000)...),
		mk("a14", "Credential leak guard", "Looks for secrets and credentials in new commits.", "daily", true, 20, ok(5, "No secrets found in the six new commits examined today", 31000)...),
		// one-off tasks that were made into agents
		mk("a15", "Migrate billing to v2", "One time job: migrate the billing module to the v2 API this week.", "", false, 12, run(10, "done", "Moved the invoice handlers to the v2 client and updated their tests accordingly", 300000)),
		mk("a16", "Rename user table", "Rename the user table and update every query. A migration for this release.", "", false, 12),
		// a job in agent clothing
		mk("a17", "Lint runner", "Runs the linter every hour and reports the output.", "hourly", true, 15, ok(5, "Linter output: 0 problems found in the sources", 20000)...),
		// never ran, always failing, always empty, idle
		mk("a18", "Changelog gardener", "Removes duplicate lines from the changelog.", "daily", true, 20),
		mk("a19", "Perf profiler", "Profiles the hot paths in the request handlers and reports regressions.", "daily", true, 25, run(1, "failed", "The profiler binary was not found", 20000), run(2, "failed", "The profiler binary was not found", 21000), run(3, "failed", "The profiler binary was not found", 20500), run(4, "failed", "The profiler binary was not found", 20000), run(5, "failed", "The profiler binary was not found", 20000)),
		mk("a20", "Quiet watcher", "Watches the staging cluster for restarts.", "hourly", true, 25, run(1, "done", "Nothing to report.", 30000), run(2, "done", "Nothing to report.", 30000), run(3, "done", "No changes.", 30000), run(4, "done", "All clear, nothing to report.", 30000), run(5, "done", "Nothing to report.", 30000)),
		mk("a21", "Standup digest", "Summarizes yesterday's commits for the daily standup.", "weekdays", true, 22, ok(4, "Yesterday: eleven commits, mostly the parser rewrite and two auth fixes", 35000)...),
		mk("a22", "Daily summary", "Recaps yesterday's commits for standup.", "weekdays", true, 22, ok(4, "Yesterday: eleven commits, mostly the parser rewrite and two auth fixes", 34000)...),
		mk("a23", "Legacy table mover", "Helps move legacy database tables into the new tool.", "", false, 120, run(70, "done", "Moved four legacy migrations into the new migration tool successfully", 80000)),
	}
	ctx = uiGateCtx{Agents: agents, Now: gateNow}
	for _, a := range agents {
		ctx.Items = append(ctx.Items, uiCatItem{Kind: "agent", ID: a.ID, Name: a.Name, Text: uiAgentText(a.Name, a.Role, a.Instructions), Folder: a.Folder})
	}
	ctx.Items = append(ctx.Items,
		uiCatItem{Kind: "rule", Name: "vet", Text: "Always run go vet before committing."},
		uiCatItem{Kind: "rule", Name: "force", Text: "Never force push to the main branch."},
		uiCatItem{Kind: "job", Name: "nightly-go-tests", Text: "nightly go tests go -C /w/app test ./..."},
		uiCatItem{Kind: "job", Name: "fetch-all", Text: "fetch all git -C /w/app fetch --all --prune"},
		uiCatItem{Kind: "skill", Name: "release-checklist", Text: "release-checklist Step by step checklist for cutting a release of the app"},
		uiCatItem{Kind: "skill", Name: "pr-description", Text: "pr-description Template for pull request descriptions with test notes"},
		uiCatItem{Kind: "proposal", ID: "p1", Name: "Flaky test hunter", Text: uiAgentText("Flaky test hunter", "Finds tests that fail intermittently and lists them.", ""), Evidence: gateEv("flaky", 6, 3, 600)},
		uiCatItem{Kind: "dismissed", ID: "d1", Name: "Migration tracker", Text: uiAgentText("Migration tracker", "Tracks the progress of every database migration.", ""), Evidence: gateEv("mig", 5, 3, 600), Decided: gateNow.Add(-12 * time.Hour)},
		uiCatItem{Kind: "dismissed", ID: "d2", Name: "Commit message coach", Text: uiAgentText("Commit message coach", "Rewrites commit messages to the imperative mood.", ""), Evidence: gateEv("cmt", 5, 3, 600), Decided: gateNow.Add(-45 * 24 * time.Hour)},
	)
	good := gateEv("g", 6, 3, 1200)
	c := func(label string, p uiAgentSuggestion, rep uiRepeat) {
		p.Evidence = rep.Evidence
		cands = append(cands, gateCand{p: p, rep: rep, label: label})
	}
	rep := gateRep(good)
	// worth proposing
	c("good", gateProp("API contract checker", "Compares the API handlers with the OpenAPI spec and reports drift between them.", "daily"), rep)
	c("good", gateProp("Incident postmortem drafter", "Drafts a postmortem from the incident sessions and lists follow-up actions.", ""), rep)
	c("good", gateProp("Terraform plan reviewer", "Reads a terraform plan and flags destructive changes before they are applied.", "", "read", "commands"), rep)
	c("good", gateProp("Schema migration reviewer", "Reviews database migrations for table locks and possible data loss.", ""), rep)
	c("good", gateProp("Accessibility auditor", "Checks pages for missing labels and contrast problems and lists each.", "weekdays"), rep)
	c("good", gateProp("Commit message coach", "Rewrites commit messages to the imperative mood with a short subject.", ""), rep) // dismissed 45 days ago: may return
	// reworded copies of agents, rules, jobs, skills
	c("duplicate", gateProp("Pull request status tracker", "Tracks open pull requests and reports what blocks each.", "hourly"), rep)
	c("duplicate", gateProp("Test suite guard", "Runs all tests after each change and tells me which failed.", "daily", "read", "commands"), rep)
	c("duplicate", gateProp("Release note drafter", "Writes release notes out of the merged changes.", ""), rep)
	c("duplicate", gateProp("Outdated package reporter", "Reports outdated packages and flags security fixes.", "weekdays"), rep)
	c("duplicate", gateProp("Second-opinion reviewer", "Reviews finished work independently, runs the checks, reports what is proven and what is only claimed.", ""), rep)
	c("duplicate", gateProp("Flaky test finder", "Finds intermittently failing tests and reports them.", "daily"), rep)
	c("duplicate", gateProp("Remote fetcher", "Fetches all git remotes and prunes deleted branches every night.", "daily", "read", "commands"), rep)
	c("duplicate", gateProp("Vet before commit", "Always run go vet before every commit to catch mistakes early.", ""), rep)
	c("duplicate", gateProp("Release checklist runner", "Walks through the step by step checklist for cutting a release of the app.", ""), rep)
	c("duplicate", gateProp("Standup recap", "Recaps yesterday's commits for the standup.", "weekdays"), rep)
	// dismissed yesterday
	c("dismissed", gateProp("Migration progress tracker", "Tracks how far each database migration has progressed.", "daily"), rep)
	// a simpler tool does it
	c("simpler", gateProp("Nightly test runner", "Runs the test suite every night and reports failures.", "daily", "read", "commands"), rep)
	c("simpler", gateProp("Naming convention keeper", "Make sure new files follow the project naming convention.", ""), rep)
	c("simpler", gateProp("Bug report template", "A template to file bug reports step by step.", ""), rep)
	c("simpler", gateProp("Build runner", "Runs the build every hour and reports whether it compiled.", "hourly", "read", "commands"), rep)
	// weak
	c("weak", gateProp("Helper", "Helps with various things.", "daily"), rep)
	c("weak", gateProp("Typo fixer", "Corrects spelling mistakes in comments throughout the codebase.", "hourly", "read", "edit"), gateRep(gateEv("t", 6, 3, 40)))
	c("weak", gateProp("Login stabiliser", "Keeps the sign in flow steady across changes in auth code.", "daily"), gateRep(gateEv("l", 2, 1, 900)))
	return
}

// uiOldPipeline is what the worker did before the gate: the name and role filter, nothing else.
func uiOldPipeline(c gateCand, agents []uiIdentity, ctx uiGateCtx) bool {
	prior := []uiAgentSuggestion{}
	for _, it := range ctx.Items {
		switch it.Kind {
		case "proposal":
			prior = append(prior, uiAgentSuggestion{Name: it.Name, Role: strings.TrimPrefix(it.Text, it.Name+" "), Folder: "/w/app", State: "new"})
		case "dismissed":
			// the old filter blocked a dismissed idea for ever, however old: here it is a waiting one
			prior = append(prior, uiAgentSuggestion{Name: it.Name, Role: strings.TrimPrefix(it.Text, it.Name+" "), Folder: "/w/app", State: "new"})
		}
	}
	out := uiAgentSuggestFilter([]uiAgentSuggestion{c.p}, agents, prior)
	return len(out) > 0 && out[0].Replaces == "" // an "update" of an agent that exists is not a new agent
}

// uiNewPipeline is the filter that ships now, then the gate.
func uiNewPipeline(c gateCand, agents []uiIdentity, ctx uiGateCtx) (bool, uiGateVerdict) {
	prior := []uiAgentSuggestion{}
	for _, it := range ctx.Items {
		if it.Kind == "proposal" {
			prior = append(prior, uiAgentSuggestion{Name: it.Name, Role: strings.TrimPrefix(it.Text, it.Name+" "), Folder: "/w/app", State: "new"})
		}
	}
	out := uiAgentSuggestFilter([]uiAgentSuggestion{c.p}, agents, prior)
	if len(out) == 0 || out[0].Replaces != "" {
		return false, uiGateVerdict{}
	}
	v := uiGateProposal(out[0], c.rep, ctx)
	return !v.Hold, v
}

func TestAuditCorpusBeforeAndAfterTheGate(t *testing.T) {
	agents, ctx, cands := gateCorpus()
	var unneeded, oldPass, newPass, goodKept, goodTotal int
	byCode := map[string]int{}
	for _, c := range cands {
		before := uiOldPipeline(c, agents, ctx)
		after, v := uiNewPipeline(c, agents, ctx)
		if c.label == "good" {
			goodTotal++
			if after {
				goodKept++
			} else {
				t.Errorf("good proposal %q lost: before=%v hold=%s %s", c.p.Name, before, v.Code, v.Reason)
			}
			continue
		}
		unneeded++
		if before {
			oldPass++
			t.Logf("old pipeline let through (%s): %s", c.label, c.p.Name)
		}
		if after {
			newPass++
			t.Errorf("unneeded proposal %q (%s) still passes the gate", c.p.Name, c.label)
		}
		if v.Hold {
			byCode[v.Code]++
		}
	}
	t.Logf("corpus: %d agents, %d rules, %d candidate proposals (%d worth proposing, %d unneeded)", len(agents), 2, len(cands), goodTotal, unneeded)
	t.Logf("unneeded proposals that reached the user: before the gate %d of %d, after %d of %d", oldPass, unneeded, newPass, unneeded)
	t.Logf("worth proposing and kept: %d of %d; gate holds by reason: %v", goodKept, goodTotal, byCode)
	if oldPass <= newPass {
		t.Fatalf("the gate removed nothing: before %d after %d", oldPass, newPass)
	}
}

// ---- roster health

func TestRosterHealthFlagsTheRightAgentsAndNoOthers(t *testing.T) {
	agents, _, _ := gateCorpus()
	got := uiBuildHealth(agents, gateNow)
	have := map[string]uiHealthFinding{}
	for _, f := range got {
		have[f.Kind+"|"+f.Agent] = f
		if f.Key == "" || f.Title == "" || f.Detail == "" || len(f.Evidence) == 0 || f.Action == "" {
			t.Errorf("incomplete finding: %+v", f)
		}
	}
	want := []string{
		"failing|Perf profiler", "empty|Quiet watcher", "never-run|Changelog gardener", "idle|Legacy table mover",
	}
	for _, w := range want {
		if _, ok := have[w]; !ok {
			t.Errorf("missing %s; have %v", w, keys(have))
		}
	}
	for _, f := range got {
		t.Logf("  %s -> %s: %s %v", f.Kind, f.Action, f.Title, f.Evidence)
	}
	t.Logf("roster of %d agents: %d suggestions: %v", len(agents), len(got), keys(have))
	redundant := 0
	for k := range have {
		if strings.HasPrefix(k, "redundant|") {
			redundant++
		}
	}
	// Pull request monitor / PR status watcher, CI failure triager / Failing build explainer, Docs freshness / Docs drift
	// checker, Secret scanner / Credential leak guard, Standup digest / Daily summary.
	if redundant < 5 {
		t.Errorf("redundant pairs found = %d, want at least 5; have %v", redundant, keys(have))
	}
	if f := have["failing|Perf profiler"]; f.Action != "pause" || f.Tokens == 0 {
		t.Errorf("failing: %+v", f)
	}
	if f := have["empty|Quiet watcher"]; f.Action != "pause" {
		t.Errorf("empty: %+v", f)
	}
	if f, ok := have["one-off|Migrate billing to v2"]; !ok || f.Action != "archive" {
		t.Errorf("one-off: %+v", f)
	}
	for _, healthy := range []string{"Test guardian", "Dependency checker", "Handoff keeper", "Independent reviewer"} {
		for k := range have {
			if strings.HasSuffix(k, "|"+healthy) && !strings.HasPrefix(k, "redundant|") {
				t.Errorf("a healthy agent was flagged: %s", k)
			}
		}
	}
	// Every suggestion is one click for the user and no more: the report never carries a change.
	for _, f := range got {
		if f.Action != "merge" && f.Action != "pause" && f.Action != "archive" && f.Action != "edit" {
			t.Errorf("unknown action %q", f.Action)
		}
		if f.Action == "merge" && (f.TargetID == "" || f.TargetID == f.AgentID) {
			t.Errorf("merge without a target: %+v", f)
		}
	}
}

func keys(m map[string]uiHealthFinding) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestRosterHealthLeavesPinnedAndArchivedAlone(t *testing.T) {
	agents, _, _ := gateCorpus()
	for i := range agents {
		if agents[i].Name == "Changelog gardener" {
			agents[i].Pinned = true
		}
		if agents[i].Name == "Quiet watcher" {
			agents[i].Archived = true
		}
	}
	for _, f := range uiBuildHealth(agents, gateNow) {
		if f.Agent == "Changelog gardener" || f.Agent == "Quiet watcher" {
			t.Errorf("flagged %s", f.Agent)
		}
	}
}

func TestEmptySummaries(t *testing.T) {
	for s, want := range map[string]bool{"Nothing to report.": true, "No changes.": true, "ok": true, "All clear, nothing to report this hour.": true,
		"Two open pull requests; one is blocked on review by the platform team and the other has failing checks.": false, "": true} {
		if uiSummaryEmpty(s) != want {
			t.Errorf("%q = %v", s, !want)
		}
	}
}

func TestMergeKeepsTheAgentWithMoreRunsAndNeverThePinnedOneAway(t *testing.T) {
	a := uiIdentity{ID: "a", Name: "A", Created: gateNow.Add(-48 * time.Hour), Runs: []uiIdentityRun{{Status: "done"}}}
	b := uiIdentity{ID: "b", Name: "B", Created: gateNow.Add(-24 * time.Hour), Runs: []uiIdentityRun{{Status: "done"}, {Status: "done"}}}
	if w, k := uiAgentMergeOrder(a, b); w.ID != "a" || k.ID != "b" {
		t.Fatalf("weak %s keep %s", w.ID, k.ID)
	}
	a.Pinned = true
	if w, k := uiAgentMergeOrder(a, b); w.ID != "b" || k.ID != "a" {
		t.Fatalf("pinned: weak %s keep %s", w.ID, k.ID)
	}
}

// ---- the worker end to end: sessions from three harnesses, a recording advisor

func seedSession(m *uiManager, id, agent, cwd, task string, ago time.Duration, sec int) {
	m.idxMu.Lock()
	defer m.idxMu.Unlock()
	m.loadIndexLocked()
	if m.index.Sessions == nil {
		m.index.Sessions = map[string]*uiIndexed{}
	}
	t := time.Now().Add(-ago)
	e := &uiIndexed{ID: id, Agent: agent, Cwd: cwd, Name: filepath.Base(cwd), Started: t.Add(-time.Hour), Updated: t, Source: "ai", Task: task, Title: task, Completed: "yes",
		uiSessionFacts: uiSessionFacts{Turns: 4, Tools: 6, ActiveSec: sec}}
	e.AnaKey, e.AnalysisV, e.Analyzed = uiFactsKey(*e), uiAnalysisVersion, t // marks it analysed
	m.index.Sessions[id] = e
}

func TestWorkerEndToEndAcrossThreeHarnesses(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiIndexManager(t)
	lowEvidence(t)
	harness := []string{"claude", "codex", "cursor"}
	for i := 0; i < 6; i++ {
		seedSession(m, "sess-"+strconv.Itoa(i), harness[i%3], repo, "Fix the flaky login test", time.Duration(2+i*13)*time.Hour, 900)
	}
	var prompts []string
	proposal := "AGENT|Login test stabiliser|Finds why the login test is flaky and reports the cause with evidence.|Read only. Never merge.|read,commands|daily|" + filepath.Base(repo) + "|Fix the flaky login test came up six times"
	m.cfg.Advisor = func(_ string, _ string, _ bool, prompt string) (string, error) {
		prompts = append(prompts, prompt)
		return proposal, nil
	}
	proposalCalls := func() int { // the look for repeated jobs by meaning also asks the advisor; only the proposal prompts count here
		n := 0
		for _, p := range prompts {
			if strings.Contains(p, "You propose named agents") {
				n++
			}
		}
		return n
	}
	n, err := m.agentSuggestRun()
	if err != nil || n != 1 || proposalCalls() != 1 { // one look for repeated jobs by meaning, one proposal
		t.Fatalf("added %d err %v prompts %d", n, err, len(prompts))
	}
	l := m.agentSuggestionsList()
	if len(l) != 1 || l[0].Gate == nil || l[0].Gate.EV == nil || l[0].Gate.EV.Line == "" || l[0].Gate.Kill == "" {
		t.Fatalf("proposal carries no gate info: %+v", l)
	}
	harnesses := map[string]bool{}
	for _, e := range l[0].Evidence {
		harnesses[e.Agent] = true
	}
	if len(harnesses) != 3 {
		t.Fatalf("evidence comes from %v, want all three harnesses", harnesses)
	}
	last := prompts[len(prompts)-1]
	if len(last) > 12000 {
		t.Fatalf("the advisor prompt is %d characters", len(last))
	}
	t.Logf("one proposal run: 2 advisor calls, proposal prompt %d characters (about %d tokens)", len(last), len(last)/4)

	// Dismiss it. The same idea, reworded, is held and recorded; and once the sessions are the same, the
	// advisor is not even asked.
	if err := m.agentSuggestionSet(l[0].ID, "dismissed"); err != nil {
		t.Fatal(err)
	}
	backdate := func() { // the dismissal happened an hour ago, so sessions from the last hour are new
		uiSuggestMu.Lock()
		defer uiSuggestMu.Unlock()
		for _, x := range uiReadAgentSuggestions() {
			if x.ID == l[0].ID {
				x.Decided = time.Now().Add(-time.Hour)
				uiDB().put("agentsuggest", x.ID, x)
			}
		}
	}
	if n, _ := m.agentSuggestRun(); n != 0 {
		t.Fatalf("a dismissed idea came back: %d", n)
	}
	if proposalCalls() != 1 {
		t.Fatalf("the advisor was asked again about sessions already dismissed: %d calls", len(prompts))
	}
	held := m.heldList()
	if len(held) == 0 || held[0].Code != gateDismissed || held[0].Reason == "" {
		t.Fatalf("held = %+v", held)
	}
	// Three new sessions after the dismissal reopen it.
	backdate()
	for i := 6; i < 9; i++ {
		seedSession(m, "sess-"+strconv.Itoa(i), harness[i%3], repo, "Fix the flaky login test", time.Duration(i)*time.Minute, 900)
	}
	if n, _ := m.agentSuggestRun(); n != 1 || proposalCalls() != 2 {
		t.Fatalf("new evidence did not reopen the idea: added %d, calls %d", n, len(prompts))
	}
}

func TestStaleEvidenceExpiresAProposal(t *testing.T) {
	m, repo, _ := uiIndexManager(t)
	s := uiAgentSuggestion{ID: "x1", Name: "Old idea", Role: "Does an old thing well", Folder: repo, State: "new", Created: time.Now().Add(-time.Hour), Evidence: []uiEvidence{{ID: "e", At: time.Now().Add(-40 * 24 * time.Hour)}}}
	fresh := uiAgentSuggestion{ID: "x2", Name: "New idea", Role: "Does a new thing well", Folder: repo, State: "new", Created: time.Now().Add(-time.Hour), Evidence: []uiEvidence{{ID: "f", At: time.Now().Add(-2 * 24 * time.Hour)}}}
	uiSuggestMu.Lock()
	uiWriteAgentSuggestions([]uiAgentSuggestion{s, fresh})
	uiSuggestMu.Unlock()
	if n := m.proposalsCurate(); n != 1 {
		t.Fatalf("archived %d", n)
	}
	for _, x := range uiReadAgentSuggestions() {
		if (x.ID == "x1") != (x.State == "archived") {
			t.Fatalf("%s is %s", x.ID, x.State)
		}
	}
}

func TestADismissedProposalIsNotForgottenToMakeRoom(t *testing.T) {
	setupGateStore(t)
	var l []uiAgentSuggestion
	l = append(l, uiAgentSuggestion{ID: "dis", Name: "Dismissed", State: "dismissed", Created: time.Now().Add(-20 * 24 * time.Hour), Decided: time.Now().Add(-5 * 24 * time.Hour)})
	for i := 0; i < uiAgentSuggestKeep+5; i++ {
		l = append(l, uiAgentSuggestion{ID: "n" + strconv.Itoa(i), Name: "Old " + strconv.Itoa(i), State: "accepted", Created: time.Now().Add(-time.Duration(60-i) * time.Hour)})
	}
	uiSuggestMu.Lock()
	uiWriteAgentSuggestions(l)
	uiSuggestMu.Unlock()
	found := false
	for _, x := range uiReadAgentSuggestions() {
		found = found || x.ID == "dis"
	}
	if !found {
		t.Fatal("a dismissal still resting was forgotten, so its idea could come back")
	}
}

func setupGateStore(t *testing.T) {
	t.Helper()
	uiIndexManager(t)
}

// ---- the API

func TestAgentHealthEndpointShape(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	srv, m, _ := uiTestServer(t, true)
	if r := uiDo(t, "GET", srv.URL+"/api/agents/health", nil, nil); r.StatusCode != 401 {
		t.Fatalf("no token: %d", r.StatusCode)
	}
	uiIdentityMu.Lock()
	m.loadIdentitiesLocked()
	m.identities = append(m.identities,
		&uiIdentity{ID: "h1", Name: "Never started", Role: "Checks the staging cluster for restarts", Approved: true, Scope: "project", Groups: map[string]bool{"read": true}, Created: time.Now().Add(-20 * 24 * time.Hour), Runs: []uiIdentityRun{}},
		&uiIdentity{ID: "h2", Name: "Healthy one", Role: "Reports open pull requests", Approved: true, Scope: "project", Groups: map[string]bool{"read": true}, Created: time.Now().Add(-2 * 24 * time.Hour), Runs: []uiIdentityRun{}})
	m.saveIdentitiesLocked()
	uiIdentityMu.Unlock()
	hdr := uiAuthed
	r := uiDo(t, "GET", srv.URL+"/api/agents/health", nil, hdr)
	if r.StatusCode != 200 {
		t.Fatalf("status %d", r.StatusCode)
	}
	var h uiAgentHealth
	uiReadJSON(t, r, &h)
	if h.Agents != 2 || len(h.Findings) != 1 || h.Findings[0].Kind != "never-run" || h.Findings[0].Action != "archive" || h.Findings[0].AgentID != "h1" || h.Held == nil {
		t.Fatalf("health = %+v", h)
	}
	// Waving a suggestion away is the only write, and it changes no agent.
	if r := uiDo(t, "POST", srv.URL+"/api/agents/health/dismiss", map[string]string{"key": h.Findings[0].Key}, hdr); r.StatusCode != 204 {
		t.Fatalf("dismiss: %d", r.StatusCode)
	}
	r = uiDo(t, "GET", srv.URL+"/api/agents/health", nil, hdr)
	var again uiAgentHealth
	uiReadJSON(t, r, &again)
	if len(again.Findings) != 0 || again.Agents != 2 {
		t.Fatalf("after dismiss = %+v", again)
	}
	for _, a := range m.identityList() {
		if a.Archived || !a.Approved {
			t.Fatalf("the health check changed %s", a.Name)
		}
	}
	if r := uiDo(t, "POST", srv.URL+"/api/agents/health/dismiss", map[string]string{"key": ""}, hdr); r.StatusCode != 400 {
		t.Fatalf("empty key: %d", r.StatusCode)
	}
}
