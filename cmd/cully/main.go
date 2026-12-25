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
	"strconv"
	"strings"

	"github.com/mcp-runtime/cully/internal/app"
	"github.com/mcp-runtime/cully/internal/cully"
	"golang.org/x/term"
)

var version = "dev"

const help = `Cully — the harness runtime for coding agents and software projects.

Start here:
  cully ui                    Start the browser UI to manage projects, tasks and agents

Other commands:
  cully setup                 Set up agent integrations and services
  cully enable COMPONENT      Enable a previously skipped setup component
  cully run AGENT [ARGS...]    Run a coding agent in the terminal
  cully update                Update Cully
  cully uninstall             Remove managed Cully setup
  cully version               Show the installed version

Use the UI for everyday work. Run cully help --all for advanced commands
and options.
Docs: https://docs.cully.net
`

const allHelp = `Cully — the harness runtime for coding agents and software projects.

Usage:
  cully setup                            Guided setup in a terminal: agents, mode, workflow rules, suggestions
  cully setup --local [--agent AGENT]    One machine: install integrations and configure local stdio MCP
  cully setup ... [--no-interview] [--answers FILE] [--yes]
                                         Skip or script the workflow rules questions
  cully setup --all [--agent claude|codex|cursor|all] [--oauth]
                                         Start the full local stack, integrations and advisor
  cully setup [--agent AGENT] --mcp-url URL [--oauth]
                                         Use an existing server; set up integrations and advisor
  cully setup --terminal-only [--skip-terminal-test]
                                         Install zsh/Oh My Zsh, select a Nerd Font and verify the terminal
  cully setup --local --no-mcp [--agent AGENT] [--native-memory]
                                         Use local CLI memory without registering a Cully MCP
  cully setup --cursor-sandbox           Prepare a user-local Cursor AppArmor profile for administrator review
  cully enable agents|memory|native-memory|advisor [options]
                                         Enable skipped integrations, memory, or advisor; see cully enable --help
  cully terminal check|configure|shell|test|restore
                                         Inspect, repair, exercise or restore terminal preferences
  cully uninstall [--purge-data]           Stop local stack and remove managed agent setup
  cully uninstall [claude|codex|cursor|all] Remove one or all agent integrations
  cully update [--check] [--version TAG]   Update this machine's CLI and running advisor
  cully workflow [--skip]                Install starter dev-workflow skill
  cully harness [--cwd DIR]               Audit instructions, guardrails, memory, skills and hooks
  cully curator [--once]                  Keep sessions named and tasks titled in the background, with no browser open
  cully memory --help                   Read and manage local SQLite memory from the CLI
  cully memory backfill [--run] [--cap N] Capture memory from past analysed sessions (dry run unless --run)
  cully status [directory]                Show session and agent status
  cully rescue [--cwd DIR] [--agent claude|codex|cursor] [--no-ai]
                                          Diagnose a stuck session from recorded evidence
  cully suggestions [--request N]         Review suggested improvements; --request prints a setup request for your agent
  cully impact [--days N] [--log] [--explain]
                                          What Cully saved and cost; --explain shows how Net tokens are built
  cully eval [setup|harness|advisor|memory] Score Cully as an agent against planted ground truth; see docs/evals.md
  cully improve [--run] [--apply N] [--dismiss N]
                                          Review how Cully scored itself every 5 hours; approve changes that improve it
  cully embed [setup|status|calibrate]    Local embedding model for semantic duplicate checks (Local mode; falls back to word overlap until set up)
  cully jobs [list|show NAME|validate|run NAME]  Show, validate or run the scheduled jobs you list in ~/.cully/jobs.json (the daemon starts them)
  cully savings [--days N]                Measure token cost against exploration avoided, from transcripts
  cully task [NAME]                       Show or set the session task (--clear removes it)
  cully workspace --mcp-url URL --input FILE
                                         Team tasks, handoffs, review and shared lessons (OAuth)
  cully run [--sidebar] [--ui] [--mode subscription|api|login] [--token-file FILE] [--account N] AGENT [ARGS...]
                                         Run any coding agent in the Cully terminal; --ui also prints a browser UI link
  cully claude|codex|cursor [--ui] [ARGS...]
                                         Shortcuts for cully run claude, codex and cursor-agent
  cully timeline [--all] [--session ID] [--cwd DIR]
                                         Show what happened in a coding session
  cully replay [--session ID] [--cwd DIR] [--files] [--speed N|--instant] [--json] [--html [FILE]]
                                         Replay what the agent did: steps, files, commands, checks
  cully handoff [AGENT] [--print] [--cwd DIR]
                                         Hand the session to another coding agent
  cully ui [--addr HOST:PORT] [--repo DIR]... [--tokens FILE] [--max-agents N] [--tls-cert F --tls-key F]
                                         Browser UI: give a task, spawn agents, talk to them, plus the Cully dashboard
  cully ui url                           Print this repository's UI link, starting the UI in the background if needed
  cully ui status                        Print the URLs of running UI servers
  cully ui code                          Print the private browser sign-in code
  cully ui stack --help                  Manage the independent Docker UI and server
  cully apply <n> [--dry-run] [--yes] [--cwd DIR]
  cully mcp add --url URL [--agent claude|codex|cursor] [--oauth]
  cully version

Solo: session health, advice, replay, handoff and private memory.
Team: project tasks, ownership, checkpoints, review evidence and shared lessons.
Works around Claude Code, Codex, Cursor and other coding agents.
Docs: https://docs.cully.net
`

func printHelp(w io.Writer, args []string) error {
	content := help
	if len(args) == 1 && args[0] == "--all" {
		content = allHelp
	} else if len(args) != 0 {
		return fmt.Errorf("usage: cully help [--all]")
	}
	_, err := io.WriteString(w, content)
	return err
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		code, show := exitStatus(err)
		if show {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(code)
	}
}

// exitStatus maps a command error to a process exit code and whether to print
// it. A --help request is a success: the flag package already printed usage.
func exitStatus(err error) (code int, show bool) {
	var exit *cully.AgentExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), false
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0, false
	}
	return 1, true
}

// parseRunFlags consumes Cully's own leading flags so they never reach the
// agent binary. Only --sidebar and --ui are Cully's; everything from the agent
// name on passes through untouched.
func parseRunFlags(args []string) (sidebar, ui bool, rest []string) {
	o, rest, _ := parseRunOptions(args)
	return o.sidebar, o.ui, rest
}

type runOptions struct {
	sidebar, ui bool
	account     cully.RunAccount
}

// parseRunOptions is parseRunFlags plus the Claude account flags --mode,
// --token-file and --account, each also as --flag=value.
func parseRunOptions(args []string) (o runOptions, rest []string, err error) {
	for len(args) > 0 {
		name, value, hasValue := strings.Cut(args[0], "=")
		switch name {
		case "--sidebar":
			o.sidebar = true
		case "--ui":
			o.ui = true
		case "--mode", "--token-file", "--account":
			if !hasValue {
				if len(args) < 2 {
					return o, args, fmt.Errorf("%s needs a value", name)
				}
				value, args = args[1], args[1:]
			}
			switch name {
			case "--mode":
				o.account.Mode = value
			case "--token-file":
				o.account.TokenFile = value
			default:
				n, convErr := strconv.Atoi(value)
				if convErr != nil || n < 1 {
					return o, args, fmt.Errorf("--account needs a number from 1")
				}
				o.account.Account = n
			}
		default:
			return o, args, nil
		}
		args = args[1:]
	}
	return o, args, nil
}

func run(args []string) error {
	cully.UIVersion = version
	// Only foreground entry points may ask first-run questions; utility calls,
	// workers, redirected streams and native agent commands keep their IO.
	onboard := len(args) == 0
	if len(args) > 0 {
		switch args[0] {
		case "setup", "status":
			onboard = true
			for _, arg := range args[1:] {
				if arg == "--help" || arg == "-h" || arg == "--cursor-sandbox" {
					onboard = false
				}
			}
		}
	}
	cully.MigrateWorkflowSkill(os.Stderr) // dev-workflow-rules from an earlier release becomes dev-workflow
	if onboard {
		if err := cully.MaybeWorkflowOnboarding(os.Stdin, os.Stdout); err != nil {
			return err
		}
	}
	if len(args) == 0 {
		return printHelp(os.Stdout, nil)
	}
	switch args[0] {
	case "help", "--help", "-h":
		return printHelp(os.Stdout, args[1:])
	case "setup":
		return runSetup(args[1:])
	case "terminal":
		return cully.RunTerminal(os.Stdin, os.Stdout, args[1:])
	case "uninstall":
		return runUninstall(args[1:])
	case "update":
		return cully.RunUpdate(os.Stdout, version, args[1:])
	case "enable":
		return cully.RunEnable(os.Stdout, args[1:])
	case "harness":
		return cully.RunHarness(os.Stdout, args[1:])
	case "workflow":
		return cully.RunWorkflowOnboarding(os.Stdin, os.Stdout, args[1:])
	case "status":
		if len(args) > 2 {
			return fmt.Errorf("usage: cully status [directory]")
		}
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		if len(args) == 2 {
			if strings.HasPrefix(args[1], "-") {
				if args[1] == "-h" || args[1] == "--help" {
					fmt.Fprintln(os.Stdout, "usage: cully status [directory]")
					return flag.ErrHelp
				}
				return fmt.Errorf("status: unknown flag %s; usage: cully status [directory]", args[1])
			}
			cwd = args[1]
		}
		cully.RunStatus(os.Stdout, cwd)
	case "rescue":
		return cully.RunRescue(os.Stdout, args[1:])
	case "task":
		return cully.RunTask(os.Stdout, args[1:])
	case "workspace":
		return runWorkspace(args[1:])
	case "suggestions":
		return cully.RunSuggestions(os.Stdout, args[1:])
	case "eval":
		return cully.RunEval(os.Stdout, args[1:])
	case "improve":
		return cully.RunImprove(os.Stdout, os.Stdin, args[1:])
	case "embed":
		return cully.RunEmbed(os.Stdout, args[1:])
	case "voice":
		return cully.RunVoice(os.Stdout, args[1:])
	case "team":
		return cully.RunTeam(os.Stdin, os.Stdout, args[1:])
	case "jobs":
		return cully.RunJobs(os.Stdout, args[1:])
	case "impact":
		return cully.RunImpact(os.Stdout, args[1:])
	case "savings":
		return cully.RunSavings(os.Stdout, args[1:])
	case "run":
		o, rest, err := parseRunOptions(args[1:])
		if err != nil {
			return err
		}
		if len(rest) < 1 {
			return fmt.Errorf("usage: cully run [--sidebar] [--ui] [--mode subscription|api|login] [--token-file FILE] [--account N] AGENT [ARGS...]")
		}
		if err := cully.ApplyRunAccount(rest[0], o.account, os.Stderr); err != nil {
			return err
		}
		cully.MaybeAnnounceUI(o.ui, rest[0], rest[1:], os.Stdin, os.Stdout)
		return cully.RunAgentOptions(rest[0], rest[1:], os.Stdin, os.Stdout, os.Stderr, o.sidebar)
	case "claude", "codex", "cursor":
		o, rest, err := parseRunOptions(args[1:])
		if err != nil {
			return err
		}
		if err := cully.ApplyRunAccount(args[0], o.account, os.Stderr); err != nil {
			return err
		}
		cully.MaybeAnnounceUI(o.ui, args[0], rest, os.Stdin, os.Stdout)
		return cully.RunAgentOptions(args[0], rest, os.Stdin, os.Stdout, os.Stderr, o.sidebar)
	case "ui", "start":
		if len(args) > 1 && args[1] == "stack" {
			return runUIStack(args[2:])
		}
		return cully.RunUI(os.Stdout, args[1:])
	case "relay":
		return cully.RunRelay(os.Stdout, args[1:])
	case "curator":
		return cully.RunCurator(os.Stdout, args[1:])
	case "memory":
		return cully.RunMemory(os.Stdout, os.Stdin, args[1:])
	case "timeline":
		return cully.RunTimeline(os.Stdout, args[1:])
	case "replay":
		return cully.RunReplay(os.Stdout, args[1:])
	case "handoff":
		return cully.RunHandoff(args[1:], os.Stdin, os.Stdout)
	case "apply":
		n, yes, dryRun, cwd, err := parseApply(args[1:])
		if err != nil {
			return err
		}
		return cully.RunApply(n, cwd, yes, dryRun)
	case "version", "--version", "-v":
		fmt.Println("cully", version)
	case "mcp":
		if len(args) >= 2 && args[1] == "serve" {
			fs := flag.NewFlagSet("mcp serve", flag.ContinueOnError)
			db := fs.String("db", cully.MemoryDBPath(), "SQLite memory database")
			owner := fs.String("owner", os.Getenv("USER"), "owner of the stored memory")
			addr := fs.String("addr", "", "serve streamable HTTP on this address instead of stdio, for example 127.0.0.1:8080")
			upstream := fs.String("url", "", "forward to the Cully MCP server at this URL (the running UI's /mcp or a hosted deployment) instead of opening the database; the server then owns the data")
			tokenFile := fs.String("token-file", "", "file holding the sign-in code for --url (default: the CULLY_MCP_TOKEN environment variable)")
			if err := fs.Parse(args[2:]); err != nil {
				return err
			}
			if len(fs.Args()) != 0 {
				return fmt.Errorf("mcp serve: unexpected arguments")
			}
			if *upstream != "" {
				if *addr != "" {
					return fmt.Errorf("mcp serve: --url forwards over stdio; it cannot be combined with --addr")
				}
				token := strings.TrimSpace(os.Getenv("CULLY_MCP_TOKEN"))
				if *tokenFile != "" {
					b, err := os.ReadFile(*tokenFile)
					if err != nil {
						return fmt.Errorf("mcp serve: read token file: %w", err)
					}
					token = strings.TrimSpace(string(b))
				}
				return app.Proxy(version, *upstream, token)
			}
			// Stdio with no explicit database or owner: if a Cully UI is running, forward to its memory service so
			// only one process has memory.db open; otherwise open the file as before.
			explicit := false
			fs.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "db" || f.Name == "owner" })
			if *addr == "" && !explicit {
				if url, token, ok := cully.RunningUIMemory(); ok {
					return app.Proxy(version, url, token)
				}
			}
			return app.Local(version, *db, *owner, *addr)
		}
		if len(args) < 2 || args[1] != "add" {
			return fmt.Errorf("usage: cully mcp serve [--db PATH] [--owner NAME] [--addr HOST:PORT] | cully mcp serve --url URL [--token-file FILE] | cully mcp add --url URL [--agent claude|codex|cursor] [--oauth]")
		}
		fs := flag.NewFlagSet("mcp add", flag.ContinueOnError)
		agent := fs.String("agent", "", "coding agent; default: detect configured agents")
		endpoint := fs.String("url", "", "MCP URL of your deployment (required)")
		oauth := fs.Bool("oauth", false, "print sign-in instructions for an OAuth-protected server")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		if len(fs.Args()) != 0 {
			return fmt.Errorf("mcp add: unexpected arguments")
		}
		if *endpoint == "" {
			return fmt.Errorf("mcp add: --url is required")
		}
		return cully.AddMCP(os.Stdout, *agent, *endpoint, *oauth)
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
	if options.answers != "" {
		if err := cully.ValidateAnswersFile(options.answers); err != nil {
			return err
		}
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
	agent := fs.String("agent", "", "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if a := *agent; a != "" {
		if a != "claude" && a != "codex" && a != "cursor" && a != "all" {
			return fmt.Errorf("--agent must be claude, codex, cursor or all")
		}
		o.Install = func(endpoint string) error { return cully.InstallAgentsOnly(endpoint, a) }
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
	if options.terminalOnly || options.cursorSandboxOnly {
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
	if options.cursorSandboxOnly {
		return cully.SetupCursorSandbox(os.Stdout)
	}
	if options.terminalOnly {
		return cully.SetupTerminal(os.Stdin, os.Stdout, options.skipTerminalTest, options.terminal)
	}
	if options.local {
		var targets []string
		if options.target != "" {
			targets = append(targets, options.target)
		}
		if options.noMCP {
			if err := cully.InstallLocalMemoryCLI(options.nativeMemory, targets...); err != nil {
				return err
			}
			fmt.Println("Local CLI memory configured. Restart your coding agents and use cully memory --help.")
			return nil
		}
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("find the cully program to register its local MCP: %w", err)
		}
		fmt.Println("Local setup: installing the agent integrations and a stdio MCP (cully mcp serve) backed by a SQLite file; no servers are started")
		if options.nativeMemory != nil {
			if err := cully.SetNativeMemory(*options.nativeMemory); err != nil {
				return fmt.Errorf("record the native memory choice: %w", err)
			}
		}
		return cully.InstallMemoryMCP(cully.StdioEndpoint(exe), false, targets...)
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
	cursorSandboxOnly              bool
	terminal                       string
	auth                           mcpAuthOptions
	all, local, yes, noInterview   bool
	nativeMemory                   *bool
	noMCP                          bool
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
	fs.BoolVar(&options.cursorSandboxOnly, "cursor-sandbox", false, "prepare a user-local Cursor AppArmor profile; an administrator must review and load it")
	fs.BoolVar(&options.local, "local", false, "one machine: install the agent integrations and keep everything local: agents start `cully mcp serve` over stdio, memory in one SQLite file, no servers")
	fs.BoolVar(&options.noMCP, "no-mcp", false, "with --local: use direct SQLite memory commands instead of registering a Cully MCP")
	nativeMemory := fs.Bool("native-memory", false, "with --local: also tell sessions started without `cully run` to load and save memory")
	fs.BoolVar(&options.yes, "yes", false, "approve the proposed dev-workflow rules without asking")
	fs.BoolVar(&options.noInterview, "no-interview", false, "skip the dev-workflow rules questions")
	fs.StringVar(&options.answers, "answers", "", "answer the rules questions from a JSON file (question id to answer, null to skip) instead of asking")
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
	if flagSet(fs, "no-mcp") && (!options.local || options.oauth) {
		return setupOptions{}, fmt.Errorf("--no-mcp needs --local and cannot be combined with --oauth")
	}
	if flagSet(fs, "native-memory") && !options.local {
		return setupOptions{}, fmt.Errorf("--native-memory needs --local")
	}
	if options.terminalOnly && (*all || options.local || options.endpoint != "" || options.target != "" || options.oauth || options.auth.specified()) {
		return setupOptions{}, fmt.Errorf("--terminal-only cannot be combined with stack or agent setup options")
	}
	if options.cursorSandboxOnly && (*all || options.local || options.endpoint != "" || options.target != "" || options.oauth || options.auth.specified() || options.terminalOnly) {
		return setupOptions{}, fmt.Errorf("--cursor-sandbox cannot be combined with terminal, stack or agent setup options")
	}
	if !*all && options.endpoint == "" && !options.terminalOnly && !options.local && !options.cursorSandboxOnly {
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
		if f.Name == "native-memory" {
			options.nativeMemory = nativeMemory
		}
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

func flagSet(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) { found = found || f.Name == name })
	return found
}

func parseApply(args []string) (n int, yes, dryRun bool, cwd string, err error) {
	if len(args) == 0 {
		err = fmt.Errorf("usage: cully apply <n> [--dry-run] [--yes] [--cwd DIR]")
		return
	}
	if args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(os.Stdout, "usage: cully apply <n> [--dry-run] [--yes] [--cwd DIR]")
		err = flag.ErrHelp
		return
	}
	n, err = strconv.Atoi(args[0])
	if err != nil || n < 1 {
		err = fmt.Errorf("apply: suggestion number must be a positive integer")
		return
	}
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	fs.BoolVar(&yes, "yes", false, "apply without a prompt")
	fs.BoolVar(&dryRun, "dry-run", false, "show plan only")
	fs.StringVar(&cwd, "cwd", "", "project directory")
	err = fs.Parse(args[1:])
	if err == nil && len(fs.Args()) != 0 {
		err = fmt.Errorf("apply: unexpected arguments")
	}
	return
}

// Internal entry points are installed by Cully; they are not user commands.
func runInternal(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("missing internal action")
	}
	switch args[0] {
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
