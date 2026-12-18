---
title: Memory store, self and hosted
description: How Cully keeps memory in a SQLite file on one machine or in PostgreSQL and Mem0 on many, behind one MCP contract.
---

# Memory store: one service, two modes

This is the design for where Cully's data lives and how the pieces find it. The rule is the one k3s follows: **one program carries the whole control plane, and a SQLite file stands where a database server would be.** Every client (coding agent, browser UI, CLI) talks to one MCP contract and never learns which mode is behind it.

## Choosing a mode in setup

### Private hosted UI state

In Setup, choose **Change mode**, enter your OAuth MCP endpoint and select **Store private UI state**. The box starts unchecked for a new connection and clears when the URL changes. Merely connecting an agent never authorizes sending UI state. Restart the UI server after changing modes. The old server continues using its previous selection until restart. Remove a conflicting explicit `--mcp-url` when switching back to local storage.

The hosted server needs migration 014 and OAuth. Run `cully-data migrate` before starting the updated data API. In the Cully data directory, create a private `ui-mcp.json` file with permissions 0600. Its JSON object takes three string fields.

- `url` must match the exact HTTPS MCP endpoint. Loopback HTTP is supported for testing.
- `token` is a current OAuth access token for that endpoint with both `tools:read` and `tools:write`. Replace expired tokens and restart. Changing accounts requires new approval.
- `key` is a random 32-byte AES key encoded in standard base64. Store a backup privately. Other trusted machines need the same account and key. Losing the key makes existing encrypted rows unreadable.

Cully encrypts documents, logs and portable metadata before uploading them. These can include task prompts and transcript excerpts. Only use a trusted server. Machine settings, capture policy, consent and credentials stay local. The server can observe row sizes and timing. The encoded row limit is 200 KiB. A larger row stops a copy. Hosted state has no SQLite full-text index.

The optional copy runs on restart and keeps existing destination records. Returning to local mode offers a separate download. Originals remain in place. Cully checks hosted memory with `cully_verify` and `cully_stats` before and after copying. Use the separate memory copy panel to preview and copy memory records. No team workspace receives UI state.

If a changed account or an expired credential prevents startup, restore the approved credential or run `cully setup --local` before restarting without a hosted URL. Review the server and approve hosted storage again in Setup. Changing the key does not re-encrypt existing rows.

### Sync local data from each machine

After working locally, choose MCP mode in Setup, approve private UI storage and save the connection. Open **Setup → Open sync → Sync local data** or run `cully ui sync` on that machine. The manual upload can run before the restart that activates hosted storage. Run it on each machine with the same account and encryption key. If a connection fails, run it again. A checkpoint in the local database records each successful write by machine, endpoint and account. Unchanged items are skipped, and a changed UI row replaces only the version previously uploaded by this machine.

Active memory records, tasks, current session links and named agents use the authenticated MCP tools. PostgreSQL holds the authoritative records and queues memory for Mem0 when indexing is enabled. Encrypted UI rows stay in PostgreSQL. The command leaves local originals in place and never propagates local deletions. It reports withheld items, including protected memory, conflicting UI edits and data blocked by the credential check. It does not migrate old revisions, inactive notes, optimization observations, raw workspace files, credentials or machine-specific settings.

### Agent connections

| | Self mode | Hosted mode |
| --- | --- | --- |
| Setup | `cully setup --local` | `cully setup --mcp-url https://your-cully/mcp` |
| What the agent starts or calls | `cully mcp serve` over **stdio** | The hosted MCP over **streamable HTTP** (OAuth) |
| Records | SQLite file `~/.cully/memory.db` | PostgreSQL, behind the Cully data API |
| Text search | SQLite FTS5 | PostgreSQL full-text |
| Semantic recall | sqlite-vec, over vectors the coding agent supplies | Mem0 |
| Who runs it | The agent launches `cully mcp serve` per session; with a Cully UI running it only forwards to the UI, which owns the file | An operator (`cully-mcp`, `cully-data`, PostgreSQL, Mem0) |
| Owner | The person running the process | The signed-in OAuth subject |

Setup registers exactly one `cully` MCP entry in each agent's own config (a `command` entry for self mode, a `url` entry for hosted mode). It never overwrites a different `cully` entry, and `cully uninstall` removes only an entry it created.

## Components

```mermaid
flowchart TB
  subgraph self[Self mode: one machine]
    A1[Coding agent] -->|stdio| S1[cully mcp serve]
    S1 --> DB1[(memory.db: SQLite + FTS5 + sqlite-vec)]
    B1[Browser] --> U1[cully start: UI server]
    U1 -->|/mcp, sign-in code| E1[Embedded memory service]
    E1 --> DB1
    U1 --> UDB[(cully.db: UI state)]
  end
  subgraph hosted[Hosted mode]
    A2[Coding agent] -->|HTTPS + OAuth| M2[cully-mcp]
    B2[Browser] --> U2[cully start --mcp-url]
    U2 -->|HTTPS| M2
    M2 -->|data API token| D2[cully-data]
    D2 --> PG[(PostgreSQL)]
    D2 --> MEM[Mem0]
  end
```

- **`cully start`** (the same command as `cully ui`) serves the browser UI. With no `--mcp-url` it also embeds the memory service at `/mcp` on the same listener, behind the UI's sign-in code sent as a Bearer token, because the local service has no accounts. With `--mcp-url` (or `CULLY_MCP_URL`) it embeds nothing and uses the hosted deployment.
- **`cully mcp serve`** is the same service on its own: stdio for an agent, or `--addr` for streamable HTTP. With no `--db`, `--owner` or `--addr`, it forwards to a Cully UI running on this computer, so only the UI process holds `memory.db`; with no UI running it opens the file itself. `--url URL [--token-file FILE]` forwards to any running Cully MCP server instead and opens no database.
- **`memory.Service`** is the one request/validation layer. `memory.Repository` is the storage seam: the SQLite store (`internal/store/sqlite`) and the PostgreSQL store (`internal/store/postgres`, with Mem0) both implement it.
- `memory.db` is a different file from `cully.db`, which holds only the UI's own state (tasks, agents, jobs, live events). They use different SQLite drivers and never open the same file.

## One request, either mode

```mermaid
sequenceDiagram
  participant Agent
  participant MCP as MCP tools
  participant Svc as memory.Service
  participant Repo as Repository
  Agent->>MCP: cully_log(summary, embedding?)
  MCP->>Svc: Request{log}, owner
  Svc->>Svc: validate, scope to owner
  Svc->>Repo: Execute
  Repo-->>Agent: id and timestamps
```

## What the UI sends to the service

In self mode the UI process holds an in-process MCP connection to the embedded service (`mcp.LocalCaller`). Its saves use the same tools an agent calls, with the same validation and owner scoping, but no network and no model call:

| UI event | Tool |
| --- | --- |
| An approved agent is saved or changed | `cully_agent_save` |
| A task is accepted or linked to a session | `cully_session` |
| Workflow records and task summaries (only after you consent to sync) | `cully_log` |

In hosted mode there is no embedded service; the UI keeps the older path, where one short headless agent call relays the save through the agent's own OAuth sign-in. Because `memory.db` is one file, anything the UI saves is visible to a coding agent running `cully mcp serve`, and the reverse. Normally only one process holds the file, because `cully mcp serve` forwards to the running UI; when both do open it (no UI running at first, or `--db`), the file uses WAL mode and waits for the other writer.

## Status

Built: the SQLite store, `cully mcp serve`, the shared tool list (including `cully_tasks`), the embedded service in `cully start`, the UI's in-process saves, and setup registering the stdio entry.

Still local to the UI, in `cully.db`: its own working state (live task events, queues, evals, jobs, caches). It is not shared memory. Reading other machines' records back (the pull side of sync) still goes through a headless agent call. Hosted-only tools (`cully_optimization_*`, `cully_workspace_*`) answer "needs the hosted Cully service" in self mode.

## Running it by hand

```sh
cully mcp serve                       # MCP on stdin/stdout: what a coding agent launches (forwards to a running UI)
cully mcp serve --url http://127.0.0.1:7777/mcp --token-file ~/.cully/ui-token   # forward to a running server, open no file
cully mcp serve --addr 127.0.0.1:8080 # the same tools over streamable HTTP at /mcp
cully mcp serve --db ~/notes.db --owner me
```

The local service has no sign-in: the process runs as its owner and every record is scoped to `--owner` (default `$USER`). Bind HTTP to loopback only. The release binaries stay `CGO_ENABLED=0`: SQLite and sqlite-vec run as WebAssembly inside the binary.

## Do not VACUUM by hand

The records, the full-text index and the vector table are joined by each record's SQLite `rowid`, and `entries` has no `INTEGER PRIMARY KEY`, so SQLite is allowed to renumber rowids during `VACUUM`. Cully never runs `VACUUM`. Do not run it on `memory.db`. If you did, `cully_verify` reports vectors without a record and records missing from the full-text index; the vector index can then be cleared and rebuilt by the UI's embedding model reset, but the full-text index has no repair command yet, so restore from a backup or export your records from the **Memory** page first.

## Data model

Every row carries its owner, and every query filters on it.

| Table | Holds | Notes |
| --- | --- | --- |
| `entries` | Work, issue, learning, decision, task and optimization records | `summary`, `approach`, `outcome`, `issue`, `learning`, `next_steps`, `occurred_at` |
| `entries_fts` | FTS5 index over the text columns | Kept in step by triggers |
| `entry_vec` | sqlite-vec `vec0` table, one vector per entry | Partitioned by owner; created when the first embedding arrives, with that vector's size |
| `entry_revisions` | Earlier saved versions of one record: its text fields, a text hash, the source and the time | Key `(entry_id, rev)`; deleted with the record |
| `entry_refs` | External references on a record, one `ref` string per row | Key `(entry_id, ref)` |
| `entry_links` | Typed edges between records of one owner (`rel` defaults to `related`) | Key `(entry_id, to_id, rel)` |
| `embeddings` | Where each stored vector came from: the model, its size and a hash of the text it embedded | Key `(entry_id, model)`; the vectors themselves are in `entry_vec` |
| `sessions` | An agent session: native id, branch, assistant, linked task | `(owner, session_ref)` is the key |
| `agents` | Named agents as JSON definitions plus notes | Names are unique per owner, ignoring case |
| `meta` | `schema_version`, `embedding_dims` | |

A task is an `entries` row of type `task`; a session links to one. A task spans many sessions.

## Tools

The same list is served in both modes. Each is owner-scoped.

| Tool | Purpose |
| --- | --- |
| `cully_log`, `cully_get`, `cully_update`, `cully_delete` | Records |
| `cully_search`, `cully_recall`, `cully_recent`, `cully_context` | Finding prior work |
| `cully_session`, `cully_session_get`, `cully_tasks` | Sessions and accepted tasks |
| `cully_agents`, `cully_agent_save`, `cully_agent_delete` | Named agents |
| `cully_optimization_*` | Workflow patterns and plans (hosted service only) |
| `cully_workspace_read`, `cully_workspace_write` | Team workspace (hosted service only) |

The tools marked hosted-only answer a clear "needs the hosted Cully service" error from the local store.

## Embeddings

The service itself never runs an embedding model. A vector comes from the caller: a coding agent that passes `embedding` (a list of up to 4096 numbers) on `cully_log`, and on `cully_search` or `cully_recall` for the query, or, in Local mode, the Cully UI's own model (see below). Rules:

- Use one model for the whole database. The first vector fixes the size; a vector of another size is refused with a message naming both sizes. `embedding_model` names the model that made a vector and is kept with it (in `embeddings`); a vector from a different named model is refused with a conflict until the index is cleared. An unnamed vector sent to an index made by a named model is not stored: the record is still saved, has no vector, and is listed as unembedded so the named model embeds it later. An index of unnamed vectors still accepts a named model's vectors (the upgrade path to the UI's local model); it is then a named-model index, and the unnamed vectors already in it stay until they are re-embedded.
- `cully_recall` and `cully_search` with an `embedding` (or, in the Cully UI, a set-up local model) fuse the FTS5 keyword ranking with the nearest-neighbour ranking by reciprocal rank fusion and mark each result `lexical`, `semantic` or `both` (see [Use Cully memory](/memory#hybrid-search-in-local-mode)). Without one, or before anything is embedded, they fall back to FTS5 text search, so the same call always works.
- Deleting a record deletes its vector (the store's own code does it; SQLite does not allow a trigger on a virtual table without weakening its schema safety, so a deletion that bypasses the store can leave an orphan, which `cully_verify` reports and a later record on the same rowid replaces), and editing a record's text drops its old vector so it is embedded again instead of ranking by the old words.
- A file store runs in WAL mode, so the UI and another process can share `memory.db` without readers and writers blocking each other; expect `memory.db-wal` and `memory.db-shm` beside it when copying or backing up the file. The hosted service ignores `embedding`; Mem0 indexes the text itself.

## Semantic duplicate checks in Local mode

In Local mode `cully ui` can compare texts by meaning. The model is `BAAI/bge-small-en-v1.5` (384 dimensions, 512 tokens), run by fastembed in a private Python environment under `~/.claude/cully-logs/embed` (set up once, with one worker that stops after ten idle minutes, the same pattern as voice input). It adds no Go dependency. Set `CULLY_EMBED_MODEL=all-MiniLM-L6-v2` to use the smaller model instead; each model needs its own setup and has its own thresholds.

```
cully embed setup                  # one time: Python environment, fastembed, the model (about 100 MB)
cully embed status                 # model, whether it is set up, the thresholds in use
cully embed calibrate [--pairs F] [--save]
```

What uses it:

- **Capture.** The UI sends each captured record's vector with its text. When a new key is created, the store reports existing active records of the same owner that score at or above the related threshold in `candidates` (`id`, `key`, `score`, `verdict` duplicate or related, `locked`). By default it only reports: both records are kept and the finding is kept (in the UI database, counted as `duplicates` in the capture state) for you to decide; the page does not list it yet. A caller can ask for `on_duplicate: "merge"`, which rewrites the best candidate instead of adding a record, but only when that candidate scores as a duplicate, has the same kind, is not locked and was not hand-edited; otherwise it is reported, never merged.
- **The proposal gate.** An agent or job proposal is compared with every existing agent, job, rule, skill and earlier proposal by word overlap (as before) and by meaning. Either can hold it back, and the reason says which decided: "by wording", "by meaning" or both, with the model name.
- **Backfill and model changes.** A background pass embeds records that have no vector from the current model for their current text. sqlite-vec fixes the dimension when the table is first created, so a change of model is handled explicitly: Cully notices that the index holds another model's vectors, clears the vector index (records are untouched) and embeds everything again. Vectors an agent supplied without naming a model are never replaced.

**Thresholds** are kept with the model name, because scores from two models are not comparable. The starting values are guesses, not measurements: merge 0.90 and related 0.78 for bge-small, 0.85 and 0.65 for MiniLM. `cully embed calibrate` scores a labelled set of pairs (36 shipped; your own with `--pairs`, a JSON list of `{a, b, label}` with label `duplicate`, `related` or `distinct`), picks the lowest merge cut with at least 0.95 precision and the related cut with the best F1, and `--save` keeps them for that model. Its precision and recall are measured on the pairs the cuts came from, so they are optimistic. The real model's quality on this project's text has **not** been measured by the tests, which use a deterministic fake embedder and never download a model.

**Not set up, or MCP mode.** Without the model every check falls back to word overlap and says so ("by wording only; the embedding model is not set up"). In MCP mode Mem0 owns embeddings: the UI embeds nothing and the checks use word overlap.
