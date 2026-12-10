---
title: Getting started with the browser page
description: A one-page tour of cully ui, from the first task to the board, sessions and dashboard.
---

# Getting started with the browser page

`cully ui` is a web page on your own computer. You describe a task, Cully starts a coding agent (Claude Code, Codex or Cursor) on its own copy of your repository, and you follow, steer and review the work from the page. This page walks through it once, in the order a new person meets things. The full reference is [The browser UI](/ui).

## 1. Start it

Run this inside the project you want to work on:

```sh
cully ui
```

Open the base UI address and enter the browser access code from `cully ui code`. Cully remembers the browser with a cookie. The private link printed by `cully ui` also works.

If you start your agent with `cully run --ui claude` (or `codex`, `cursor`), Cully prints the same link and starts the page in the background for you.

What you need:

- At least one coding tool installed and working in a terminal: Claude Code (`claude`), Codex (`codex`) or Cursor (`cursor-agent`). The task box shows the global default and lets you override it for that task. With Auto selected, Cully detects an installed harness; an unavailable explicit choice is reported. If none is found, the task box says so.
- A git repository is best. In a folder with no git, the agent works directly in the folder (there is no separate branch), and Cully takes snapshots you can go back to. A brand-new repository with no commits works too: the agent's branch starts empty, so its diff is everything it creates.
- Browser access and coding-agent credentials are separate. Claude uses a subscription pool (`--tokens FILE`) or API credentials from the environment, otherwise its CLI login (`claude auth login`). See [Claude credentials](/ui#claude-credentials-subscription-vs-api).

If the page says **Signed out**, your browser has not opened the full link yet (or the link changed): open the link again, or run `cully ui url`. If the terminal says the port is in use, a `cully ui` is probably already running: run `cully ui url` to get its link, or start another on a free port with `--addr 127.0.0.1:0`.

## 2. The first screen

The first screen is **Tasks**, with List and Board views. Choose **New task** to open "What should we do?". Type a task in plain words and press **Ctrl+Enter** (or the arrow button) to start it.

A [task](/tasks) is the work you want finished. A session is one agent conversation or run inside that work. One task can contain several sessions across Claude Code, Codex and Cursor; its goal, recorded checks and handoffs help the next run continue.

A banner may say that Setup is not finished. Setup is optional: it links shared rules and skills into your coding tools and picks where Cully keeps its memory. You can start a task without it, and come back through **Setup**.

## 3. Your first task

1. Write what you want done. A sentence is enough.
2. Leave **How should it work?** on **Edit** (the agent changes files and runs commands).
3. Press **Ctrl+Enter**.

Cully gathers context (your last saved session summary and what git says has changed), makes a worktree (a second copy of the repository on its own branch, so your files stay untouched), and starts the agent there. A failed preparation step is shown and skipped; it never blocks the agent.

The task window opens. You can type to talk to the agent while it works. **Enter** sends a message now; **Alt+Enter** holds it until the agent finishes its current turn. Messages waiting for their turn are on the **Queue** tab. The current Codex and Cursor adapters queue messages sent in the middle of a turn: yours waits and goes out when the turn ends. **Stop** ends the task; what it did stays on its branch.

### Choosing a recipe

**How should it work?** chooses the way the task runs. Pick one when it matches the job; otherwise Edit is the right choice.

| Recipe | Use it when | What happens |
| --- | --- | --- |
| Edit | Most jobs | The agent changes files and runs commands. |
| Plan only | You want a plan, not changes | The agent reads your code and proposes a plan. It changes no files. |
| Test first | New behavior | The agent writes tests that fail first, asks you if the request is unclear, then makes them pass. |
| Debug | A bug with an unknown cause | The agent reproduces it, tests its guesses about the cause, makes the smallest fix and adds a test. |
| Fix a known bug | You can already describe the bug | It finds where the bug is, makes the smallest fix, then runs the project's checks, for up to three rounds. |
| Best of N | A command can check the result | The same task runs 2 to 4 times at once, each result is checked against Done when, and you pick among the ones that passed. Cully never picks for you. |
| Factory | A bigger feature | You say what finished looks like; the agent writes a spec, plans, builds and tests, and a separate reviewer who sees your scenarios decides. |

Each recipe shows a badge: **Strong**, **Mixed** or **Weak evidence**. It says how well published research supports that way of working, and hovering or focusing it shows the reasons and sources. It is not a promise about your task. The reasons are in [Task recipes: what the research supports](/research#task-recipes-what-the-research-supports).

**Done when** is how you will know the task is finished, one check per line, for example `the login test passes`. Some recipes require it (Best of N, Factory). With it, Cully compares the finished work with your lines and sends the agent back for up to three rounds if they are not met. **Keep these checks hidden from the agent** means the agent only hears what is still missing, so it cannot write code that merely satisfies a check it has seen.

Under **Options** you can also turn on **Context**, **Recall** (what Cully remembers about similar work, which needs the Cully MCP signed in), **Scout** (a web search for current practice), **Keep going until checked**, a dollar or turn limit, and voice input. Preparation is optional; the agent still needs to run the project’s checks and you review the result.

### Which tool runs it

**Setup → Preferences → Behaviour → Default harness** saves one choice for new tasks, named agents and background AI work. The menu next to the task box shows that default and can override it for this task. Choose **Use global default** to inherit again. After starting or queuing the task, the next new task returns to the global default. Changing the default leaves running and resumed work on its existing harness. A tool that has run out of tokens is hidden with a note saying when it is back. Every recipe works with all three tools, with these limits:

- Claude Code and Codex show an approval card before a risky action. **Cursor does not use per-tool permission cards here**: its plan mode is read only and edit mode uses Cursor’s native sandbox. Choose Plan only for an intentionally read-only run.
- The check that compares work with **Done when** uses the configured global harness default. Eval-case judges have their own setting.
- Cursor does not report token use, limits or context size, so those numbers are missing for Cursor tasks.

## 4. Approvals

When an agent wants to do something it is not already allowed to (a command such as `ssh`, a file outside its folder, a web fetch), the task stops and shows a card with the exact action and a risk label (low, medium or high, worked out by fixed rules, not by a model). Nothing happens until you answer:

- **Allow once** (press `y`) lets that call through.
- **Allow for this task** lets the same exact call through again for the rest of the task. It is not offered for high-risk calls.
- **Deny** (press `n` or `Esc`) refuses it and the agent carries on without it.

No answer for ten minutes counts as Deny. The header’s **Inbox** collects permissions, questions and proposed changes that need you.

## 5. Queue and the board

**Queue for later** (under the arrow beside the start button) holds a task until a slot is free; Cully runs up to four tasks at once by default. Queued tasks keep the tool, limits and Done when you chose. Best of N cannot be queued because it starts several runs together.

The **Board** view of Tasks shows tasks as columns: Up next, Working, Needs you and Finished. Drag a card to Working to start it, or to Finished to stop it, or use the **Move to...** menu on the card. It also warns when two agents edited the same file.

## 6. The result

Open a finished task and use its tabs:

- **Changes** shows the whole change against the commit the task started from, and the snapshots Cully took after each turn that changed something. **Revert files to here** puts the files back (stop the task first).
- **Summary** shows what the task did, step by step, with a handoff: a short summary of where the task stands, so you or another agent can carry on. **Copy for another agent** copies it, and **Continue in a new task** starts from it, which you can edit first.
- **Graph** shows the observed task flow, tool calls, checks and handoffs. **Task details** also opens the Summary, Checkpoints and Changes views.

The task's branch is named `cully/<title>-<id>`. Cully does not merge it for you: review the changes, then merge or cherry-pick the branch with git like any other.

### Carry the same task into another session

Use **Continue** or **Reopen and continue** on a saved task. To move a running task to another harness, open **More → Switch harness** (or its harness chip). Cully prepares a handoff and starts a run in the same worktree and branch; the earlier run stays visible and read only. The task’s session list records which harness did each part. This carries task context, not the provider’s hidden conversation state. See [Tasks across sessions and harnesses](/tasks).

## 7. Sessions

The **Sessions** tab lists every Claude, Codex and Cursor session open on this computer, in any folder, however it was started, plus recent ones. Claude sessions can be resumed or forked from there; a session open in a terminal can only be forked, so two writers never share one session. Cully reads only process names, folders and session files, not your conversation, to list them.

In **Sessions**, open **Session insights** for health, time worked and analysis. Open **Evals** to review or run cases you make from past sessions.

## 8. Insights

Open **Insights** in the top bar.

- **Overview** shows what needs your attention, what is running, token savings and usage limits.
- **Savings** shows tokens Cully estimates it saved, for example by skipping repeated analysis or answering from memory. It is empty until there is something to count.
- **Advisor** reviews an agent's work and gives up to three pieces of advice you can send to the agent or dismiss. It uses the global default when you selected one; automatic selection uses an installed harness. Live session analysis is limited to six requests an hour.
- **Background work** lists everything that runs by itself, including scheduled jobs: fixed commands such as running the tests.

Memory: without a hosted `--mcp-url`, the UI embeds a local MCP memory service. UI state lives in `cully.db`; durable notes live in `memory.db`. Local session lookup uses keywords, and memory tools can recall by meaning when the agent supplies compatible embeddings. A hosted MCP deployment can keep your private notes available across machines. These are storage choices for your solo work, not Team mode. See [Memory store](/memory-store) and [One machine or many?](/choose-a-mode).

## Personal agents, setup and settings

**Agents** creates reusable personal workers with a role, instructions, tools and an optional schedule. You approve a draft before it runs. You can ask one from a task with `@name`, review its answer and inspect its evals. This is part of solo Cully, not a shared Team workspace.

**Setup** contains the setup checklist, Harness inspection, Improve Cully and Preferences. Use **Harness** to inspect configured agents, connected servers and tools; use **Improve Cully** to inspect evaluations and review proposals before accepting a change. The [full UI reference](/ui#find-a-feature) maps every area to its instructions.

## 9. Shortcuts and help

- **Ctrl+K** (Cmd+K on a Mac) opens the command palette: type to jump to any page, task or action. Start with `>` for commands, `#` for tasks, `/` for pages.
- **?** opens a list of shortcuts and a short glossary of the words Cully uses (the first screen also has a help link, because `?` types a question mark while the task box has focus).
- **g then a letter** goes to a page: `g t` Tasks, `g n` New task, `g b` Board, `g s` Sessions, `g d` Insights.
- In a task: **Enter** sends, **Shift+Enter** adds a line, **Ctrl+Enter** starts the task you are describing, **y**, **n** and **Esc** answer an approval.

## When something goes wrong

| You see | What it means | Fix |
| --- | --- | --- |
| Cully asks you to sign in | This browser needs a Cully session | Get the browser access code with `cully ui code` and enter it on the page. |
| "No coding tool found" | None of `claude`, `codex`, `cursor-agent` runs | Install one and check it runs in a terminal (`claude --version`), then reload. |
| Task fails with "was not found" | The tool you chose is not installed, or is updating itself | Pick another tool, or try Continue in a minute. |
| "port ... is already in use" (terminal) | Another `cully ui` is running | `cully ui url` for its link, or `--addr 127.0.0.1:0`. |
| "Cully cannot ask you about risky commands" | Your Claude Code is too old for approval cards | Update Claude Code. Risky commands are refused until then. |
| Banner "Offline" | The `cully ui` process stopped | Run it again; the page reconnects by itself. |
