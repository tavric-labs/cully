---
title: Set up Cully
description: Install Cully, start cully ui and finish setup from the browser or with cully setup.
---

# Set up Cully

Cully is a solo meta-harness around your coding agents. Setup connects memory, configures your agents and lets you review one shared workflow-rules skill. Start with the browser or the terminal wizard; both use the same mode and rules engine. Local memory, a Docker stack and a hosted MCP are deployment choices for your own work, not different Solo and Team products.

## Use local CLI memory without MCP

Where your organization permits local CLI tools, enable this mode for Claude
Code, Codex, and Cursor with the setup command below. Omit `--native-memory`
if you only want guidance in sessions started through `cully run`.

```bash
cully setup --local --no-mcp --agent all --native-memory
```

For an existing installation, run `cully enable memory --local --no-mcp --agent all`.
Existing memory stays in the same private SQLite database. Setup removes a
matching Cully stdio registration from each selected agent. If setup finds a
different Cully registration, review and remove it in the agent's settings
before retrying. Review project-level or plugin-provided registrations separately.

Restart the agents, then run `cully memory mode` to confirm it prints `cli`.
Use one JSON object on stdin for each memory operation. For example:

```bash
printf '%s\n' '{"query":"release checks","limit":3}' | cully memory context
printf '%s\n' '{"summary":"Verified release checklist","assistant":"codex"}' | cully memory log
```

`cully memory --help` lists commands for reading, editing, and deleting records,
linking accepted tasks, and inspecting local storage. The commands open SQLite
directly and work without a running server, network access, or a Cully sign-in.
This preference controls Cully's agent memory guidance. Existing browser UI
services, third-party MCP servers, and organization policies are managed
separately. Hosted memory and team workspace tools require their existing
connection. Run `cully setup --local` to switch back to local stdio MCP.


## 1. Install and start

Install the CLI as described in the [quickstart](/quickstart), then start the browser UI:

```sh
cully ui
```

If setup is not done yet, the UI sends you to its Setup page. Prefer the terminal? Run `cully setup` instead.

## 2. The Setup page

1. **Welcome and check.** Cully looks for the agents you have installed and for an existing configuration.
2. **Mode.** Choose self mode (one machine: a SQLite file, no servers) or hosted mode (many machines: the MCP service, the Cully service, Postgres and Mem0). See [One machine or many?](/choose-a-mode).
3. **Rules interview.** Cully asks a few questions about how you work. Answer or skip each one. Existing repository facts, rules and available session summaries can suggest answers. Model-backed analysis runs only when you request it.
4. **Review and approve.** Cully shows the workflow rules as a diff. It writes those rules only after approval. Saving a memory mode separately registers the chosen connection in detected agents; it does not start a Docker stack or change terminal preferences.
5. **Suggestions.** Cully shows your session count, time and token use, and suggests agents and background jobs you could add.
6. **Done.** Restart native coding agents to load changed MCP configuration and hooks. In **Preferences → Behaviour → Default harness**, choose the default for new browser tasks and background AI work. Tasks can override it; `--agent` during setup selects integrations to install, not this global execution default.

## 3. The terminal route

```sh
cully setup
```

On a terminal this runs an interactive wizard with the same steps. The existing flags still work: `--all` (local stack), `--mcp-url URL` (connect to a deployment), `--local` (self mode: registers `cully mcp serve` over stdio in each agent, with memory in `~/.claude/cully-logs/memory.db` (or `memory.db` under `CULLY_STATE_DIR` when it is set); no Docker, no servers) and `--yes` (apply without a prompt). `--no-interview` skips the rules questions, and `--answers FILE` takes the answers from a file. See [installer options](/installation) for the rest.

## Pick the setup path explicitly

| Need | Command | What it starts or changes |
| --- | --- | --- |
| Browser-first setup | `cully ui` | Starts the browser/task server with embedded local memory unless a hosted MCP URL was supplied. Finish the Setup page and choose a harness. |
| Guided terminal setup | `cully setup` | Requires interactive stdin and stdout; asks for local or hosted memory, registers the connection and installs detected agents' integrations, then offers workflow rules and suggestions. |
| One machine, no Docker | `cully setup --local` (add `--native-memory` so plain agent sessions use memory too) | Registers this Cully binary as `cully mcp serve` over stdio. It installs agent integrations but starts no daemon or service and does not provision the terminal. |
| Local Docker memory stack | `cully setup --all` | Starts the stack and advisor, connects detected agents and, in a local interactive terminal, provisions and checks shell/font settings. |
| Existing hosted memory | `cully setup --mcp-url https://mcp.example.com/mcp --oauth` | Connects agents, checks the endpoint and starts the local advisor; it deploys no remote services. Authentication is a separate step in the agent. |
| Terminal appearance only | `cully setup --terminal-only` | Configures the backed-up shell/font preset and runs the live exercise, without changing memory or agent integration. |

Use `--agent claude`, `codex`, `cursor` or `all` on explicit installation paths to choose integrations; omitting it detects installed agents. Bare `cully setup` without a terminal needs an explicit path such as `--local`. For a noninteractive rules interview, add `--answers FILE --yes` (JSON question IDs mapped to answers, with `null` to skip), or `--no-interview` to skip it. `--yes` approves the proposed rules; it does not grant remote access or bypass an agent's tool permissions.

Choosing local memory in the browser or bare wizard registers the same stdio connection as `cully setup --local`. An existing different `cully` MCP entry is preserved and reported as an error. Review and edit that entry explicitly before switching transports; setup does not silently replace it. Registrations that succeeded before another agent's error remain in place, so fix the reported configuration and rerun the same choice.

## Verify before your first task

Run `cully version`, restart the agent, and inspect its MCP list. For example, `cully codex mcp get cully` should show a stdio command ending in `mcp serve` for local memory, or your chosen URL for hosted memory. Open `cully ui` and check Setup, connected servers and the default harness. Ask a small read-only question in the agent to confirm a Cully MCP tool call succeeds; detecting a config file alone is not a live connection check.

Use `cully status` and `cully harness` for local diagnostics. A local setup that intentionally starts no daemon is not a failed stack installation. The standalone terminal advisor needs its daemon and real `cully run` signals; `cully setup --all` or the hosted setup path starts that daemon. Terminal glyphs, mouse gestures and external OAuth still need their own checks.

### Enable a skipped component

Use `cully enable` to add or repair a setup component without repeating the
workflow interview or changing unrelated setup choices:

```bash
cully enable agents --agent all
cully enable memory --agent all --mcp-url https://mcp.example.com/mcp --oauth
# Choose local memory instead of hosted memory when that is your intended mode:
cully enable memory --agent all --local
cully enable native-memory --agent all
cully enable advisor
```

`agents` repairs Cully skills and hooks for Claude, Codex and Cursor while
preserving MCP connection choices. `memory` requires an explicit hosted URL or
`--local` and refuses to replace a conflicting connection. It starts no memory
server or Docker stack. `native-memory` opts into memory guidance for sessions
started without `cully run`, preserving their existing MCP connections; other
hooks still require the wrapper. `advisor` starts or checks only the daemon.
Omitting `--agent` detects installed agents; `--agent all` explicitly installs
the integrations for all three.

Interactive and headless coding invocations through `cully run` activate the
session hooks, including `claude --print`, `cursor-agent --print` and `codex
exec`. Utilities such as model lists, login and MCP configuration retain their
native behavior. The agent receives the Cully skill path and instructions to
recall context before substantive work and save one concise outcome. These are
agent instructions, not a guarantee that an agent made a successful tool call.

Restart each affected agent, complete its Cully MCP authentication if needed,
then verify a real recall and save through that agent. Neither the enable
command nor the presence of a config file proves an authenticated connection.
Never copy OAuth credentials between agents to bypass sign-in.

## Cursor sandbox on Linux VMs

Cursor browser edit tasks run with its sandbox enabled. On Linux hosts where AppArmor restricts unprivileged user namespaces, setup reports when no matching Cully AppArmor profile was found. This is separate from signing in to the Cully MCP server.

```sh
cully setup --cursor-sandbox
```

This prepares a profile in `~/.local/share/cully/apparmor/` for the installed Cursor sandbox helper, including installations outside `/home`. It does not change agent configuration, memory mode, terminal preferences, kernel settings or loaded policy. Review the profile and have an administrator run the printed validation, backed-up installation and load commands. AppArmor 4 and its parser are required. A user-local installation cannot load kernel policy.

The profile applies only to the current helper path. Regenerate and reload it if a Cursor update moves that helper. A profile file on disk does not prove the kernel loaded it; verify by starting a fresh Cursor task. Keep global namespace restrictions enabled. See [Ubuntu's explanation of restricted user namespaces](https://documentation.ubuntu.com/release-notes/24.04/).

For MCP tools that report an authentication failure, sign in separately with `cully cursor mcp login cully`.

## What each mode registers

| Mode | Command | Entry written in each agent's config |
| --- | --- | --- |
| Self | `cully setup --local` | `command = <path to cully>`, `args = ["mcp", "serve"]` (stdio). The agent starts it when it needs it. |
| Self, with a local stack | `cully setup --all` | `url` of the Docker stack's MCP |
| Hosted | `cully setup --mcp-url URL` | `url` of your deployment (OAuth if it asks for it) |

Setup preserves unrelated agent settings and refuses to overwrite a different `cully` entry. Repeating the same successful registration is idempotent. `cully uninstall` removes only the entry it created; `cully uninstall --purge-data` also deletes `memory.db` (with its `-wal`, `-shm` and `-journal` files) and `~/.cully/self-hosted`. It leaves `cully.db` (browser UI settings, tasks and capture marks) and the rest of the state directory in place. Run `cully start` afterwards for the browser UI; in self mode it embeds the same service. The design is in [Memory store](/memory-store).

## Where things live

The rules skill has a single source, `~/.cully/skills/dev-workflow/SKILL.md`. Setup links it into the skills folder of each harness you use: `~/.claude/skills`, `~/.codex/skills` and Cursor's skills folder. Edit the one file and every harness sees the change.

## Approval and rollback

Workflow-rule proposals and suggested agents/jobs require their own approval. The browser records supported changes in the [history of changes](/ui#history-of-changes), where a reversible entry can be rolled back. This is separate from explicit installation: setup can write agent MCP/hooks configuration when you choose that path, and terminal configuration uses its own backups and restore commands. Do not assume the browser ledger rolls back a Docker deployment, MCP registration or login-shell change.

## What the session analysis uses

The analysis uses counts, hours and tokens, and session titles. No transcripts leave your machine. See [privacy](/privacy).

## Suggestions need history

Suggestions of agents and background jobs need at least 20 analysed sessions. With fewer, Setup skips them and says so. See [agents](/agents) and [scheduled jobs](/scheduled-jobs).

## Setting up a new machine

In MCP mode a machine you have not used before can pick up where your other machines left off. Connect the MCP, open Setup, and use the step "Sync from your Cully memory" (also a Sync card on the Dashboard). This machine gets a random id, kept in `~/.cully`, and a name you can edit (the hostname by default). The id, not the name, tells machines apart.

What syncs:

- Session records: title, a one-sentence summary, harness, folder name (the last part of the path only), repo remote (host/owner/name, no credentials), branch, task goal, times and counts. Tasks go with the records of their sessions.
- Agent definitions: name, role, instructions, tool groups, mode, schedule, folder name and remote.
- Your workflow rules text and your tool policy (rules longer than 7000 characters are not synced).

What does not sync: transcripts, files, absolute paths, agent notes and run history, secrets. A session's own file stays on the machine that made it, so a past session from another machine is continued from its stored summary ("Continue here" starts a new task in a folder you choose), not resumed in place. Sessions that are not summarised yet wait until they are.

"Bring them here" reads your memory and keeps the other machines' sessions in a separate, read-only list (the Sessions page has a filter: all, this machine, other machines; you search them there. They are not put into a task's automatic recall, because text written on another machine should not reach a model without a person reading it first). Found agents open the review form, or "Restore as draft": a restored agent is a draft and nothing runs until you approve it. Rules show the before and after and are written only when you approve. Your tool policy is approved separately and only ever gets stricter (block rules are added and risky-command questions are turned on; nothing is loosened). "Continue here" shows you the first message before the task starts, with what the other machine wrote fenced as untrusted notes; the change is in the ledger and can be rolled back. "Share this machine's sessions" sends this machine's new records. Both are incremental, resumable and capped at 10 calls per run, because each call is a short model call that costs tokens; the page shows the estimate (about 17 calls and ten minutes for 200 sessions). After your first press, Cully shares new sessions on its own, at most every 30 minutes, and never while new work is paused. In local mode none of this runs and nothing leaves the machine.
