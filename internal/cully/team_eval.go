package cully

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// The team noise eval replays a deterministic synthetic session through the
// real router (teamTriggered, routeTeam) and budget (admitTeamRequestFor)
// with a fake runner that answers by rule, so no model is called. It measures
// how often teammates would speak, not how good their replies are.

type teamNoiseEvent struct {
	Event   string
	Signals string
}

type teamNoiseResult struct {
	Events            int
	Triggers          int // teammate/event pairs offered to the router
	Suppressed        int // pairs dropped because signals were unchanged
	DuplicateRate     float64
	Requests          int // model requests the fake runner admitted
	BudgetSkipped     int
	Declined          int
	Replies           int            // substantive replies shown to the user
	PerTeammate       map[string]int // substantive replies per teammate
	RepeatSignalReply int            // replies caused by identical repeated signals
	MaxPerTeammate    int
}

func teamNoiseStream() []teamNoiseEvent {
	var s []teamNoiseEvent
	add := func(event, signals string, n int) {
		for i := 0; i < n; i++ {
			s = append(s, teamNoiseEvent{event, signals})
		}
	}
	add("task", "task=add export", 1)
	for i := 1; i <= 10; i++ {
		add("edit", fmt.Sprintf("edits=%d", i), 1)
		if i%3 == 0 {
			add("verify", "verify=fail", 1) // repeated identical failures
		}
	}
	add("verify", "verify=pass", 2)
	add("stop", "stop=idle", 4)
	add("error", "error=timeout", 4)
	add("edit", "edits=11 touched=.env secret", 1)
	add("error", "error=secret in diff", 1)
	add("release", "release=v1 tagged", 2)
	add("stop", "stop=done", 2)
	add("edit", "edits=11 touched=.env secret", 1) // identical to an earlier edit
	for len(s) < 40 {
		add("verify", "verify=pass", 1)
	}
	return s[:40]
}

func teamNoiseRoster() []Teammate {
	r := builtinTeammates()
	return append(r, Teammate{
		Name: "release", Role: "Release owner", Memory: "none",
		Responsibility: "own release notes and the changelog",
		Watches:        []string{"verify", "stop", "release"},
		HourLimit:      teamDefaultLimit, CooldownSecs: int(teamDefaultCool / time.Second),
	})
}

// evalTeamNoise runs the stream at one event per simulated minute in an
// isolated state directory so the real budget accounting applies.
func evalTeamNoise() teamNoiseResult {
	res := teamNoiseResult{PerTeammate: map[string]int{}}
	dir, err := os.MkdirTemp("", "cully-team-eval-")
	if err != nil {
		return res
	}
	defer os.RemoveAll(dir)
	old, had := os.LookupEnv("CULLY_STATE_DIR")
	os.Setenv("CULLY_STATE_DIR", dir)
	defer func() {
		if had {
			os.Setenv("CULLY_STATE_DIR", old)
		} else {
			os.Unsetenv("CULLY_STATE_DIR")
		}
	}()

	roster := teamNoiseRoster()
	watchers := map[string]int{}
	for _, t := range roster {
		for _, w := range t.Watches {
			watchers[w]++
		}
	}
	start := time.Now().Add(-2 * time.Hour)
	now := start
	repeat := false
	var mu sync.Mutex
	run := func(_ context.Context, t Teammate, _, signals string) TeamReply {
		mu.Lock()
		why := admitTeamRequestFor(t, now)
		if why == "" {
			res.Requests++
		}
		mu.Unlock()
		if why != "" {
			return TeamReply{Teammate: t.Name, Skipped: why}
		}
		// Rule-based replies: security only owns secrets; release only owns
		// release-ish signals; the reviewer comments on edits and failures.
		switch t.Name {
		case "security":
			if !strings.Contains(signals, "secret") {
				return TeamReply{Teammate: t.Name, Declined: true, Owner: "reviewer"}
			}
		case "release":
			if !strings.Contains(signals, "release") && !strings.Contains(signals, "done") {
				return TeamReply{Teammate: t.Name, Declined: true, Owner: "reviewer"}
			}
		case "reviewer":
			if !strings.Contains(signals, "edits") && !strings.Contains(signals, "fail") {
				return TeamReply{Teammate: t.Name, Declined: true}
			}
		}
		return TeamReply{Teammate: t.Name, Text: t.Name + " note on " + signals}
	}

	last := map[string]string{}
	prev := map[string]string{} // event -> previous signals
	for _, ev := range teamNoiseStream() {
		res.Events++
		now = now.Add(time.Minute)
		repeat = prev[ev.Event] == ev.Signals
		prev[ev.Event] = ev.Signals
		names := teamTriggered(roster, ev.Event, ev.Signals, last)
		res.Triggers += len(names)
		res.Suppressed += watchers[ev.Event] - len(names)
		if len(names) == 0 {
			continue
		}
		q := "@" + strings.Join(names, " @") + " " + ev.Event
		d := routeTeam(context.Background(), roster, q, ev.Signals, run)
		for _, r := range d.Replies {
			switch {
			case r.Skipped != "":
				res.BudgetSkipped++
			case r.Declined:
				res.Declined++
			case r.Error == "" && r.Text != "":
				res.Replies++
				res.PerTeammate[r.Teammate]++
				if repeat {
					res.RepeatSignalReply++
				}
			}
		}
	}
	for _, n := range res.PerTeammate {
		if n > res.MaxPerTeammate {
			res.MaxPerTeammate = n
		}
	}
	if total := res.Triggers + res.Suppressed; total > 0 {
		res.DuplicateRate = float64(res.Suppressed) / float64(total)
	}
	return res
}

func (r teamNoiseResult) String() string {
	var names []string
	for n := range r.PerTeammate {
		names = append(names, n)
	}
	sort.Strings(names)
	var per []string
	for _, n := range names {
		per = append(per, fmt.Sprintf("%s=%d", n, r.PerTeammate[n]))
	}
	return fmt.Sprintf("events=%d triggers=%d suppressed_duplicates=%d (%.0f%% of watcher/event pairs) model_requests=%d declined=%d budget_skipped=%d replies=%d (%s) replies_on_identical_signals=%d max_per_teammate=%d",
		r.Events, r.Triggers, r.Suppressed, r.DuplicateRate*100, r.Requests, r.Declined, r.BudgetSkipped, r.Replies, strings.Join(per, " "), r.RepeatSignalReply, r.MaxPerTeammate)
}
