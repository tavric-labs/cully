package cully

import (
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mcp-runtime/cully/internal/embed"
)

// The proposal gate. Cully's background worker reads analysed sessions and proposes agents. A worker that is
// not needed costs tokens and attention, and more agents are often not better (Cemri et al., arXiv
// 2503.13657, report minimal gains and many failure modes in multi-agent systems), so a proposal passes
// through explicit rules before anyone sees it, and a proposal that is held back is recorded with its
// reason instead of vanishing:
//
//  1. Evidence: at least three distinct sessions on at least two different days (configurable below).
//  2. Overlap: compared with your agents, background jobs, workflow rules, skills, the proposals already
//     waiting and the ones you dismissed. A close match is held back and names the item and the score.
//  3. Dismissed ideas rest for 30 days, and come back sooner only with new evidence.
//  4. Simplest tool first: work a job, a rule or a skill would serve is not proposed as an agent
//     (Anthropic, "Building effective agents": find the simplest solution, add complexity only when needed).
//  5. Expected value: runs per week, tokens per run, and a plain verdict. Cully's own estimate.
//  6. A hard cap on proposals waiting for an answer.
//
// The numbers are Cully's own choices, not findings; docs/research.md says so.

// uiGateConfig holds the gate's limits. Tests and a future setting change them.
type uiGateConfig struct {
	MinSessions   int     // distinct sessions that must show the pattern
	MinDays       int     // on at least this many different days
	PendingMax    int     // agent and job proposals waiting for an answer, all together
	CooldownDays  int     // a dismissed idea stays quiet this long
	NewEvidence   int     // sessions after the dismissal that reopen it sooner
	Block         float64 // similarity at or above this holds a proposal back
	Warn          float64 // similarity at or above this is shown on the card
	SameSessions  float64 // share of sessions two proposals hold in common to be one pattern
	EvidenceStale int     // days; proposals whose newest session is older than this expire
}

var uiGate = uiGateConfig{MinSessions: 3, MinDays: 2, PendingMax: 3, CooldownDays: 30, NewEvidence: 3, Block: 0.40, Warn: 0.30, SameSessions: 0.6, EvidenceStale: 30}

// Why a proposal was held back.
const (
	gateEvidence  = "evidence"
	gateDuplicate = "duplicate"
	gateDismissed = "dismissed"
	gateSimpler   = "simpler"
	gateWorth     = "not-worth"
	gateCap       = "cap"
	gateSame      = "same-sessions"
	gateVague     = "vague"
)

// uiGateMatch is the item a proposal is close to, so the card can say "Similar to agent X (82%)".
type uiGateMatch struct {
	Kind  string `json:"kind"` // agent, job, rule, skill, proposal or dismissed
	Name  string `json:"name"`
	ID    string `json:"id,omitempty"`
	Score int    `json:"score"` // percent
	Why   string `json:"why,omitempty"`
	// Method says what scored it: wording (word overlap), meaning (the embedding model), both, or name (the
	// same name). Hold is true when that score alone is enough to hold the proposal back.
	Method string `json:"method,omitempty"`
	Hold   bool   `json:"-"`
}

// uiGateEV is the expected value of an agent: how often it would run, what a run costs, and whether that
// is worth the hand work it would replace. The estimate is Cully's own and is labelled as one.
type uiGateEV struct {
	RunsPerWeek     float64 `json:"runsPerWeek"`
	TokensPerRun    int     `json:"tokensPerRun"`
	TokensPerWeek   int     `json:"tokensPerWeek"`
	TokensFrom      string  `json:"tokensFrom"`      // where the per-run figure comes from
	Basis           string  `json:"basis"`           // "measured" (from agents' own recorded runs) or "default" (Cully's guess)
	HandMinutesWeek int     `json:"handMinutesWeek"` // what the same work takes you by hand each week, from the sessions
	Verdict         string  `json:"verdict"`         // yes, maybe or no
	Line            string  `json:"line"`
}

// uiGateInfo is what the gate learned about a proposal that passed it. It is stored with the proposal.
type uiGateInfo struct {
	Similar []uiGateMatch `json:"similar,omitempty"` // close but not close enough to hold it back
	EV      *uiGateEV     `json:"ev,omitempty"`
	Kill    string        `json:"kill,omitempty"` // when to pause or archive it
	// Method is how the duplicate check ran: "wording and meaning" or "wording only". Note says why the meaning
	// check did not run, when it did not.
	Method string `json:"method,omitempty"`
	Note   string `json:"note,omitempty"`
}

type uiGateVerdict struct {
	Hold   bool
	Code   string
	Reason string
	Match  *uiGateMatch
	Info   uiGateInfo
}

// uiCatItem is one thing a proposal can overlap: something that exists, or a proposal already made.
type uiCatItem struct {
	Kind     string // agent, job, rule, skill, proposal, dismissed
	ID       string
	Name     string
	Text     string
	Folder   string
	Evidence []uiEvidence
	Decided  time.Time // dismissed: when
}

// uiGateCtx is everything the gate looks at besides the proposal itself.
type uiGateCtx struct {
	Items   []uiCatItem
	Sem     *uiSemantic // the meaning check; nil when the model is not set up, with SemNote saying why
	SemNote string
	Agents  []uiIdentity
	Pending int
	Now     time.Time
}

// ---- pattern checks, run before the advisor is asked (a held pattern saves the model call)

// uiGateEvidence checks that a repeat rests on enough distinct sessions over enough days. Sessions that are
// the runs of one of your own agents are not counted: an agent's own work is not work you repeat.
func uiGateEvidence(ev []uiEvidence, agents []uiIdentity) (sessions, days int, ok bool) {
	own := map[string]bool{}
	for _, a := range agents {
		own[strings.ToLower(strings.TrimSpace(a.Name))] = true
	}
	ids, ds := map[string]bool{}, map[string]bool{}
	for _, e := range ev {
		if ids[e.ID] || own[strings.ToLower(strings.TrimSpace(e.Title))] {
			continue
		}
		ids[e.ID] = true
		ds[e.At.Format("2006-01-02")] = true
	}
	return len(ids), len(ds), len(ids) >= uiGate.MinSessions && len(ds) >= uiGate.MinDays
}

// uiGatePattern decides whether a repeated pattern may be turned into a proposal at all. A non-nil verdict
// holds it back. Nothing is sent to a model when it does.
func uiGatePattern(rep uiRepeat, ctx uiGateCtx) *uiGateVerdict {
	s, d, ok := uiGateEvidence(rep.Evidence, ctx.Agents)
	if !ok {
		return &uiGateVerdict{Hold: true, Code: gateEvidence, Reason: "Only " + uiItoa(s) + " " + uiPlural(s, "session", "sessions") + " on " + uiItoa(d) + " " + uiPlural(d, "day", "days") + " show this; Cully needs at least " + uiItoa(uiGate.MinSessions) + " sessions on " + uiItoa(uiGate.MinDays) + " days before it proposes anything."}
	}
	if ctx.Pending >= uiGate.PendingMax {
		return &uiGateVerdict{Hold: true, Code: gateCap, Reason: uiItoa(ctx.Pending) + " proposals are waiting for you; answer them before Cully adds more."}
	}
	var newest time.Time
	for _, e := range rep.Evidence {
		if e.At.After(newest) {
			newest = e.At
		}
	}
	if uiGate.EvidenceStale > 0 && !newest.IsZero() && ctx.Now.Sub(newest) > time.Duration(uiGate.EvidenceStale)*24*time.Hour {
		return &uiGateVerdict{Hold: true, Code: gateEvidence, Reason: "The newest session showing this is more than " + uiItoa(uiGate.EvidenceStale) + " days old; the habit may be over."}
	}
	for _, it := range ctx.Items {
		if (it.Kind != "proposal" && it.Kind != "dismissed") || uiEvidenceOverlap(rep.Evidence, it.Evidence) < uiGate.SameSessions {
			continue
		}
		if it.Kind == "dismissed" && uiGateReopened(rep.Evidence, it, ctx.Now) {
			continue
		}
		code, why := gateSame, "Drawn from the same sessions as a proposal that is already waiting: "+it.Name+"."
		m := uiGateMatch{Kind: it.Kind, Name: it.Name, ID: it.ID, Score: int(100 * uiEvidenceOverlap(rep.Evidence, it.Evidence)), Why: "same sessions"}
		if it.Kind == "dismissed" {
			code, why = gateDismissed, "Drawn from the same sessions as "+it.Name+", which you dismissed "+uiAgo(ctx.Now, it.Decided)+"."
		}
		return &uiGateVerdict{Hold: true, Code: code, Reason: why, Match: &m}
	}
	return nil
}

// uiGateReopened reports whether enough new sessions have appeared since a dismissal, or the cool-down has
// passed, for the idea to be proposed again.
func uiGateReopened(ev []uiEvidence, it uiCatItem, now time.Time) bool {
	if !it.Decided.IsZero() && now.Sub(it.Decided) >= time.Duration(uiGate.CooldownDays)*24*time.Hour {
		return true
	}
	old := map[string]bool{}
	for _, e := range it.Evidence {
		old[e.ID] = true
	}
	fresh := 0
	for _, e := range ev {
		if !old[e.ID] && e.At.After(it.Decided) {
			fresh++
		}
	}
	return fresh >= uiGate.NewEvidence
}

// ---- proposal checks, run on what the advisor wrote

// uiGateMatches lists the catalog items a proposal resembles, closest first.
func uiGateMatches(f uiAgentSuggestion, ctx uiGateCtx) []uiGateMatch {
	ms, _ := uiGateMatchesNote(f, ctx)
	return ms
}

// uiGateMatchesNote is uiGateMatches plus a note when the meaning check could not run. Each item is scored by
// word overlap (uiTextSim) and, when the model is set up, by the cosine similarity of the embeddings. Either
// score can hold a proposal: wording at uiGate.Block, meaning at the model's merge threshold. A meaning score
// at the model's related threshold, or a wording score at uiGate.Warn, is shown on the card but does not hold.
func uiGateMatchesNote(f uiAgentSuggestion, ctx uiGateCtx) ([]uiGateMatch, string) {
	text := uiAgentText(f.Name, f.Role, f.Instructions)
	note := ctx.SemNote
	var cands []embed.Candidate
	var idx []int
	for i, it := range ctx.Items {
		if it.ID != "" && it.ID == f.Replaces {
			continue // the agent it would change is not a duplicate of itself
		}
		cands, idx = append(cands, embed.Candidate{ID: strconv.Itoa(i), Text: it.Text}), append(idx, i)
	}
	sem := map[int]float64{}
	if ctx.Sem != nil && len(cands) > 0 {
		cx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		ms, err := ctx.Sem.Matcher.Rank(cx, text, cands, -1)
		cancel()
		if err != nil {
			note = "the meaning check failed (" + uiClipWords(err.Error(), 80) + "), so this check is by wording only"
		}
		for _, m := range ms {
			n, _ := strconv.Atoi(m.ID)
			sem[n] = m.Score
		}
	}
	var out []uiGateMatch
	for _, i := range idx {
		it := ctx.Items[i]
		lx := uiTextSim(text, it.Text)
		sm, haveSem := sem[i]
		mt := uiGateMatch{Kind: it.Kind, Name: it.Name, ID: it.ID}
		lexHold, semHold := int(lx*100+0.5) >= int(uiGate.Block*100), haveSem && sm >= ctx.Sem.Th.Merge
		switch {
		case strings.EqualFold(strings.TrimSpace(f.Name), strings.TrimSpace(it.Name)):
			mt.Score, mt.Method, mt.Hold = 100, "name", true
		case lexHold && semHold:
			mt.Score, mt.Method, mt.Hold = int(math.Max(lx, sm)*100+0.5), "both", true
		case semHold:
			mt.Score, mt.Method, mt.Hold = int(sm*100+0.5), "meaning", true
		case lexHold:
			mt.Score, mt.Method, mt.Hold = int(lx*100+0.5), "wording", true
		case haveSem && sm >= ctx.Sem.Th.Related && sm >= lx:
			mt.Score, mt.Method = int(sm*100+0.5), "meaning"
		case lx >= uiGate.Warn:
			mt.Score, mt.Method = int(lx*100+0.5), "wording"
		default:
			continue
		}
		out = append(out, mt)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Hold != out[j].Hold {
			return out[i].Hold
		}
		return out[i].Score > out[j].Score
	})
	return out, note
}

// uiGateWhat names how a match was scored, for the line shown to the user.
func uiGateWhat(mt uiGateMatch, ctx uiGateCtx) string {
	switch mt.Method {
	case "meaning", "both":
		return uiItoa(mt.Score) + "% by meaning" + map[bool]string{true: " and wording", false: ""}[mt.Method == "both"] + ", " + ctx.Sem.Matcher.E.Model()
	case "name":
		return "the same name"
	}
	if ctx.Sem == nil {
		if ctx.SemNote == "" {
			return uiItoa(mt.Score) + "% by wording only"
		}
		return uiItoa(mt.Score) + "% by wording; " + ctx.SemNote
	}
	return uiItoa(mt.Score) + "% by wording"
}

func uiGateItem(ctx uiGateCtx, kind, id string) (uiCatItem, bool) {
	for _, it := range ctx.Items {
		if it.Kind == kind && it.ID == id {
			return it, true
		}
	}
	return uiCatItem{}, false
}

// uiGateProposal runs a proposal through every rule. A proposal that updates an agent (Replaces) is never
// compared with that agent: uiAgentSuggestFilter has already turned it into an update or dropped it.
func uiGateProposal(f uiAgentSuggestion, rep uiRepeat, ctx uiGateCtx) uiGateVerdict {
	var v uiGateVerdict
	if p := uiGatePattern(rep, ctx); p != nil {
		return *p
	}
	if uiVagueRole(f) {
		return uiGateVerdict{Hold: true, Code: gateVague, Reason: "The role is too vague to judge by (\"" + uiClipWords(f.Role, 80) + "\"). An agent needs one clear job it can be checked against."}
	}
	matches, note := uiGateMatchesNote(f, ctx)
	if note != "" {
		ctx.Sem, ctx.SemNote = nil, note // the meaning check did not run: every line below says so
	}
	v.Info.Method = "wording and meaning"
	if ctx.Sem == nil {
		v.Info.Method, v.Info.Note = "wording only", note
	}
	for _, mt := range matches {
		mt := mt
		if mt.Hold {
			it, _ := uiGateItem(ctx, mt.Kind, mt.ID)
			if mt.Kind == "dismissed" && uiGateReopened(f.Evidence, it, ctx.Now) {
				mt.Why = "You dismissed something similar " + uiAgo(ctx.Now, it.Decided) + "; there is new evidence since."
				v.Info.Similar = append(v.Info.Similar, mt)
				continue
			}
			v.Hold, v.Code, v.Match = true, gateDuplicate, &mt
			what := uiGateWhat(mt, ctx)
			switch mt.Kind {
			case "dismissed":
				v.Code, v.Reason = gateDismissed, "Similar to "+mt.Name+" (dismissed "+uiAgo(ctx.Now, it.Decided)+", "+what+"). It rests for "+uiItoa(uiGate.CooldownDays)+" days unless "+uiItoa(uiGate.NewEvidence)+" new sessions show it again."
			case "proposal":
				v.Reason = "Similar to " + mt.Name + ", already waiting for your answer (" + what + ")."
			default:
				v.Reason = "Similar to " + mt.Kind + " " + mt.Name + " (" + what + "), so a new agent would repeat it."
			}
			return v
		}
		v.Info.Similar = append(v.Info.Similar, mt)
	}
	if len(v.Info.Similar) > 3 {
		v.Info.Similar = v.Info.Similar[:3]
	}
	if route, why := uiRouteSimplest(f); route != "" {
		v.Hold, v.Code, v.Reason = true, gateSimpler, why
		v.Match = &uiGateMatch{Kind: route, Name: route, Why: why}
		return v
	}
	ev := uiEstimateValue(f, rep, ctx)
	v.Info.EV = &ev
	v.Info.Kill = "Pause it if " + uiItoa(uiHealthRuns) + " runs in a row fail or find nothing to report, and archive it if it has not run for " + uiItoa(uiStaleAgentDays) + " days."
	if ev.Verdict == "no" {
		v.Hold, v.Code, v.Reason = true, gateWorth, ev.Line
	}
	return v
}

// uiVagueRole is true for a role that names no concrete job: very few distinct words, or a catch-all phrase.
func uiVagueRole(f uiAgentSuggestion) bool {
	n := len(uiSimSet(uiSimTokens(f.Name + " " + f.Role)))
	generic := uiHasAny(strings.ToLower(f.Role), "helps with", "assists with", "various", "anything", "general purpose", "miscellaneous", "things", "as needed", "whatever")
	return n < 4 || (generic && n < 9)
}

// ---- simplest tool first

func uiHasAny(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// uiRouteSimplest says whether a job, a rule or a skill would do what the proposal asks, and why. It is a
// plain keyword rule and says so: it errs towards leaving a proposal alone. A job runs one command with no
// model, so it costs no tokens; a rule is one line of guidance always in view; a skill is a procedure
// loaded only when asked for. An agent is for work that needs judgement on its own, more than once.
func uiRouteSimplest(f uiAgentSuggestion) (route, why string) {
	head := strings.ToLower(f.Name + " " + f.Role)
	body := strings.ToLower(f.Name + " " + f.Role + " " + f.Instructions)
	judgement := uiHasAny(body, "review", "summar", "triage", "decide", "judge", "explain", "analy", "prioriti", "recommend", "investigat", "diagnos", "draft", "compare", "report on", "propose", "classif")
	cheapTools := true
	for g, on := range f.Groups {
		if on && g != "read" && g != "commands" {
			cheapTools = false
		}
	}
	switch {
	case !judgement && cheapTools && f.Schedule != "" && uiHasAny(head, "run ", "runs ", "execute", "run the", "lint", "fetch", "compile", "build", "vet", "test suite", "tests"):
		return "job", "This is one command on a timer with nothing to decide, so a background job does it with no tokens. Try a job before an agent."
	case !judgement && f.Schedule == "" && uiHasAny(head, "always ", "never ", "make sure", "convention", "naming", "remind", "do not forget", "style guide", "before you "):
		return "rule", "This reads as guidance every session should follow, not work to run. Try a one-line workflow rule before an agent."
	case f.Schedule == "" && uiHasAny(head, "how to", "checklist", "template", "playbook", "procedure", "step by step", "walk through", "walkthrough", "recipe"):
		return "skill", "This is a procedure to follow when asked, not a worker to run. A skill loads only when needed; try one before an agent."
	}
	return "", ""
}

// ---- expected value

// uiGateDefaultTokens is Cully's guess at what one run costs when nothing similar has run yet, by what the
// agent may do. It is a guess, and the card says so.
func uiGateDefaultTokens(groups map[string]bool) int {
	switch {
	case groups["edit"]:
		return 150000
	case groups["commands"]:
		return 80000
	}
	return 40000
}

func uiRunsPerWeek(schedule string, rep uiRepeat) float64 {
	switch s := strings.ToLower(strings.TrimSpace(schedule)); s {
	case "":
		return uiEvidencePerWeek(rep)
	case "weekdays":
		return 5
	default:
		if d, ok := uiScheduleInterval(s); ok && d > 0 {
			return float64(7*24*time.Hour) / float64(d)
		}
	}
	return uiEvidencePerWeek(rep)
}

// uiEvidencePerWeek is how often the work happened: sessions over the span they cover, at least a week.
func uiEvidencePerWeek(rep uiRepeat) float64 {
	n := rep.Count
	if n < len(rep.Evidence) {
		n = len(rep.Evidence)
	}
	var lo, hi time.Time
	for _, e := range rep.Evidence {
		if lo.IsZero() || e.At.Before(lo) {
			lo = e.At
		}
		if e.At.After(hi) {
			hi = e.At
		}
	}
	span := hi.Sub(lo).Hours() / 24
	if span < 7 {
		span = 7
	}
	return float64(n) / span * 7
}

// uiHandMinutesWeek is the active time the repeated sessions took, per week.
func uiHandMinutesWeek(rep uiRepeat) int {
	sec := 0
	for _, e := range rep.Evidence {
		sec += e.Sec
	}
	if len(rep.Evidence) == 0 || sec == 0 {
		return 0
	}
	perWeek := uiEvidencePerWeek(rep) / float64(len(rep.Evidence)) // sessions per week over the ones sampled
	return int(float64(sec) / 60 * perWeek)
}

// uiTokensPerRun takes the cost of a run from the most similar agent that has measured runs, else the
// median of all measured runs, else a default for the tool groups.
func uiTokensPerRun(f uiAgentSuggestion, agents []uiIdentity) (int, string) {
	n, from, _ := uiTokensPerRunBasis(f, agents)
	return n, from
}

// uiGateMeasuredRuns is how many finished runs with recorded tokens an agent needs before its numbers replace the guess.
const uiGateMeasuredRuns = 3

func uiTokensPerRunBasis(f uiAgentSuggestion, agents []uiIdentity) (int, string, string) {
	text := uiAgentText(f.Name, f.Role, f.Instructions)
	med := func(a uiIdentity) int {
		var t []int
		for _, r := range a.Runs {
			if r.Tokens > 0 && r.Status == "done" {
				t = append(t, r.Tokens)
			}
		}
		if len(t) < uiGateMeasuredRuns {
			return 0
		}
		sort.Ints(t)
		return t[len(t)/2]
	}
	best, bestSc, bestName := 0, 0.25, ""
	var all []int
	for _, a := range agents {
		m := med(a)
		if m == 0 {
			continue
		}
		all = append(all, m)
		if sc := uiTextSim(text, uiAgentText(a.Name, a.Role, a.Instructions)); sc > bestSc {
			best, bestSc, bestName = m, sc, a.Name
		}
	}
	switch {
	case best > 0:
		return best, "the runs of " + bestName + ", a similar agent", "measured"
	case len(all) > 0:
		sort.Ints(all)
		return all[len(all)/2], "the median of your agents' measured runs", "measured"
	}
	return uiGateDefaultTokens(f.Groups), "Cully's default guess, as no agent has 3 measured runs yet", "default"
}

func uiTokensWords(n int) string {
	switch {
	case n >= 1000000:
		return uiItoa(n/100000/10) + "." + uiItoa(n/100000%10) + "M"
	case n >= 1000:
		return uiItoa(n/1000) + "k"
	}
	return uiItoa(n)
}

// uiEstimateValue works out runs a week, tokens a run and a plain verdict. The verdict is "no" only when the
// work takes you under five minutes a week by hand yet the agent would spend over 300k tokens a week on it;
// "yes" when it takes you 15 minutes or more; otherwise "maybe". These cut-offs are Cully's own.
func uiEstimateValue(f uiAgentSuggestion, rep uiRepeat, ctx uiGateCtx) uiGateEV {
	ev := uiGateEV{RunsPerWeek: uiRunsPerWeek(f.Schedule, rep)}
	ev.TokensPerRun, ev.TokensFrom, ev.Basis = uiTokensPerRunBasis(f, ctx.Agents)
	ev.TokensPerWeek = int(ev.RunsPerWeek * float64(ev.TokensPerRun))
	ev.HandMinutesWeek = uiHandMinutesWeek(rep)
	switch {
	case ev.HandMinutesWeek < 5 && ev.TokensPerWeek > 300000:
		ev.Verdict = "no"
	case ev.HandMinutesWeek >= 15:
		ev.Verdict = "yes"
	default:
		ev.Verdict = "maybe"
	}
	runs := uiItoa(int(ev.RunsPerWeek+0.5)) + " runs a week"
	line := "Estimate from defaults, not measured: "
	if ev.Basis == "measured" {
		line = "Measured from recorded runs: "
	}
	line += "about " + runs + " at roughly " + uiTokensWords(ev.TokensPerRun) + " tokens each (" + ev.TokensFrom + "), so about " + uiTokensWords(ev.TokensPerWeek) + " tokens a week. "
	if ev.HandMinutesWeek > 0 {
		line += "The same work takes you about " + uiItoa(ev.HandMinutesWeek) + " minutes a week by hand. "
	} else {
		line += "How long the work takes you by hand is not known. "
	}
	switch ev.Verdict {
	case "yes":
		line += "Worth it: the work is regular and costs you real time."
	case "no":
		line += "Probably not worth it: little of your time goes here and the agent would spend a lot."
	default:
		line += "Maybe worth it: try it for two weeks, then keep it only if its runs tell you something."
	}
	ev.Line = line
	return ev
}

// ---- the catalog: everything a proposal can overlap

// gateCatalog reads agents, background jobs, workflow rules, skills in all three harnesses and every
// proposal made so far.
func (m *uiManager) gateCatalog() uiGateCtx {
	ctx := uiGateCtx{Now: time.Now()}
	ctx.Sem, ctx.SemNote = m.embed.semantic()
	ctx.Agents = m.identityAll() // a hidden folder must not hide an agent from the duplicate check
	for _, a := range ctx.Agents {
		ctx.Items = append(ctx.Items, uiCatItem{Kind: "agent", ID: a.ID, Name: a.Name, Text: uiAgentText(a.Name, a.Role, a.Instructions), Folder: a.Folder})
	}
	if jobs, _ := loadJobs(jobsConfigFile()); len(jobs) > 0 {
		for _, j := range jobs {
			ctx.Items = append(ctx.Items, uiCatItem{Kind: "job", Name: j.Name, Text: strings.ReplaceAll(j.Name, "-", " ") + " " + strings.Join(j.Command, " ")})
		}
	}
	for _, line := range uiRuleLines(uiRulesCurrent()) {
		ctx.Items = append(ctx.Items, uiCatItem{Kind: "rule", Name: uiClipWords(line, 60), Text: line})
	}
	for _, dir := range []string{filepath.Join(ConfigDir(), "skills"), filepath.Join(uiCodexHome(), "skills"), filepath.Join(uiCursorHome(), "skills")} {
		for _, s := range uiSkillsIn(dir, "yours") {
			ctx.Items = append(ctx.Items, uiCatItem{Kind: "skill", Name: s.Name, Text: s.Name + " " + s.Description})
		}
	}
	uiSuggestMu.Lock()
	for _, s := range uiReadAgentSuggestions() {
		if it, ok := uiProposalItem(s.State, s.ID, s.Name, uiAgentText(s.Name, s.Role, ""), s.Folder, s.Evidence, s.Created, s.Decided); ok {
			ctx.Items = append(ctx.Items, it)
		}
		if s.State == "new" && len(s.Evidence) > 0 {
			ctx.Pending++
		}
	}
	uiSuggestMu.Unlock()
	uiJobSuggestMu.Lock()
	for _, s := range uiReadJobSuggestions() {
		if it, ok := uiProposalItem(s.State, s.ID, s.Name, strings.ReplaceAll(s.Name, "-", " ")+" "+s.Why, s.Folder, s.Evidence, s.Created, s.Decided); ok {
			ctx.Items = append(ctx.Items, it)
		}
		if s.State == "new" && len(s.Evidence) > 0 {
			ctx.Pending++
		}
	}
	uiJobSuggestMu.Unlock()
	return ctx
}

// uiProposalItem turns a stored proposal into a catalog item: waiting ones are "proposal", dismissed and
// expired ones are "dismissed" (decided when the user said no, or when it expired).
func uiProposalItem(state, id, name, text, folder string, ev []uiEvidence, created, decided time.Time) (uiCatItem, bool) {
	it := uiCatItem{ID: id, Name: name, Text: text, Folder: folder, Evidence: ev, Decided: decided}
	switch state {
	case "new":
		it.Kind = "proposal"
	case "dismissed", "archived":
		it.Kind = "dismissed"
		if it.Decided.IsZero() {
			it.Decided = created
			if state == "archived" {
				it.Decided = created.Add(uiStaleProposalDays * 24 * time.Hour)
			}
		}
	default:
		return it, false
	}
	return it, true
}

// uiRuleLines splits a workflow rules file into its rules: bullets and numbered lines, not headings.
func uiRuleLines(md string) []string {
	var out []string
	for _, l := range strings.Split(md, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "---") || strings.HasPrefix(l, "name:") || strings.HasPrefix(l, "description:") {
			continue
		}
		l = strings.TrimLeft(l, "-*0123456789. ")
		if len(strings.Fields(l)) >= 4 {
			out = append(out, l)
		}
	}
	return out
}

// ---- held-back ideas: never silent

type uiHeld struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Code   string       `json:"code"`
	Reason string       `json:"reason"`
	Match  *uiGateMatch `json:"match,omitempty"`
	At     time.Time    `json:"at"`
}

const uiHeldKeep = 30

var heldCodeWords = map[string]string{gateEvidence: "not enough evidence", gateDuplicate: "already covered", gateDismissed: "dismissed before", gateSimpler: "a simpler tool fits", gateWorth: "not worth the cost", gateCap: "too many waiting", gateSame: "same sessions as a waiting proposal", gateVague: "role too vague"}

// gateHold records an idea the gate held back, once per reason and subject, so Housekeeping can show what
// was not proposed and why. It keeps the newest thirty.
func (m *uiManager) gateHold(name string, v uiGateVerdict) {
	key := v.Code + ":" + strings.ToLower(uiClipWords(name, 60))
	db := uiDB()
	db.put("agentheld", key, uiHeld{ID: key, Name: name, Code: v.Code, Reason: v.Reason, Match: v.Match, At: time.Now().UTC()})
	var all []uiHeld
	for _, raw := range db.all("agentheld") {
		var h uiHeld
		if json.Unmarshal(raw, &h) == nil {
			all = append(all, h)
		}
	}
	if len(all) > uiHeldKeep {
		sort.Slice(all, func(i, j int) bool { return all[i].At.Before(all[j].At) })
		for _, h := range all[:len(all)-uiHeldKeep] {
			db.del("agentheld", h.ID)
		}
	}
}

func (m *uiManager) heldList() []uiHeld {
	out := []uiHeld{}
	for _, raw := range uiDB().all("agentheld") {
		var h uiHeld
		if json.Unmarshal(raw, &h) == nil {
			out = append(out, h)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

func uiPlural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func uiAgo(now, t time.Time) string {
	if t.IsZero() {
		return "earlier"
	}
	d := int(now.Sub(t).Hours() / 24)
	switch {
	case d <= 0:
		return "today"
	case d == 1:
		return "yesterday"
	}
	return uiItoa(d) + " days ago"
}
