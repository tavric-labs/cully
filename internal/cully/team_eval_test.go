package cully

import "testing"

func TestTeamNoiseEval(t *testing.T) {
	r := evalTeamNoise()
	t.Log(r.String())
	if r.Events != 40 {
		t.Fatalf("events = %d", r.Events)
	}
	if r.RepeatSignalReply != 0 {
		t.Fatalf("identical signals produced %d replies", r.RepeatSignalReply)
	}
	if r.Suppressed == 0 {
		t.Fatal("no duplicate suppression observed")
	}
	if r.MaxPerTeammate > teamDefaultLimit {
		t.Fatalf("a teammate spoke %d times, limit %d", r.MaxPerTeammate, teamDefaultLimit)
	}
	if r.Requests > teamOverallLimit || r.Replies > r.Requests {
		t.Fatalf("requests=%d replies=%d exceed cap %d", r.Requests, r.Replies, teamOverallLimit)
	}
	if r.Replies > 10 {
		t.Fatalf("%d replies in 40 events is too noisy", r.Replies)
	}
	if again := evalTeamNoise(); again.String() != r.String() {
		t.Fatalf("not deterministic:\n%s\n%s", r, again)
	}
}
