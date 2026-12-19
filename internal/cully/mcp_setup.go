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
	"time"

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
		fmt.Fprintf(w, "Local MCP: %s mcp serve (stdio, SQLite memory at %s)\n", exe, MemoryDBPath())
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
// cully program, which the agent starts as `cully mcp serve` (the self-hosted SQLite service).
func stdioEndpoint(exe string) string { return "stdio:" + exe }

// StdioEndpoint is the endpoint form for the self-hosted stdio service run by the cully program at exe.
func StdioEndpoint(exe string) string { return stdioEndpoint(exe) }

func stdioCommand(endpoint string) (string, bool) { return strings.CutPrefix(endpoint, "stdio:") }

func mcpEntryFor(endpoint string, httpType bool) map[string]any {
	if exe, ok := stdioCommand(endpoint); ok {
		entry := map[string]any{"command": exe, "args": []any{"mcp", "serve"}}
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

// mcpEntryMatches reports whether an existing cully entry is exactly one Cully created for an endpoint.
func mcpEntryMatches(entry map[string]any, endpoints []string) bool {
	for _, ep := range endpoints {
		if exe, ok := stdioCommand(ep); ok {
			args, _ := entry["args"].([]any)
			if entry["url"] == nil && entry["command"] == exe && len(args) == 2 && args[0] == "mcp" && args[1] == "serve" {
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
	return removeJSONMCP(path, endpoints, false)
}

// removeJSONMCP removes the cully entry. force removes whatever entry is there, for an explicit replacement.
func removeJSONMCP(path string, endpoints []string, force bool) error {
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
	if !ok {
		return nil
	}
	if !force {
		if !mcpEntryMatches(entry, endpoints) || !onlyKeys(entry, "url", "type", "command", "args") {
			return nil
		}
		if t, has := entry["type"]; has && t != "http" && t != "streamable-http" && t != "stdio" {
			return nil
		}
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
	return removeTOMLMCP(path, endpoints, false)
}

func removeTOMLMCP(path string, endpoints []string, force bool) error {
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
	if !ok || (!force && (!mcpEntryMatches(entry, endpoints) || !onlyKeys(entry, "url", "command", "args"))) {
		return nil
	}
	updated, ok := dropTOMLCullyTables(string(data))
	if !ok {
		return nil
	}
	var check map[string]any
	if err := toml.Unmarshal([]byte(updated), &check); err != nil {
		return fmt.Errorf("cannot safely remove Cully MCP table: %w", err)
	}
	return writeMCPConfig(path, []byte(updated))
}

// tomlHeaderName returns the normalized dotted name of a plain [table] header line (no quotes, spaces or
// trailing comment) and whether the line is such a header.
func tomlHeaderName(line string) (string, bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "[") || strings.HasPrefix(t, "[[") {
		return "", false
	}
	end := strings.Index(t, "]")
	if end < 0 {
		return "", false
	}
	if rest := strings.TrimSpace(t[end+1:]); rest != "" && !strings.HasPrefix(rest, "#") {
		return "", false
	}
	return strings.NewReplacer(" ", "", "\t", "", "\"", "", "'", "").Replace(t[1:end]), true
}

// dropTOMLCullyTables removes [mcp_servers.cully] and its sub-tables, keeping everything else byte for byte.
func dropTOMLCullyTables(text string) (string, bool) {
	const target = "mcp_servers.cully"
	var out strings.Builder
	skipping, found := false, false
	for _, line := range strings.SplitAfter(text, "\n") {
		if name, isHeader := tomlHeaderName(line); isHeader {
			skipping = name == target || strings.HasPrefix(name, target+".")
			found = found || skipping
		}
		if !skipping {
			out.WriteString(line)
		}
	}
	if !found {
		return text, false
	}
	return strings.TrimRight(out.String(), "\n") + "\n", true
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
		if ok && mcpEntryMatches(old, []string{endpoint}) && (!httpType || old["type"] == nil || old["type"] == "http" || old["type"] == "streamable-http" || old["type"] == "stdio") {
			return nil
		}
		return fmt.Errorf("%s already has a different cully server; edit that entry explicitly before adding another endpoint", path)
	}
	servers["cully"] = mcpEntryFor(endpoint, httpType)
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
			return nil
		}
		return fmt.Errorf("%s already has a different cully server; edit that entry explicitly before adding another endpoint", path)
	}
	// Append only our table, preserving all existing formatting and comments.
	body := "url = " + strconv.Quote(endpoint) + "\n"
	if exe, ok := stdioCommand(endpoint); ok {
		body = "command = " + strconv.Quote(exe) + "\nargs = [\"mcp\", \"serve\"]\n"
	}
	text := strings.TrimRight(string(b), "\n") + "\n\n[mcp_servers.cully]\n" + body
	if err := toml.Unmarshal([]byte(text), &config); err != nil {
		return fmt.Errorf("cannot safely append MCP table; configure cully manually: %w", err)
	}
	return writeMCPConfig(path, []byte(text))
}

func writeMCPConfig(path string, b []byte) error {
	// Write through a symlink (dotfile managers) and keep the file's permissions.
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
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
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// MCPConflict is an agent whose configuration already has a cully server that is not the one being set up.
type MCPConflict struct {
	Agent   string `json:"agent"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Current string `json:"current"` // what the existing entry points at, in plain words
}

// describeMCPEntry says what an existing cully entry connects to, without its arguments' values beyond the command.
func describeMCPEntry(entry map[string]any) string {
	if cmd, _ := entry["command"].(string); cmd != "" {
		if args, _ := entry["args"].([]any); len(args) == 2 && args[0] == "mcp" && args[1] == "serve" {
			return "Local mode: " + cmd + " mcp serve (SQLite memory on this computer)"
		}
		return "a program: " + cmd
	}
	if u, _ := entry["url"].(string); u != "" {
		return "MCP server at " + u
	}
	return "a custom entry"
}

// cullyMCPEntry reads the cully entry in an agent's configuration, if there is one.
func cullyMCPEntry(spec agentSpec) (path string, entry map[string]any, present bool, err error) {
	path, err = spec.MCPPath()
	if err != nil {
		return "", nil, false, err
	}
	if _, serr := os.Stat(path); os.IsNotExist(serr) {
		return path, nil, false, nil
	}
	var servers map[string]any
	if spec.MCPKind == "toml" {
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return path, nil, false, rerr
		}
		var config map[string]any
		if terr := toml.Unmarshal(b, &config); terr != nil {
			return path, nil, false, fmt.Errorf("invalid config: %w", terr)
		}
		servers, _ = config["mcp_servers"].(map[string]any)
	} else {
		config, lerr := loadSettings(path)
		if lerr != nil {
			return path, nil, false, lerr
		}
		servers, _ = config["mcpServers"].(map[string]any)
	}
	e, ok := servers["cully"].(map[string]any)
	return path, e, ok, nil
}

// MCPConflictFor reports whether the agent has a cully entry other than endpoint.
func MCPConflictFor(agent, endpoint string) (*MCPConflict, error) {
	spec, ok := lookupAgentSpec(agent)
	if !ok {
		return nil, fmt.Errorf("unknown MCP agent %q", agent)
	}
	path, entry, present, err := cullyMCPEntry(spec)
	if err != nil || !present || mcpEntryMatches(entry, []string{endpoint}) {
		return nil, err
	}
	return &MCPConflict{Agent: agent, Name: spec.DisplayName, Path: path, Current: describeMCPEntry(entry)}, nil
}

// ReplaceMCP points an agent at endpoint even though it already has a different cully entry. The whole
// configuration file is copied to a backup beside it first, and only the cully entry is replaced.
func ReplaceMCP(agent, endpoint string) (backup string, err error) {
	if err := validateMCPURL(endpoint); err != nil {
		return "", err
	}
	spec, ok := lookupAgentSpec(agent)
	if !ok {
		return "", fmt.Errorf("unknown MCP agent %q", agent)
	}
	path, _, present, err := cullyMCPEntry(spec)
	if err != nil {
		return "", err
	}
	if present {
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return "", rerr
		}
		backup = path + ".cully-backup-" + time.Now().Format("20060102-150405")
		if werr := os.WriteFile(backup, data, 0o600); werr != nil {
			return "", werr
		}
		if spec.MCPKind == "toml" {
			err = removeTOMLMCP(path, nil, true)
		} else {
			err = removeJSONMCP(path, nil, true)
		}
		if err != nil {
			return backup, err
		}
	}
	if err := spec.SetupMCP(path, endpoint); err != nil {
		return backup, fmt.Errorf("configure %s MCP: %w", agent, err)
	}
	return backup, nil
}
