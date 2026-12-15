package cully

import (
	"net/http"
	"path/filepath"
	"sort"
	"strings"
)

// The agent's own slash commands and skills, for the chat box's "/" menu. Cully inserts the text; the agent
// decides what it means. Names come from files on this machine (yours and the project's) and, for Claude, from
// the list Claude itself reported when a task last started, which includes MCP prompts and plugin commands.

const uiSlashMax = 300

type uiSlashItem struct {
	Name        string `json:"name"`   // what the menu shows
	Insert      string `json:"insert"` // what goes into the message
	Kind        string `json:"kind"`   // command, skill, mcp
	Description string `json:"description,omitempty"`
	Scope       string `json:"scope"` // yours, project, reported
}

type uiSlashList struct {
	Agent string        `json:"agent"`
	Items []uiSlashItem `json:"items"`
	Note  string        `json:"note,omitempty"`
}

// slashItems lists what the agent offers. repoDir may be empty, then only your own commands and skills show.
func (m *uiManager) slashItems(agent, repoDir string) uiSlashList {
	out := uiSlashList{Agent: agent, Items: []uiSlashItem{}}
	seen := map[string]bool{}
	add := func(it uiSlashItem) {
		// One entry per thing the message would say: a skill the agent also reports as a command is listed once,
		// with your own file's description.
		key := it.Insert
		if it.Name == "" || seen[key] || len(out.Items) >= uiSlashMax {
			return
		}
		seen[key] = true
		out.Items = append(out.Items, it)
	}
	commands := func(dir, scope, prefix string) {
		for _, n := range uiMarkdownNames(dir) {
			add(uiSlashItem{Name: "/" + prefix + n, Insert: "/" + prefix + n, Kind: "command", Scope: scope})
		}
	}
	skills := func(dir, scope string, asSlash bool) {
		for _, s := range uiSkillsIn(dir, scope) {
			ins := "Use the " + s.Name + " skill: "
			if asSlash {
				ins = "/" + s.Name
			}
			add(uiSlashItem{Name: s.Name, Insert: ins, Kind: "skill", Description: s.Description, Scope: scope})
		}
	}
	switch agent {
	case "claude":
		commands(filepath.Join(ConfigDir(), "commands"), "yours", "")
		skills(filepath.Join(ConfigDir(), "skills"), "yours", true)
		if repoDir != "" {
			commands(filepath.Join(repoDir, ".claude", "commands"), "project", "")
			skills(filepath.Join(repoDir, ".claude", "skills"), "project", true)
		}
		if n := m.initKnown(); n != nil {
			for _, c := range n.Commands {
				name := strings.TrimPrefix(c, "/")
				kind := "command"
				if strings.HasPrefix(name, "mcp__") {
					kind = "mcp"
				}
				add(uiSlashItem{Name: "/" + name, Insert: "/" + name, Kind: kind, Scope: "reported"})
			}
		} else {
			out.Note = "Start a task once and Claude's own command list, with MCP prompts and plugin commands, appears here."
		}
		out.Note += " Built-in commands that only work in the interactive terminal may do nothing in this chat."
	case "codex":
		commands(filepath.Join(uiCodexHome(), "prompts"), "yours", "prompts:")
		skills(filepath.Join(uiCodexHome(), "skills"), "yours", false)
		if repoDir != "" {
			skills(filepath.Join(repoDir, ".codex", "skills"), "project", false)
			skills(filepath.Join(repoDir, ".agents", "skills"), "project", false) // the shared location Codex reads in a repository
		}
		out.Note = "Codex has no command list Cully can run. Skills are inserted as the plain text \"Use the <name> skill:\" and saved prompts as plain /prompts:<name> text; Codex reads them as ordinary message text. Entries labelled Cully are Cully's own."
	case "cursor":
		commands(filepath.Join(uiCursorHome(), "commands"), "yours", "")
		skills(filepath.Join(uiCursorHome(), "skills"), "yours", false)
		if repoDir != "" {
			commands(filepath.Join(repoDir, ".cursor", "commands"), "project", "")
		}
		out.Note = "Cursor has no command list Cully can run. Commands are inserted as plain /<name> text and skills as \"Use the <name> skill:\"; Cursor reads them as ordinary message text. Entries labelled Cully are Cully's own."
	}
	out.Note = strings.TrimSpace(out.Note)
	sort.SliceStable(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if a.Scope != b.Scope {
			return a.Scope == "project" || (a.Scope == "yours" && b.Scope != "project")
		}
		return a.Name < b.Name
	})
	return out
}

func (s *uiServer) slashGet(w http.ResponseWriter, r *http.Request) {
	agent := r.URL.Query().Get("agent")
	if agent == "" {
		agent = "claude"
	}
	if !uiKnownAgent(agent) {
		uiError(w, http.StatusBadRequest, "unknown harness")
		return
	}
	dir := ""
	if repo := r.URL.Query().Get("repo"); repo != "" {
		d, err := s.m.resolveRepo(repo)
		if err != nil {
			uiError(w, http.StatusBadRequest, err.Error())
			return
		}
		dir = d
	}
	uiJSON(w, http.StatusOK, s.m.slashItems(agent, dir))
}
