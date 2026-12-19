# Background work

Everything Cully does without you asking, what it reads, what it sends to a model, what it costs, how it fails and how to stop it. The live version is the Background work page (`#/insights/background`, under Insights or the command palette). Token figures are estimates (four bytes a token over what was sent and received); the model's own count is not returned to Cully, so none of this is a bill.

## Inventory

| Worker (id) | Process | Trigger and schedule | Reads | Sends to a model | Writes | Fails by | Pause |
|---|---|---|---|---|---|---|---|
| Session library (`session-index`), free | page or curator | every 2 min | changed Claude, Codex and Cursor history files | nothing | session index (counts, labels) | skips the file, retries next tick | not pausable |
| Naming and judging sessions (`session-analysis`), paid | page or curator | 2 per tick, up to 30 an hour, after 15 quiet minutes | one digest per session | about 2,500 tokens each, redacted; own daily cap (150k) | title, summary, outcome | 3 tries per session | analysis off, header, background pause |
| Coach (`coach`), cheap | page or curator | at most hourly, only when more sessions are named | up to 40 session lines | about 3,000 tokens; cap 60k a day | latest suggestions | backoff, dead letter | header, background, worker |
| Scout (`scout`), paid | page or curator | at most hourly, only while a session changed in 90 min, only if switched on | up to 25 session lines | topic call about 2,000 plus a web search estimated at 12,000; cap 150k | findings in History | the hour is spent either way | scout off, header, background, worker |
| Scout digest (`scout-digest`), cheap | page or curator | at most every 12 h, only when idle, 2 or more findings | scout findings | about 3,000; cap 20k | one digest entry | the 12 h are spent | header, background, worker |
| Scheduled agents (`scheduled-agents`), paid | page or curator | 2 min check, one per tick, each agent has a schedule | agent schedules | a whole agent session, not metered here | the agent's runs | shown on the agent | header, the agent's own Pause |
| Agent proposals (`agent-proposals`), cheap | page or curator | every 12 h and 5 new named sessions | counted repeats | up to three short looks plus a proposal, about 14,000; cap 80k | waiting proposals | backoff, dead letter | header, background, worker |
| Job proposals (`job-proposals`), cheap | page or curator | every 3 days and 10 new named sessions | counted repeats, existing jobs | about 3,000; cap 40k | a waiting proposal | backoff, dead letter | header, background, worker |
| Rules draft (`rules-draft`), cheap | page or curator | daily and 5 new named sessions | current rules, counts, 25 session lines | about 5,000; cap 40k | one draft awaiting approval | backoff, dead letter | header, background, worker |
| Sync with your other machines (`mcp-sync`), paid | page or curator | opt-in, MCP mode, at most 3 calls every 30 min | session and task summaries, agent definitions, rules | reduced records through Cully MCP | per-record watermark | retries unsaved records | header, background, worker |
| Save to Cully memory (`memory-sync`), free | page or curator | at most every 10 min | analysed sessions, finished tasks, agents not yet captured | nothing in Local mode; a hosted server saves through one short Claude call per record | one record per key in memory (`session/<id>`, `task/<id>`, `agent/<id>`) | logged, retried later | Memory capture on the Setup page (pause, or leave folders out) |
| Scheduled eval suite (`eval-schedule`), paid | page or curator | off by default; weekly or daily when enabled | eval cases and past results | an agent run and judge per case; separate eval dollar budget | eval runs and last-start time | waits until the next interval | header, background, schedule off |
| Request summaries (`request-summaries`), cheap | page | when a task rail has unlabeled messages; up to 12 per call | redacted messages you sent that task | about 600 tokens; cap 20k | short request labels | trimmed first clause after two failures | header, background |
| Task titles (`task-titles`), free | page or curator | every 2 min | task names, titles | nothing | better task titles | skips | not pausable |
| Connected servers check (`harness-probe`), free | page | once at start, if older than 12 h | `claude mcp` output | nothing | cache | shows unknown | not pausable |
| Live session advisor (`daemon-advisor`), paid | daemon | when a live session's signals change, at most 6 an hour a session | reduced signals file | about 450 tokens plus instructions; cap 400k | advice, small budget file | rule-based fallback | header, background (takes no jobs; drops ones older than 30 min) |
| Rate-limit refresh (`daemon-acquisition`), free | daemon | every 3 s | usage state, snapshots | nothing | snapshots when changed | skips a tick | not pausable |
| Scheduled jobs (`daemon-jobs`), free | daemon | every 5 min; each job has its time | jobs.json | nothing | per-job log (rotated), run history | per-job attempts | header, each job's own Pause |
| Self-check (`daemon-self-eval`), free | daemon | every 5 h by default (`CULLY_EVAL_INTERVAL`) | Cully's own configuration | nothing | eval history, proposals | logs, retries | header, background |

Not background work: the task queue (starts queued tasks when there is room) is governed by the header's Pause new work. `cully update` is manual; there is no background update check or notification poll.

## `cully curator`

The workers marked "page or curator" run while the UI server is running, even if the browser tab is closed. `cully curator` runs the same loop with no browser: it indexes sessions, names and summarises them, retitles weak task names, refreshes suggestions and saves summaries to memory. Analysis follows the switch on the Sessions page.

```sh
cully curator                          # keep running until Ctrl+C
cully curator --once                   # one pass, then exit (suits a scheduled job)
cully curator --quiet                  # no status output
cully curator --hide-sessions-in DIR   # leave sessions under DIR out of the library
```

Only one process indexes at a time, decided by a lock file (`indexer.lock`). If the UI or another curator holds it, `cully curator` says so and exits; the UI then re-reads what the indexer wrote every few seconds.

## Work inside tasks

Tasks can start their own subagents, workflows and background shell jobs. These are not Cully workers, but the page lists them in a **Working inside tasks** section, with a link to each task, so you can see everything that is running in one place. The task window has the full list. See [What is going on inside a task](/ui#what-is-going-on-inside-a-task).

## Pause, in words

- **Pause new work** (header): nothing starts on its own: queued tasks, scheduled agents and jobs, and all background analysis.
- **Pause background analysis** (Background work page): only the workers above. Tasks, the queue and jobs carry on.
- **Pause** on a worker: that worker only. **Run now** ignores pauses and backoff but never the budget.

## Budgets

Defaults are caps above normal use and below the worst case the old schedules allowed: 600,000 estimated tokens a day for all workers together, and the per-worker caps in the table. Session analysis keeps its own cap (150,000), which the page shows and counts. Reaching a cap stops that worker (status "Budget reached, resumes tomorrow") until local midnight; free workers and things you start by hand are unaffected. A call you start by hand is charged but never refused. Change the global cap on the page (or `PUT /api/workers/budget`); -1 means no limit.

## The framework (`ui_workers.go`)

Adopting it takes three calls:

```go
reg := m.workers()                                        // registry (daemon: daemonWorkers())
reg.Register(workerSpec{ID: "my-worker", Label: "...", Does: "One sentence.", Why: "...",
    Schedule: "...", Class: workerCheap, Budget: 40000, Inv: workerInv{...}})
reg.Do("my-worker", workerOpt{}, func(rc *workerRun) { /* work */ rc.Did("3 items") })
```

Model calls inside go through `m.adviseWorker("my-worker", cwd, research, prompt)`: cache first (identical input costs zero for the spec's `CacheTTL`, default 6 h; `Version` invalidates; `NoCache` opts out), then budget reservation, then the call, then the charge. `rc.Fail(err)` records a failure the worker met itself; `rc.Charge(n)` adds tokens spent elsewhere; `Native` shows a budget the worker already keeps; `Live` reports a worker in another process; `Preview` is the free dry run; `Run` is Run now.

Behaviour: single-flight per id; pause at three levels; per-worker and global daily budgets with reservations (never exceeded under concurrency); exponential backoff from 10 min to 6 h with 20% jitter; dead letter after 5 failures in a row (Resume or Try again clears it; otherwise it is tried once more after a day, then after 2, 4 and up to 7 days); a run that found nothing due is a check, not a run; the run log (300 kept) records worker, start, duration, calls, reused answers, bytes sent and received, estimated tokens, result. State lives in the Cully database, so the page, curator and daemon agree. API: `GET /api/workers`, `GET /api/workers/audit`, `GET /api/workers/{id}/preview`, `POST /api/workers/{id}/pause|resume|run`, `POST /api/workers/pause`, `PUT /api/workers/budget`.

A test fails when a new `time.NewTicker` appears in non-test code without being named in `workerTickerAllowList`.

## Choose the harness

**Setup → Preferences → Behaviour → Default harness** selects Claude Code, Codex or Cursor for future tasks and background AI work. The Background work page shows the current default and links to that setting. A task can override it; changing the global setting does not interrupt a running task or rewrite an existing task’s harness. Scheduled shell jobs still run their configured commands, with no AI harness.

A cached worker answer is keyed by its execution harness as well as the request, so choosing another default does not reuse the former harness’s answer. Cully keeps the originating terminal session’s identity when another selected harness executes its advisor analysis. See [global harness settings](/ui#preferences-the-checklist-and-about).

Hosted exact-call memory sync has a narrower capability boundary: embedded saves are direct, but the verified hosted relay supports Claude. Auto/Claude can use it; an explicit Codex or Cursor default reports the limit without launching Claude, leaving local records for retry. Choose Claude for that hosted sync or use embedded memory. A registry label such as “free” describes the direct-copy worker; hosted model relays can still consume model tokens. See [memory sync](/ui#saving-agents-to-cully-memory).

## Harness coverage

Workers that read sessions cover Claude, Codex and Cursor. Cursor history has no token counts or tool errors, so its sessions carry fewer measured signals. Rate limits are Claude only. The connected-servers check is Claude only. AI analysis and research use the saved global harness default when one is selected. Auto keeps the existing automatic selection rules; research prefers a harness with web search. An explicit Cursor selection does not create web-search capability that Cursor’s print mode lacks.
