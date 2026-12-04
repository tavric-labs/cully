---
title: Memory store, self and hosted
description: How Cully keeps memory in a SQLite file on one machine or in PostgreSQL and Mem0 on many, behind one MCP contract.
---

# Memory store: one service, two modes

This is the design for where Cully's data lives and how the pieces find it. The rule is the one k3s follows: **one program carries the whole control plane, and a SQLite file stands where a database server would be.** Every client (coding agent, browser UI, CLI) talks to one MCP contract and never learns which mode is behind it.

## Choosing a mode in setup

| | Self mode | Hosted mode |
| --- | --- | --- |
| Setup | `cully setup --local` | `cully setup --mcp-url https://your-cully/mcp` |
| What the agent starts or calls | `cully _internal mcp-stdio` over **stdio** | The hosted MCP over **streamable HTTP** (OAuth) |
| Records | SQLite file `~/.cully/memory.db` | PostgreSQL, behind the Cully data API |
| Text search | SQLite FTS5 | PostgreSQL full-text |
| Semantic recall | sqlite-vec, over vectors the coding agent supplies | Mem0 |
| Who runs it | Nobody: the agent launches it per session | An operator (`cully-mcp`, `cully-data`, PostgreSQL, Mem0) |
| Owner | The person running the process | The signed-in OAuth subject |

Setup registers exactly one `cully` MCP entry in each agent's own config (a `command` entry for self mode, a `url` entry for hosted mode). It never overwrites a different `cully` entry, and `cully uninstall` removes only an entry it created.

## Components

```mermaid
flowchart TB
  subgraph self[Self mode: one machine]
    A1[Coding agent] -->|stdio| S1[cully _internal mcp-stdio]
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
- **`cully _internal mcp-stdio`** is the same service on its own: stdio for an agent, or `--addr` for streamable HTTP.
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

In hosted mode there is no embedded service; the UI keeps the older path, where one short headless agent call relays the save through the agent's own OAuth sign-in. Because `memory.db` is one file, anything the UI saves is visible to a coding agent running `cully _internal mcp-stdio`, and the reverse (SQLite file locking serialises the two processes).

## Status

Built: the SQLite store, `cully _internal mcp-stdio`, the shared tool list (including `cully_tasks`), the embedded service in `cully start`, the UI's in-process saves, and setup registering the stdio entry.

Still local to the UI, in `cully.db`: its own working state (live task events, queues, evals, jobs, caches). It is not shared memory. Reading other machines' records back (the pull side of sync) still goes through a headless agent call. Hosted-only tools (`cully_optimization_*`, `cully_workspace_*`) answer "needs the hosted Cully service" in self mode.

## Running it by hand

```sh
cully _internal mcp-stdio                       # MCP on stdin/stdout: what a coding agent launches
cully _internal mcp-stdio --addr 127.0.0.1:8080 # the same tools over streamable HTTP at /mcp
cully _internal mcp-stdio --db ~/notes.db --owner me
```

The local service has no sign-in: the process runs as its owner and every record is scoped to `--owner` (default `$USER`). Bind HTTP to loopback only. The release binaries stay `CGO_ENABLED=0`: SQLite and sqlite-vec run as WebAssembly inside the binary.

## Data model

Every row carries its owner, and every query filters on it.

| Table | Holds | Notes |
| --- | --- | --- |
| `entries` | Work, issue, learning, decision, task and optimization records | `summary`, `approach`, `outcome`, `issue`, `learning`, `next_steps`, `occurred_at` |
| `entries_fts` | FTS5 index over the text columns | Kept in step by triggers |
| `entry_vec` | sqlite-vec `vec0` table, one vector per entry | Partitioned by owner; created when the first embedding arrives, with that vector's size |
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

Cully never runs an embedding model. The coding agent that calls the tool makes the vector and passes it as `embedding` (a list of up to 4096 numbers) on `cully_log`, and on `cully_search` or `cully_recall` for the query. Rules:

- Use one model for the whole database. The first vector fixes the size; a vector of another size is refused with a message naming both sizes.
- `cully_recall` with an `embedding` ranks by meaning (nearest neighbours inside your own records). Without one, or before anything is embedded, it falls back to FTS5 text search, so the same call always works.
- Deleting a record deletes its vector. The hosted service ignores `embedding`; Mem0 indexes the text itself.
