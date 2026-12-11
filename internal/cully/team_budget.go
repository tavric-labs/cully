package cully

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const teamBudgetWindow = time.Hour

type teamBudget struct {
	All      []time.Time            `json:"all"`
	Teammate map[string][]time.Time `json:"teammate"`
}

func teamBudgetFile() string { return filepath.Join(cullyDir(), "team-budget.json") }

// admitTeamRequest loads the saved teammate's limits and admits or refuses one
// model request. Empty means admitted; otherwise the reason it was skipped.
func admitTeamRequest(name string, now time.Time) string {
	all, err := loadTeam()
	if err != nil {
		return "team request accounting unavailable"
	}
	for _, t := range all {
		if t.Name == name {
			return admitTeamRequestFor(t, now)
		}
	}
	return "unknown teammate"
}

// admitTeamRequestFor applies t's hourly limit and cooldown plus the overall
// teamOverallLimit. State holds timestamps only; if accounting is unavailable
// the optional model work is skipped.
func admitTeamRequestFor(t Teammate, now time.Time) string {
	const unavailable = "team request accounting unavailable"
	if t.Paused {
		return "teammate is paused"
	}
	limit := clampTeamLimit(t.HourLimit, teamDefaultLimit, teamDefaultLimit*3)
	cool := time.Duration(clampTeamLimit(t.CooldownSecs, int(teamDefaultCool/time.Second), int(teamDefaultCool/time.Second)*3)) * time.Second
	f, err := os.OpenFile(teamBudgetFile(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return unavailable
	}
	defer f.Close()
	if lockFile(f) != nil {
		return unavailable
	}
	defer unlockFile(f)
	data, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil || len(data) > 16384 {
		return unavailable
	}
	var b teamBudget
	if len(data) > 0 && json.Unmarshal(data, &b) != nil {
		return unavailable
	}
	prune := func(in []time.Time) ([]time.Time, bool) {
		var out []time.Time
		for _, s := range in {
			if now.Before(s) {
				return nil, false
			}
			if now.Sub(s) < teamBudgetWindow {
				out = append(out, s)
			}
		}
		return out, true
	}
	allRecent, ok := prune(b.All)
	if !ok {
		return "team request cooldown: clock moved backwards"
	}
	mine, ok := prune(b.Teammate[t.Name])
	if !ok {
		return "team request cooldown: clock moved backwards"
	}
	if len(mine) >= limit {
		return fmt.Sprintf("%s request limit reached (%d per hour)", t.Name, limit)
	}
	if len(mine) > 0 && now.Sub(mine[len(mine)-1]) < cool {
		return fmt.Sprintf("%s cooldown (%s)", t.Name, cool)
	}
	if len(allRecent) >= teamOverallLimit {
		return fmt.Sprintf("team request limit reached (%d per hour)", teamOverallLimit)
	}
	next := teamBudget{All: append(allRecent, now.UTC()), Teammate: map[string][]time.Time{}}
	for name, stamps := range b.Teammate {
		if name == t.Name {
			continue
		}
		if kept, ok := prune(stamps); ok && len(kept) > 0 {
			next.Teammate[name] = kept
		}
	}
	next.Teammate[t.Name] = append(mine, now.UTC())
	encoded, err := json.Marshal(next)
	if err != nil {
		return unavailable
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return unavailable
	}
	if _, err = f.Write(encoded); err != nil {
		return unavailable
	}
	if f.Truncate(int64(len(encoded))) != nil {
		return unavailable
	}
	return ""
}
