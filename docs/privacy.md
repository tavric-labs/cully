---
title: Privacy
description: Exactly what Cully records about your coding sessions, where it is stored and how to turn parts of it off.
---

# Privacy

Cully watches your coding sessions, so it is specific about what it keeps. Your conversations are not Cully's database.

```text
Agent conversation
       │
       │  hooks send one small event per tool call
       ▼
┌──────────────────────────────┐
│ Session journal (local)      │   when · agent · kind of tool
│                              │   passed or failed
│                              │   file path + operation
│                              │   program + subcommand
└──────────────────────────────┘

Never recorded:  prompts · file contents · diffs · command arguments
                 tool output · environment values · URLs · credentials
```

## The session journal

| Recorded | Example | Why |
| --- | --- | --- |
| Time and agent | `10:34`, Claude Code | Timeline and replay |
| Kind of tool | edit, check, search, memory call | Loop detection, status |
| Passed or failed | check failed | Verification and risk |
| Project-relative file path and operation | `internal/auth/resource.go`, edited | Replay and file activity. Taken from file tools only, never from shell text |
| Program and recognized CLI subcommand of a command | `go test`, `git commit` | Replay |
| A one-way hash of a normalized command | `3f9a1c07` | Spotting the same failing command repeated, without keeping the command |
| Fixed notes | a loop was detected | Timeline |

Paths outside the project are dropped, as are URLs and other schemes. Paths longer than 200 characters are dropped. Shell commands contribute a program and, when it matches a fixed list of CLI verbs, a subcommand. Free-form targets and script names are omitted.

**Not recorded:** prompts, file contents, diffs, command arguments, tool output, environment values, URLs, credentials and transcripts.

The journal is stored in your Cully directory on your machine, readable only by you, bounded in size per session, and pruned after 30 days or beyond the newest 40 sessions. It is never uploaded by Cully.

## Turn path and command recording off

```sh
export CULLY_JOURNAL_PATHS=0
```

With this set, the journal still records the kind of tool and whether it passed. Replay then shows activity without file names or commands, and says so.

## Self-hosted memory

In self mode, project memory is one SQLite file on your machine, `~/.cully/memory.db` (mode 0600). Nothing leaves it. Cully runs no embedding model: if your coding agent supplies an embedding with a note or a query, the vector is stored beside the note and used only for recall in that file. Deleting a record overwrites its freed pages (SQLite `secure_delete`) and truncates the write-ahead log. Cully keeps the newest 20 saved versions (revisions) of each record, so older edited text is dropped as new edits arrive; until then an edited-away version is still in the file. Free space is not returned to the file system until you run `VACUUM`. `secure_delete` covers the database file only. It cannot erase copies you or a backup tool made, blocks a journaling file system or an SSD has already remapped, or text that also sits in the files listed under [Other files in the Cully directory](#other-files-in-the-cully-directory). `cully uninstall --purge-data` deletes the file. The UI's saves to it (agents, task and session links) follow the same limits as hosted sync: settings and one-line summaries, never a transcript, a file's contents, an absolute path or a secret.

## Other files in the Cully directory

Two kinds of local file stay after a session ends. Both are outside the memory database and outside `secure_delete`.

- **Session `.log` files.** Each session has a `<session>.log` in the Cully directory (mode 0600). It holds timestamped advisor diagnostics and, at the end of a session, a debrief summary of that session's instruments. Cully removes the other per-session files (reports, snapshots, signals) when a session ends but keeps the `.log` as a durable record. Nothing prunes these files automatically today, and the Claude Code integration uninstall does not delete them. Delete them yourself if you want them gone.
- **`history.jsonl`.** One line per ended session with its time, a sanitized session ID, the working directory (an absolute path), cost, context use and error counts. It holds no prompts or output. Cully reads only the newest 1 MiB of it for the seven-day baseline, but does not prune the file; the Claude Code integration uninstall deletes it.

Pending: automatic retention and a narrower file mode for these two files are not part of Cully yet. This page describes current behavior and will change when they are.

## Session logs and history

Each session writes a log, `~/.cully/<session>.log`, with timestamps, the working directory and a short debrief. Each ended session also adds one line (time, session id, working directory, cost, context use and error counts) to `~/.cully/history.jsonl`. Both files are mode 0600 and hold no transcripts or file contents. Session logs not written to for 30 days are deleted when a session ends. `history.jsonl` keeps its newest 1000 lines once it passes 256 KiB. `cully uninstall --purge-data` removes every session log and `history.jsonl`.

## Project memory is separate

The journal is local and automatic. Project memory is different: your connected agent chooses what is worth keeping and saves a short summary through its own MCP connection. Hooks do not upload transcripts. See [memory](/memory) for what a saved note contains.

The local advisor does not hold your agent's OAuth credentials. Its worker may save a concise workflow observation or researched plan through the agent's authenticated `cully_optimization_save` tool. Stored evidence contains a summary, opaque session/window links and timestamps, not a transcript or tool payload. User decisions remain foreground-only. Deleting a pattern removes its observation records and queues removal of its semantic projection.

## Explicit team sharing

Workspace tasks, criteria, selected checkpoints, branch/artifact references and reported checks are visible to authorized project members. Separate workspace actions author this content; the journal and private memory are never imported automatically. Do not include transcripts or credentials. The same credential-pattern validation used for memory applies; it cannot guarantee arbitrary prose is safe to share.

Draft lessons are visible only to their author while that author retains project access. `learning_publish` shares the lesson with its project; `learning_edit` makes it private again, and `learning_unshare` or `learning_delete` removes it from shared lookup immediately. Dependent playbooks stop appearing. There are no shared semantic projections or managed lesson caches yet. Membership removal denies subsequent reads and writes; Cully cannot erase material already read or exported.

Audit events contain actor, action, target IDs and timestamp, without checkpoint or lesson text. Operators access them in the private database; they are not a coworker activity feed. Agent/session metadata is declared, with no inferred productivity scores or automatic journal uploads.

## UI task checkpoints

The browser UI snapshots a task's worktree at the start and after each turn so you can revert files. Snapshots are Git tree objects in a private shadow or task repository on your machine and are never uploaded. They include tracked and untracked files but skip ignored files and secret-like names: `.env`, `.env.*`, `*.pem`, `*.key`, `id_rsa*`, `id_ed25519*` and similar keys, `*token*`, `.netrc`, `.npmrc`, `.pypirc` and `credentials.json`. Revert never restores, overwrites or deletes those files, and never writes through a symlink that leaves the worktree. This is name-based, so a secret stored in an ordinary file name can still be snapshotted.

## Your workflow profile

The optional `dev-workflow-rules` skill is a private file under `~/.cully/skills/dev-workflow-rules/` that you write and edit yourself; Cully installs only a starter with hint comments. Cully sends at most 12 KiB of it, with likely credentials redacted, to your configured advisor model as background for local analysis: `SKILL.md` up to 10 KiB (cut at a line with a notice when longer) plus up to 2 KiB of the newest lines of `references/lessons.md` when that file exists. It is excluded from web-research prompts, is never saved to memory automatically, and grants no tool or infrastructure access. Hint comments are not sent, and likely credentials are redacted. Delete the file to remove it.

## Public advisor discovery

The periodic public scout receives only the active agent's name and the current date. Cully does not include the project, accepted task title, private memory, workflow profile or transcript in that prompt. The scout is instructed to use public web tools only. After private analysis, dated documentation, article and research-paper findings enter a private synthesis, which determines relevance to the current task; web content remains untrusted evidence. The local cooldown stores only a timestamp. The session report can retain relevant recommendations with their public source links, not fetched articles. Set `CULLY_DISCOVERY=off` to disable periodic discovery. See [the advisor](/advisor#discover-current-techniques) for cadence and limitations.

## Harness measurements

`cully harness` checks instruction and skill file names and selected agent configuration keys without printing their contents. It also streams recent local transcripts of the running agent (Claude Code or Codex) to count oversized tool output and actual subagent calls. The terminal’s Harness column does this automatically for up to 20 sessions from the exact project’s folder, over the last 30 days, refreshed every five minutes. The CLI defaults to 40 sessions per project; `--all` explicitly measures all project folders, optionally filtered with `--only`.

These measurements retain aggregate counts and token estimates, not transcript text, prompts, credentials or output. The background panel cache is in memory only. Nothing from these measurements is uploaded or saved to project memory automatically. Cursor transcripts are not measured; unsupported history formats are reported explicitly. See [the harness guide](/harness) for limitations.

The PreToolUse guard reads the size of a file the agent is about to read, never its contents, and compares a command's one-way signature with the session journal. It stores only empty marker files, so it does not repeat a note. It sends nothing off the machine.

## Cost reports, evaluation and mobile

`cully savings` reads local Claude Code or Codex transcripts for the selected agent and reports aggregate injection and exploration estimates. `cully impact` reads a private local event ledger and may use a transcript-derived comparison for an estimated memory benefit. `cully eval advisor` replays that same agent’s supported local history; its explicit `--live` option sends derived signal summaries through the configured agent/model and may use recall or targeted public research. The replay evaluator creates private temporary checkpoint files and removes them after evaluation. These tools do not retain or upload raw transcript text. See [token impact](/token-impact) for the separate cost and sample boundaries.

The [mobile Self preview](/mobile) retrieves bounded private personal notes through your signed-in MCP connection. Local tasks stay on the phone, downloaded models run locally, microphone capture is explicit and inference stops on backgrounding. It does not expose memory writes or Team actions. Device-specific credential handling and unverified preview behavior are documented in the mobile guide.

## Where file names can appear

- In `cully replay`, `cully timeline`, `cully handoff` and `cully rescue` output on your machine.
- In the advisor's prompt only as part of an evidence block you can read in the command's output. File contents are never sent.
- In a replay HTML file you generate. It contains paths and command names, no file contents. Treat it like a build log before you share it.
