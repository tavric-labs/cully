<p align="center">
  <img src="assets/brand/cully-logo.png" alt="Cully" width="420">
</p>

# Cully

**A solo meta-harness for coding agents, tasks and private context.**

[Website](https://cully.net) · [Documentation](https://docs.cully.net)

Cully runs Claude Code, Codex, Cursor and other coding agents from one browser UI, keeping a task connected across sessions with session health, advisor guidance and private project memory. Each agent keeps its own reasoning and tools; Cully supplies the session around it. It also scores itself every five hours and proposes fixes, which it writes only after you approve them.

## Why Cully

Useful context should survive a session. Cully surfaces repeated failures and unchecked edits, and brings back saved decisions and next steps when you switch sessions or agents. See what happened, then continue with the context that matters.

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

## Solo today; Team only if the community needs it

Cully's product focus is the **solo meta-harness**. Team mode is a possible future product, conditional on real adoption and a clear community need for shared workflows. It has no promised launch date. Existing experimental CLI/MCP coordination APIs are documented for technical evaluation; they are not a commitment to launch Team mode. [Product direction](https://docs.cully.net/product-direction) explains the distinction. Private memory across your own machines remains a Solo use case.

## Privacy

The local journal records session metadata, not prompts, file contents or tool output. Historical measurement tools read local Claude transcripts without saving raw transcript text. Set `CULLY_JOURNAL_PATHS=0` to omit paths and command names from the journal. Read the [privacy guide](https://docs.cully.net/privacy) for storage and model boundaries.

## Mobile preview

[Cully Self](https://docs.cully.net/mobile) brings dated personal work briefs, local tasks and read-only questions to Android and iOS. Source builds are available; store distribution and device verification remain incomplete.

## Learn more

[Architecture](https://docs.cully.net/architecture) · [Self-hosting](https://docs.cully.net/hosting) · [Development](https://docs.cully.net/development) · [Product direction](https://docs.cully.net/product-direction)

Licensed under [Apache 2.0](LICENSE).
