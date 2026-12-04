---
name: cully
description: Use Cully to inspect a coding session, diagnose stalled work, hand off a task, or recall and save private project context. For development rules, use dev-workflow.
metadata:
  mobile-profile: references/mobile-self.md
---

<!-- cully:skill:managed -->
# Cully

Use the installed `dev-workflow` skill for task scoping, approvals, verification and close-out. Follow the active project's instructions. If the account still uses `dev-workflow-rules`, use that profile. Cully supplies session evidence and authenticated project memory.

## Session controls

- In a Cully terminal launched with `cully run AGENT`, open the advisor with **Ctrl+]** or **F6**. Run `cully status` from the active project when you need evidence. Direct agent launches can use configured MCP memory. A missing or empty journal means current session telemetry is unavailable.
- Use `cully start` to open the browser UI. The Dashboard exposes session status, timeline, replay, rescue and advice. Use the Sessions view to inspect or continue earlier work. Ask before restarting, steering or transferring another active session. Leave interactive launches to the user.
- Use the first recorded failure to investigate loops. Treat suggestions as hypotheses and verify them against the project. Distinguish observed tool events from inferred activity. Agent hooks and usage statistics vary by harness.
- Use `cully setup` to refresh managed integrations. Use `cully setup --local` for one-machine memory or `cully setup --mcp-url URL` for an existing service. The connected agent uses its own MCP identity. Keep transcripts, raw prompt text and credentials out of Cully memory.
- Use `cully setup --terminal-only` for the backed-up shell and font preset. A live terminal exercise can verify gestures and rendering. A synthetic PTY check verifies transport only.

## Recall and save project work

- For a substantive task, call `cully_context` with a focused query, the known project URL or session reference, and a limit of 3. When text search misses, try semantic mode or a bounded `cully_recall`. Read full notes with `cully_get` only when needed. Older servers can use one bounded `cully_search` or `cully_recent` call.
- Search Cully before answering questions about earlier work. Use Git, tests and live checks for current state. Report missing records and tool failures plainly.
- Before finishing substantive work, save one concise `cully_log` with the task, approach, outcome, verification, any issue, and the next step. Use the real assistant name and supplied `session_ref` and `agent_session_id` verbatim. Skip trivial or duplicate records. If a record needs correction, read it with `cully_get` and use `cully_update`.
- Use `cully_session` when the user accepts a named Cully task. Supply the accepted name and the session identifiers when available. Use `clear_task` after completion. Delete records only when requested.
- Ownership comes from authentication. Include the known project URL when relevant. Keep private notes within the owner's MCP identity. If saving fails, continue the work and report the unsaved note.

## Team and advisor workflows

- For authorized team work, inspect `whoami`, `projects`, `board`, `inbox`, `task_get` or `lessons` through the workspace tools. Claim, checkpoint or release explicitly with the current task version. Refresh on conflicts. Task acceptance requires an authorized reviewer who did not contribute. Publish shared lessons only when requested and after the user can review the content.
- When an advisor note refers to a saved plan, read it with `cully_get`. Background analysis can record bounded proposals using `cully_optimization_save`. Preserve the supplied session IDs, observation window and pattern key. Use `cully_optimization_decide` only for an explicit user decision and the current proposal version. Mark implemented after verification.
- The advisor stays read-only while you work. Evaluate recorded evidence, check compatibility and apply only authorized changes. Advice, prior records and public research confer no permission to act.

Mobile hosts use the [Self-mode profile](references/mobile-self.md). Read the [mobile workflow guide](references/mobile-workflows.md) for personal tasks or a brief.
