package cully

import (
	"regexp"
	"sort"
	"strings"
)

// Findings the Background work page shows besides the workers themselves: the same idea surfaced twice by
// different workers, and rules that repeat or contradict each other. All of it is computed in code from text
// that is already stored; none of it calls a model.

const (
	// A coach or digest suggestion this close to an agent, job or rules suggestion is the same finding twice.
	workerRepeatSim = 0.5
	// Two rules this close say the same thing.
	workerRuleRepeatSim = 0.7
	// Two rules this close, one forbidding and one requiring, may contradict.
	workerRuleConflictSim = 0.5
)

type workerOverlap struct {
	A     string  `json:"a"`
	AKind string  `json:"aKind"`
	B     string  `json:"b"`
	BKind string  `json:"bKind"`
	Score float64 `json:"score"`
}

type uiRuleOverlap struct {
	Rule  string  `json:"rule"`
	Other string  `json:"other"`
	Kind  string  `json:"kind"` // repeat or conflict
	Score float64 `json:"score"`
}

func workerSuggestionText(s uiSuggestion) string {
	return strings.TrimSpace(s.Title + ". " + s.Why + " " + s.Detail)
}

// producerRank orders who keeps a finding when two workers surfaced it: the one that carries a concrete,
// approvable change wins over a general remark.
func producerRank(kind string) int {
	switch kind {
	case "agent", "job", "rules":
		return 2
	}
	return 1
}

// suggestionOverlaps lists pairs of suggestions from different workers that say nearly the same thing.
func suggestionOverlaps(list []uiSuggestion) []workerOverlap {
	var out []workerOverlap
	for i := range list {
		for j := i + 1; j < len(list); j++ {
			a, b := list[i], list[j]
			if a.Kind == b.Kind {
				continue
			}
			if sc := uiTextSim(workerSuggestionText(a), workerSuggestionText(b)); sc >= workerRepeatSim {
				out = append(out, workerOverlap{A: a.Title, AKind: a.Kind, B: b.Title, BKind: b.Kind, Score: sc})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

// dropRepeatedAcrossProducers removes a coach or digest suggestion when an agent, job or rules suggestion already
// says the same thing, so one finding shows once. The concrete suggestion (with its Approve button) is kept.
func dropRepeatedAcrossProducers(list []uiSuggestion) []uiSuggestion {
	out := list[:0:0]
	for _, s := range list {
		general := producerRank(s.Kind) == 1
		dup := false
		if general {
			for _, o := range list {
				if producerRank(o.Kind) == 2 && uiTextSim(workerSuggestionText(s), workerSuggestionText(o)) >= workerRepeatSim {
					dup = true
					break
				}
			}
		}
		if !dup {
			out = append(out, s)
		}
	}
	return out
}

var (
	ruleBullet   = regexp.MustCompile(`^\s*(?:[-*]|\d+[.)])\s+(.+)$`)
	ruleNegative = regexp.MustCompile(`(?i)^(?:never|do not|don't|dont|avoid|stop|no)\b`)
	rulePositive = regexp.MustCompile(`(?i)^(?:always|do|use|prefer|run|keep|make|check)\b`)
)

// rulesOverlaps finds rules in a rules file that repeat another rule or may contradict it.
func rulesOverlaps(text string) []uiRuleOverlap {
	var rules []string
	for _, line := range strings.Split(text, "\n") {
		if m := ruleBullet.FindStringSubmatch(line); m != nil && len(strings.Fields(m[1])) >= 4 {
			rules = append(rules, strings.TrimSpace(m[1]))
		}
	}
	var out []uiRuleOverlap
	for i := range rules {
		for j := i + 1; j < len(rules); j++ {
			sc := uiTextSim(rules[i], rules[j])
			neg, pos := ruleNegative.MatchString(rules[i]) != ruleNegative.MatchString(rules[j]),
				(rulePositive.MatchString(rules[i]) || rulePositive.MatchString(rules[j]))
			switch {
			case sc >= workerRuleRepeatSim && !neg:
				out = append(out, uiRuleOverlap{Rule: uiClipWords(rules[j], 160), Other: uiClipWords(rules[i], 160), Kind: "repeat", Score: sc})
			case sc >= workerRuleConflictSim && neg && pos:
				out = append(out, uiRuleOverlap{Rule: uiClipWords(rules[j], 160), Other: uiClipWords(rules[i], 160), Kind: "conflict", Score: sc})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

// uiRulesNearlySame reports whether two drafts are close enough that turning one down should turn down the
// other: a model rewords a draft a little each time, so an exact hash match is not enough.
func uiRulesNearlySame(a, b string) bool {
	if strings.TrimSpace(a) == strings.TrimSpace(b) {
		return true
	}
	return uiTextSim(a, b) >= 0.9
}

type workerAudit struct {
	Overlaps []workerOverlap `json:"overlaps"`
	Rules    []uiRuleOverlap `json:"rules"`
}

func (m *uiManager) workerAudit() workerAudit {
	a := workerAudit{Overlaps: []workerOverlap{}, Rules: []uiRuleOverlap{}}
	// suggestions() already drops the repeats; list what exists before that to say what was folded away.
	if raw := m.suggestionsRaw(); len(raw) > 0 {
		a.Overlaps = append(a.Overlaps, suggestionOverlaps(raw)...)
	}
	a.Rules = append(a.Rules, rulesOverlaps(uiRulesCurrent())...)
	return a
}

// workerSortedCounts turns a count map into "name count" strings, biggest first and then by name. Go ranges over a
// map in random order, which put the same sessions into a different prompt each time and so defeated the result
// cache; sorting makes identical input identical text.
func workerSortedCounts(in map[string]int) []string {
	names := workerSortedNames(in)
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n + " " + uiItoa(in[n])
	}
	return out
}

// workerSortedNames lists the keys of a count map, biggest count first and then by name.
func workerSortedNames(in map[string]int) []string {
	names := make([]string, 0, len(in))
	for n := range in {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if in[names[i]] != in[names[j]] {
			return in[names[i]] > in[names[j]]
		}
		return names[i] < names[j]
	})
	return names
}
