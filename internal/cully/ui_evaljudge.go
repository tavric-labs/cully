package cully

import (
	"encoding/json"
	"net/http"
	"os/exec"
)

// Who judges an eval run. A model that grades work from its own family tends to prefer it (self-preference
// bias, Zheng et al., arXiv 2306.05685), so by default the judge is a different harness than the one that did
// the work, when one is installed. Nothing about the choice is hidden or random: the judge is named in each
// result. When no other harness is installed the judge is the same family and the result says so.

type uiEvalJudgeCfg struct {
	Harness string `json:"harness"` // auto (default), claude, codex or cursor
}

func uiEvalJudgeGet() uiEvalJudgeCfg {
	c := uiEvalJudgeCfg{Harness: "auto"}
	uiDB().get("evaljudge", "cfg", &c)
	switch c.Harness {
	case "claude", "codex", "cursor":
	default:
		c.Harness = "auto"
	}
	return c
}

// uiJudgeInstalled says whether a harness can be started here. A variable so tests need no real program.
var uiJudgeInstalled = func(agent string) bool {
	if agent == "cursor" {
		return (&uiManager{}).cursorBin() != ""
	}
	bin := map[string]string{"claude": claudeExecutable(), "codex": "codex", "cursor": "cursor-agent"}[agent]
	if bin == "" {
		return false
	}
	_, err := exec.LookPath(bin)
	return err == nil
}

// uiJudgeModel is the model the advisor uses for a harness, when Cully chooses it.
func uiJudgeModel(agent string) string {
	if agent == "claude" {
		return "haiku" // advisorCommand pins Claude's advisor to the small model
	}
	return ""
}

// uiEvalAdvisorHarness is the harness that drafts eval cases for an agent, where no run is being judged. It is
// the judge you chose when that harness is installed, otherwise the first installed one (Claude, Codex, Cursor),
// so a machine with only Codex or only Cursor works without Claude.
func uiEvalAdvisorHarness() string {
	if h := defaultHarness(); h != "" {
		return h
	}
	for _, h := range []string{uiEvalJudgeGet().Harness, "claude", "codex", "cursor"} {
		if (h == "claude" || h == "codex" || h == "cursor") && uiJudgeInstalled(h) {
			return h
		}
	}
	return "claude"
}

type uiJudgePick struct {
	Harness    string
	Model      string
	SameFamily bool
	Note       string
}

// uiEvalJudgePick chooses the judge for a run made on runHarness.
func uiEvalJudgePick(runHarness, setting string, installed func(string) bool) uiJudgePick {
	run := uiHarnessID(runHarness)
	mk := func(h, note string) uiJudgePick {
		return uiJudgePick{Harness: h, Model: uiJudgeModel(h), SameFamily: h == run, Note: note}
	}
	if setting == "claude" || setting == "codex" || setting == "cursor" {
		if installed(setting) {
			return mk(setting, "")
		}
		// the chosen judge is not installed: fall through to the automatic choice, and say so
		p := uiEvalJudgePick(run, "auto", installed)
		p.Note = "The judge you chose (" + setting + ") is not installed here. " + p.Note
		return p
	}
	for _, h := range []string{"claude", "codex", "cursor"} {
		if h != run && installed(h) {
			return mk(h, "")
		}
	}
	if installed(run) {
		return mk(run, "No other harness is installed, so the same family judged its own work. Judges favour their own family's output (Zheng et al., arXiv 2306.05685): treat this verdict with care.")
	}
	return mk("claude", "No harness other than the one that did the work could be found; Claude judged.")
}

func (s *uiServer) evalJudgeGet(w http.ResponseWriter, r *http.Request) {
	inst := map[string]bool{}
	for _, h := range []string{"claude", "codex", "cursor"} {
		inst[h] = uiJudgeInstalled(h)
	}
	uiJSON(w, http.StatusOK, struct {
		uiEvalJudgeCfg
		Installed map[string]bool `json:"installed"`
	}{uiEvalJudgeGet(), inst})
}

func (s *uiServer) evalJudgeSet(w http.ResponseWriter, r *http.Request) {
	var c uiEvalJudgeCfg
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&c); err != nil {
		uiError(w, http.StatusBadRequest, "invalid request")
		return
	}
	switch c.Harness {
	case "auto", "claude", "codex", "cursor":
	default:
		uiError(w, http.StatusBadRequest, "the judge is auto, claude, codex or cursor")
		return
	}
	uiDB().put("evaljudge", "cfg", c)
	uiJSON(w, http.StatusOK, c)
}
