package cully

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

const enableUsage = `Usage: cully enable COMPONENT [options]

Enable a skipped setup component without rerunning the setup interview.
  agents         Install or repair agent hooks and Cully skills; keep MCP choices
  memory         Configure agent integrations and an explicit local or hosted MCP
  native-memory  Also request memory in sessions started outside cully run
  advisor        Start or check the advisor daemon

Options for agents, memory and native-memory:
  --agent claude|codex|cursor|all   Default: detect installed agents
Options for memory only:
  --local                         Use this computer's private memory
  --no-mcp                        With --local, use CLI commands instead of stdio MCP
  --mcp-url URL                   Register an existing hosted Cully MCP
  --oauth                         Print hosted MCP sign-in instructions

Existing conflicting MCP connections are preserved and reported as errors.
Configuration does not prove authentication or successful agent memory calls.
`

// RunEnable applies only the named, explicit setup component. It never starts
// a stack, changes terminal preferences, or repeats the workflow interview.
func RunEnable(out io.Writer, args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		_, err := io.WriteString(out, enableUsage)
		return err
	}
	component := args[0]
	fs := flag.NewFlagSet("enable "+component, flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() { fmt.Fprint(out, enableUsage) }
	target := fs.String("agent", "", "coding agent; default: detect installed agents")
	local := fs.Bool("local", false, "register local stdio memory")
	endpoint := fs.String("mcp-url", "", "hosted MCP endpoint")
	noMCP := fs.Bool("no-mcp", false, "use CLI memory without MCP with --local")
	oauth := fs.Bool("oauth", false, "print MCP sign-in instructions")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("enable does not accept extra arguments")
	}
	switch component {
	case "agents", "memory", "native-memory":
	case "advisor":
		if fs.NFlag() != 0 {
			return fmt.Errorf("enable advisor does not accept agent or memory options")
		}
		if err := StartDaemonDetached(); err != nil {
			return err
		}
		_, err := fmt.Fprintln(out, "Advisor started or already running; inspect with cully status.")
		return err
	default:
		return fmt.Errorf("unknown setup component %q; run cully enable --help", component)
	}
	if flagVisited(fs, "agent") && *target == "" || *target != "" && *target != "all" && *target != "claude" && *target != "codex" && *target != "cursor" {
		return fmt.Errorf("--agent must be claude, codex, cursor or all")
	}
	if component != "memory" && (flagVisited(fs, "local") || flagVisited(fs, "mcp-url") || flagVisited(fs, "oauth") || flagVisited(fs, "no-mcp")) {
		return fmt.Errorf("memory connection options require cully enable memory")
	}
	if component == "memory" {
		if *local == (*endpoint != "") {
			return fmt.Errorf("choose --local or --mcp-url URL for memory")
		}
		if *oauth && *local {
			return fmt.Errorf("--oauth requires a hosted --mcp-url")
		}
		if flagVisited(fs, "no-mcp") && !*local {
			return fmt.Errorf("--no-mcp needs --local")
		}
		if *local && !*noMCP {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			*endpoint = StdioEndpoint(exe)
		}
	}
	targets := installedAgents()
	if *target != "" {
		targets = expandInstallTargets([]string{*target})
	}
	if len(targets) == 0 {
		return fmt.Errorf("no coding agents detected; select --agent claude, codex, cursor or all")
	}
	if *noMCP {
		if err := InstallLocalMemoryCLI(nil, targets...); err != nil {
			return err
		}
		RecordSetupMode("local", "")
		_, err := fmt.Fprintln(out, "Local CLI memory configured. Restart your coding agents and use cully memory --help.")
		return err
	}
	// Preflight all targets before the opt-in marker or any integration is written.
	for _, agent := range targets {
		if err := preflightInstall(agent, *endpoint); err != nil {
			return err
		}
	}
	previousNative := nativeMemoryEnabled()
	if component == "native-memory" {
		if err := SetNativeMemory(true); err != nil {
			return err
		}
	}
	install := installAgents
	if component == "memory" {
		install = InstallMemoryMCP
	}
	if err := install(*endpoint, *oauth, targets...); err != nil {
		if component == "native-memory" && !previousNative {
			return errors.Join(err, SetNativeMemory(false))
		}
		return err
	}
	fmt.Fprintln(out, "Agent hooks request the Cully skill, recall before substantive work, and one concise saved outcome.")
	if LocalMemoryCLIEnabled() {
		_, err := fmt.Fprintln(out, "Local CLI memory remains enabled. Restart your coding agents to load the refreshed hooks.")
		return err
	}
	fmt.Fprintln(out, "MCP authentication and successful memory calls are not verified. Restart the agent and complete its Cully MCP sign-in if needed.")
	if component == "agents" || component == "native-memory" {
		fmt.Fprintln(out, "Existing MCP connection choices were preserved; use cully enable memory --mcp-url URL or --local to add a missing connection.")
	}
	return nil
}

func flagVisited(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}
