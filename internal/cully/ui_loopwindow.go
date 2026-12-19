package cully

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// Loop detection thresholds. See docs/session-loops.md.
const (
	// uiLoopWindowSize is how many recent tool calls the loop window keeps. Counts saturate at this size.
	uiLoopWindowSize = 32
	// uiLoopWarn is the loop count that costs a little in the session score.
	uiLoopWarn = 3
	// uiLoopStuck is the loop count that marks a session as stuck and costs more in the score.
	uiLoopStuck = 8
	// uiLoopFailStuck is how many times one identical call may fail before the session counts as stuck.
	uiLoopFailStuck = 3
	// uiLoopAltMinCycles is how many full A,B cycles an alternating loop needs before it is counted.
	uiLoopAltMinCycles = 3
)

const (
	uiLoopRepeat    = "repeat"    // the same call again and again
	uiLoopAlternate = "alternate" // two different calls taking turns
)

type uiLoopEntry struct {
	id, tool, args, outcome string
}

// same reports whether two calls have one fingerprint. A call whose result has not arrived yet
// (outcome "pending") matches on tool and arguments alone.
func (e uiLoopEntry) same(o uiLoopEntry) bool {
	if e.tool != o.tool || e.args != o.args {
		return false
	}
	return e.outcome == o.outcome || e.outcome == "pending" || o.outcome == "pending"
}

// uiLoopWindow keeps the last calls as (tool, normalized-args hash, outcome) fingerprints. The one
// window serves the Claude, Codex and Cursor scanners.
type uiLoopWindow struct {
	entries []uiLoopEntry
}

// uiLoopArgsHash hashes tool arguments after collapsing whitespace, so spacing differences do not hide a loop.
func uiLoopArgsHash(args string) string {
	sum := sha256.Sum256([]byte(strings.Join(strings.Fields(args), " ")))
	return hex.EncodeToString(sum[:4])
}

// call records a tool call (id may be empty) and returns the loop it now completes.
// kind is "" when no loop of at least two calls is under way; count is the repeat count
// (calls in a row for a repeat, full cycles for an alternation).
func (w *uiLoopWindow) call(id, tool, args string) (kind, label string, count int) {
	w.entries = append(w.entries, uiLoopEntry{id: id, tool: tool, args: uiLoopArgsHash(args), outcome: "pending"})
	if len(w.entries) > uiLoopWindowSize {
		w.entries = w.entries[len(w.entries)-uiLoopWindowSize:]
	}
	return w.loop()
}

// result sets the outcome ("ok" or "fail") of an earlier call by id.
func (w *uiLoopWindow) result(id string, failed bool) {
	if id == "" {
		return
	}
	for i := len(w.entries) - 1; i >= 0; i-- {
		if w.entries[i].id == id {
			w.entries[i].outcome = "ok"
			if failed {
				w.entries[i].outcome = "fail"
			}
			return
		}
	}
}

func (w *uiLoopWindow) loop() (kind, label string, count int) {
	e := w.entries
	n := len(e)
	if n == 0 {
		return "", "", 0
	}
	last := e[n-1]
	run, ref := 1, last
	for run < n && e[n-1-run].same(ref) {
		if ref.outcome == "pending" {
			ref = e[n-1-run] // the newest call's result is not in yet: take the outcome of the call before it
		}
		run++
	}
	if run > 1 {
		return uiLoopRepeat, uiLoopLabel(last), run
	}
	if n < 2 {
		return "", "", 0
	}
	// Alternation: the longest suffix where each call equals the one two back.
	l := 2
	for l < n && e[n-1-l].same(e[n-1-l+2]) {
		l++
	}
	if cycles := l / 2; cycles >= uiLoopAltMinCycles {
		return uiLoopAlternate, uiLoopLabel(e[n-2]) + " / " + uiLoopLabel(last), cycles
	}
	return "", "", 0
}

func uiLoopLabel(e uiLoopEntry) string { return e.tool + "#" + e.args[:6] }

// note folds a call into the facts: the loop with the highest count wins.
func (w *uiLoopWindow) note(facts *uiSessionFacts, id, tool, args string) {
	kind, label, count := w.call(id, tool, args)
	if kind != "" && count > facts.MaxRepeat {
		facts.MaxRepeat, facts.LoopKind, facts.LoopLabel = count, kind, label
	}
}

// uiLoopText describes a loop for the advisory.
func uiLoopText(f uiSessionFacts) string {
	n := strconv.Itoa(f.MaxRepeat)
	if f.LoopKind == uiLoopAlternate {
		return "Two calls took turns " + n + " times (" + f.LoopLabel + ")"
	}
	s := "The same call was repeated " + n + " times in a row"
	if f.LoopLabel != "" {
		s += " (" + f.LoopLabel + ")"
	}
	return s
}
