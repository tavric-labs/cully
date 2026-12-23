---
title: Directory layout
description: What Cully saves, where, and how skills reach Claude Code, Codex and Cursor.
---

# Directory layout

Cully keeps all of its own data in `~/.cully/`, apart from your agents' configuration and from your repositories. Setup and uninstall never write into the project you run them from, so no project `.cully` folder is created.

## Two roots

| Root | Default | Override | Holds |
| --- | --- | --- | --- |
| Cully | `~/.cully/` | `CULLY_STATE_DIR` moves runtime state only | Everything Cully owns: state, logs, the UI database, memory, configuration, skills and backups |
| Agent configuration | `~/.claude`, `~/.codex`, `~/.cursor` | `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `CURSOR_CONFIG_DIR` | Hooks, commands, MCP registration and skills that each agent loads |

Earlier versions kept runtime state in `~/.claude/cully-logs/`. The first run of this version moves each entry into `~/.cully/` and never replaces a file already there; anything it cannot move stays in place. When a file was left in `~/.claude/cully-logs/` because `~/.cully/` already had one, the migration lists it in `~/.cully/MIGRATION-SKIPPED.txt`; Cully never merges two databases, so keep the copy you want in `~/.cully/` and move or delete the other. The directory is created with mode `0700`. A service such as the Docker or systemd UI sets `CULLY_STATE_DIR` (for example `~/.local/state/cully-ui`) so it does not share state with an agent profile. Use the same value for the service and for any command that reads its state.

## Runtime state in `~/.cully/`

| Path | What it saves |
| --- | --- |
| `cully.db` | Browser and task settings, proposals, history of changes (SQLite) |
| `memory.db` | Local-mode private memory records and vectors (`cully mcp serve --db` overrides it) |
| `journals/` | One journal per session: tool kind, pass or fail, relative path, program, one-way command hash. No prompts, file contents or output |
| `impact.jsonl`, `history.jsonl`, `eval-history.jsonl`, `applied-changes.jsonl` | Impact ledger, session history, self-evaluation results and applied changes |
| `session-index.json`, `improvements.json`, `team-budget.json` | Session index, saved improvements, teammate request budget |
| `cully-jobs/` | Advisor job queue |
| `team/`, `voice/`, `embed/` | Teammate definitions, text-to-speech engine, local embedding environment |
| `agents/` | Agent workspaces |
| `guard/`, `.sa-count-*`, `.continuity-*`, `.cully-*` | Per-session counters, guard state, daemon pid, lock and log, snapshots |
| `ui-token`, `ui.json`, `ui.log`, `ui-mcp.json`, `ui-server-*.json` | UI sign-in code, address, log and per-process records |

Task worktrees stay under `<claude config>/ui-worktrees/`. Everything in `~/.cully/` is private to your account. Transcripts and credentials are not copied into it.

## Configuration, skills and backups in `~/.cully/`

| Path | What it saves |
| --- | --- |
| `~/.cully/config.json` | Generated database passwords, service tokens and the single-user owner. Keep it private |
| `~/.cully/tokens.env` | Claude subscription tokens, one per line |
| `~/.cully/jobs.json`, `~/.cully/jobs/` | Scheduled jobs and their run records |
| `~/.cully/self-hosted/` | Docker stack files and `config/.env` |
| `~/.cully/skills/dev-workflow-rules/SKILL.md` | The single source of your workflow rules skill |
| `~/.cully/skills/projects/<name>_<id>/` | What Cully learns about one project, with `index.json` mapping repositories to ids. It is recognised by Git common directory and normalised remote, so all worktrees and clones share it |
| `~/.cully/backups/skills/<agent>/` | Copies of a real skill folder that setup replaced with a link |
| `~/.cully/terminal/` | Terminal and font settings backups |

## Where skills go

| Skill | Source | Installed to | Method |
| --- | --- | --- | --- |
| Workflow rules (`dev-workflow-rules`) | `~/.cully/skills/dev-workflow-rules/` | `<agent>/.cully-runtime/skills/dev-workflow-rules` | Symlink, shared by all agents; the `cully` skill tells the agent to read it |
| Cully, `cully-setup`, `cully-sessions` and the starter skills | Written once to `~/.cully/skills/<name>/SKILL.md` from the text embedded in the binary (canonical text in `skills/` in the repository), marked `<!-- cully:skill:managed -->` | `<agent>/.cully-runtime/skills/<name>/SKILL.md` | Symlink to the source; a plain copy where symlinks are unavailable |
| Your own skills | You | `<agent>/skills/<name>/` or a repository's `.claude/skills`, `.codex/skills`, `.cursor` folder | Untouched |

Runtime skills are linked into `.cully-runtime`, not the agent's native `skills` folder, so they load only in sessions started with `cully run` and native agent sessions stay unchanged. Setup replaces only what Cully wrote: a skill file or source you wrote or edited without the marker is left alone, and editing a skill through its link edits the shared source for every agent. Uninstall removes an agent's links when the source still matches the shipped text and leaves `~/.cully/skills` in place for other agents. Setups from earlier versions, which wrote plain copies, are converted to links on the next `cully setup`.

Cully reads, but never writes, project-level `.cully/skills/`, `.claude/skills`, `.codex/skills` and `.agents` folders when it lists what an agent can use.

## Linking a skill to every agent

`cully setup` creates the rules link for each agent it configures. To link your own skill by hand, keep one source and point each agent at it:

```sh
src=~/.cully/skills/my-skill          # contains SKILL.md
ln -s "$src" "${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills/my-skill"
ln -s "$src" "${CODEX_HOME:-$HOME/.codex}/skills/my-skill"
ln -s "$src" "${CURSOR_CONFIG_DIR:-$HOME/.cursor}/skills/my-skill"
```

Create each `skills` folder first with `mkdir -p`. A path that already exists is not overwritten by `ln -s`; move it aside first. If a filesystem cannot make symlinks, setup writes a copy with a `cully:linked-copy of` header naming the source. Edit the source, never the copy.

## Agent binaries

`~/.local/bin/cully` is the only binary. `~/.claude/bin/cully`, `~/.codex/bin/cully` and `~/.cursor/bin/cully` are symlinks to it. See [installer options](/installation#binary-location-and-path).
