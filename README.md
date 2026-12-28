<p align="center">
  <img src="assets/brand/cully-logo.png" alt="Cully" width="420">
</p>

# Cully

**Find what slows your agents down. Fix it.**

[Website](https://cully.net) · [Documentation](https://docs.cully.net)

Cully analyses your coding-agent sessions, shows where they loop, skip checks or stall, and suggests fixes you approve. It is also one browser workspace to run Claude Code, Codex and Cursor on your own machine.

## Session analysis

Turn it on and Cully reads your finished sessions:

- **What went wrong.** A health score, how the session ended, whether it drifted and what could go better.
- **What to change.** A suggested job, skill, MCP server, habit or eval, based on work you repeat or steps you skip.
- **Your call.** Nothing is created until you approve it.

Analysis is off by default. Claude does the reading, with secrets scrubbed and a daily token cap. See [session insights](https://docs.cully.net/ui#sessions-and-health).

## While you work

| Cully helps you | How |
| --- | --- |
| **Run any agent** | Start tasks in the browser and switch agents midway with a structured handoff. |
| **Check its work** | Review diffs against your "done when". Get warned about repeated failures and unchecked edits. Replay what happened. |
| **Keep what it learns** | Agents save short private notes on what they tried and what is next, and all of them can search those notes. |

Cully is not another coding agent. It is the layer around the ones you already use.

## Get started

Install on macOS or Linux: First install [Cosign](https://docs.sigstore.dev/cosign/system_config/installation/) to verify signed release downloads.

```sh
curl -fsSL https://cully.net/install.sh | sh -s -- --agent codex
```

Open a new terminal, then:

```sh
cully ui              # start the browser UI and finish setup there
```

Use the UI for everyday work: manage projects, give tasks and talk to your agents. `cully --help` shows the essentials; `cully help --all` lists advanced commands and options. The terminal wrapper (`cully run codex`) remains available as an advanced option; the browser UI is the supported way to work.

Setup is user-wide: run it once, then use Cully in any project. No project `.cully` folder is required. For setup in the terminal, use `cully setup --local` for local SQLite memory without Docker, `cully setup --all` for the Docker memory stack, or `cully setup --mcp-url URL` for an existing server. See the [quickstart](https://docs.cully.net/quickstart) for prerequisites and other agents.

## One machine or many?

One machine: self mode is enough (`cully setup --local`: a stdio MCP and one SQLite file, no Docker; `cully start` for the browser UI with the same service embedded; design in [Memory store](https://docs.cully.net/memory-store)). Many machines, VMs and a laptop: MCP mode (the MCP service, the Cully service, Postgres and Mem0) is the preferred way if you can deploy it, with one shared memory and semantic recall. See [One machine or many?](https://docs.cully.net/choose-a-mode) and [Set up Cully](https://docs.cully.net/setup): install, run `cully ui`, and finish setup in the UI or with `cully setup`.

Cully supports native terminals on macOS and Linux with **zsh + Oh My Zsh**. Setup installs the required shell and Nerd Font preset automatically, with backups. Use macOS Terminal, Ghostty, iTerm2, Kitty, WezTerm, Alacritty, Warp or a supported GNOME terminal on Linux. See [terminal setup](https://docs.cully.net/terminal#configure-and-verify-your-terminal).

## What you get

| Capability | What it helps with |
| --- | --- |
| [Live guidance](https://docs.cully.net/advisor) | Notice context pressure, repeated failures and edits awaiting checks. |
| [Terminal compatibility](https://docs.cully.net/terminal#configure-and-verify-your-terminal) | Install zsh/Oh My Zsh and a Nerd Font preset; verify icons, colors, wheel, divider and advisor behavior. |
| [Technique discovery](https://docs.cully.net/advisor#discover-current-techniques) | Hourly, bounded public research on current agent releases, workflows, skills and hooks, filtered against your task. Opt out with `CULLY_DISCOVERY=off`. |
| [Harness audit](https://docs.cully.net/harness) | Find setup gaps in instructions, permissions, memory, skills and hooks. |
| [Token impact](https://docs.cully.net/token-impact) | Inspect lookup overhead, oversized output and observational savings estimates. |
| [Replay and handoff](https://docs.cully.net/session-intelligence) | Review recorded steps, recover a stuck session and prepare the next agent. |
| [Project memory](https://docs.cully.net/memory) | Recall saved decisions, attempts, results and next steps through MCP and Mem0. |
| [Scheduled jobs](https://docs.cully.net/scheduled-jobs) | The Cully daemon starts a command you list in `~/.cully/jobs.json` once a day, with no launchd or cron entry; `cully jobs` shows and runs them |
| [Self-improvement](https://docs.cully.net/self-improvement) | Cully evaluates itself on a schedule, proposes fixes from failing checks, and applies one only when you approve it in `cully improve`. |
| [Evals](https://docs.cully.net/evals) | Score setup, harness, the improvement loop, task efficiency (verified, time, steps), advisor and memory against planted ground truth. |
| [Workflow profile](https://docs.cully.net/installation#optional-workflow-skill) | A starter skill with hint comments for your build, test and release habits; fill it in when you know more. |

```sh
cully status           # session health and pending checks
cully harness          # read-only setup audit and recent output baseline
cully replay           # recorded session activity
cully handoff --print  # a continuation summary
cully improve         # review what Cully suggests for itself
cully eval tasks       # task efficiency from your own sessions
cully impact --explain # how the net token figure is built
cully update --check   # check for a newer CLI
```

Signals depend on the agent's integrations. Token figures are estimates, not billing totals or proof of savings. See [current capabilities](https://docs.cully.net/capabilities).

## One task, several sessions

A task is the piece of work you want finished; a session is one agent's attempt to move it forward. A browser task can continue across multiple Claude Code, Codex and Cursor sessions. Cully keeps its goal, workspace, checks and handoff connected, while memory, the advisor and optional verification loops help you work through it. [Follow a task across sessions](https://docs.cully.net/tasks).

## Who it is for

One developer with several agents. That is the product today. Team mode is only a possibility, to be built if people adopt Cully and show a clear need; there is no launch date. Private memory across your own machines is part of solo use. See [product direction](https://docs.cully.net/product-direction).

## Privacy

The local journal records session metadata, not prompts, file contents or tool output. Historical measurement tools read local Claude transcripts without saving raw transcript text. Set `CULLY_JOURNAL_PATHS=0` to omit paths and command names from the journal. Read the [privacy guide](https://docs.cully.net/privacy) for storage and model boundaries.

## Mobile preview

[Cully Self](https://docs.cully.net/mobile) brings dated personal work briefs, local tasks and read-only questions to Android and iOS. Source builds are available; store distribution and device verification remain incomplete.

## Learn more

[Architecture](https://docs.cully.net/architecture) · [Self-hosting](https://docs.cully.net/hosting) · [Development](https://docs.cully.net/development) · [Product direction](https://docs.cully.net/product-direction)

Licensed under [Apache 2.0](LICENSE).
