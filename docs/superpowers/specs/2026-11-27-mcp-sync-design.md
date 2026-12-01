# Sync through the Cully MCP: design

Status: built. Applies to MCP mode only; local mode sends nothing.

## What syncs

Session records (title, one-sentence summary, task goal, harness, folder base name, repo remote without credentials, branch, times, counts), tasks with the refs of their sessions, agent definitions (name, role, instructions, tool groups, mode, schedule, folder base name and remote), the workflow rules text and the tool policy. Not synced: raw transcripts, files, absolute paths, agent notes and run history, secrets, and anything already handled elsewhere (notes, the memory summaries that `syncTasks` and `syncSessions` write).

Honest limit: a harness's own session file stays on the machine that made it. A session from another machine is a read-only record; it is continued by a handoff built from its stored summary, never resumed in place.

## Which MCP tools carry what

The server has no list-by-machine tool and `cully_log` is not idempotent (every call inserts a row). So:

- Session and task records: `cully_log`, `entry_type: decision`, one entry per batch. The first line is `cullysyncv1 {"k":"sessions","m":<machine id>,"n":<machine name>}`, then one JSON record per line (summary limit is 8000 characters, so about 12 records per batch). `decision` keeps the batches out of the `work` stream that recall and handoffs read. Pull pages with `cully_recent` (`entry_type: decision`, `until`, limit 5 because batches are large).
- Agents: the existing `cully_agent_save` and `cully_agents` (20 agents, 16 KB definition).
- Rules and policy: no tool is needed. Each is one typed `decision` entry (`cullysyncv1 {"k":"rules"...}`), the newest one wins. Rules over 7000 characters are not synced (stated in the page).
- Server work that would make this cheaper and cleaner: a `sync` entry type, an idempotency key on `cully_log`, and a bulk write. Not needed to ship.

## Identity

A record's ref is `ms-` plus 16 hex of sha256(harness, harness session id). Harness session ids are already globally unique, so two machines never collide and pushing twice never duplicates: the watermark (a local doc per ref with a fingerprint of the record) skips what the store already has, and pull dedupes by ref. The machine id is 16 random hex bytes created once and kept in the SQLite meta in `~/.cully`; the machine name defaults to the hostname and is editable. The hostname alone is never the identity.

## Cost

Today an MCP write from the page is a headless Claude (haiku) call allowed one tool. The repo has no direct MCP client: the probe only lists servers and the OAuth token belongs to the harness. Chosen approach: keep the verified relay (`uiVerifyToolCall` checks the one call and its exact arguments), but batch and budget it.

- Push: about 12 records per `cully_log` call. Incremental via the watermark. A manual run does at most 10 calls; the scheduler at most 3 calls every 30 minutes, only after the user has pressed a sync button once (consent), and never while new work is paused. Resumable: records are marked as each batch lands.
- Pull: `cully_agents` once, then `cully_recent` pages of 5 batches (about 60 records). The result is read from the tool result in the stream, not from the model's words. At most 8 calls per run, with a saved cursor.
- Estimate for 200 sessions: push is about 17 calls, roughly 8k input and 3k output tokens each, about 190k haiku tokens and 10 to 14 minutes in two or three runs of 10 calls. A new machine pulling the same 200 is about 5 calls, 60k tokens, 3 to 4 minutes. The page shows the estimate, the cap, and how many calls remain.

## Safety

Every outbound field goes through `cleanOut`; the whole argument string through `outboundOK`; folder names are `filepath.Base` only (the home folder becomes empty); remotes go through `uiCleanRemote` (host/owner/name, no credentials). Pulled records are data: clipped, control characters stripped, stored in their own SQLite namespace (`remotesession`), never executed. Restoring an agent creates a draft (`approved: false`) through `identityCreate`, which writes a ledger entry; rules and policy install only on an explicit approval, through the ledger, so each can be rolled back.
