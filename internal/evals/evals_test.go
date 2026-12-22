package evals

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mcp-runtime/cully/internal/memory"
)

// fakeStore matches every query word as a substring of the stored record.
// ignoreSession simulates a store that leaks other projects' notes.
type fakeStore struct {
	entries       []memory.Entry
	summaries     map[string]string
	deleted       []string
	ignoreSession bool
	broken        string
}

func (f *fakeStore) Log(_ context.Context, in memory.LogInput) (string, error) {
	id := fmt.Sprintf("id-%d", len(f.entries))
	if f.summaries == nil {
		f.summaries = map[string]string{}
	}
	f.summaries[id] = in.Summary
	text := in.Summary
	for _, p := range []*string{in.Approach, in.Outcome, in.Learning} {
		if p != nil {
			text += " " + *p
		}
	}
	when, _ := time.Parse(time.RFC3339, in.OccurredAt)
	f.entries = append(f.entries, memory.Entry{ID: id, Summary: text, SessionRef: in.SessionRef, OccurredAt: when})
	return id, nil
}

func (f *fakeStore) Search(_ context.Context, mode string, in memory.SearchInput) ([]memory.Entry, error) {
	if mode == ModeSemantic {
		return nil, nil
	}
	if f.broken == "empty" {
		return nil, nil
	}
	if f.broken == "unseeded" {
		return []memory.Entry{{ID: "unexpected", SessionRef: in.SessionRef}}, nil
	}
	var out []memory.Entry
	for _, e := range f.entries {
		if !f.ignoreSession && *e.SessionRef != *in.SessionRef {
			continue
		}
		match := true
		for _, word := range strings.Fields(strings.ToLower(in.Query)) {
			match = match && strings.Contains(strings.ToLower(e.Summary), word)
		}
		if match {
			out = append(out, e)
		}
	}
	// Prefer query terms in the summary over incidental mentions in the other
	// fields; like the SQL store, break ties in favour of the newest record.
	weight := func(e memory.Entry) int {
		n := 0
		for _, word := range strings.Fields(strings.ToLower(in.Query)) {
			if strings.Contains(strings.ToLower(f.summaries[e.ID]), word) {
				n++
			}
		}
		return n
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := weight(out[i]), weight(out[j]); a != b {
			return a > b
		}
		return out[i].OccurredAt.After(out[j].OccurredAt)
	})
	if f.broken == "duplicate" && len(out) > 0 {
		out = append(out, out[0])
	}
	if f.broken == "reverse" {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, nil
}

func (f *fakeStore) Delete(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return nil
}

func TestDatasetIsValid(t *testing.T) {
	t.Parallel()
	ds, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	coverage := map[string]int{}
	for _, c := range ds.Cases {
		coverage[c.Mode+"/"+c.Ability]++
	}
	for _, mode := range []string{ModeText, ModeSemantic} {
		for _, ability := range []string{AbilityExtraction, AbilityMultiNote, AbilityUpdate, AbilityAbstention} {
			if coverage[mode+"/"+ability] < 5 {
				t.Errorf("dataset too thin for %s/%s: %d cases", mode, ability, coverage[mode+"/"+ability])
			}
		}
	}
}

func TestValidateRejectsBadCases(t *testing.T) {
	notes := []Note{{Key: "a", Summary: "x"}, {Key: "o", Other: true, Summary: "y"}}
	for name, c := range map[string]Case{
		"unknown note":    {ID: "1", Ability: AbilityExtraction, Mode: ModeText, Query: "q", Relevant: []string{"zz"}},
		"other project":   {ID: "1", Ability: AbilityExtraction, Mode: ModeText, Query: "q", Relevant: []string{"o"}},
		"bad mode":        {ID: "1", Ability: AbilityAbstention, Mode: "fuzzy", Query: "q"},
		"empty query":     {ID: "1", Ability: AbilityAbstention, Mode: ModeText, Query: " "},
		"unknown ability": {ID: "1", Ability: "vibes", Mode: ModeText, Query: "q", Relevant: []string{"a"}},
		"fake abstention": {ID: "1", Ability: AbilityAbstention, Mode: ModeText, Query: "q", Relevant: []string{"a"}},
		"fake multi-note": {ID: "1", Ability: AbilityMultiNote, Mode: ModeText, Query: "q", Relevant: []string{"a"}},
	} {
		if err := (Dataset{Notes: notes, Cases: []Case{c}}).Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestRunScoresAndCleansUp(t *testing.T) {
	ds, _ := Load()
	store := &fakeStore{}
	report, err := Run(context.Background(), store, ds, "https://github.com/e/app", "https://github.com/e/other", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(store.deleted) != len(ds.Notes) {
		t.Fatalf("cleaned %d of %d seeded notes", len(store.deleted), len(ds.Notes))
	}
	// The fake finds text cases exactly, and has no semantic ability.
	if err := report.Check(ModeText, Thresholds{Recall: 1, MRR: 1, Silence: 1}); err != nil {
		t.Fatalf("%v\n%s", err, report.Format())
	}
	if err := report.Check(ModeSemantic, Thresholds{Recall: 0.1}); err == nil {
		t.Fatal("semantic misses passed a recall floor")
	}
}

func TestRunDetectsSessionLeak(t *testing.T) {
	ds, _ := Load()
	report, err := Run(context.Background(), &fakeStore{ignoreSession: true}, ds, "https://github.com/e/app", "https://github.com/e/other", 5)
	if err != nil {
		t.Fatal(err)
	}
	err = report.Check(ModeText, Thresholds{MaxLeaked: 0})
	if err == nil || !strings.Contains(err.Error(), "leaked") {
		t.Fatalf("leak not reported: %v", err)
	}
}

func TestScoreMetrics(t *testing.T) {
	other := map[string]bool{"o": true}
	got := score(Case{Relevant: []string{"a", "b"}}, []string{"x", "a", "o"}, other)
	if got.Recall != 0.5 || got.RR != 0.5 || got.Leaked != 1 || got.Precision < 0.33 || got.Precision > 0.34 || got.F1 < 0.39 || got.F1 > 0.41 {
		t.Fatalf("score = %+v", got)
	}
	if s := score(Case{}, nil, other); s.Recall != 1 || !s.Silent {
		t.Fatalf("silence = %+v", s)
	}
	if s := score(Case{}, []string{"a"}, other); s.Recall != 0 {
		t.Fatalf("noise on a silent case scored %+v", s)
	}
}

func TestRetrievalEvaluatorRejectsBrokenStores(t *testing.T) {
	ds, _ := Load()
	for _, tc := range []struct{ broken, want string }{
		{"empty", "recall"}, {"duplicate", "duplicate results"}, {"unseeded", "silence"}, {"reverse", "mrr"},
	} {
		t.Run(tc.broken, func(t *testing.T) {
			report, err := Run(context.Background(), &fakeStore{broken: tc.broken}, ds, "https://github.com/e/app", "https://github.com/e/other", 5)
			if err != nil {
				t.Fatal(err)
			}
			err = report.Check(ModeText, Thresholds{Recall: 1, MRR: 1, Silence: 1})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("broken store passed %s: %v\n%s", tc.broken, err, report.Format())
			}
		})
	}
}

func TestDuplicateResultsCannotInflateRecall(t *testing.T) {
	r := score(Case{Relevant: []string{"a", "b"}}, []string{"a", "a", "a"}, nil)
	if r.Recall != 0.5 || r.Precision != 1.0/3 || r.Duplicates != 2 {
		t.Fatalf("inflated score: %+v", r)
	}
}

func TestStaleResultsAreScoredForKnowledgeUpdates(t *testing.T) {
	c := Case{ID: "u", Ability: AbilityUpdate, Relevant: []string{"new"}, Superseded: []string{"old"}}
	for name, tc := range map[string]struct {
		returned []string
		stale    int
	}{
		"current first":        {[]string{"new", "old"}, 0},
		"stale first":          {[]string{"old", "new"}, 1},
		"only stale":           {[]string{"old"}, 1},
		"stale twice counts 1": {[]string{"old", "old"}, 1},
		"nothing":              {nil, 0},
	} {
		if got := score(c, tc.returned, nil).Stale; got != tc.stale {
			t.Errorf("%s: stale = %d, want %d", name, got, tc.stale)
		}
	}
	r := Report{Results: []CaseResult{score(c, []string{"old", "new"}, nil)}}
	r.Results[0].Mode = ModeText
	if err := r.Check(ModeText, Thresholds{GateStale: true}); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("stale gate did not fire: %v", err)
	}
	if err := r.Check(ModeText, Thresholds{}); err != nil {
		t.Fatalf("stale results must not gate unless asked: %v", err)
	}
	if err := r.Check(ModeText, Thresholds{Precision: 0.9}); err == nil {
		t.Fatal("precision floor did not fire")
	}
}

func TestValidateRequiresSupersededNotesForUpdates(t *testing.T) {
	notes := []Note{{Key: "a", Summary: "x"}, {Key: "b", Summary: "y"}}
	for name, c := range map[string]Case{
		"update without superseded": {ID: "1", Ability: AbilityUpdate, Mode: ModeText, Query: "q", Relevant: []string{"a"}},
		"superseded on extraction":  {ID: "1", Ability: AbilityExtraction, Mode: ModeText, Query: "q", Relevant: []string{"a"}, Superseded: []string{"b"}},
		"unknown superseded":        {ID: "1", Ability: AbilityUpdate, Mode: ModeText, Query: "q", Relevant: []string{"a"}, Superseded: []string{"zz"}},
		"relevant and superseded":   {ID: "1", Ability: AbilityUpdate, Mode: ModeText, Query: "q", Relevant: []string{"a"}, Superseded: []string{"a"}},
	} {
		if err := (Dataset{Notes: notes, Cases: []Case{c}}).Validate(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestByModeAbilityKeepsModesApart(t *testing.T) {
	r := Report{Results: []CaseResult{
		{Mode: ModeText, Ability: AbilityExtraction, F1: 1},
		{Mode: ModeSemantic, Ability: AbilityExtraction, F1: 0},
	}}
	by := r.ByModeAbility()
	if by["text/extraction"] != 1 || by["semantic/extraction"] != 0 || r.ByAbility()[AbilityExtraction] != 0.5 {
		t.Fatalf("by mode = %v, pooled = %v", by, r.ByAbility())
	}
}

type deleteFailsStore struct{ fakeStore }

func (d *deleteFailsStore) Delete(context.Context, string) error { return fmt.Errorf("boom") }

func TestRunSurfacesCleanupFailures(t *testing.T) {
	ds, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(context.Background(), &deleteFailsStore{}, ds, "https://github.com/e/app", "https://github.com/e/other", 5)
	if err == nil || !strings.Contains(err.Error(), "left") {
		t.Fatalf("cleanup failure was not reported: %v", err)
	}
}

type noRefStore struct{ fakeStore }

func (n *noRefStore) Search(context.Context, string, memory.SearchInput) ([]memory.Entry, error) {
	return []memory.Entry{{ID: "mystery"}}, nil
}

func TestRunRefusesUnseededResultsWithoutSessionRef(t *testing.T) {
	ds, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Run(context.Background(), &noRefStore{}, ds, "https://github.com/e/app", "https://github.com/e/other", 5); err == nil || !strings.Contains(err.Error(), "session reference") {
		t.Fatalf("a result that cannot be leak-checked passed: %v", err)
	}
}
