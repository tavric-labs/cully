package cully

import (
	"encoding/json"
	"os"
	"regexp"

	"github.com/pelletier/go-toml/v2"
)

// Reject explicit recommendations for another harness even if the model ignores
// the prompt. Shared tools and general workflow advice remain usable everywhere.
var advisorHarnessReferences = map[string]*regexp.Regexp{
	"codex":  regexp.MustCompile(`(?i)\bcodex\b`),
	"claude": regexp.MustCompile(`(?i)\bclaude(?:[ -]code)?\b|/loop\b|\bExplore subagent\b`),
	"cursor": regexp.MustCompile(`\bCursor\b|(?i:cursor-agent|cursor\.com|\.cursor[/\\])`),
}

func advisorAdviceFits(agent, line string) bool {
	if agent == "" {
		return true // unscoped diagnostic commands
	}
	for host, pattern := range advisorHarnessReferences {
		if host != agent && pattern.MatchString(line) {
			return false
		}
	}
	return true
}

func advisorScopedLines(agent string, lines []string) []string {
	var out []string
	for _, line := range lines {
		if advisorAdviceFits(agent, line) {
			out = append(out, line)
		}
	}
	return out
}

func advisorReportAgent(agents []string) string {
	if len(agents) > 0 {
		return agents[0]
	}
	return os.Getenv("CULLY_AGENT")
}

func advisorCommandHint(agent string) string {
	switch agent {
	case "", "codex":
		return "/prompts:cully"
	case "claude", "cursor":
		return "/cully"
	default:
		return "cully suggestions"
	}
}

func firstString(v []string) string {
	if len(v) > 0 {
		return v[0]
	}
	return ""
}

func scopeSuggestions(agent string, in []classifiedSuggestion) []classifiedSuggestion {
	var out []classifiedSuggestion
	for _, c := range in {
		if advisorAdviceFits(agent, c.Text) {
			out = append(out, c)
		}
	}
	return out
}

// tomlMCPServers names the enabled [mcp_servers.*] entries of a Codex config.
func tomlMCPServers(data []byte) []string {
	var cfg struct {
		Servers map[string]struct {
			Enabled *bool `toml:"enabled"`
		} `toml:"mcp_servers"`
	}
	if toml.Unmarshal(data, &cfg) != nil {
		return nil
	}
	var names []string
	for name, server := range cfg.Servers {
		if server.Enabled == nil || *server.Enabled {
			names = append(names, name)
		}
	}
	return names
}

// advisorCapabilities lists what the named harness can actually use, so the
// advisor never recommends another harness's skills, agents, plugins or MCP servers.
func advisorCapabilities(agent, cwd string) string {
	if cwd == "" {
		cwd = currentDir()
	}
	return "available_skills: " + listSkills(cwd, agent) + "\navailable_agents: " + listAgents(cwd, agent) +
		"\navailable_mcp_servers: " + listMCPServers(cwd, agent) + "\navailable_plugins: " + listPlugins(cwd, agent) + "\n"
}

// foreignHarness reports whether agent differs from the harness that launched
// this wrapped session (CULLY_AGENT). Unwrapped processes have no owner.
func foreignHarness(agent string) bool {
	owner := normalizeAgentID(os.Getenv("CULLY_AGENT"))
	return owner != "" && agent != "" && normalizeAgentID(agent) != owner
}

// paneBelongsToOtherHarness is true when the session's registered pane was
// launched for a different harness than the one a job targets.
func paneBelongsToOtherHarness(session, agent string) bool {
	b, err := os.ReadFile(paneRegistrationFile(session))
	if err != nil {
		return false
	}
	var pane paneRegistration
	return json.Unmarshal(b, &pane) == nil && pane.Agent != "" && normalizeAgentID(pane.Agent) != normalizeAgentID(agent)
}
