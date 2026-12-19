package cully

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLoopRecipesSetUpTheTaskAndKeepTheTitle(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	cases := []struct {
		recipe, brief string
		holdout       bool
		rounds        int
	}{
		{"tdd", "Work test first", false, 0},
		{"debug", "Debug by hypothesis", false, 0},
		{"fix", "Fix in three phases", false, 3},
	}
	for _, c := range cases {
		if _, err := m.start(uiStartRequest{Repo: repo, Prompt: "x", Recipe: c.recipe, Mode: "plan"}); err == nil || !strings.Contains(err.Error(), "plan only") {
			t.Fatalf("%s accepted plan only: %v", c.recipe, err)
		}
		a, err := m.start(uiStartRequest{Repo: repo, Prompt: "parse empty input without panicking", Recipe: c.recipe, DoneWhen: "go test ./... passes", MaxRounds: 6})
		if err != nil {
			t.Fatalf("%s: %v", c.recipe, err)
		}
		r := a.req
		if !r.Loop || !r.Context || r.Holdout != c.holdout || r.Mode != "edit" || r.Recipe != c.recipe || r.Factory {
			t.Fatalf("%s flags: %+v", c.recipe, r)
		}
		if c.rounds > 0 && r.MaxRounds != c.rounds {
			t.Fatalf("%s rounds = %d", c.recipe, r.MaxRounds)
		}
		if !strings.HasPrefix(r.Prompt, "parse empty input") || !strings.Contains(r.Prompt, c.brief) {
			t.Fatalf("%s prompt = %q", c.recipe, r.Prompt)
		}
		v := a.snapshot()
		if !strings.Contains(strings.ToLower(v.Title), "parse empty input") || strings.Contains(v.Title, "\n") {
			t.Fatalf("%s title came from the brief: %q", c.recipe, v.Title)
		}
		if v.Recipe != c.recipe || v.RecipeLabel == "" {
			t.Fatalf("%s view: %q %q", c.recipe, v.Recipe, v.RecipeLabel)
		}
		if a.harness == nil || a.harness.criteria != "go test ./... passes" {
			t.Fatalf("%s: Done when is not the judge criteria", c.recipe)
		}
		uiWaitFor(t, "run info", func() bool { return a.snapshot().Run != nil })
		v = a.snapshot()
		if v.Run == nil || !strings.Contains(strings.Join(v.Run.Brief, "|"), "Recipe: "+v.RecipeLabel) || v.Run.Recipe != v.RecipeLabel {
			t.Fatalf("%s run info: %+v", c.recipe, v.Run)
		}
		a.stop()
	}
	// Done when is optional for these three.
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "fix the crash", Recipe: "fix"})
	if err != nil { // a is nil here: report the error itself, not a dereference of it
		t.Fatalf("fix without done when: %v", err)
	}
	if a.harness == nil || a.harness.criteria != "" || a.req.MaxRounds != 3 {
		t.Fatalf("fix without done when: %+v", a.req)
	}
	if _, err := m.start(uiStartRequest{Repo: repo, Prompt: "x", Recipe: "nonesuch"}); err == nil || !strings.Contains(err.Error(), "unknown recipe") {
		t.Fatalf("unknown recipe: %v", err)
	}
	if _, err := m.start(uiStartRequest{Repo: repo, Prompt: "x", Recipe: "tdd", Factory: true}); err == nil {
		t.Fatal("factory and tdd together accepted")
	}
}

func TestFactoryFlagIsAnAliasForTheFactoryRecipe(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	for _, req := range []uiStartRequest{{Factory: true}, {Recipe: "factory"}} {
		req.Repo, req.Prompt, req.DoneWhen = repo, "add export", "the page shows Export"
		a, err := m.start(req)
		if err != nil {
			t.Fatal(err)
		}
		if a.req.Recipe != "factory" || !a.req.Factory || !a.req.Holdout || !strings.Contains(a.req.Prompt, "Work in factory mode") {
			t.Fatalf("%+v", a.req)
		}
		a.stop()
	}
	if _, err := m.start(uiStartRequest{Repo: repo, Prompt: "x", Recipe: "factory"}); err == nil || !strings.Contains(err.Error(), "acceptance scenario") {
		t.Fatalf("factory recipe without scenarios: %v", err)
	}
}

func TestBestOfNNeedsFanoutAndAVerifier(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	if _, err := m.start(uiStartRequest{Repo: repo, Prompt: "x", Recipe: "bestofn", DoneWhen: "it works"}); err == nil || !strings.Contains(err.Error(), "options") {
		t.Fatalf("bestofn started single: %v", err)
	}
	if _, err := m.enqueue(uiStartRequest{Repo: repo, Prompt: "x", Recipe: "bestofn", DoneWhen: "it works"}); err == nil || !strings.Contains(err.Error(), "cannot be queued") {
		t.Fatalf("bestofn queued: %v", err)
	}
	if _, err := m.fanout(uiStartRequest{Repo: repo, Prompt: "x", Recipe: "bestofn"}, 2); err == nil || !strings.Contains(err.Error(), "verifier") {
		t.Fatalf("bestofn without verifier: %v", err)
	}
	if _, err := m.fanout(uiStartRequest{Repo: repo, Prompt: "x", Recipe: "bestofn", DoneWhen: "d", Mode: "plan"}, 2); err == nil {
		t.Fatal("bestofn plan only accepted")
	}
	if len(m.list()) != 0 {
		t.Fatal("a refused fan-out started something")
	}
	res, err := m.fanout(uiStartRequest{Repo: repo, Prompt: "add a retry", Recipe: "bestofn", DoneWhen: "go test ./... passes"}, 2)
	if err != nil || res.Started != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	var ids []string
	for _, v := range m.list() {
		a, _ := m.get(v.ID)
		if !a.req.Loop || !a.req.Holdout || a.req.Recipe != "bestofn" || !strings.Contains(a.req.Prompt, "Several options") || !strings.HasPrefix(a.req.Prompt, "add a retry") {
			t.Fatalf("option: %+v", a.req)
		}
		ids = append(ids, v.ID)
	}
	g, ok := m.groupView(res.Group)
	if !ok || g.Recipe != "bestofn" || len(g.Options) != 2 || g.Finished || len(g.Passed) != 0 {
		t.Fatalf("running group: %+v", g)
	}
	// Option A met its checks, B did not: the view says so and does not choose.
	for _, id := range ids {
		a, _ := m.get(id)
		a.stop()
		uiWaitFor(t, "stopped", func() bool { return !uiLive(a.snapshot().State) })
		a.harness.mu.Lock()
		a.harness.status = map[string]string{"A": "done", "B": "stopped"}[a.req.option]
		a.harness.mu.Unlock()
	}
	g, _ = m.groupView(res.Group)
	if !g.Finished || len(g.Passed) != 1 || g.Passed[0] != "A" || !strings.Contains(g.Note, "Option A passed") {
		t.Fatalf("group: %+v", g)
	}
	for _, id := range ids {
		a, _ := m.get(id)
		a.harness.mu.Lock()
		a.harness.status = "stopped"
		a.harness.mu.Unlock()
	}
	g, _ = m.groupView(res.Group)
	if len(g.Passed) != 0 || g.Note != "No option passed its checks." {
		t.Fatalf("none passed: %+v", g)
	}
	if _, ok := m.groupView("nope"); ok {
		t.Fatal("unknown group found")
	}
}

func TestQueuedAndFannedOutTasksGetTheRecipe(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	var first []*uiAgent
	for i := 0; i < 2; i++ {
		a, err := m.start(uiStartRequest{Repo: repo, Prompt: "go"})
		if err != nil {
			t.Fatal(err)
		}
		first = append(first, a)
	}
	if _, err := m.enqueue(uiStartRequest{Repo: repo, Prompt: "x", Recipe: "factory"}); err == nil || !strings.Contains(err.Error(), "acceptance scenario") {
		t.Fatalf("queued factory without scenarios: %v", err)
	}
	if _, err := m.enqueue(uiStartRequest{Repo: repo, Prompt: "x", Recipe: "debug", Mode: "plan"}); err == nil {
		t.Fatal("queued debug plan only")
	}
	if _, err := m.enqueue(uiStartRequest{Repo: repo, Title: "later", Prompt: "fix the flaky test", Recipe: "tdd"}); err != nil {
		t.Fatal(err)
	}
	if got := m.queueList(); len(got) != 1 || strings.Contains(got[0].Prompt, "test first") {
		t.Fatalf("the queue shows the request as typed: %+v", got)
	}
	first[0].stop()
	uiWaitFor(t, "queued task to start", func() bool { return len(m.queueList()) == 0 })
	var started *uiAgent
	for _, v := range m.list() {
		if v.Title == "later" {
			started, _ = m.get(v.ID)
		}
	}
	if started == nil || !started.req.Loop || started.req.Recipe != "tdd" || strings.Count(started.req.Prompt, "Work test first") != 1 {
		t.Fatalf("queued recipe not applied once: %+v", started)
	}
	// Fan-out options that wait in the queue get the recipe when they start, not twice.
	res, err := m.fanout(uiStartRequest{Repo: repo, Prompt: "fix it", Recipe: "fix"}, 2)
	if err != nil || res.Queued == 0 {
		t.Fatalf("%+v %v", res, err)
	}
	first[1].stop()
	started.stop()
	uiWaitFor(t, "options to start", func() bool { return len(m.queueList()) == 0 })
	options := make(map[string]int)
	for _, v := range m.list() {
		if v.Group == res.Group {
			a, _ := m.get(v.ID)
			options[v.Option]++
			if !a.req.Loop || a.req.MaxRounds != 3 || strings.Count(a.req.Prompt, "Fix in three phases") != 1 {
				t.Fatalf("option: %+v", a.req)
			}
		}
	}
	if len(options) != 2 || options["A"] != 1 || options["B"] != 1 {
		t.Fatalf("expected each fan-out option to start once, got %v", options)
	}
}

func TestSwitchHarnessCarriesTheRecipe(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // state lives under HOME/.cully
	uiSwitchFast(t)
	m, _, _ := uiTestManager(t, uiWriteScript(t, switchClaude), "tok-aaa1")
	m.cfg.CodexBin = uiWriteScript(t, fakeCodex)
	a, err := m.start(uiStartRequest{Prompt: "add a file", Title: "Add a file", Recipe: "factory", DoneWhen: "a.txt exists", MaxRounds: 4})
	if err != nil {
		t.Fatal(err)
	}
	uiWaitFor(t, "waiting", func() bool { return a.snapshot().State == uiWaiting })
	n, err := m.switchHarness(a.id, "codex", "")
	if err != nil {
		t.Fatal(err)
	}
	r := n.req
	if r.Recipe != "factory" || !r.Loop || r.DoneWhen != "a.txt exists" || !r.Holdout || r.MaxRounds != 4 || n.harness == nil || n.harness.criteria == "" {
		t.Fatalf("not carried: %+v", r)
	}
	if strings.Count(r.Prompt, "Work in factory mode") > 1 {
		t.Fatal("the brief was added again")
	}
	if n.snapshot().Recipe != "factory" {
		t.Fatal("view lost the recipe")
	}
}

func TestRecipeIsStoredWithTheTaskAndSurvivesAContinue(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	a, err := m.start(uiStartRequest{Repo: repo, Prompt: "crash on empty input", Recipe: "debug"})
	if err != nil {
		t.Fatal(err)
	}
	var rec uiTaskRecord
	if !uiDB().get("task", a.taskID(), &rec) || rec.Recipe != "debug" {
		t.Fatalf("record: %+v", rec)
	}
	list := m.taskList("all")
	found := false
	for _, r := range list {
		if r.ID == a.taskID() {
			found = true
			if r.Recipe != "debug" || r.RecipeLabel != "Debug" {
				t.Fatalf("listed: %q %q", r.Recipe, r.RecipeLabel)
			}
		}
	}
	if !found {
		t.Fatal("task not listed")
	}
	a.stop()
	uiWaitFor(t, "stopped", func() bool { return !uiLive(a.snapshot().State) })
	b, err := m.start(uiStartRequest{Repo: repo, Prompt: "carry on", taskRef: a.taskID()})
	if err != nil {
		t.Fatal(err)
	}
	if b.req.Recipe != "debug" || strings.Contains(b.req.Prompt, "Debug by hypothesis") || b.snapshot().RecipeLabel != "Debug" {
		t.Fatalf("continue lost the recipe or repeated the brief: %+v", b.req)
	}
}

func TestRecipesEndpointShape(t *testing.T) {
	srv, _, _ := uiTestServer(t, false)
	res := uiDo(t, "GET", srv.URL+"/api/recipes", nil, uiAuthed)
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	var list []map[string]any
	if err := json.NewDecoder(res.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, r := range list {
		ids = append(ids, r["id"].(string))
		for _, k := range []string{"label", "hint", "needsDoneWhen", "doneLabel", "donePlaceholder", "canQueue", "canFanout", "needsFanout", "forcesMode", "evidence", "evidenceNote", "sources", "harnessNotes"} {
			if _, ok := r[k]; !ok {
				t.Fatalf("%v lacks %s", r["id"], k)
			}
		}
		if e := r["evidence"]; e != "strong" && e != "mixed" && e != "weak" {
			t.Fatalf("evidence %v", e)
		}
		if len(r["sources"].([]any)) == 0 {
			t.Fatalf("%v has no sources", r["id"])
		}
		notes := r["harnessNotes"].(map[string]any)
		for _, h := range []string{"all", "claude", "codex", "cursor"} {
			if notes[h] == nil {
				t.Fatalf("%v lacks a %s note", r["id"], h)
			}
		}
	}
	if strings.Join(ids, ",") != "tdd,debug,fix,bestofn,factory" {
		t.Fatalf("ids %v", ids)
	}
	for _, r := range list {
		if r["id"] == "bestofn" && (r["canQueue"] != false || r["needsFanout"] != true || r["needsDoneWhen"] != true) {
			t.Fatalf("bestofn row: %+v", r)
		}
		if r["id"] == "factory" && (r["canQueue"] != true || r["needsDoneWhen"] != true) {
			t.Fatalf("factory row: %+v", r)
		}
	}
	if uiDo(t, "GET", srv.URL+"/api/groups/nope", nil, uiAuthed).StatusCode != 404 {
		t.Fatal("unknown group is not a 404")
	}
}

// A fan-out option whose loop reached a verdict sits in "waiting" (it needs you), which is how every finished
// task looks. The group must still call it ended, or Best of N never reports Checks passed through the API.
func TestOptionWaitingAfterVerdictCountsAsEnded(t *testing.T) {
	cases := []struct {
		state, status string
		harness       bool
		ended         bool
	}{
		{uiWaiting, "done", true, true},
		{uiWaiting, "stopped", true, true},
		{uiWaiting, "verifying", true, false},
		{uiWaiting, "judging", true, false},
		{uiWaiting, "", false, false},
		{uiWorking, "done", true, false},
		{uiStopped, "done", true, true},
	}
	for _, c := range cases {
		v := uiAgentView{State: c.state}
		if c.harness {
			v.Harness = &uiHarnessView{Status: c.status}
		}
		if got := uiOptionEnded(v); got != c.ended {
			t.Errorf("state %q status %q: ended=%v want %v", c.state, c.status, got, c.ended)
		}
	}
}

func TestCrashedOptionDoesNotPass(t *testing.T) {
	m, repo, _ := uiTestManager(t, uiWriteScript(t, fakeClaude), "tok-aaa1")
	res, err := m.fanout(uiStartRequest{Repo: repo, Prompt: "add a retry", Recipe: "bestofn", DoneWhen: "go test ./... passes"}, 2)
	if err != nil || res.Started != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	for _, v := range m.list() {
		a, _ := m.get(v.ID)
		a.stop()
		uiWaitFor(t, "stopped", func() bool { return !uiLive(a.snapshot().State) })
		a.harness.mu.Lock()
		a.harness.status = "done" // the loop said done, then the process failed
		a.harness.mu.Unlock()
		a.setState(uiFailed)
	}
	g, _ := m.groupView(res.Group)
	if len(g.Passed) != 0 || !g.Finished {
		t.Fatalf("failed options reported as passed: %+v", g)
	}
}

func TestDescribeLoopShowsRecipeAndChecksForAnyHarness(t *testing.T) {
	req := uiStartRequest{Recipe: "tdd", Loop: true, DoneWhen: "tests pass", Harness: "cursor"}
	a := &uiAgent{req: req, harness: newUIHarness(req)}
	info := &uiRunInfo{Brief: []string{"Only your task"}}
	a.describeLoop(info)
	if info.Recipe != "Test first" || !info.DoneWhen || len(info.LoopChecks) < 4 || info.MaxRounds == 0 {
		t.Fatalf("%+v", info)
	}
}
