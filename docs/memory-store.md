# Memory store: one service, two modes

Cully's memory service answers the same requests whether it runs on your machine or as a shared deployment. The MCP tools, the CLI and the browser UI never learn which one is behind them. This is the idea behind k3s: one program carries the control plane, and a SQLite file stands where a database server would.

```mermaid
flowchart LR
  Agent[Coding agent] -->|MCP tools| MCP[Cully MCP]
  UI[Browser UI / CLI] --> MCP
  MCP --> Svc[memory.Service]
  Svc -->|local| SQ[(SQLite + FTS5 + sqlite-vec)]
  Svc -->|hosted| PG[(PostgreSQL)]
  PG --> M0[Mem0 semantic index]
```

| | Local (self-host) | Hosted |
| --- | --- | --- |
| Transport | `cully mcp serve` over stdio, or `--addr` for streamable HTTP | Streamable HTTP, OAuth |
| Records | One SQLite file, `~/.cully/memory.db` | PostgreSQL |
| Text search | SQLite FTS5 (BM25) | PostgreSQL full-text |
| Semantic recall | sqlite-vec, over vectors your coding agent supplies | Mem0 |
| Owner | The person running the process | The signed-in OAuth subject |

`memory.db` is separate from `cully.db`, which holds only the browser UI's own state (tasks, agents, jobs). They use different SQLite drivers and never open the same file.

## Running the local service

```sh
cully mcp serve                       # MCP on stdin/stdout: what a coding agent launches
cully mcp serve --addr 127.0.0.1:8080 # the same tools over streamable HTTP at /mcp
cully mcp serve --db ~/notes.db --owner me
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
