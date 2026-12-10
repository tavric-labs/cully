---
title: Tasks across sessions
description: Keep one piece of work connected across Claude Code, Codex and Cursor sessions.
---

# One task, several sessions

A **task** is the outcome you want: fix a bug, build a feature, or investigate a problem. A **session** is one agent run that works toward it. The task can continue after a session ends, and across Claude Code, Codex and Cursor.

Cully is the solo meta-harness around those agents. It keeps the task's goal, workspace, checks and handoff context connected. Its advisor, private memory and optional verification loop help you make progress and inspect the result. Each coding agent still supplies its own reasoning, model and tools.

## A concrete example

1. Create a task in the browser: “Fix the login redirect,” with **Done when** checks describing the behavior you can verify.
2. Work on it with Claude Code. Inspect its changes and checks in the task window.
3. Choose **More → Switch harness**, then Codex. Cully prepares a handoff and starts a new run in the same task worktree and branch.
4. Continue with another session when needed, or switch to Cursor. The task groups these sessions so you can inspect where the work stood.
5. Review the diff and evidence before treating the task as finished.

Switching starts a new native agent session. It transfers a bounded handoff, not hidden model reasoning or an agent's live process. Installed harnesses have different capabilities; see [Codex](/ui#tasks-on-codex) and [Cursor](/ui#tasks-on-cursor).

## What Cully keeps connected

| Component | What it contributes |
| --- | --- |
| Task record | The request, project/workspace, branch, selected recipe, settings and linked session history. |
| Task goal | The goal and working state shown in the task rail; inspect it as the work develops. |
| Checks and verification | Commands and outcomes the harness reports, plus whether checks followed edits. Missing evidence is not a pass. |
| Advisor | Suggestions grounded in observed work, including repeated failures and missing verification. |
| Private memory | Useful saved decisions, attempts and next steps that authorized agents can recall in later sessions. |
| Handoff and Continue | Context for another run, with the task workspace and history preserved where available. |
| Optional keep-going loop | Bounded rounds that check progress against your criteria, warn about loops and request further work. |

These components help you work through a task; they do not guarantee completion, correct code or lower costs. You choose the scope, approve tool actions when requested, and review the result.

## Create, continue and switch

Start with **Tasks → New task**. Choose the task's harness or leave **Use global default** selected. The global default is saved under **Setup → Preferences → Behaviour → Default harness** and also controls new background AI work. A task override does not change it.

**Continue** reopens work under the existing task record. A server restart can mark a task interrupted; use its recovery controls to continue. The original workspace must still be accessible. Cully may start a new native session rather than resume the prior agent process. A task's saved harness is retained when continuing it; change it explicitly with **Switch harness**.

Switching waits for the current turn to finish, with a bounded stop path if it does not. It refuses the current harness, an unavailable harness and one known to be out of tokens. The previous run remains visible and read-only. See [switching harness mid-task](/ui#out-of-tokens-and-switching-harness-mid-task).

Task history and handoff context are bounded. Worktrees, native session files and Cully's saved records have different lifecycles; deleting one does not recreate it from another. Review [what is stored](/ui#what-is-not-stored) and [privacy](/privacy).

## Tasks in the terminal

The terminal wrapper also has task context:

```sh
cully run codex
# From another terminal in the same project:
cully task "Fix the login redirect"
cully task
cully handoff --print
```

`cully task NAME` sets a short accepted task title for that terminal session. The installed agent skill links it to private memory using `cully_session`. This command does **not** create a browser task, move an agent process, or automatically group every native CLI thread into a browser task. Clear the title with `cully task --clear` when finished. See [session intelligence](/session-intelligence) for journal, replay and handoff commands.

## Find each feature

Use the [browser UI feature map](/ui) for the task rail, requests, changes, checkpoints, permissions, queues, recipes, agents, background work and insights. Use the [terminal reference](/terminal) for native sessions, the health bar, advisor, scrolling and terminal configuration. [Setup](/setup) explains local and hosted memory registration and how to verify the result.
