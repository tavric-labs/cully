---
title: Connect an agent
description: Connect Claude Code, Codex or Cursor to Cully, then run any agent in the Cully terminal.
---

# Connect an agent

The [quickstart](/quickstart) starts Cully and connects your first agent. To connect another agent or use an existing Cully server, give that agent the MCP URL printed by setup.

<InstallCommand template="cully setup --agent {agent} --mcp-url http://127.0.0.1:8080/mcp" />

Pick your agent and use the URL printed by your server. Restart your agent after setup. In Codex, review and trust the Cully hooks in `/hooks` when prompted. For an OAuth-enabled HTTPS server, append `--oauth` and sign in using the steps below.

The browser UI (`cully ui`) is the main task workspace: a task can hold several sessions and switch between supported harnesses. Setup connects native agents to **memory and hooks**. For a native CLI session with Cully’s **health bar, advisor panel, loop detection, replay and handoff**, use the optional [Cully terminal](/terminal):

```sh
cully run claude
cully run codex
cully run cursor     # starts cursor-agent
cully run my-agent   # any other agent on your PATH
```

| Agent | Run it in the Cully terminal | OAuth sign-in, when enabled |
| --- | --- | --- |
| Claude Code | `cully run claude` | Use `/mcp`. |
| Codex | `cully run codex` | Run `codex mcp login cully`. |
| Cursor | `cully run cursor` (the `cursor-agent` CLI) | Use Cursor's MCP settings. |

### Choose the Claude account in the terminal

`cully run claude` takes the same account settings as the browser UI. Put these flags before the agent name; everything after it goes to the agent:

```sh
cully run --mode subscription --account 2 claude   # the second token in the file
cully run --mode subscription claude               # the next token in turn, each run
cully run --mode api claude                        # ANTHROPIC_API_KEY from the file or environment
cully run --mode login claude                      # Claude's own login
```

Tokens come from `~/.cully/tokens.env` (or `CULLY_UI_TOKENS_FILE`, or `--token-file FILE`), one `CLAUDE_CODE_OAUTH_TOKEN_<N>=...` line each; make one with `claude setup-token`. Cully names the account by number and never prints a token. Without these flags the agent keeps its own login. A terminal run does not switch account when one reaches its limit; exit and start the next. The flags apply to `claude` only.

The Cursor editor itself is not a terminal program, so the Cully terminal wraps the `cursor-agent` CLI. The editor can use its configured MCP tools and user command. Automatic terminal hooks activate only when the CLI runs through Cully; setup does not add runtime guidance to every native editor session.

Prefer the agent's plugin marketplace? See [install as a plugin](/plugins). Use one route per agent.

## Choose execution separately from installation

`cully setup --agent codex --local` selects the Codex integration to install. It does not select the global execution default. Choose **Setup → Preferences → Behaviour → Default harness** for new browser tasks, advisors and other background AI work. One task can override that choice. Native commands such as `cully run claude` explicitly select the foreground harness; an advisor can execute on the global default while its report remains attached to the originating session. Auto retains the previous automatic selection rules.

## What setup installs

All integrations live in the selected agent’s user configuration and work across local projects. Setup does not create project files. See [user-level paths](/installation#one-setup-across-projects).

| Agent | Installed by `cully setup --all` |
| --- | --- |
| Claude Code | Session and stop hooks, a [PreToolUse guard](/advisor#the-pretooluse-guard), an asynchronous tool-event hook for the terminal, a `/cully` command and the Cully skill. Hooks run only inside `cully run`. |
| Codex | A session-start hook, an asynchronous tool-event hook, a `/prompts:cully` prompt, and the skill. Cully writes nothing to `AGENTS.md`, and Codex's native footer settings stay yours. |
| Cursor | Continuity hooks, asynchronous shell, file-edit and MCP hooks for the terminal, a user-level `/cully` command and the skill. |

The tool-event hooks send one small event per tool call to the local [session journal](/privacy), and only while the agent runs inside the Cully terminal. They store no prompts, commands or tool output. See [privacy](/privacy).

If the server uses OAuth, add `--oauth` to setup and sign in as shown in the table.

## What differs by agent

Signals depend on what each agent exposes. Hooks run only inside `cully run`. See [current capabilities](/capabilities) for the full status list.

| Signal | Claude Code | Codex | Cursor CLI |
| --- | --- | --- | --- |
| Tool events | Hooks | Hooks | Shell, file-edit and MCP hooks |
| Command success or failure | Reported | Reported | Not reported, so a failed command is not marked failed and loop detection is weaker |
| Model, context, tokens, quota | Session-only status callback | Native footer | Model, and a labeled context sample at `preCompact`; no token totals or quota |
| Billable cost | Shown when reported | Not provided | Not provided |
| Historical transcript measurements (`cully harness`, `cully savings`) | Read | Read | Not read yet |

Loop, verification and risk values are rules over the local journal. They report what was observed, never a cause, and they cannot prove that a session is healthy: a missing signal means unknown.

## Claude Code

Run `cully setup --agent claude --mcp-url URL`, using the URL printed by your private stack or supplied by your team. Restart Claude Code, then start it with `cully run claude`. Analysis jobs use the shared background worker through the global default harness when one is selected, or the originating Claude CLI in Auto. The worker consults configured Cully memory read-only and can research a concrete tool or documentation gap. The foreground session owns durable handoff writes.

Cully installs no status line for Claude Code. Its own status line, settings and shortcuts are unchanged.

## Codex

Run `cully setup --agent codex --mcp-url URL`, then restart Codex and start it with `cully run codex`. Review Cully's hooks in `/hooks` when Codex asks you to trust them.

The terminal reads Codex's native footer from the rendered screen in memory, never a transcript, and shows its model, reasoning effort, context, tokens and quota in the Cully panel. Your Codex configuration file stays unchanged. Cost and cache usage are unavailable from Codex and are shown as such. Exiting the wrapper stops its Codex child. `cully run codex resume` restores a thread's saved metrics.

The Codex wrapper also dispatches bounded session signals to the shared worker. In Auto the analysis uses an ephemeral Codex process; an explicit global default selects its executor while preserving the Codex session’s report ownership. Its findings are combined with immediate context and tool warnings. Worker availability never replaces those local checks.

## Cursor

Run `cully setup --agent cursor --mcp-url URL`, then restart Cursor. Start the CLI agent with `cully run cursor`. With an OAuth server, sign in from Cursor's MCP settings. User-level hooks on your laptop do not run in Cursor cloud agents. Connected cloud agents can still use the Cully MCP tools.

Cursor's shell hook reports no exit code, so a failed Cursor command is not marked failed, and loop detection is weaker for Cursor. The continuity stop hook can dispatch coarse session metadata to the shared worker. In Auto it uses Cursor print/ask mode; an explicit global default selects the background executor. Cursor’s alternate `agent` executable is detected when `cursor-agent` is unavailable. It does not read transcripts. Cursor has no native model, context or rate-limit feed for the terminal panel, so those rows show unavailable instead of waiting for an agent signal that will not arrive. Use Cursor's own UI for model and context.

## Any other agent

`cully run NAME` starts any executable on your PATH in the same terminal. It gets the health bar, Git state and the advisor panel. It gets tool counts, loops, replay and handoff only if the agent can run Cully's hook, because those come from tool events.

## Running several agents in T3 Code

If you switch between agents, [T3 Code](/t3code) can start them from one window. Cully needs no extra setup there. See [Use Cully in T3 Code](/t3code).

## If you already installed the advisor

Use `cully mcp add --agent codex --url URL` to add only the MCP connection. Add `--oauth` when the server requires sign-in. If you installed Cully before the terminal hooks were available, rerun `cully setup --agent claude --all` (with your agent name; replace `--all` with `--mcp-url URL` if you use an existing server) to refresh the skill and hooks. Setup preserves unrelated agent configuration and does not replace a Cully connection that points at another URL. Run `cully status` to inspect the local integration.

Running `cully setup --all` starts the standard local memory stack and advisor, and installs integrations for detected agents. Use `--agent AGENT` to select one or `--agent all` for all supported agents. With `--mcp-url URL`, setup connects to that existing server and starts the local advisor without starting Docker services. Setup does not sign you into an OAuth server automatically. For server requirements, see [self-hosting](/hosting) and [team deployment](/team-deployment).

For detailed client configuration, see the [client reference](https://github.com/tavric-labs/cully/blob/main/clients/README.md).
