package cully

import (
	"os"
	"path/filepath"
	"strings"
)

// One table of where each coding agent discovers skills and instructions. The slash menu, the harness info panel
// and `cully setup` all read it, so a path is spelled in one place.

type harnessSkillRoot struct {
	Dir   string
	Scope string // yours (user level) or project
}

// harnessPaths describes one agent's discovery locations.
type harnessPaths struct {
	// UserInstruction is the instruction file in the agent's user-level folder ("" when it has none).
	UserInstruction string
	// SkillRoots are the folders the agent scans for skills, user level first.
	SkillRoots []harnessSkillRoot
	// RuleDirs are project folders of instruction rules (Cursor's .cursor/rules).
	RuleDirs []string
}

// harnessHome is the agent's user-level folder.
func harnessHome(agent string) string {
	switch agent {
	case "claude":
		return ConfigDir()
	case "codex":
		return CodexConfigDir()
	case "cursor":
		if d := os.Getenv("CURSOR_CONFIG_DIR"); d != "" {
			return d
		}
		return uiCursorHome()
	}
	return ""
}

// harnessPathsFor returns the discovery table for an agent. repoDir may be empty, then only user-level paths show.
func harnessPathsFor(agent, repoDir string) harnessPaths {
	home := harnessHome(agent)
	var p harnessPaths
	user := func(dir string) { p.SkillRoots = append(p.SkillRoots, harnessSkillRoot{dir, "yours"}) }
	project := func(parts ...string) {
		if repoDir != "" {
			p.SkillRoots = append(p.SkillRoots, harnessSkillRoot{filepath.Join(append([]string{repoDir}, parts...)...), "project"})
		}
	}
	switch agent {
	case "claude":
		p.UserInstruction = "CLAUDE.md"
		user(filepath.Join(home, "skills"))
		project(".claude", "skills")
	case "codex":
		p.UserInstruction = "AGENTS.md"
		user(filepath.Join(home, "skills"))
		user(filepath.Join(uiHomeDir(), ".agents", "skills")) // the shared user location Codex also reads
		project(".codex", "skills")
		project(".agents", "skills") // the shared location Codex reads in a repository
	case "cursor":
		user(filepath.Join(home, "skills"))
		project(".cursor", "skills")
		if repoDir != "" {
			p.RuleDirs = []string{filepath.Join(repoDir, ".cursor", "rules")}
		}
	}
	return p
}

// userSkillDirs lists the user-level skill folders an agent scans.
func (p harnessPaths) userSkillDirs() []string {
	var out []string
	for _, r := range p.SkillRoots {
		if r.Scope == "yours" {
			out = append(out, r.Dir)
		}
	}
	return out
}

// harnessSeesSkill reports whether an agent started normally would discover the skill file: it must sit in
// one of the agent's user-level skill folders.
func harnessSeesSkill(agent, skillFile string) bool {
	for _, d := range harnessPathsFor(agent, "").userSkillDirs() {
		if rel, err := filepath.Rel(d, skillFile); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// harnessExpectedSkillPath is where the agent expects a user-level skill of this name.
func harnessExpectedSkillPath(agent, name string) string {
	dirs := harnessPathsFor(agent, "").userSkillDirs()
	if len(dirs) == 0 {
		return ""
	}
	return filepath.Join(dirs[0], name, "SKILL.md")
}
