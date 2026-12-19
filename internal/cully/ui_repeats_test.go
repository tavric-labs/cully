package cully

import "testing"

func TestUISimilarNeedsRealOverlap(t *testing.T) {
	long := uiGoalWords("deploy the staging cluster and rotate database credentials before friday")
	if uiSimilar(uiGoalWords("deploy"), long) {
		t.Fatal("one-word goal matched an unrelated long goal")
	}
	if !uiSimilar(uiGoalWords("rotate database credentials"), long) {
		t.Fatal("goal sharing most words should match")
	}
}

func TestUIAutomatedCallMarker(t *testing.T) {
	real := uiIndexed{Title: "Fix advisor panel layout", Task: "the advisor panel overlaps", uiSessionFacts: uiSessionFacts{Turns: 5, Tools: 3}}
	if uiAutomatedCall(real) {
		t.Fatal("real session mentioning advisor treated as automated")
	}
	auto := uiIndexed{Task: "Cully's advisor reviewing the progress", uiSessionFacts: uiSessionFacts{Turns: 5, Tools: 3}}
	if !uiAutomatedCall(auto) {
		t.Fatal("advisor call not detected")
	}
}
