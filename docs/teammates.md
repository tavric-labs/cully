---
title: "Teammates: read-only AI roles"
description: Role-based, read-only AI teammates that watch a session, speak rarely and can be discussed with by text or voice.
---

# Teammates: read-only AI roles

Teammates are advisory, read-only personas that you create with a responsibility. They run on the advisor worker harness Cully already uses (`claude` print mode, `codex exec`, `cursor-agent`), so there is no new model setup and no external multi-agent framework. This page is the design for [issue #129](https://github.com/tavric-labs/cully/issues/129). The [local advisor](/advisor) remains the single background reviewer; teammates split its concerns (review, security, docs, release) into named roles.

## Non-goals

- Teammates that edit files, install anything or act unattended.
- Embedding CrewAI, AutoGen or a similar multi-agent framework.
- Always-listening voice.
- Sending session content to outside speech services.
- Mobile or narrow-viewport layouts (the browser UI targets desktop).

## What is read-only

A teammate only receives text and returns text. It has no file, shell or network tools, never writes to the project and never starts work in the background. You carry out a decision through the foreground agent. The only things Cully writes are the user-level definition files, an optional owner-scoped memory note you request, and bounded counters for budgets.

## Definition format

Definitions are JSON, one file per teammate, stored under the user-level Cully directory (`cullyDir()/team`). Nothing is written to project directories, and setup never generates project `.cully` folders.

| Field | Meaning |
| --- | --- |
| `name` | Lowercase `@handle`, at most 24 characters. |
| `role` | Short role label, for example `release`. |
| `responsibility` | Your plain words, at most 500 characters. Sets scope. |
| `goal` | One-sentence goal derived from the responsibility. |
| `watches` | Subset of `task`, `edit`, `verify`, `stop`, `release`, `error`. |
| `memory` | `none` or `task` (see memory scoping). |
| `agent` | Optional worker adapter override. |
| `voice` | Optional voice name; empty means text only. |
| `paused` | Paused teammates never speak or spend budget. |
| `built_in` | Set for the starter roles `reviewer` and `security`. |
| `hour_limit` | Requests per rolling hour (default 4). |
| `cooldown_secs` | Minimum gap between requests (default 300). |
| `created`, `updated` | Timestamps. |

You give a name and a responsibility such as "own release notes and the changelog". Cully drafts the rest of the definition, shows it, and saves only after you review it. At most eight teammates exist. They can be added, paused, edited and removed at any time.

The responsibility sets scope: which events a teammate watches, when it speaks and which memory it can read. A question outside its scope gets a declined reply that names the teammate who owns it, when one is known.

## Triggers and watched events

A teammate is only considered for an event it lists in `watches`. The bounded signals are the same ones the advisor uses: the accepted task title (60 characters), edit and verify counts, stops, release activity and errors. Raw prompts and transcripts are never forwarded.

Before a request is made, the router checks: paused, watched event, changed signals (a teammate does not re-answer identical signals), cooldown, per-teammate hourly limit and the overall cap. A skipped teammate carries a reason in `skipped`; nothing is sent to the model.

## Chat flow

- **Direct:** `@release did we update the changelog?` goes to one teammate.
- **Discussion:** a question without a mention opens a short discussion. Each in-scope teammate answers once; out-of-scope teammates decline and point to the owner.
- Replies are capped at 1200 characters and show who said what. When replies take different positions, the discussion lists the disagreement with the names on each side, shown side by side instead of merged into one answer.
- Teammates see the accepted task title and bounded session signals, not raw prompts or transcripts. They do not receive your workflow profile (the advisor-only background context).

## Memory scoping

- `none` reads no memory, enforced in the adapter and not only in the prompt: Claude gets an empty MCP server set and no `mcp__cully__*` tools, and Codex runs with every configured MCP server disabled. Cursor print mode has no per-run MCP switch, so for Cursor `none` is a prompt-level guard only. `task` recalls through the owner-scoped `cully_context` for the accepted task only.
- Memory validation and authenticated owner scoping are shared with the other transports; a teammate cannot read another owner's records.
- Chat history is saved only when you ask, as one concise owner-scoped note. Transcripts are never saved.

## Budgets

- Per teammate: `hour_limit` requests per rolling hour and a `cooldown_secs` gap (defaults 4 and 5 minutes).
- Overall: 12 model requests per rolling hour across all teammates, on top of the per-teammate limits.
- Your own questions count against the same budgets, so a noisy session cannot exceed the cap. When a budget blocks a reply, the panel says which one.

## Voice

Text stays the source of truth; voice is opt-in per teammate or globally and off by default.

- Speech to text reuses faster-whisper, already used by the browser UI mic.
- Text to speech: Kokoro-82M (Apache-2.0) is the proposed default, installed only by an explicit setup step into Cully's own folder. `CULLY_TTS_CMD` plugs in any other local command, mirroring `CULLY_STT_CMD`.
- Piper is a lighter option, but its current repository is GPL-3.0-or-later. Confirm the license against the official repository before Cully bundles or links it; until then it is usable only as a user-supplied `CULLY_TTS_CMD`.
- macOS `say` can be an optional fallback. It is not open source.
- Each teammate can have its own voice. Spoken replies are one or two sentences; the detail stays in the panel.
- Push to talk only. Spoken output uses a queue and stops when you speak, so teammates do not talk over you or each other.
- Voice input is browser-only at first. With no engine available the panel shows a clear "voice unavailable" state and everything keeps working as text.

## Security model

- Definitions are user-level; nothing is written to a project.
- No session content leaves the machine except to the worker harness you already use.
- Errors report a category, never stderr.
- Credentials, transcripts and personal memory stay out of Git.

## REST and CLI surface

REST (local, authenticated like the other private data API routes): `/api/team` lists the roster, with create, update, pause, resume and delete on `/api/team/{name}`, a draft route that turns a responsibility into a reviewable definition, and chat and discussion routes for questions.

CLI:

```sh
cully team add NAME "responsibility in plain words"   # drafts, shows, asks before saving
cully team list
cully team edit NAME
cully team pause NAME
cully team resume NAME
cully team remove NAME
```

## Noise eval

`evalTeamNoise` (`internal/cully/team_eval.go`) replays a deterministic 40-event synthetic stream (edits, verifies, stops, errors and long runs of identical signals) against a roster of reviewer, security and a custom release teammate, using a fake runner that answers by rule instead of calling a model. It measures replies per teammate, how many triggers were suppressed as duplicates, and asserts that the total stays within the budgets. The test fails if identical signals produce any reply or the total exceeds the bound.

Recorded numbers:

```text
events=40 triggers=31 suppressed_duplicates=34 (52% of watcher/event pairs)
model_requests=11 declined=6 budget_skipped=20 replies=5 (release=1 reviewer=4)
replies_on_identical_signals=0 max_per_teammate=4
```

In this stream, 34 of 65 watcher/event pairs were suppressed because signals had not changed, identical repeated signals produced no replies, and the whole team spoke 5 times in 40 events (11 model requests; the hourly and cooldown budgets refused 20 further attempts).

This measures router and budget behavior only. It says nothing about the quality of real model replies.

## Verification status

Verified by automated tests: the noise eval above, plus Go formatting, vet and race tests for the team code.

Not verified yet:

- `memory: none` against real agents. Claude and Codex are restricted by command line and covered by tests of the generated arguments; Cursor can only be prompt-guarded, so a Cursor teammate with Cursor's own MCP config may still reach tools.
- The terminal panel through a PTY (wheel, divider, Unicode transport).
- A real microphone, push to talk and stop-on-speak with a physical device.
- Kokoro-82M, Piper and `CULLY_TTS_CMD` engines; they are untested in Cully and the licenses are to be confirmed against the official repositories.
- Real worker replies from `claude`, `codex` and `cursor-agent` as teammates.
- Browser checks of the panel controls on a physical desktop browser.
