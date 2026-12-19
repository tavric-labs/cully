package cully

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
	"unicode"
)

const teamMaxParallel = 4

var teamMentionRE = regexp.MustCompile(`@([A-Za-z0-9_-]+)`)

// parseMentions returns the roster teammates named with @name, in order of
// first mention, and the text with those mentions removed.
func parseMentions(text string, roster []Teammate) (names []string, cleaned string) {
	known := map[string]string{}
	for _, t := range roster {
		known[strings.ToLower(t.Name)] = t.Name
	}
	seen := map[string]bool{}
	cleaned = teamMentionRE.ReplaceAllStringFunc(text, func(m string) string {
		name, ok := known[strings.ToLower(m[1:])]
		if !ok {
			return m
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
		return ""
	})
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	return names, cleaned
}

func teamTokens(s string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		set[w] = true
	}
	return set
}

func teamJaccard(a, b string) float64 {
	x, y := teamTokens(a), teamTokens(b)
	if len(x) == 0 || len(y) == 0 {
		return 0
	}
	inter := 0
	for w := range x {
		if y[w] {
			inter++
		}
	}
	return float64(inter) / float64(len(x)+len(y)-inter)
}

func normTeamKey(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

// routeTeam asks the mentioned teammates, or every unpaused teammate when
// none is mentioned, and returns replies in roster order.
func routeTeam(ctx context.Context, roster []Teammate, question, signals string, run teamRunner) TeamDiscussion {
	mentioned, cleaned := parseMentions(question, roster)
	if cleaned == "" {
		cleaned = strings.TrimSpace(question)
	}
	want := map[string]bool{}
	for _, n := range mentioned {
		want[n] = true
	}
	ctx = withTeamRoster(ctx, roster)
	var picked []Teammate
	for _, t := range roster {
		if len(mentioned) > 0 && !want[t.Name] {
			continue
		}
		if len(mentioned) == 0 && t.Paused {
			continue
		}
		picked = append(picked, t)
	}
	replies := make([]TeamReply, len(picked))
	sem := make(chan struct{}, teamMaxParallel)
	var wg sync.WaitGroup
	for i, t := range picked {
		if t.Paused {
			replies[i] = TeamReply{Teammate: t.Name, Skipped: "paused"}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				replies[i] = TeamReply{Teammate: t.Name, Error: "cancelled"}
				return
			}
			r := run(ctx, t, cleaned, signals)
			r.Teammate = t.Name
			replies[i] = r
		}()
	}
	wg.Wait()

	disc := TeamDiscussion{Question: question}
	type stance struct{ name, topic, pos string }
	var stances []stance
	known := map[string]bool{}
	for _, t := range roster {
		known[t.Name] = true
	}
	for i := range replies {
		r := &replies[i]
		if r.Declined && !known[r.Owner] {
			r.Owner = ""
		}
		if r.Declined || r.Skipped != "" || r.Error != "" {
			continue
		}
		topic, pos, body := splitStance(r.Text)
		r.Text = body
		if body == "" {
			// A STANCE-only reply carries no content.
			r.Error = "empty reply"
			continue
		}
		if topic != "" {
			stances = append(stances, stance{r.Teammate, topic, pos})
		}
	}
	// Dedupe near-identical replies, keeping the first.
	for i := range replies {
		a := &replies[i]
		if a.Declined || a.Skipped != "" || a.Error != "" || a.Text == "" {
			continue
		}
		for j := 0; j < i; j++ {
			b := replies[j]
			if b.Declined || b.Skipped != "" || b.Error != "" || b.Text == "" {
				continue
			}
			if teamJaccard(a.Text, b.Text) >= 0.8 {
				a.Skipped = "duplicate of " + b.Teammate
				a.Text = ""
				break
			}
		}
	}
	live := map[string]bool{}
	for _, r := range replies {
		if r.Skipped == "" {
			live[r.Teammate] = true
		}
	}
	type group struct {
		topic string
		names []string
		pos   map[string]bool
	}
	var order []string
	groups := map[string]*group{}
	for _, s := range stances {
		if !live[s.name] {
			continue
		}
		key := normTeamKey(s.topic)
		g := groups[key]
		if g == nil {
			g = &group{topic: s.topic, pos: map[string]bool{}}
			groups[key] = g
			order = append(order, key)
		}
		g.names = append(g.names, s.name)
		g.pos[normTeamKey(s.pos)] = true
	}
	for _, key := range order {
		if g := groups[key]; len(g.pos) > 1 {
			disc.Disagreements = append(disc.Disagreements, TeamConflict{Topic: g.topic, Names: g.names})
		}
	}
	disc.Replies = replies
	return disc
}

// teamTriggered returns unpaused teammates watching event whose signals
// changed since last time. lastSignals is keyed by name|event and updated.
func teamTriggered(roster []Teammate, event, signals string, lastSignals map[string]string) []string {
	sum := sha256.Sum256([]byte(signals))
	hash := hex.EncodeToString(sum[:])
	var names []string
	for _, t := range roster {
		if t.Paused {
			continue
		}
		watching := false
		for _, w := range t.Watches {
			if w == event {
				watching = true
				break
			}
		}
		if !watching {
			continue
		}
		key := t.Name + "|" + event
		if lastSignals[key] == hash {
			continue
		}
		lastSignals[key] = hash
		names = append(names, t.Name)
	}
	return names
}
