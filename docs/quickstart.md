---
title: Quickstart
description: Set up Cully's solo task workspace, connect your coding agents and continue work across sessions.
---

# Quickstart

Cully is a solo meta-harness: one task can continue through several sessions across Claude Code, Codex and Cursor. The browser workspace keeps its goal, context, checks and handoffs together. Each agent keeps its own model and tools.

Start locally without Docker. Use a hosted MCP when you want private memory across your own machines; that deployment choice is separate from the conditional future [Team product](/product-direction).

## 1. Install Cully

Install on macOS or Linux, selecting an agent if you already use one: First install [Cosign](https://docs.sigstore.dev/cosign/system_config/installation/) to verify signed release downloads.

<InstallCommand />

The installer places one binary at `~/.local/bin/cully`, creates links in selected agent directories and adds the canonical directory to your shell's startup configuration. Open a new terminal, or refresh the current one:

```sh
export PATH="$HOME/.local/bin:$PATH"
hash -r
command -v cully
cully version
```

A bare install downloads the CLI; setup is the next step. Existing wrappers and unrelated agent settings are preserved. See [installation](/installation) for source builds, version pinning and platform requirements.

## 2. Set up Cully once for your user

For one machine, install the detected agents' integrations and local stdio memory, then open the browser:

```sh
cully setup --local
cully ui
```

This registers `cully mcp serve` in the agents and stores private memory in `~/.cully/memory.db`. It needs no Docker or deployed service. `--local` does not start the standalone advisor daemon or provision a native terminal. The browser runs its own task and background workflows. You can also begin with `cully ui` and choose local memory on its Setup page, or use bare interactive `cully setup` for the guided terminal wizard.

Setup is user-level and works across projects. It does not create project `.cully` folders. Restart native agents after registration; in Codex, review the installed hooks in `/hooks` when asked. If an agent already has a different `cully` MCP entry, review it explicitly before switching: setup reports the conflict and preserves it.

On the Setup page, check detected harnesses, review or skip the workflow-rules interview and inspect any proposed rules before approving them. In **Preferences → Behaviour → Default harness**, choose the executor for new tasks and background AI work. Individual tasks can choose another harness. See [setup paths and verification](/setup).

### Other memory choices

| Need | Setup |
| --- | --- |
| A Docker memory stack on this machine | Start Docker, then run `cully setup --all`. This starts PostgreSQL, Mem0, the data API, Cully MCP and the advisor, and connects detected agents. |
| An existing hosted memory service | Run `cully setup --agent codex --mcp-url https://mcp.example.com/mcp --oauth` with your agent and server URL. No local Docker stack is started. Sign in from the agent when prompted. |

For local interactive `--all` and hosted setup, Cully also provisions the backed-up zsh/Oh My Zsh and Nerd Font preset. Headless/SSH setup leaves desktop preferences alone. The optional [terminal wrapper](/terminal) has a separate live gesture/glyph check; run `cully setup --terminal-only` locally if you want that experience. A synthetic test cannot confirm your physical terminal renders the icons or delivers mouse gestures correctly.

## 3. Work on a real task

Open Cully from your project directory, or supply it explicitly:

```sh
cully ui --repo /path/to/project
```

Describe the outcome in **New task**, choose Edit or Plan only, and start it. Read its proposed tool requests before allowing them. Inspect the task's goal, changed files and checks; use checkpoints or the review view when appropriate. A task in a Git project normally works in its own branch/worktree; ordinary folders are supported too. See [your first browser task](/getting-started-ui) and the [UI guide](/ui).

For optional terminal work, run `cully run codex` (or `claude` / `cursor`). Native agent launches keep their normal behavior; automatic Cully terminal hooks and session guidance activate inside the wrapper.

## 4. Continue in a new session

A browser task can outlast a session. Reopen it from Tasks, continue where it stopped, or choose **Switch harness** to hand it to another installed agent. Cully preserves the task record and prepares the handoff; a fresh run keeps the same worktree and branch where available. Changing the global default affects future work, not a running task.

For private recall across native sessions, ask the connected agent to look up the task with `cully_context`, open a needed note with `cully_get` and save a concise outcome through `cully_log`. Ask which record supports its answer. A successful MCP result is evidence of a saved note; a reminder or a working daemon is not. If MCP is unavailable, the agent should report that the note was not saved.

Local mode supports recency and keyword recall, plus vector recall when the caller supplies embeddings. Hosted mode uses PostgreSQL source notes and Mem0 semantic indexing; a fresh note can appear in text search before semantic recall. Neither uploads a transcript. See [memory](/memory) and [memory store](/memory-store).

## How Cully keeps sessions focused

Cully combines private recall, session signals, an advisor and verification around the task. It can surface repeated failures, unchecked edits and useful next steps, and its checked-task recipes can request further work against your criteria. You still review permissions and decide whether the result satisfies the task. Advice and memory calls have costs; they are not a guarantee of lower billing or faster completion.

See [guardrails](/guardrails), [session optimization](/session-optimization) and [recipes](/ui#recipes) for the behavior and each agent's limits.

## 5. Check the local advisor

Use the browser's task health, advice and **Background work** page for browser tasks. In an observed terminal session:

```sh
cully status
cully suggestions
cully apply 1 --dry-run
```

The last command previews an existing numbered suggestion; use a number actually listed by `cully suggestions`. `cully status` distinguishes daemon health from available agent signals. `--all` and hosted setup start the standalone daemon; `--local` intentionally starts no service. A native agent that was never wrapped has no Cully terminal journal to inspect.

For in-session controls, Claude Code and Cursor use `/cully`; Codex uses `/prompts:cully`. See [advisor commands](/advisor#commands) and [agent integration](/agents).

## Check your setup and keep it current

```sh
cully harness         # read-only setup audit and supported history baseline
cully workflow        # inspect or install an optional private workflow profile
cully update --check  # check for a newer CLI without replacing it
```

Read [audit your harness](/harness) to interpret gaps. After setup, confirm a real Cully tool call succeeds from your selected agent; a configuration entry alone is not a connection test. A background signal test, OAuth sign-in and physical terminal exercise are separate checks.

`cully update` verifies and updates the local CLI and restarts a running advisor. Refresh integrations with your original setup options; memory services use their deployment procedure. `cully uninstall` removes managed integration and keeps notes by default. Data deletion is a separate explicit option. See [installation and updates](/installation) and [memory storage](/memory-store).
