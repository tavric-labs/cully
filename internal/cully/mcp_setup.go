package cully

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// AddMCP registers a remote service. It neither deploys servers nor stores OAuth tokens.
func AddMCP(w io.Writer, agent, endpoint string, oauth bool) error {
	if err := validateMCPURL(endpoint); err != nil {
		return err
	}
	if agent == "" {
		var detected []string
		for _, spec := range agentCatalog() {
			if codingAgentInstalled(spec.ID) {
				detected = append(detected, spec.ID)
			}
		}
		if len(detected) != 1 {
			return fmt.Errorf("select one agent with --agent claude, --agent codex, or --agent cursor (detected %d)", len(detected))
		}
		agent = detected[0]
	}
	spec, ok := lookupAgentSpec(agent)
	if !ok {
		return fmt.Errorf("unknown MCP agent %q; choose one of claude, codex or cursor", agent)
	}
	for _, target := range []string{agent} {
		path, err := spec.MCPPath()
		if err == nil {
			err = spec.SetupMCP(path, endpoint)
		}
		if err != nil {
			return fmt.Errorf("configure %s MCP: %w", target, err)
		}
		fmt.Fprintf(w, "Cully MCP configured for %s in %s\n", target, path)
		if _, stdio := stdioCommand(endpoint); stdio {
			// a program the agent starts itself: there is no server to sign in to
		} else if oauth {
			fmt.Fprintln(w, spec.SignInHint)
		} else {
			fmt.Fprintln(w, "Your agent discovers whether this server requires sign-in; use its MCP settings to authenticate when prompted.")
		}
	}
	if exe, ok := stdioCommand(endpoint); ok {
		fmt.Fprintf(w, "Local MCP: %s _internal mcp-stdio (SQLite memory at %s)\n", exe, MemoryDBPath())
		return nil
	}
	fmt.Fprintf(w, "Remote MCP: %s\n", endpoint)
	fmt.Fprintln(w, "The server must be deployed before the connection can succeed. Data, PostgreSQL and Mem0 are configured by its operator.")
	return nil
}

// RemoveMCPIfMatching removes a Cully connection only when its URL matches an
// endpoint created by the local self-hosted setup. Other MCP settings remain.
func RemoveMCPIfMatching(agent string, endpoints []string) error {
	if len(endpoints) == 0 {
		return nil
	}
	spec, ok := lookupAgentSpec(agent)
	if !ok {
		return fmt.Errorf("unknown MCP agent %q", agent)
	}
	path, err := spec.MCPPath()
	if err != nil {
		return err
	}
	return spec.RemoveMCP(path, endpoints)
}

// stdioEndpoint names a local stdio MCP server in the same places a URL goes: "stdio:" plus the path of the
// cully program, which the agent starts as `cully _internal mcp-stdio` (the self-hosted SQLite service).
func stdioEndpoint(exe string) string { return "stdio:" + exe }

// StdioEndpoint is the endpoint form for the self-hosted stdio service run by the cully program at exe.
func StdioEndpoint(exe string) string { return stdioEndpoint(exe) }

func stdioCommand(endpoint string) (string, bool) { return strings.CutPrefix(endpoint, "stdio:") }

func mcpEntryFor(endpoint string, httpType bool) map[string]any {
	if exe, ok := stdioCommand(endpoint); ok {
		entry := map[string]any{"command": exe, "args": []any{"_internal", "mcp-stdio"}}
		if httpType { // Claude Code names the transport
			entry["type"] = "stdio"
		}
		return entry
	}
	entry := map[string]any{"url": endpoint}
	if httpType {
		entry["type"] = "http"
	}
	return entry
}

func legacyStdioArgs(entry map[string]any) bool {
	args, _ := entry["args"].([]any)
	return len(args) == 2 && args[0] == "mcp" && args[1] == "serve"
}

// mcpEntryMatches reports whether an existing cully entry is exactly one Cully created for an endpoint.
func mcpEntryMatches(entry map[string]any, endpoints []string) bool {
	for _, ep := range endpoints {
		if exe, ok := stdioCommand(ep); ok {
			args, _ := entry["args"].([]any)
			if entry["url"] == nil && entry["command"] == exe && (legacyStdioArgs(entry) || (len(args) == 2 && args[0] == "_internal" && args[1] == "mcp-stdio")) {
				return true
			}
			continue
		}
		if entry["command"] == nil && entry["url"] == ep {
			return true
		}
	}
	return false
}

func onlyKeys(entry map[string]any, keys ...string) bool {
	for k := range entry {
		if !slices.Contains(keys, k) {
			return false
		}
	}
	return true
}

func matchingMCPEndpoint(value any, endpoints []string) bool {
	url, ok := value.(string)
	if !ok {
		return false
	}
	for _, endpoint := range endpoints {
		if url == endpoint {
			return true
		}
	}
	return false
}

func removeJSONMCPIfMatching(path string, endpoints []string) error {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	config, err := loadSettings(path)
	if err != nil {
		return err
	}
	servers, ok := config["mcpServers"].(map[string]any)
	if !ok {
		return nil
	}
	entry, ok := servers["cully"].(map[string]any)
	if !ok || !mcpEntryMatches(entry, endpoints) || !onlyKeys(entry, "url", "type", "command", "args") {
		return nil
	}
	if t, has := entry["type"]; has && t != "http" && t != "streamable-http" && t != "stdio" {
		return nil
	}
	delete(servers, "cully")
	if len(servers) == 0 {
		delete(config, "mcpServers")
	}
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return writeMCPConfig(path, append(data, '\n'))
}

func removeTOMLMCPIfMatching(path string, endpoints []string) error {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var config map[string]any
	if err := toml.Unmarshal(data, &config); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}
	servers, ok := config["mcp_servers"].(map[string]any)
	if !ok {
		return nil
	}
	entry, ok := servers["cully"].(map[string]any)
	if !ok || !mcpEntryMatches(entry, endpoints) || !onlyKeys(entry, "url", "command", "args") {
		return nil
	}
	text := string(data)
	start, end, ok := tomlTableBounds(text, "mcp_servers.cully")
	if !ok {
		return nil
	}
	header := strings.LastIndex(text[:start], "[mcp_servers.cully]")
	if header < 0 {
		return nil
	}
	updated := strings.TrimRight(text[:header], "\n") + "\n" + text[end:]
	if err := toml.Unmarshal([]byte(updated), &config); err != nil {
		return fmt.Errorf("cannot safely remove Cully MCP table: %w", err)
	}
	return writeMCPConfig(path, []byte(updated))
}

func validateMCPURL(endpoint string) error {
	if exe, ok := stdioCommand(endpoint); ok {
		if !filepath.IsAbs(exe) {
			return fmt.Errorf("the stdio command must be a full path")
		}
		return nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return fmt.Errorf("MCP URL must be an absolute HTTP(S) URL without credentials, query or fragment")
	}
	return nil
}

func claudeMCPConfigPath() (string, error) {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, ".claude.json"), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".claude.json"), err
}

func addJSONMCP(path, endpoint string, httpType bool) error {
	config, err := loadSettings(path)
	if err != nil {
		return err
	}
	if config == nil {
		return fmt.Errorf("%s: configuration must be an object", path)
	}
	servers, ok := config["mcpServers"].(map[string]any)
	if _, exists := config["mcpServers"]; exists && !ok {
		return fmt.Errorf("%s: mcpServers must be an object", path)
	}
	if servers == nil {
		servers = map[string]any{}
	}
	if entry, exists := servers["cully"]; exists {
		old, ok := entry.(map[string]any)
		if !ok || !mcpEntryMatches(old, []string{endpoint}) || (httpType && old["type"] != nil && old["type"] != "http" && old["type"] != "streamable-http" && old["type"] != "stdio") {
			return fmt.Errorf("%s already has a different cully server; edit that entry explicitly before adding another endpoint", path)
		}
		if _, stdio := stdioCommand(endpoint); !stdio || !legacyStdioArgs(old) {
			return nil
		}
		old["args"] = mcpEntryFor(endpoint, httpType)["args"]
	} else {
		servers["cully"] = mcpEntryFor(endpoint, httpType)
	}
	config["mcpServers"] = servers
	b, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return writeMCPConfig(path, append(b, '\n'))
}

func addTOMLMCP(path, endpoint string) error {
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var config map[string]any
	if err := toml.Unmarshal(b, &config); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}
	servers, ok := config["mcp_servers"].(map[string]any)
	if _, exists := config["mcp_servers"]; exists && !ok {
		return fmt.Errorf("mcp_servers must be a table")
	}
	if entry, exists := servers["cully"]; exists {
		old, ok := entry.(map[string]any)
		if ok && mcpEntryMatches(old, []string{endpoint}) {
			if _, stdio := stdioCommand(endpoint); stdio && legacyStdioArgs(old) {
				text := string(b)
				start, end, found := tomlTableBounds(text, "mcp_servers.cully")
				// Update the line emitted by the old installer within the managed table.
				const oldArgs = "args = [\"mcp\", \"serve\"]"
				if found {
					if at := strings.Index(text[start:end], "\n"+oldArgs); at >= 0 {
						at++
						at += start
						updated := text[:at] + "args = [\"_internal\", \"mcp-stdio\"]" + text[at+len(oldArgs):]
						return writeMCPConfig(path, []byte(updated))
					}
				}
				return fmt.Errorf("%s: replace the Cully MCP args with [\"_internal\", \"mcp-stdio\"]", path)
			}
			return nil
		}
		return fmt.Errorf("%s already has a different cully server; edit that entry explicitly before adding another endpoint", path)
	}
	// Append only our table, preserving all existing formatting and comments.
	body := "url = " + strconv.Quote(endpoint) + "\n"
	if exe, ok := stdioCommand(endpoint); ok {
		body = "command = " + strconv.Quote(exe) + "\nargs = [\"_internal\", \"mcp-stdio\"]\n"
	}
	text := strings.TrimRight(string(b), "\n") + "\n\n[mcp_servers.cully]\n" + body
	if err := toml.Unmarshal([]byte(text), &config); err != nil {
		return fmt.Errorf("cannot safely append MCP table; configure cully manually: %w", err)
	}
	return writeMCPConfig(path, []byte(text))
}

func writeMCPConfig(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".cully-mcp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
