package cully

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var teamNameRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,23}$`)

func teamDir() string { return filepath.Join(cullyDir(), "team") }

// teamFile is the only place a teammate name becomes a path. It re-checks the
// handle rule (lowercase letters, digits, - and _), so a name that was never
// validated cannot reach the file system, and it can only name a file directly
// inside the team directory.
func teamFile(name string) string {
	if !teamNameRE.MatchString(name) {
		name = "invalid-name"
	}
	return filepath.Join(teamDir(), filepath.Base(name)+".json")
}

func teamContains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func clampTeamLimit(n, def, hi int) int {
	if n == 0 {
		n = def
	}
	if n < 1 {
		n = 1
	}
	if n > hi {
		n = hi
	}
	return n
}

// validateTeammate normalizes t in place (limits, watch order) and rejects
// anything outside the bounded contract.
func validateTeammate(t *Teammate) error {
	if t == nil {
		return errors.New("teammate is required")
	}
	if !teamNameRE.MatchString(t.Name) {
		return fmt.Errorf("invalid name %q: use a lowercase handle of up to %d letters, digits, - or _, starting with a letter", t.Name, teamMaxName)
	}
	for field, v := range map[string]string{"role": t.Role, "goal": t.Goal, "voice": t.Voice, "agent": t.Agent} {
		if len(v) > 200 {
			return fmt.Errorf("%s is too long (max 200 characters)", field)
		}
		if strings.ContainsAny(v, "\x00") {
			return fmt.Errorf("%s contains invalid characters", field)
		}
	}
	if strings.TrimSpace(t.Role) == "" {
		return errors.New("role is required")
	}
	t.Responsibility = strings.TrimSpace(t.Responsibility)
	if t.Responsibility == "" {
		return errors.New("responsibility is required")
	}
	if len(t.Responsibility) > teamMaxResp {
		return fmt.Errorf("responsibility is too long (max %d characters)", teamMaxResp)
	}
	if strings.ContainsRune(t.Responsibility, 0) {
		return errors.New("responsibility contains invalid characters")
	}
	if len(t.Watches) == 0 {
		return errors.New("at least one watch event is required")
	}
	seen := map[string]bool{}
	var watches []string
	for _, w := range t.Watches {
		if !teamContains(teamEvents, w) {
			return fmt.Errorf("unknown watch event %q (valid: %s)", w, strings.Join(teamEvents, ", "))
		}
		if !seen[w] {
			seen[w] = true
			watches = append(watches, w)
		}
	}
	t.Watches = watches
	if !teamContains(teamMemoryScopes, t.Memory) {
		return fmt.Errorf("unknown memory scope %q (valid: %s)", t.Memory, strings.Join(teamMemoryScopes, ", "))
	}
	// Definitions are user-level only; reject anything that names a project path.
	for _, v := range []string{t.Role, t.Goal, t.Responsibility, t.Agent, t.Voice} {
		if strings.Contains(v, "/.cully") || strings.Contains(v, ".cully/") {
			return errors.New("definitions must not reference project paths")
		}
	}
	t.HourLimit = clampTeamLimit(t.HourLimit, teamDefaultLimit, teamDefaultLimit*3)
	t.CooldownSecs = clampTeamLimit(t.CooldownSecs, int(teamDefaultCool/time.Second), int(teamDefaultCool/time.Second)*3)
	return nil
}

func builtinTeammates() []Teammate {
	mk := func(name, role, resp, goal string, watches []string) Teammate {
		return Teammate{Name: name, Role: role, Responsibility: resp, Goal: goal, Watches: watches,
			Memory: "task", BuiltIn: true, HourLimit: teamDefaultLimit, CooldownSecs: int(teamDefaultCool / time.Second)}
	}
	return []Teammate{
		mk("reviewer", "Code reviewer", "Review edits for correctness, clarity and missing tests.",
			"Point out likely bugs, risky changes and missing verification in the work so far.", []string{"edit", "verify"}),
		mk("security", "Security reviewer", "Watch for security risks in changes and commands.",
			"Flag secrets, unsafe input handling, permissions problems and risky dependencies.", []string{"edit", "error"}),
	}
}

func readTeammateFile(name string) (Teammate, bool) {
	data, err := os.ReadFile(teamFile(name))
	if err != nil || len(data) > 64<<10 {
		return Teammate{}, false
	}
	var t Teammate
	if json.Unmarshal(data, &t) != nil || t.Name != name {
		return Teammate{}, false
	}
	if validateTeammate(&t) != nil {
		return Teammate{}, false
	}
	return t, true
}

// loadTeam returns saved teammates merged with the built-in starters,
// built-ins first, then custom ones sorted by name. Invalid files are skipped.
func loadTeam() ([]Teammate, error) {
	entries, err := os.ReadDir(teamDir())
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	saved := map[string]Teammate{}
	for _, e := range entries {
		n, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || e.IsDir() || !teamNameRE.MatchString(n) {
			continue
		}
		if t, ok := readTeammateFile(n); ok {
			saved[n] = t
		}
	}
	var out []Teammate
	for _, b := range builtinTeammates() {
		if o, ok := saved[b.Name]; ok {
			o.BuiltIn = true
			b = o
			delete(saved, b.Name)
		}
		out = append(out, b)
	}
	var custom []Teammate
	for _, t := range saved {
		t.BuiltIn = false
		custom = append(custom, t)
	}
	sort.Slice(custom, func(i, j int) bool { return custom[i].Name < custom[j].Name })
	return append(out, custom...), nil
}

func writeTeammate(t Teammate) error {
	if err := os.MkdirAll(teamDir(), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(teamDir(), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), teamFile(t.Name))
}

// saveTeammate validates and stores t, creating or replacing it.
func saveTeammate(t Teammate) error {
	if err := validateTeammate(&t); err != nil {
		return err
	}
	all, err := loadTeam()
	if err != nil {
		return err
	}
	exists := false
	for _, x := range all {
		if x.Name == t.Name {
			exists = true
			t.BuiltIn = x.BuiltIn
			if !x.Created.IsZero() {
				t.Created = x.Created
			}
		}
	}
	if !exists && len(all) >= teamMaxTeammates {
		return fmt.Errorf("team is full (max %d teammates); remove one first", teamMaxTeammates)
	}
	now := time.Now().UTC()
	if t.Created.IsZero() {
		t.Created = now
	}
	t.Updated = now
	return writeTeammate(t)
}

// removeTeammate deletes a custom teammate. Built-ins can only be paused; this
// resets a built-in override to its default instead of failing silently.
func removeTeammate(name string) error {
	all, err := loadTeam()
	if err != nil {
		return err
	}
	for _, t := range all {
		if t.Name == name {
			if t.BuiltIn {
				return fmt.Errorf("%s is built in and cannot be removed; pause it instead", name)
			}
			return os.Remove(teamFile(name))
		}
	}
	return fmt.Errorf("no teammate named %q", name)
}

func setTeammatePaused(name string, paused bool) error {
	all, err := loadTeam()
	if err != nil {
		return err
	}
	for _, t := range all {
		if t.Name == name {
			t.Paused = paused
			return saveTeammate(t)
		}
	}
	return fmt.Errorf("no teammate named %q", name)
}

type draftRule struct {
	words   []string
	role    string
	goal    string
	watches []string
}

var draftRules = []draftRule{
	{[]string{"release", "changelog", "version", "ship"}, "Release steward", "Keep release notes, changelog and version steps accurate before shipping.", []string{"release", "stop"}},
	{[]string{"challenge", "design", "architecture", "devil", "assumption"}, "Design challenger", "Challenge the plan and design, name hidden assumptions and propose alternatives.", []string{"task", "edit"}},
	{[]string{"security", "secret", "vulnerab", "auth"}, "Security reviewer", "Flag secrets, unsafe input handling and permission risks.", []string{"edit", "error"}},
	{[]string{"test", "coverage", "qa", "regression"}, "Test advocate", "Check that changes are verified and point out missing tests.", []string{"edit", "verify"}},
	{[]string{"doc", "readme", "explain"}, "Docs steward", "Keep documentation and explanations in step with the changes.", []string{"stop", "release"}},
	{[]string{"review", "bug", "quality", "refactor"}, "Code reviewer", "Review changes for correctness and clarity.", []string{"edit", "verify"}},
	{[]string{"error", "fail", "debug", "crash"}, "Debugging aide", "Help diagnose failures and suggest the next check.", []string{"error", "verify"}},
	{[]string{"plan", "scope", "requirement", "product"}, "Planner", "Clarify scope and requirements before work starts.", []string{"task"}},
}

// draftTeammate derives a definition from plain words with a deterministic
// keyword heuristic; no model is called.
func draftTeammate(name, responsibility string) Teammate {
	resp := strings.TrimSpace(responsibility)
	low := strings.ToLower(resp)
	role, goal := "Advisor", "Give brief, focused advice within this responsibility: "+resp
	var watches []string
	for _, r := range draftRules {
		hit := false
		for _, w := range r.words {
			if strings.Contains(low, w) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		if len(watches) == 0 {
			role, goal = r.role, r.goal
		}
		for _, w := range r.watches {
			if !teamContains(watches, w) {
				watches = append(watches, w)
			}
		}
	}
	if len(watches) == 0 {
		watches = []string{"task", "stop"}
	}
	var ordered []string
	for _, e := range teamEvents {
		if teamContains(watches, e) {
			ordered = append(ordered, e)
		}
	}
	memory := "task"
	if strings.Contains(low, "no memory") || strings.Contains(low, "without memory") || strings.Contains(low, "fresh eyes") {
		memory = "none"
	}
	return Teammate{
		Name: name, Role: role, Responsibility: resp, Goal: goal, Watches: ordered, Memory: memory,
		HourLimit: teamDefaultLimit, CooldownSecs: int(teamDefaultCool / time.Second),
	}
}
