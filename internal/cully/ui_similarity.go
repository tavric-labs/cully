package cully

import (
	"sort"
	"strings"
)

// A cheap, local text similarity for "is this the same job as that one". No network and no embeddings:
// text is lower-cased, split into words, stripped of filler, lightly stemmed and mapped through a small
// table of developer synonyms ("watch", "monitor" and "track" are one word). Two texts are then compared
// as sets of words and word pairs, and as sets of character 4-grams so that a typo or an ending does not
// matter. The measure is Jaccard overlap (|A and B| / |A or B|), the quantity that MinHash (Broder, 1997)
// and SimHash (Charikar, 2002) approximate for very large collections. A roster is tens of items, so the
// exact value is computed and no sketch is needed.
//
// What this is not: it does not understand meaning. Two descriptions with no word in common are not seen
// as the same even when they are. The synonym table narrows that gap for the commonest developer words
// and nothing more; ui_similarity_test.go reports precision and recall on a labelled set so the limit is
// measured and not assumed.

var uiSimStop = map[string]bool{
	"the": true, "a": true, "an": true, "and": true, "or": true, "to": true, "of": true, "in": true, "on": true, "for": true,
	"with": true, "is": true, "it": true, "this": true, "that": true, "from": true, "by": true, "as": true, "at": true, "be": true,
	"are": true, "my": true, "me": true, "our": true, "we": true, "you": true, "your": true, "its": true, "any": true, "all": true,
	"each": true, "every": true, "then": true, "when": true, "also": true, "into": true, "over": true, "than": true, "so": true,
	"agent": true, "worker": true, "job": true, "task": true, "never": true, "only": true, "read": true, "must": true, "should": true,
	"will": true, "can": true, "not": true, "do": true, "does": true, "one": true, "per": true, "new": true, "use": true, "using": true,
	"daily": true, "hourly": true, "weekdays": true, "weekday": true, "time": true, "after": true, "before": true, "about": true,
	"what": true, "which": true, "where": true, "who": true, "how": true, "if": true, "but": true, "has": true, "have": true,
	"may": true, "merge": true, "push": true, "edit": true, "modify": true, "file": true, "files": true, "repo": true, "repository": true, "code": true, "project": true, "make": true, "sure": true, "them": true, "they": true, "their": true, "there": true, "these": true, "those": true,
}

// uiSimSyn maps a stem to a shared word. Keys are already stemmed (see uiSimStem).
var uiSimSyn = map[string]string{
	"pull": "pr", "prs": "pr", "mr": "pr", "mrs": "pr", "pr": "pr",
	"watch": "monitor", "track": "monitor", "poll": "monitor", "observ": "monitor", "monitor": "monitor",
	"summariz": "report", "tell": "report", "list": "report", "inform": "report", "notif": "report", "alert": "report", "summaris": "report", "summary": "report", "digest": "report", "recap": "report", "brief": "report", "overview": "report", "report": "report", "writeup": "report", "status": "report",
	"audit": "review", "inspect": "review", "critiqu": "review", "examin": "review", "review": "review", "look": "review", "read": "review",
	"repair": "fix", "resolv": "fix", "patch": "fix", "fix": "fix", "correct": "fix",
	"verif": "check", "validat": "check", "check": "check", "confirm": "check", "ensur": "check", "guard": "check", "guardian": "check",
	"hunt": "find", "find": "find", "detect": "find", "locat": "find", "discover": "find", "suit": "test", "spec": "test", "test": "test", "qa": "test", "unittest": "test", "tests": "test",
	"broken": "fail", "fail": "fail", "failur": "fail", "red": "fail", "flaky": "fail", "break": "fail", "crash": "fail",
	"dependenc": "dep", "dep": "dep", "deps": "dep", "packag": "dep", "librar": "dep", "upgrad": "dep", "bump": "dep",
	"pipelin": "ci", "ci": "ci", "build": "ci",
	"doc": "doc", "docs": "doc", "documentation": "doc", "readme": "doc", "changelog": "changelog", "release": "release", "note": "note",
	"lint": "lint", "linter": "lint", "format": "lint", "style": "lint", "gofmt": "lint", "prettier": "lint",
	"commit": "commit", "message": "commit",
	"secur": "security", "vulnerab": "security", "cve": "security", "secret": "security", "credential": "security", "leak": "security", "key": "security", "scanner": "review", "scan": "review", "freshness": "stale", "drift": "stale", "obsolet": "stale", "outdat": "stale", "stale": "stale",
	"handoff": "handoff", "progress": "handoff", "resum": "handoff", "continu": "handoff", "session": "session",
	"issu": "ticket", "ticket": "ticket", "bug": "ticket", "jira": "ticket",
	"opinion": "independent", "fresh": "independent", "independ": "independent", "separat": "independent",
}

// uiSimStem lower-cases a word, drops a common ending and applies the synonym table.
func uiSimStem(w string) string {
	if s, ok := uiSimSyn[w]; ok {
		return s
	}
	for _, suf := range []string{"ings", "ing", "ers", "ions", "ion", "ed", "er", "es", "ly", "s"} {
		if len(w) > len(suf)+2 && strings.HasSuffix(w, suf) {
			w = strings.TrimSuffix(w, suf)
			break
		}
	}
	if s, ok := uiSimSyn[w]; ok {
		return s
	}
	if len(w) > 4 && strings.HasSuffix(w, "e") { // change and changes are one word
		w = w[:len(w)-1]
	}
	return w
}

// uiSimTokens returns the normalised words of a text, in order, with fillers dropped.
func uiSimTokens(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }) {
		if len(w) < 2 || uiSimStop[w] {
			continue
		}
		t := uiSimStem(w)
		if len(t) >= 2 && !uiSimStop[t] {
			out = append(out, t)
		}
	}
	return out
}

func uiSimSet(in []string) map[string]bool {
	m := make(map[string]bool, len(in))
	for _, x := range in {
		m[x] = true
	}
	return m
}

func uiSimBigrams(t []string) map[string]bool {
	m := map[string]bool{}
	for i := 0; i+1 < len(t); i++ {
		m[t[i]+" "+t[i+1]] = true
	}
	return m
}

func uiSimGrams(t []string, n int) map[string]bool {
	s := strings.Join(t, " ")
	m := map[string]bool{}
	r := []rune(s)
	for i := 0; i+n <= len(r); i++ {
		m[string(r[i:i+n])] = true
	}
	return m
}

func uiSimInter(a, b map[string]bool) int {
	if len(a) > len(b) {
		a, b = b, a
	}
	n := 0
	for k := range a {
		if b[k] {
			n++
		}
	}
	return n
}

func uiSimJaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	in := uiSimInter(a, b)
	return float64(in) / float64(len(a)+len(b)-in)
}

// uiTextSim scores two texts from 0 (nothing shared) to 1 (the same words). Containment (how much of the
// shorter text the longer one holds) counts, so a one-line rule is found inside a long description, but it
// is damped when the shorter text has fewer than four distinct words, where it proves little.
func uiTextSim(a, b string) float64 {
	ta, tb := uiSimTokens(a), uiSimTokens(b)
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	ua, ub := uiSimSet(ta), uiSimSet(tb)
	small := len(ua)
	if len(ub) < small {
		small = len(ub)
	}
	cont := float64(uiSimInter(ua, ub)) / float64(small)
	if small < 4 {
		cont *= float64(small) / 4
	}
	if j := uiSimJaccard(ua, ub); cont < j {
		cont = j // identical short texts are identical
	}
	score := 0.40*uiSimJaccard(ua, ub) + 0.25*cont + 0.15*uiSimJaccard(uiSimBigrams(ta), uiSimBigrams(tb)) + 0.20*uiSimJaccard(uiSimGrams(ta, 4), uiSimGrams(tb, 4))
	if score > 1 {
		score = 1
	}
	return score
}

// uiAgentText is the text an agent or a proposal is compared by: its name, its role and the start of its
// instructions. Instructions are clipped because every agent ends with the same "never merge, read only"
// boilerplate that would otherwise make unrelated agents look alike.
func uiAgentText(name, role, instructions string) string {
	return name + " " + role + " " + uiClipWords(instructions, 160)
}

// uiEvidenceOverlap is the share of the smaller list of sessions that the other also holds. Two proposals
// drawn from the same sessions are about the same pattern, however differently they are worded.
func uiEvidenceOverlap(a, b []uiEvidence) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	ids := map[string]bool{}
	for _, e := range a {
		ids[e.ID] = true
	}
	small, in := len(ids), 0
	seen := map[string]bool{}
	for _, e := range b {
		if ids[e.ID] && !seen[e.ID] {
			in++
		}
		seen[e.ID] = true
	}
	if len(seen) < small {
		small = len(seen)
	}
	if small == 0 {
		return 0
	}
	return float64(in) / float64(small)
}

// uiTopWords lists the words a text is mostly about, for a short plain "because" line.
func uiTopWords(s string, n int) []string {
	count := map[string]int{}
	for _, w := range uiSimTokens(s) {
		count[w]++
	}
	var ws []string
	for w := range count {
		ws = append(ws, w)
	}
	sort.Slice(ws, func(i, j int) bool {
		if count[ws[i]] != count[ws[j]] {
			return count[ws[i]] > count[ws[j]]
		}
		return ws[i] < ws[j]
	})
	if len(ws) > n {
		ws = ws[:n]
	}
	return ws
}
