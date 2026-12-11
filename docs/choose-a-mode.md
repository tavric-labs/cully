---
title: One machine or many?
description: Choose local mode for a single machine or MCP mode for many machines and VMs.
---

# One machine or many?

Cully is a solo meta-harness. It keeps your private notes and recall in one of two ways; pick by how many machines you work on. Hosted memory across your own machines is separate from a shared Team product. Team mode is a conditional future direction, driven by adoption and a clear community need; see [product direction](/product-direction).

The browser Setup page and `cully setup` wizard described in [Set up Cully](/setup) ask which mode you want. The design is in the [memory modes design](https://github.com/tavric-labs/cully/blob/main/docs/superpowers/specs/2026-11-26-memory-modes-design.md).

Cully calls them **self mode** (also "local mode": one machine, SQLite) and **hosted mode** (also "MCP mode": many machines). The agents see the same tools either way; only where the records live changes. See [Memory store](/memory-store) for the design.

## Self mode and hosted mode side by side

| | Self mode | Hosted mode |
| --- | --- | --- |
| Where memory lives | Private memory in `~/.cully/memory.db`; browser/task settings in `cully.db` under the Cully state directory (normally `~/.claude/cully-logs/`, or `CULLY_STATE_DIR`) | In PostgreSQL behind the Cully MCP, shared by every machine you sign in from |
| Recall quality | Recency and keyword (SQLite FTS5, no model call), and by meaning with sqlite-vec when your agent supplies embeddings (the UI also embeds with a local model for duplicate checks once `cully embed setup` has run) (`cully mcp serve`, see [Memory store](/memory-store)). Agents may read more context and use more tokens | Semantic recall through Mem0, checked against your live records |
| What you deploy | Nothing. `cully setup --local` registers `cully mcp serve` (stdio, SQLite) in your agents; `cully start` embeds the same service in the UI. No Docker, Postgres or Mem0 | The MCP service, the Cully service, PostgreSQL and Mem0 |
| Who it is for | One person on a single machine | One person on multiple VMs and a laptop; an authenticated deployment can also isolate each contributor’s private notes |
| Effort | Lowest: install and set up | Higher: deploy and operate the services once |
| Works offline | Yes | Needs a reachable, signed-in MCP |

## Which should I use?

**You work on one machine.** Local mode is enough. Your sessions, notes and handoffs stay on that machine, and nothing needs deploying.

**You work on many machines.** If you move between several VMs, shared machines and a local laptop, consider MCP mode if you can operate the services:

- One shared memory and recall across every machine. A decision saved on a VM is found from your laptop.
- Semantic recall through Mem0, so an agent retrieves only what is relevant instead of re-reading recent notes.
- One place for sessions and handoffs, so you can continue work started elsewhere.

## What MCP mode needs

Deploy four things:

1. the Cully MCP service, which gives agents the memory tools;
2. the Cully service (the data API) that validates and stores requests;
3. PostgreSQL, which holds the authoritative notes;
4. Mem0, which indexes notes for semantic recall.

[Self-hosting](/hosting) starts all four with Docker Compose on one machine, and the [contributor deployment guide](/team-deployment) shows how to run them for shared use with [OAuth sign-in](/oauth). [Mem0 recall](/mem0) explains what the index does. Then run `cully setup --mcp-url URL` on every other machine to connect it to the deployment.

## Switching later

- **Local to MCP.** `cully mcp add --agent AGENT --url URL --oauth` registers an MCP. If that agent already has a different `cully` entry, first review and edit it explicitly; Cully refuses to overwrite it. Restart the agent and sign in when required.
- **Keeping your local notes.** The design is that a reconciliation job pushes local notes to the MCP with an idempotency key, so a retry or a second machine never duplicates a note, and asks before deleting any local copy. This is designed but not built yet: the design document states that nothing in it is built. Do not rely on automatic note migration until it ships.
- **MCP to local.** Syncing in that direction is a stated non-goal.

## What stays the same

Both modes use the same CLI, the same agents (Claude Code, Codex and Cursor), the same skill and hooks, the same advisor and the same [browser UI](/ui). Neither mode writes into your project folders. Memory stays private to you; shared infrastructure does not share notes. See [privacy](/privacy).

Next: [Set up Cully](/setup).

## Setting up a new machine

MCP mode is what lets a second machine, a shared VM or a laptop know what the first one did. After you connect the MCP on the new machine, Setup's "Sync from your Cully memory" step brings over your session records (not transcripts or files), agent definitions, workflow rules and tool policy, and shares this machine's own sessions back. Past sessions are continued from their stored summary, since the harness's own session file stays on the machine that made it. Restored agents are drafts and rules need your approval. Local mode is enough for one machine and never sends anything. The full list of what syncs is in [setup](/setup).
