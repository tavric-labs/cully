package cully

import (
	"errors"
	"net/http"
	"strings"
)

// Recipes are named ways of starting a task, beside Edit, Plan only and Factory in the start form. A recipe is
// not a permission mode: the harness still runs in edit (or plan) and the adapters know nothing of recipes. A
// recipe turns on the keep-going loop, sets the loop's knobs and appends a short brief to the prompt, so Claude,
// Codex and Cursor all run it the same way. The judge that reads "Done when" always runs on Claude, whichever
// harness runs the task.
//
// Where a recipe is applied: at start, once. A queued task stores the request as typed and the recipe is applied
// when it starts (a queued request is only validated against the recipe when it is queued, so an impossible one is
// refused then). Fan-out options each get the recipe when they start. A switch of harness and a resume keep the
// recipe (recipeApplied) without adding the brief a second time.

type uiRecipe struct {
	ID              string   `json:"id"`
	Label           string   `json:"label"`
	Hint            string   `json:"hint"`
	NeedsDoneWhen   bool     `json:"needsDoneWhen"`
	DoneLabel       string   `json:"doneLabel"`
	DonePlaceholder string   `json:"donePlaceholder"`
	CanQueue        bool     `json:"canQueue"`
	CanFanout       bool     `json:"canFanout"`
	NeedsFanout     bool     `json:"needsFanout"`
	ForcesMode      string   `json:"forcesMode"` // "edit" when the recipe cannot be plan only
	Evidence        string   `json:"evidence"`   // strong, mixed or weak
	EvidenceNote    string   `json:"evidenceNote"`
	Sources         []uiLink `json:"sources"`
	// HarnessNotes says what differs per harness; "all" holds what is true everywhere.
	HarnessNotes map[string]string `json:"harnessNotes"`

	apply func(m *uiManager, req *uiStartRequest) error
}

type uiLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

const uiRecipeJudgeNote = "The judge that reads Done when runs on Claude, whichever harness runs the task."

func uiRecipeNotes(extra string) map[string]string {
	n := map[string]string{
		"all":    uiRecipeJudgeNote,
		"claude": "Runs in accept-edits mode; tool calls outside the allowed groups ask you first.",
		"codex":  "Runs in Codex's workspace sandbox with Cully's block list applied.",
		"cursor": "Edit recipes run without permission cards: Cursor does not ask per tool call here.",
	}
	if extra != "" {
		n["all"] += " " + extra
	}
	return n
}

func uiRecipeSources(ids ...string) []uiLink {
	out := []uiLink{}
	for _, s := range researchFor(ids...) {
		out = append(out, uiLink{Label: s.Title, URL: s.URL})
	}
	return out
}

const uiTDDBrief = `

Work test first:
1. Write failing tests that express this request. Show them. If the request is ambiguous, say what you assumed or ask before going on.
2. Run them and confirm they fail for the right reason.
3. Implement until they pass.
4. Never edit a test to make it pass without saying why.
5. Quote the final test run.`

const uiDebugBrief = `

Debug by hypothesis:
1. Reproduce the problem first and show how.
2. State your hypotheses about the cause.
3. Test each with a minimal experiment (a debugger, logging or a narrow test). Say what each ruled out.
4. Then make the smallest fix and add a regression test.
5. Quote the final run.`

const uiFixBrief = `

Fix in three phases, and name each as you start it:
1. Localize: name the files and functions at fault, with the evidence.
2. Repair: make the smallest patch that fixes it. No refactors.
3. Validate: run the project's checks and quote the result.`

const uiBestOfNBrief = `

Several options of this task run in parallel and a verifier checks each against checks you cannot see. Satisfy the real goal. After your last edit run the project's own checks and quote the result.`

var uiRecipes = []uiRecipe{
	{
		ID: "tdd", Label: "Test first", Hint: "For new behavior. The agent first writes tests that fail, asks you if the request is unclear, then makes them pass.",
		DoneLabel: "Test command or scenarios (optional)", DonePlaceholder: "go test ./... passes, and the new tests cover the empty-input case",
		CanQueue: true, CanFanout: true, ForcesMode: "edit", Evidence: "strong",
		EvidenceNote: "Giving a model tests alongside the request raises its pass rate (arXiv 2402.13521). The larger gains for asking you to confirm the tests (TiCoder, up to +45.97% in one measure) come from simulated user feedback, so treat them as an upper bound.",
		Sources:      uiRecipeSources("tdd-codegen", "ticoder"),
		HarnessNotes: uiRecipeNotes("When Done when is given it is the judge's criteria."),
		apply: func(m *uiManager, req *uiStartRequest) error {
			return uiLoopRecipe(req, "Test first", uiTDDBrief, 0, false)
		},
	},
	{
		ID: "debug", Label: "Debug", Hint: "For a bug with an unknown cause. The agent reproduces it, tests its guesses about the cause one by one, then makes the smallest fix and adds a test so it stays fixed.",
		DoneLabel: "Repro command (optional)", DonePlaceholder: "./repro.sh exits 0 and the regression test passes",
		CanQueue: true, CanFanout: true, ForcesMode: "edit", Evidence: "mixed",
		EvidenceNote: "Scientific debugging with hypotheses helped developers in a small study (AutoSD, arXiv 2304.02195), but it was shown on short Python bugs, not on large repositories.",
		Sources:      uiRecipeSources("autosd"),
		HarnessNotes: uiRecipeNotes("When Done when is given it is the judge's criteria."),
		apply: func(m *uiManager, req *uiStartRequest) error {
			return uiLoopRecipe(req, "Debug", uiDebugBrief, 0, false)
		},
	},
	{
		ID: "fix", Label: "Fix a known bug", Hint: "For a bug you can already describe. The agent finds where it is, makes the smallest fix, then runs the project's checks, for up to three rounds.",
		DoneLabel: "How to tell it is fixed (optional)", DonePlaceholder: "the failing test in pkg/x passes and go test ./pkg/x is green",
		CanQueue: true, CanFanout: true, ForcesMode: "edit", Evidence: "mixed",
		EvidenceNote: "A plain localize, repair, validate pipeline matched or beat open-ended agents on SWE-bench Lite at lower cost (Agentless, arXiv 2407.01489). That is a 2024 snapshot on one benchmark; current agents have moved on.",
		Sources:      uiRecipeSources("agentless"),
		HarnessNotes: uiRecipeNotes("Rounds are capped at 3."),
		apply: func(m *uiManager, req *uiStartRequest) error {
			return uiLoopRecipe(req, "Fix a known bug", uiFixBrief, 3, false)
		},
	},
	{
		ID: "bestofn", Label: "Best of N", Hint: "For work that a command can check. The same task runs 2 to 4 times at once, each result is checked against Done when, and you pick among the ones that passed.",
		NeedsDoneWhen: true, DoneLabel: "Verifier (required)", DonePlaceholder: "go test ./... passes and the export button appears on the report page",
		CanQueue: false, CanFanout: true, NeedsFanout: true, ForcesMode: "edit", Evidence: "strong",
		EvidenceNote: "Sampling many answers and picking by a verifier scales well when the verifier is reliable (arXiv 2407.21787, AlphaCode arXiv 2203.07814). Without a reliable verifier the gain largely disappears, which is why Done when is required; a model judge is only as good as your checks.",
		Sources:      uiRecipeSources("monkeys", "alphacode"),
		HarnessNotes: uiRecipeNotes("Costs N times one run. Cully marks which options passed; it never picks one for you."),
		apply: func(m *uiManager, req *uiStartRequest) error {
			if strings.TrimSpace(req.DoneWhen) == "" {
				return errors.New("best of N needs a verifier in Done when: sampling several options only helps when something reliable can tell them apart")
			}
			if req.group == "" {
				return errors.New("best of N runs several options at once: start it with 2 to 4 options")
			}
			return uiLoopRecipe(req, "Best of N", uiBestOfNBrief, 0, true)
		},
	},
	{
		ID: "factory", Label: "Factory", Hint: "For a bigger feature. You say what finished looks like; the agent writes a spec, plans, builds and tests, and a separate reviewer who sees your scenarios decides.",
		NeedsDoneWhen: true, DoneLabel: "Acceptance scenarios (required)", DonePlaceholder: "the report page shows an Export button\nclicking it downloads a CSV",
		CanQueue: true, CanFanout: true, ForcesMode: "edit", Evidence: "mixed",
		EvidenceNote: "Holdout scenarios and spec-first work come mostly from vendor and practitioner accounts, not independent studies. See docs/research.md.",
		Sources:      uiRecipeSources("strongdm", "spec-driven", "anthropic-harness-design"),
		HarnessNotes: uiRecipeNotes("An approved agent named \"independent reviewer\" takes the finished work."),
		apply:        func(m *uiManager, req *uiStartRequest) error { return m.applyFactory(req) },
	},
}

func uiRecipeByID(id string) (*uiRecipe, bool) {
	for i := range uiRecipes {
		if uiRecipes[i].ID == id {
			return &uiRecipes[i], true
		}
	}
	return nil, false
}

// uiRecipeLabel is the short name of a recipe, or "" for none or an unknown one.
func uiRecipeLabel(id string) string {
	if r, ok := uiRecipeByID(id); ok {
		return r.Label
	}
	return ""
}

// uiLoopRecipe is what the loop-based recipes share: edit mode, the keep-going loop and a brief. maxRounds > 0
// caps the rounds (at least 2 so there is a second look); holdout hides Done when from the agent.
func uiLoopRecipe(req *uiStartRequest, label, brief string, maxRounds int, holdout bool) error {
	if req.Mode == "plan" {
		return errors.New(strings.ToLower(label) + " builds and checks, so it cannot be plan only")
	}
	req.Mode = "edit"
	req.Loop, req.Context = true, true
	if holdout {
		req.Holdout = true
	}
	if maxRounds > 0 {
		if req.MaxRounds < 2 || req.MaxRounds > maxRounds {
			req.MaxRounds = maxRounds
		}
	}
	req.Prompt = strings.TrimSpace(req.Prompt) + brief
	return nil
}

// applyRecipe is the one entry point: it reads Recipe (and the older Factory flag, an alias for "factory"),
// checks it and applies it. It is safe to call twice on a request.
func (m *uiManager) applyRecipe(req *uiStartRequest) error {
	id := strings.ToLower(strings.TrimSpace(req.Recipe))
	if req.Factory {
		if id != "" && id != "factory" {
			return errors.New("factory and recipe " + id + " cannot both be set")
		}
		id = "factory"
	}
	if id == "" {
		req.Recipe = ""
		return nil
	}
	r, ok := uiRecipeByID(id)
	if !ok {
		return errors.New("unknown recipe " + id)
	}
	req.Recipe, req.Factory = id, id == "factory"
	if req.recipeApplied {
		return nil // a continuation: the settings came with it and the brief is already in its history
	}
	if err := r.apply(m, req); err != nil {
		return err
	}
	req.recipeApplied = true
	return nil
}

// checkRecipeQueued validates a request that will start later (queued, or one option of a fan-out) without
// changing it: the recipe is applied again, for real, when it starts.
func (m *uiManager) checkRecipeQueued(req uiStartRequest, fanout bool) error {
	if id := strings.ToLower(strings.TrimSpace(req.Recipe)); id != "" {
		if r, ok := uiRecipeByID(id); ok && !r.CanQueue && !fanout {
			return errors.New(r.Label + " cannot be queued: it starts several runs at once, so start it now instead")
		}
	}
	if fanout {
		req.group = "check"
	}
	return m.applyRecipe(&req)
}

// A task that continues an earlier one (a resume, a continue) keeps the recipe the task was started with, and
// the setup stored with the task (loop, done when, helpers and the rest), unless the request says otherwise.
func uiTaskRecipe(req *uiStartRequest) {
	if req.taskRef == "" || req.Factory {
		return
	}
	var rec uiTaskRecord
	if !uiDB().get("task", req.taskRef, &rec) {
		return
	}
	if req.Recipe == "" && uiRecipeLabel(rec.Recipe) != "" {
		req.Recipe, req.recipeApplied = rec.Recipe, true
	}
	if req.Recipe == "" || req.Recipe == rec.Recipe { // continuing it as it was: the loop settings come back too
		uiRestoreSetup(req, rec)
	}
}

// uiGroupOption is one option of a fan-out as the group view reports it.
type uiGroupOption struct {
	ID     string `json:"id"`
	Option string `json:"option"`
	State  string `json:"state"`
	Status string `json:"status"` // the loop's status: done means it met its checks
	Passed bool   `json:"passed"`
}

// uiGroupView says how a fan-out stands. Passed lists the options whose loop ended "done" (their checks were
// met). Cully does not choose among them: that is the person's call.
type uiGroupView struct {
	Group    string          `json:"group"`
	Recipe   string          `json:"recipe,omitempty"`
	Options  []uiGroupOption `json:"options"`
	Waiting  int             `json:"waiting"`  // options still queued
	Finished bool            `json:"finished"` // every option has ended
	Passed   []string        `json:"passed"`   // option letters that met their checks
	Note     string          `json:"note"`
}

// uiOptionEnded says an option has nothing more to do on its own: it stopped, or its loop reached a final
// verdict and the task now waits for you. A task waiting between rounds of its loop has not ended, so it is
// not counted, and a plain task waiting for you has not ended either (nothing said it was finished).
func uiOptionEnded(a uiAgentView) bool {
	if !uiLive(a.State) {
		return true
	}
	if a.State != uiWaiting || a.Harness == nil {
		return false
	}
	switch a.Harness.Status {
	case "done", "stopped", "gap", "error", "failed":
		return true
	}
	return false
}

func (m *uiManager) groupView(group string) (uiGroupView, bool) {
	v := uiGroupView{Group: group, Options: []uiGroupOption{}, Passed: []string{}}
	live := 0
	for _, a := range m.list() {
		if a.Group != group {
			continue
		}
		o := uiGroupOption{ID: a.ID, Option: a.Option, State: a.State}
		if a.Harness != nil {
			o.Status = a.Harness.Status
			o.Passed = a.Harness.Status == "done" && a.State != uiFailed && uiOptionEnded(a) // a crashed option met nothing
		}
		if !uiOptionEnded(a) {
			live++
		}
		if a.Recipe != "" {
			v.Recipe = a.Recipe
		}
		if o.Passed {
			v.Passed = append(v.Passed, a.Option)
		}
		v.Options = append(v.Options, o)
	}
	m.qmu.Lock()
	for _, q := range m.queue {
		if q.req.group == group {
			v.Waiting++
			if v.Recipe == "" {
				v.Recipe = q.req.Recipe
			}
		}
	}
	m.qmu.Unlock()
	if len(v.Options) == 0 && v.Waiting == 0 {
		return v, false
	}
	// newest first from list(); show the options in order
	for i, j := 0, len(v.Options)-1; i < j; i, j = i+1, j-1 {
		v.Options[i], v.Options[j] = v.Options[j], v.Options[i]
	}
	for i, j := 0, len(v.Passed)-1; i < j; i, j = i+1, j-1 {
		v.Passed[i], v.Passed[j] = v.Passed[j], v.Passed[i]
	}
	v.Finished = live == 0 && v.Waiting == 0
	switch {
	case !v.Finished:
		v.Note = "Options are still running."
	case len(v.Passed) == 0:
		v.Note = "No option passed its checks."
	case len(v.Passed) == 1:
		v.Note = "Option " + v.Passed[0] + " passed its checks. Look at it before you take it."
	default:
		v.Note = "Options " + strings.Join(v.Passed, ", ") + " passed their checks. Compare them and pick one."
	}
	return v, true
}

func (s *uiServer) recipesGet(w http.ResponseWriter, r *http.Request) {
	uiJSON(w, http.StatusOK, uiRecipes)
}

func (s *uiServer) groupGet(w http.ResponseWriter, r *http.Request) {
	v, ok := s.m.groupView(r.PathValue("id"))
	if !ok {
		uiError(w, http.StatusNotFound, "no such group")
		return
	}
	uiJSON(w, http.StatusOK, v)
}
