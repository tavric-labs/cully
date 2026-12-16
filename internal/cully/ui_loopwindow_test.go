package cully

import (
	"encoding/json"
	"strings"
	"testing"
)

type loopCall struct {
	tool, args, outcome string // outcome: "", "ok" or "fail"
}

func runLoop(calls []loopCall) uiSessionFacts {
	var w uiLoopWindow
	var f uiSessionFacts
	for i, c := range calls {
		id := "c" + uiItoa(i)
		w.note(&f, id, c.tool, c.args)
		switch c.outcome {
		case "ok":
			w.result(id, false)
		case "fail":
			w.result(id, true)
		}
	}
	return f
}

func rep(c loopCall, n int) []loopCall {
	out := make([]loopCall, n)
	for i := range out {
		out[i] = c
	}
	return out
}

func TestLoopWindow(t *testing.T) {
	a := loopCall{"Read", `{"p":"a.go"}`, "ok"}
	b := loopCall{"Grep", `{"q":"x"}`, "ok"}
	test := func(o string) loopCall { return loopCall{"Bash", `{"command":"go test ./..."}`, o} }
	edit := func(i int) loopCall { return loopCall{"Edit", `{"n":` + uiItoa(i) + `}`, "ok"} }
	var cycle []loopCall
	for i := 0; i < 6; i++ {
		cycle = append(cycle, edit(i), test("fail"))
	}
	var alt []loopCall
	for i := 0; i < 4; i++ {
		alt = append(alt, a, b)
	}
	tests := []struct {
		name  string
		calls []loopCall
		kind  string
		count int
	}{
		{"none", []loopCall{a, b}, "", 0},
		{"repeat", rep(a, 5), uiLoopRepeat, 5},
		{"whitespace normalised", []loopCall{{"Bash", `{"c":"ls   -l"}`, "ok"}, {"Bash", `{"c":"ls -l"}`, "ok"}}, uiLoopRepeat, 2},
		{"alternating", alt, uiLoopAlternate, 4},
		{"alternating too short", []loopCall{a, b, a, b}, "", 0},
		// The newest call has no result yet, so it may pair with the call before it: at most a count of 2, below uiLoopWarn.
		{"outcome splits repeat", []loopCall{{"Bash", "x", "fail"}, {"Bash", "x", "ok"}, {"Bash", "x", "fail"}, {"Bash", "x", "ok"}}, uiLoopRepeat, 2},
		{"edit-test cycle", cycle, "", 0},
		{"fail-fix-pass", append(append([]loopCall{}, cycle...), test("ok"), test("ok")), uiLoopRepeat, 2},
		{"loop after progress", append([]loopCall{edit(1), test("fail")}, alt...), uiLoopAlternate, 4},
	}
	for _, tc := range tests {
		f := runLoop(tc.calls)
		if f.LoopKind != tc.kind || f.MaxRepeat != tc.count {
			t.Errorf("%s: got %q %d (%s), want %q %d", tc.name, f.LoopKind, f.MaxRepeat, f.LoopLabel, tc.kind, tc.count)
		}
	}
}

func TestLoopWindowLabelAndText(t *testing.T) {
	var alt []loopCall
	for i := 0; i < 3; i++ {
		alt = append(alt, loopCall{"Read", "a", "ok"}, loopCall{"Grep", "b", "ok"})
	}
	f := runLoop(alt)
	if !strings.HasPrefix(f.LoopLabel, "Read#") || !strings.Contains(f.LoopLabel, " / Grep#") {
		t.Fatalf("label %q", f.LoopLabel)
	}
	if got := uiLoopText(f); !strings.Contains(got, "took turns 3 times") || !strings.Contains(got, f.LoopLabel) {
		t.Fatalf("text %q", got)
	}
}

func TestLoopWindowSaturates(t *testing.T) {
	if f := runLoop(rep(loopCall{"Read", "a", "ok"}, uiLoopWindowSize+10)); f.MaxRepeat != uiLoopWindowSize {
		t.Fatalf("count %d", f.MaxRepeat)
	}
}

// Older stored entries have no loop fields and must still decode.
func TestLoopFactsBackwardCompatible(t *testing.T) {
	var f uiSessionFacts
	if err := json.Unmarshal([]byte(`{"turns":1,"tools":9,"maxRepeat":9}`), &f); err != nil || f.MaxRepeat != 9 || f.LoopKind != "" {
		t.Fatalf("%v %+v", err, f)
	}
	if got := uiLoopText(f); !strings.Contains(got, "9 times in a row") {
		t.Fatal(got)
	}
}
