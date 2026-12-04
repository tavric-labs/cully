// Command cully helps users guide coding agents and improve their workflow.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"

	"github.com/mcp-runtime/cully/internal/app"
	"github.com/mcp-runtime/cully/internal/cully"
	"golang.org/x/term"
)

var version = "dev"

const help = `Cully runs coding agents in the browser or terminal.

Usage:
  cully setup                 Set up Cully and your installed coding agents
  cully start                 Start the browser UI on port 7777 (alias: ui)
  cully run AGENT [ARGS...]   Run a coding agent in the Cully terminal
  cully status [DIR]          Show session status
  cully update                Update Cully
  cully uninstall             Remove managed Cully setup
  cully version               Print the installed version

Docs: https://docs.cully.net
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		var exit *cully.AgentExitError
		if errors.As(err, &exit) {
			os.Exit(exit.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// parseRunFlags consumes Cully's own leading flags so they never reach the
// agent binary. Only --sidebar and --ui are Cully's; everything from the agent
// name on passes through untouched.
func parseRunFlags(args []string) (sidebar, ui bool, rest []string) {
	for len(args) > 0 {
		switch args[0] {
		case "--sidebar":
			sidebar = true
		case "--ui":
			ui = true
		default:
			return sidebar, ui, args
		}
		args = args[1:]
	}
	return sidebar, ui, args
}

func run(args []string) error {
	cully.UIVersion = version
	// Only foreground entry points may ask first-run questions; utility calls,
	// workers, redirected streams and native agent commands keep their IO.
	onboard := false
	if len(args) > 0 {
		switch args[0] {
		case "setup":
			onboard = true
			for _, arg := range args[1:] {
				if arg == "--help" || arg == "-h" {
					onboard = false
				}
			}
		}
	}
	if onboard {
		if err := cully.MaybeWorkflowOnboarding(os.Stdin, os.Stdout); err != nil {
			return err
		}
	}
	if len(args) == 0 {
		fmt.Print(help)
		return nil
	}
	switch args[0] {
	case "help", "--help", "-h":
		fmt.Print(help)
	case "setup":
		return runSetup(args[1:])
	case "uninstall":
		return runUninstall(args[1:])
	case "update":
		return cully.RunUpdate(os.Stdout, version, args[1:])
	case "status":
		if len(args) > 2 {
			return fmt.Errorf("usage: cully status [directory]")
		}
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		if len(args) == 2 {
			cwd = args[1]
		}
		cully.RunStatus(os.Stdout, cwd)
	case "run":
		sidebar, ui, rest := parseRunFlags(args[1:])
		if len(rest) < 1 {
			return fmt.Errorf("usage: cully run [--sidebar] [--ui] AGENT [ARGS...]")
		}
		cully.MaybeAnnounceUI(ui, rest[0], rest[1:], os.Stdin, os.Stdout)
		return cully.RunAgentOptions(rest[0], rest[1:], os.Stdin, os.Stdout, os.Stderr, sidebar)
	case "ui", "start":
		if len(args) > 1 && args[1] == "stack" {
			return runUIStack(args[2:])
		}
		return cully.RunUI(os.Stdout, args[1:])
	case "version", "--version", "-v":
		fmt.Println("cully", version)
	case "_internal":
		return runInternal(args[1:])
	default:
		return fmt.Errorf("unknown command %q; run cully help", args[0])
	}
	return nil
}

func runSetup(args []string) error {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return fmt.Errorf("Cully setup supports macOS and Linux only")
	}
	options, err := parseSetup(args)
	if errors.Is(err, errSetupNeedsAction) && isTerminal(os.Stdin) && isTerminal(os.Stdout) {
		return runSetupWizard(args)
	}
	if err != nil {
		return err
	}
	fmt.Printf("Cully %s setup\n", version)
	if err := runSetupFlow(options); err != nil {
		return err
	}
	return setupRulesAfterFlags(options)
}

func isTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }

// runSetupWizard is the friendly interactive setup, used when no setup option
// was given and both ends are a terminal.
func runSetupWizard(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	var o cully.SetupWizardOptions
	fs.BoolVar(&o.NoInterview, "no-interview", false, "")
	fs.BoolVar(&o.Yes, "yes", false, "")
	fs.StringVar(&o.AnswersFile, "answers", "", "")
	fs.String("agent", "", "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	o.In, o.Out, o.Index = os.Stdin, os.Stdout, true
	if cwd, err := os.Getwd(); err == nil {
		o.Repos = []string{cwd}
	}
	fmt.Printf("Cully %s setup\n", version)
	return cully.RunSetupWizard(o)
}

// setupRulesAfterFlags records the mode a flag chose and, in a terminal or when
// answers were supplied, runs the rules and suggestions steps.
func setupRulesAfterFlags(options setupOptions) error {
	if options.terminalOnly {
		return nil
	}
	mode, url := "local", ""
	if options.endpoint != "" {
		mode, url = "mcp", options.endpoint
	} else if options.all {
		mode = "mcp"
	}
	cully.RecordSetupMode(mode, url)
	interactive := isTerminal(os.Stdin) && isTerminal(os.Stdout)
	if !interactive && options.answers == "" {
		return nil
	}
	cwd, _ := os.Getwd()
	return cully.RunSetupWizard(cully.SetupWizardOptions{In: os.Stdin, Out: os.Stdout, Mode: mode, MCPURL: url, NoInterview: options.noInterview,
		AnswersFile: options.answers, Yes: options.yes, Index: true, Repos: []string{cwd}})
}

func runSetupFlow(options setupOptions) error {
	if options.terminalOnly {
		return cully.SetupTerminal(os.Stdin, os.Stdout, options.skipTerminalTest, options.terminal)
	}
	if options.local {
		var targets []string
		if options.target != "" {
			targets = append(targets, options.target)
		}
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("find the cully program to register its local MCP: %w", err)
		}
		fmt.Println("Local setup: installing the agent integrations and a stdio MCP (cully _internal mcp-stdio) backed by a SQLite file; no servers are started")
		return cully.InstallAgentsOnly(cully.StdioEndpoint(exe), targets...)
	}
	if options.endpoint != "" {
		fmt.Println("Setting up Cully with an existing MCP server")
		var targets []string
		if options.target != "" {
			targets = append(targets, options.target)
		}
		if err := cully.InstallWithMCP(options.endpoint, options.oauth, targets...); err != nil {
			return err
		}
		if err := checkSetupMCP(os.Stdout, options.endpoint, options.oauth); err != nil {
			return err
		}
		if err := cully.SetupInteractiveTerminal(os.Stdin, os.Stdout, options.skipTerminalTest, options.terminal); err != nil {
			return err
		}
		fmt.Println("Setup complete. Restart your coding agent to load the Cully skill, hooks and MCP tools.")
		printT3CodeHint(os.Stdout, exec.LookPath)
		return nil
	}
	if err := runSelfHost(options.target, options.oauth, options.auth); err != nil {
		return err
	}
	printT3CodeHint(os.Stdout, exec.LookPath)
	return cully.SetupInteractiveTerminal(os.Stdin, os.Stdout, options.skipTerminalTest, options.terminal)
}

// printT3CodeHint tells T3 Code users that Cully already works in it. T3 Code
// starts the real agent CLIs, so setup needs no T3 Code configuration. The
// hint is informational and never changes anything.
func printT3CodeHint(w io.Writer, lookPath func(string) (string, error)) {
	if _, err := lookPath("t3"); err != nil {
		return
	}
	fmt.Fprintln(w, "T3 Code detected: agents it starts use the Cully MCP and hooks configured above. See https://docs.cully.net/t3code")
}

type setupOptions struct {
	target, endpoint               string
	oauth                          bool
	terminalOnly, skipTerminalTest bool
	terminal                       string
	auth                           mcpAuthOptions
	all, local, yes, noInterview   bool
	answers                        string
}

// errSetupNeedsAction is what parseSetup returns when no way to set up was
// chosen; in a terminal the friendly wizard runs instead of failing.
var errSetupNeedsAction = errors.New("setup requires --all to start Cully on this machine, --mcp-url URL to connect to a deployed Cully stack, or --local for one machine without servers")

func parseSetup(args []string) (setupOptions, error) {
	var options setupOptions
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.StringVar(&options.target, "agent", "", "coding agent: claude, codex, cursor, or all; default: detect installed agents")
	all := fs.Bool("all", false, "start the full stack on this machine, configure agents, and start the advisor")
	fs.StringVar(&options.endpoint, "mcp-url", "", "connect to an already deployed Cully MCP server")
	fs.BoolVar(&options.oauth, "oauth", false, "server uses OAuth; print sign-in instructions")
	fs.BoolVar(&options.terminalOnly, "terminal-only", false, "install the required zsh/Oh My Zsh and font setup without services or agents")
	fs.BoolVar(&options.local, "local", false, "one machine: install the agent integrations and keep everything local: agents start `cully _internal mcp-stdio` over stdio, memory in one SQLite file, no servers")
	fs.BoolVar(&options.yes, "yes", false, "approve the proposed dev-workflow changes without asking")
	fs.BoolVar(&options.noInterview, "no-interview", false, "skip the dev-workflow questions")
	fs.StringVar(&options.answers, "answers", "", "answer the dev-workflow questions from a JSON file (question id to answer, null to skip) instead of asking")
	fs.StringVar(&options.terminal, "terminal", "", "native terminal program; default: detect")
	fs.BoolVar(&options.skipTerminalTest, "skip-terminal-test", false, "configure terminal settings without the interactive wheel/divider/advisor exercise")
	fs.StringVar(&options.auth.Image, "mcp-auth-image", "", "testing only: override the automatically selected latest mcp-auth release image")
	fs.StringVar(&options.auth.ConfigDir, "mcp-auth-config-dir", "", "mount this directory of mcp-auth configuration files read-only at /etc/mcp-auth")
	fs.StringVar(&options.auth.EnvFile, "mcp-auth-env", "", "environment file for mcp-auth, including its configuration-file paths and provider secrets")
	if err := fs.Parse(args); err != nil {
		return setupOptions{}, err
	}
	if len(fs.Args()) != 0 {
		return setupOptions{}, fmt.Errorf("setup does not accept positional agents; use cully setup --agent codex --all or cully setup --agent codex --mcp-url URL")
	}
	if (*all && options.endpoint != "") || (options.local && (*all || options.endpoint != "")) {
		return setupOptions{}, fmt.Errorf("choose one of --all for a local stack, --mcp-url for a deployed stack, or --local for one machine")
	}
	if options.terminalOnly && (*all || options.local || options.endpoint != "" || options.target != "" || options.oauth || options.auth.specified()) {
		return setupOptions{}, fmt.Errorf("--terminal-only cannot be combined with stack or agent setup options")
	}
	if !*all && options.endpoint == "" && !options.terminalOnly && !options.local {
		return setupOptions{}, errSetupNeedsAction
	}
	if *all {
		options.all = true
	}
	if options.auth.specified() {
		if !*all || !options.oauth {
			return setupOptions{}, fmt.Errorf("mcp-auth options require --all --oauth")
		}
		if (options.auth.ConfigDir == "") != (options.auth.EnvFile == "") {
			return setupOptions{}, fmt.Errorf("provide --mcp-auth-config-dir and --mcp-auth-env together")
		}
	}
	if options.target != "" && options.target != "claude" && options.target != "codex" && options.target != "cursor" && options.target != "all" {
		return setupOptions{}, fmt.Errorf("choose --agent claude, codex, cursor, or all")
	}
	var emptyFlag string
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "agent" && options.target == "" || f.Name == "mcp-url" && options.endpoint == "" {
			emptyFlag = f.Name
		}
		if f.Name == "mcp-auth-image" && options.auth.Image == "" || f.Name == "mcp-auth-config-dir" && options.auth.ConfigDir == "" || f.Name == "mcp-auth-env" && options.auth.EnvFile == "" {
			emptyFlag = f.Name
		}
	})
	if emptyFlag != "" {
		return setupOptions{}, fmt.Errorf("--%s requires a value", emptyFlag)
	}
	return options, nil
}

// Internal entry points are installed by Cully; they are not user commands.
func runInternal(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("missing internal action")
	}
	switch args[0] {
	case "ui-serve":
		return cully.RunManagedUI(os.Stdout, args[1:])
	case "mcp-stdio":
		fs := flag.NewFlagSet("mcp-stdio", flag.ContinueOnError)
		db := fs.String("db", cully.MemoryDBPath(), "SQLite memory database")
		owner := fs.String("owner", os.Getenv("USER"), "owner of the stored memory")
		addr := fs.String("addr", "", "serve streamable HTTP on this address instead of stdio")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if len(fs.Args()) != 0 {
			return fmt.Errorf("mcp-stdio: unexpected arguments")
		}
		return app.Local(version, *db, *owner, *addr)
	case "eval":
		return cully.RunEval(os.Stdout, args[1:])
	case "workflow-init":
		return cully.RunWorkflowOnboarding(os.Stdin, os.Stdout, args[1:])
	case "terminal":
		return cully.RunTerminal(os.Stdin, os.Stdout, args[1:])
	case "hook-run":
		// cully _internal hook-run KIND --id ID -- ARG : run by a hook Cully added, never by hand.
		if len(args) != 6 || args[2] != "--id" || args[4] != "--" {
			return fmt.Errorf("hook-run is run by a hook Cully added")
		}
		if code := cully.RunHook(os.Stdin, os.Stdout, os.Stderr, args[1], args[5]); code != 0 {
			os.Exit(code)
		}
		return nil
	case "hook-check":
		// cully _internal hook-check stop --id ID -- CHECK : run by an added Stop hook, never by hand.
		if len(args) != 6 || args[1] != "stop" || args[2] != "--id" || args[4] != "--" {
			return fmt.Errorf("hook-check is run by a hook Cully added")
		}
		if code := cully.RunHookCheck(os.Stdin, os.Stderr, args[5]); code != 0 {
			os.Exit(code)
		}
		return nil
	case "usage":
		forward := ""
		if len(args) == 3 && args[1] == "--forward" {
			forward = args[2]
		} else if len(args) != 1 {
			return fmt.Errorf("internal usage accepts only --forward COMMAND")
		}
		cully.RunUsageFeed(os.Stdin, os.Stdout, forward)
	case "terminal-check-output":
		return cully.RunTerminalCheckOutput(os.Stdin, os.Stdout)
	case "analyze":
		cully.RunAnalyze(os.Stdin)
	case "cleanup":
		cully.RunCleanup(os.Stdin)
	case "continuity":
		if len(args) != 3 {
			return fmt.Errorf("internal continuity requires agent and event")
		}
		cully.RunContinuityHook(args[1], args[2], os.Stdin, os.Stdout)
	case "guard":
		if len(args) != 2 {
			return fmt.Errorf("internal guard requires an agent")
		}
		cully.RunGuardHook(args[1], os.Stdin, os.Stdout)
	case "codex-signal":
		cully.RunSignalHook(os.Stdin)
	case "pane-signal":
		if len(args) != 2 {
			return fmt.Errorf("internal pane-signal requires an agent")
		}
		cully.RunPaneSignalHook(args[1], os.Stdin)
	case "perm-mcp":
		if len(args) != 2 {
			return fmt.Errorf("internal perm-mcp requires a socket")
		}
		return cully.RunPermissionMCP(args[1])
	case "daemon":
		cully.RunDaemon()
	case "stop-daemon":
		return cully.StopDaemon()
	case "worker":
		if len(args) != 4 {
			return fmt.Errorf("internal worker requires signals, session and directory")
		}
		cully.RunWorker(args[1], args[2], args[3])
	case "self-hosted-credentials":
		return runSelfHostCredentials(args[1:])
	case "self-hosted-ports":
		return runSelfHostPorts(args[1:])
	default:
		return fmt.Errorf("unknown internal action %q", args[0])
	}
	return nil
}
