---
title: Use Cully memory
description: Private work notes and session links for Solo and individual contributors.
---

# Use Cully memory

Working on one machine, or on many? [One machine or many?](/choose-a-mode) compares local mode and MCP mode, and [Set up Cully](/setup) walks through setup.

Solo keeps records for one local owner. IC (individual contributor) lets people within a company or team use the same Cully, PostgreSQL, Mem0 and embedding services, with private records for each signed-in contributor. Shared infrastructure does not share notes. Existing [Team workflows](/team-workflows) use separate authorized project records; they never publish private notes automatically.

Start with `cully setup --all` for a local owner, or `cully setup --mcp-url URL` for an existing deployment. Setup detects an OAuth challenge and directs you to sign in; contributors do not need to select IC. The server infers IC from OAuth and assigns each request's owner from verified sign-in. Solo and IC describe how the deployment is used; there is no mode flag. To enable sign-in on a new shared deployment, use `cully setup --all --oauth`; see [authentication](/oauth) for provider configuration.

## Save useful facts

`cully_log` requires only `summary` and `assistant`. Optional content includes `approach`, `outcome`, `issue`, `learning` and `next_steps`. Save the task, what was tried, the result, any blocker and a useful next action. Text fields allow up to 8,000 characters. Keep credentials and transcripts out of notes.

Use the exact `session_ref` and `agent_session_id` supplied by the installed hook when available. The opaque reference groups related notes; the native ID lets you reopen the agent conversation, for example with `codex resume ID`. Both remain private. `cully_session` accepts these IDs, an optional branch and a short task name. Repeating the task name keeps or relinks one task record; omitting it preserves the current link and `clear_task` unlinks it without deleting the record.

There are no project, repository URL, section, category, theme or tag fields in private memory. Cully does not guess them from `.git`, a submodule, a folder or a company name. Search by the task's words, session reference or time instead. Measured tool activity and counters belong to the local harness journal; a saved summary is not a measurement.

Ownership is assigned by the server: a fixed configured owner in Solo, or the verified OAuth subject in IC. Public tool inputs cannot supply an owner. Every source read/write, session and projection job is owner-scoped. Mem0 uses a hashed owner namespace, and candidate results are checked against live records belonging to that owner before being returned.

## Find and change notes

The self-hosted service (`cully mcp serve`) offers the same tools over SQLite; see [Memory store](/memory-store).

| Tool | Purpose |
| --- | --- |
| `cully_log` | Save a structured private note. |
| `cully_context` | Get three concise previews by default, at most five. |
| `cully_search` | Search source text (PostgreSQL full-text; in Local mode also ranked by meaning when a model is set up, see below). |
| `cully_recall` | Recall semantic candidates through Mem0, verified against source records. |
| `cully_recent` | List recent owned records. |
| `cully_get` | Read an owned note by ID. |
| `cully_update` | Change supplied content fields; empty optional text clears a field. |
| `cully_delete` | Delete an owned note and queue removal of its semantic projection. |
| `cully_session` | Link a session to a task or explicitly clear that link. |
| `cully_tasks` | List accepted tasks, newest first. A task spans many sessions. |
| `cully_session_get` | Read an owned session and its current task. |
| `cully_sessions` | List private sessions by reference in pages of 50. |
| `cully_capture` | Save or update one record by its stable key (`session/<id>`, `task/<id>`, `agent/<id>`). An unchanged fingerprint writes nothing; a locked or hand-edited record is never overwritten. Cully's own workers use it. |
| `cully_schema` | List the allowed entry types, kinds, statuses and sources, and what this backend supports. |
| `cully_verify` | Check local records, full-text rows, vectors and embedding provenance. PostgreSQL checks for missing current revisions of versioned records. |
| `cully_stats` | Count records by kind and status, sessions and agents. SQLite also reports vector counts and the embedding model. |
| `cully_logs` | Read recent local UI server log lines and worker runs, optionally for one boot id; read-only. Local mode only. |
| `cully_browse` | Page through your records with the Memory page's filters (at most 50 whole records a page). Read-only. |
| `cully_revisions` | List saved versions of one record. Read-only. |
| `cully_ui_read` | Read encrypted UI rows for the authenticated owner through OAuth. |
| `cully_ui_write` | Write or remove encrypted UI rows for the authenticated owner through OAuth. |
| `cully_ui_review` | Pin or unpin one record, or forget a session or project on explicit request. Requires OAuth write access. |
| `cully_optimization_save` | Save idempotent workflow evidence and an optional reviewable plan. |
| `cully_optimizations` | Recall private patterns/plans with text, semantic or recent lookup. |
| `cully_optimization_decide` | Record a versioned, explicit user decision about a plan. |

Start substantive work with `cully_context` and a focused query. Use semantic mode if text lookup misses, then fetch only needed details with `cully_get`. Save one concise note before finishing. If MCP is unavailable, continue the task and report that the note was not saved.

Search and recall require query text and accept an optional `session_ref`, entry type and `since`. Recent records also accept `until`; time windows are inclusive at `since` and exclusive at `until`. Limits are capped at 50. `cully_context` accepts text, semantic or recent mode, with time windows in recent mode. Times use RFC3339; omitted `occurred_at` uses the current time. Stored instants use PostgreSQL `timestamptz`, returned in Asia/Kolkata (`+05:30`).

Entry types are `work`, `issue`, `learning` and `decision`; `work` is the default. `task` records are created only by `cully_session`; `optimization` records only by `cully_optimization_save`. Use the optimization tools to change a pattern rather than `cully_update`. Missing or differently owned IDs return no entry, and deletion reports whether an owned record was removed. Read tools require `tools:read`; mutations require `tools:write` in IC.

## Filter, limit and preview writes

All of these are optional; callers that omit them behave as before.

- **Filters.** `cully_search`, `cully_recall`, `cully_recent` and `cully_context` accept `kind`, `area`, `project` and `status`. They combine with AND. `kind` and `status` must be one of the allowed values (an invalid one returns an error listing them; `cully_schema` shows the lists). SQLite and PostgreSQL filter in the query; hosted semantic recall filters the live source records after Mem0 returns its matches, and Mem0 metadata is not extended. A filtered recall may therefore return fewer than `limit` records.
- **`max_tokens`.** Caps the text returned (about four characters per token, 0 to 100000). Whole records are kept while they fit; the first is shortened if it alone is too long, and the result says `truncated` (`cully_context` also sets `has_more`).
- **Telling records apart.** Search results carry `kind`, `key`, `status`, `rev`, `updated_at` and `confidence`; `cully_context` notes carry `kind`, `key`, `status`, `rev`, `updated` and `confidence`.
- **`dry_run`.** `cully_log` and `cully_capture` accept `dry_run: true`. The input is validated and the result reports `outcome` without writing anything: `created`, `updated`, `unchanged` or `locked` (capture rules for an existing key), or `duplicate-candidate` when a new record would repeat the text of an active record (or, for `cully_log`, reuse a taken key). The matching record is returned in `entry`. A hosted server too old to know `dry_run` is reported as an error because it may have written the record.

## Hybrid search in Local mode

In Local mode (the SQLite store), `cully_search` and `cully_recall` rank by keywords and by meaning together when they can, and say which found each result.

- **How.** The keyword ranking (FTS5 BM25) and the meaning ranking (nearest vectors) each give up to 50 candidates. They are merged by reciprocal rank fusion with k=60: a record scores the sum of `1/(60 + rank)` over the rankings it appears in, so one that both rankings like beats one that only one likes, and neither side's raw scores are compared. The usual filters (`kind`, `area`, `project`, `status`, `session_ref`, `entry_type`, `since`) are applied inside each side's search, so a narrow filter finds its matches however far they are from the query (when more than 5,000 records pass a filter, the meaning side examines the 4,096 nearest and filters those, which is safe because so many pass). Then the best `limit` are returned, then `max_tokens` is applied.
- **When the meaning side is used.** Only when the query has a vector from the model that made the stored ones: either the caller sent an `embedding`, or the Cully UI is running with its local model set up (`cully embed setup`) and embeds the query itself within three seconds. With no model, no vectors yet, another model's vectors, a model error or a timeout, the search is the keyword search it always was.
- **Exact strings.** A quoted or backticked span is searched as an exact phrase (its words adjacent and in order) and the query skips the meaning side. A token that looks like an identifier, error code, path, flag or number (`SQLITE_BUSY`, `internal/cully/app.js`, `E1234`) also adds its words as a phrase, and a query containing one gives the meaning side a weight of 0.5 against 1 for keywords (a bare four-digit number such as a year does not count). The weights are untested guesses, not tuned values.
- **`match` on each result.** `lexical`, `semantic` or `both`. Existing fields are unchanged and every parameter is optional. A `semantic` result found no keyword in common with the query, so it may be only loosely related: judge it by its text. Meaning-only candidates have no minimum similarity.
- **Not covered.** Hosted (MCP mode) retrieval is unchanged: PostgreSQL text search and Mem0 recall. There is no reranker yet. A cross-encoder reranker gave the largest further gain in the research this follows, but it should be added only after the fused ranking has been measured on real records, so it is the next step, not part of this.
- **Quality.** The built-in evaluation (`go test ./internal/store/sqlite -run HybridEvaluation -v`) uses 40 records, 20 labelled queries and a fake hashed bag-of-words embedder, and reports recall@5 and MRR for keywords only, meaning only and hybrid. The fake knows no synonyms, so the numbers check the plumbing; they say nothing about how a real model performs, which has not been measured.

## Automatic capture

Cully records what it learns itself, with no action from you. Its background worker (**Save to Cully memory**) captures three kinds of item by a stable key, so each item has one record that is updated in place:

| Key | What it holds |
| --- | --- |
| `session/<id>` | The analysis of a session: its goal, how it ended, what went wrong and the lesson. Never the conversation. |
| `task/<id>` | A finished task: its name, how it ended and what each session did. |
| `agent/<id>` | An agent you keep: its name, role and the folder name it works in. An archived agent is kept and says so. |

An unchanged source writes nothing, and a record you locked or edited by hand is never overwritten. Text is stripped of keys and tokens before it is captured. In Local mode capture writes through the embedded service and costs no tokens; hosted, each record goes through the Cully MCP with one short Claude call. If the hosted server is older than the schema (it has no `cully_capture` tool), Cully logs it, keeps saving the earlier plain notes and asks again after an hour.

**Setup, Your mode, Memory capture** turns capture on or pauses it, and lists folders that never capture (their subfolders too). It is on by default. The setting lives in `cully.db`, not in memory.

## Backfill from past sessions

Capture only sees sessions as they are analysed from now on. To bring in the sessions Cully analysed before that, run a backfill from **Setup, Your mode, Backfill memory from past sessions** or from the terminal:

```
cully memory backfill                 # dry run: counts, estimated tokens, what would be created or updated
cully memory backfill --run --cap 200000
```

A backfill is a dry run first. It counts the analysed sessions, estimates the tokens and lists what would be created, updated or left unchanged, and writes nothing. A run then goes newest session first, so recent work is captured before old work. It has no token cap unless you set one (the optional cap field, or `--cap` in the terminal): in Local mode it goes on until every record is in, and when memory is hosted it goes on until every Claude account is out of budget, then stops with a message and the time the first account comes back. Run it again after that and it continues where it stopped. It reads the analysis already stored in `cully.db` and never analyses a session itself, so it makes no new model call to read one; in Local mode the embedded service writes with no model call (the estimate counts the text written), and hosted each record is one short model call, which the estimate includes. It goes through the same path as automatic capture: text is redacted first, the capture pause and the folders left out are honoured, and each session goes in by its key `session/<id>`, so a record is updated in place and an unchanged one is skipped. That makes it resumable and safe to repeat: stop it at any time (Stop, or Ctrl+C in the terminal) and run it again to continue. Progress shows live on the page. The estimate is a guide, not a bill; the dry run lists records one by one so you can see what would be saved first.

## Copy memory between modes

Switching between Local and MCP mode does not move your records. **Setup, Your mode, Copy memory between modes** copies them across, in either direction, only after you preview it and confirm. Open it from a Cully started against your server (`cully ui --mcp-url URL`); from a Local-mode page it explains the steps instead, because the server is not reachable from there. Each record is captured by its key, so copying twice never makes a second record; a record with no key gets `legacy/` plus a hash of its text; a record that is locked or hand-edited on the other side is left alone; task and optimisation records are not copied; nothing is deleted on either side. Text still goes through the secret check, and the copy has the same token cap and Stop button. Reading from the server costs a few short model calls; writing to it costs one per record. The server is read newest first in pages of fifty by time, so more than fifty records made in the very same second cannot all be reached.

## Upgrade the private schema

The hosted service requires schema version 14 (`cully-data migrate` applies every step in order). Version 11 adds named agents. Version 12 adds entry quality fields (stable capture key, kind, area, project, status, provenance, revision counter and lock) with constraints added as not validated, and version 13 validates those constraints once version 12 releases its table lock. Version 14 adds opaque, client-encrypted browser UI state rows, private to each owner. Back up the database before migrating; normal startup refuses an older schema. The steps below describe what the earlier versions changed.

Schema version 8 removes the obsolete classification columns and `cully_projects` tool, while preserving note IDs, authenticated owners, content, timestamps and session/task links. It adds a native agent session ID to session records. Back up the database, stop old data-service writers, run the new `cully-data migrate`, then start matching data/MCP versions and refresh agent integrations with `cully setup` using your existing options. Old clients that send removed fields must be refreshed. Migration is explicit; normal startup refuses an outdated database.

The migration queues a rebuild of each owner's Mem0 metadata. PostgreSQL text lookup remains available while the worker catches up; semantic recall may lag. Mem0 owns embeddings, and no extraction model is used (`infer=false`). The advisor may save bounded workflow evidence and proposals; ordinary task notes and explicit decisions remain with the foreground agent. See [Mem0](/mem0) and [privacy](/privacy).

## Remember workflow patterns across days

`cully_optimization_save` requires a stable `pattern_key`, a concise `summary` (up to 600 characters), `evidence` (up to 1,000), `assistant`, supplied opaque `session_ref`, and stable `window_id`, such as `prompts-1-12`. Include the native `agent_session_id` when supplied. Saving the same pattern/session/window again does not increase its observation count. Distinct session counts come from recorded evidence, not a model-supplied number. Only three recent evidence summaries are returned; the source retains deduplication records until deleted.

An optional `proposal` has `kind` (skill, workflow, plugin, tool, process or harness), `title`, `benefit`, 1–12 actionable `steps`, up to five HTTPS `sources`, and a `validation` plan. Research papers should state limitations and propose a comparison against a baseline. Never save raw prompts, transcripts, commands, copied notes or credentials. A proposal with one observation is a new idea, not a proven cross-session habit.

`cully_optimizations` defaults to three active records, at most ten. It accepts `query`, `mode` (text, semantic or recent) and `status` (active, all, observing, proposed, accepted, dismissed or implemented). Semantic candidates come from Mem0 and are checked against the current owner-scoped source and decision state. Use `cully_get` for the full saved plan.

`cully_optimization_decide` takes `entry_id`, its current `version`, `status` and an optional reason. Record accepted/dismissed only from the user's decision, implemented only after verification, or observing to explicitly reopen it. A stale version conflicts; another owner's ID returns no record. Observation writes preserve these decisions. Deleting the source through `cully_delete` also deletes its evidence and queues Mem0 cleanup.

Schema version 10 adds these records and their observation deduplication table without moving or reclassifying existing notes. Back up the database, run the new `cully-data migrate` before starting matching data/MCP services, and refresh managed hooks with `cully setup` using your existing options. Normal startup requires the current schema. The new tools need matching MCP/data services; older servers can still support ordinary work notes but cannot store pattern proposals.
