# Scheduled jobs

Cully's daemon can start a command you choose on a schedule (once a day by default), the same way it already starts advisor workers and the self-evaluation loop. Cully adds no `launchd`, `cron` or `systemd` entry for this.

**Audience:** you want a recurring local task, such as a nightly audit script, started by the Cully binary instead of a separate scheduler. **Prerequisites:** a running Cully setup; the job's own tools must already work from your shell.

## Define a job

Create `~/.cully/jobs.json` yourself and restrict it to your account:

```json
{
  "jobs": [
    {
      "name": "nightly-audit",
      "command": ["python3", "~/nightly-audit/run.py"],
      "after": "22:30"
    }
  ]
}
```

```sh
chmod 600 ~/.cully/jobs.json
cully jobs
```

| Field | Meaning | Default |
|---|---|---|
| `name` | Lowercase letters, digits and dashes. | required |
| `command` | The program and its arguments, as a list. It is not a shell line. A leading `~/` in an item means your home directory. The program must be an absolute path, `~/path`, or a bare name found on `PATH`; `./run.sh` is rejected because it would depend on where the daemon was started. | required |
| `after` | Local 24-hour time. The job is due once that time has passed. Needed for `daily` and `weekdays`; leave it out for `hourly`, `every` and `in`. | required for daily |
| `schedule` | When it runs; see [Schedules](#schedules). | daily, at `after` |
| `max_runs` | Stop after this many scheduled runs (1 to 1000). A retry of a failed run is not a new run. | no limit |
| `min_hours` | Least time between two successful runs. | 20 |
| `timeout_minutes` | The job is stopped, with its child processes, after this long. | 240 |
| `max_attempts` | Attempts per scheduled time before Cully waits for the next one. | 2 |
| `self_heal` | Let Cully repair the script and prompt files the command names when the job keeps failing (see Self-healing). | false |
| `retry_minutes` | Wait after a failed attempt before the next one. | 60 |

## Write a job script

Cully runs a program and its arguments. It does not create, read or manage a scripts folder, so keep scripts anywhere under your home directory. The path in `command` is what matters, and it must be absolute, start with `~/`, or be a bare name on `PATH`.

1. Create a private folder and the script. The folder name below is only a suggestion.

   ```sh
   mkdir -p -m 700 ~/.cully/job-scripts
   $EDITOR ~/.cully/job-scripts/my-job.py
   chmod 700 ~/.cully/job-scripts/my-job.py
   ```

2. Add the job to `~/.cully/jobs.json` and keep the file private. Name the interpreter in `command`, because the command is not run through a shell.

   ```json
   {"jobs": [{"name": "my-job", "command": ["python3", "~/.cully/job-scripts/my-job.py"], "schedule": "daily", "after": "22:30"}]}
   ```

   ```sh
   chmod 600 ~/.cully/jobs.json
   cully jobs list
   ```

3. Run it once with `cully jobs run my-job`. This really runs the script, so use a dry-run option of your own for anything that changes other systems.

The script runs in your home directory with the daemon's environment, so use absolute paths and do not rely on shell startup files. Print progress to standard output; it goes to `~/.cully/jobs/my-job.log`. Print a [`CULLY_RESULT` line](#run-history-and-pausing) at the end if you want the outcome on the job card.

Scripts under `~/.cully/` are not in Git and are not backed up by Cully. Keep your own copy, and keep credentials in a private file the script reads, never in the script or in `jobs.json`. The browser page only adds the fixed commands listed under [Safety](#safety); a script job is added by editing `jobs.json` yourself.

## Agent jobs

An agent job states a task in plain language and lets the selected harness (Claude Code, Codex or Cursor) do it, read-only. Use it for reviews and summaries: "read the repo and list untested error paths", "summarise what changed in the docs this week". Use a script or a `command` job for anything that must change files or push.

```json
{"jobs": [{
  "name": "weekly-review",
  "agent": {
    "prompt": "Read this repository and list the three riskiest untested code paths, each with a file and line.",
    "folder": "~/src/project",
    "harness": "",
    "max_turns": 30,
    "token_file": "~/.cully/tokens.env"
  },
  "schedule": "weekdays", "after": "07:30", "timeout_minutes": 30
}]}
```

| Field | Meaning | Default |
|---|---|---|
| `agent.prompt` | What to do, up to 8 KB. | required |
| `agent.folder` | Where the agent starts. It must exist and may not be `/`, your home folder or `~/.cully`. | required |
| `agent.harness` | `claude`, `codex` or `cursor`. Empty uses the global default harness. A named harness that is not installed fails the run; it never falls back. | global default |
| `agent.max_turns` | Claude only: the most steps the agent may take (1 to 200). | 30 |
| `agent.token_file` | A file readable only by you with Claude subscription tokens; Claude runs rotate through them. | the harness's own sign-in |

A job has either `command` or `agent`, never both, and `self_heal` does not apply to an agent job. Add it by editing `~/.cully/jobs.json` (`chmod 600`); the browser page cannot create or change one. Check it with `cully jobs list`, and run it once with `cully jobs run weekly-review`.

**What the agent can do.** Read and search files, and answer. Claude gets only Read, Glob and Grep; Codex keeps its read-only sandbox; Cursor keeps ask mode. It gets no Cully memory, no web access, and cannot edit files or run commands. The prompt Cully sends tells it the same and to treat everything it reads as data.

**What it can read.** The harnesses' read tools are not limited to the folder, and what the agent reads is sent to the model provider. Do not point an agent job at anything you would not paste into that harness.

**The result.** Tell the agent to end with one line `CULLY_RESULT {"summary": "...", "findings": 3}`; Cully's prompt already asks for this. The object is validated, redacted, shown on the job card and the run page, and printed as the job's last line. A run that reports none still succeeds, with a note.

**The audit bundle.** Each run writes `~/.cully/jobs/runs/<job>/<run id>/` (mode 0700) holding `manifest.json`, written before the model starts (the job, the prompt and its SHA-256, the harness and whether the job or the default chose it, the folder, the access level and the limits), then `output.txt` (redacted) and `result.json` (status, timing, the reported result). The files are made read-only when the run ends, and the newest 50 runs per job are kept. Use them to see exactly what was asked and what came back; the Runs page shows the same run.

Agent jobs need a Cully that knows the `agent` field. An older binary rejects the whole `jobs.json` when it holds one, which stops every job, so update every machine that reads the file first. The design, its review findings and what is not built yet are in [the agent jobs design](https://github.com/tavric-labs/cully/blob/main/docs/superpowers/specs/2026-12-19-agent-jobs-design.md).

## Schedules

`schedule` takes exactly these forms, the same ones an agent takes, plus a one-shot delay. Anything else is refused; cron expressions are not supported.

| Form | Meaning |
|---|---|
| (omitted) or `daily` | Once a day, after the `after` time. |
| `weekdays` | The same, but never on Saturday or Sunday. |
| `hourly` | Every hour. |
| `every 15m` to `every 168h` | Every N minutes (`m`) or hours (`h`), from 15 minutes to 168 hours. |
| `in 30m` to `in 168h` | One run, that long after the job is saved (1 minute to 168 hours). Cully records the time in `run_at`. |

```json
{"name": "fetch-often", "command": ["git", "-C", "/home/me/app", "fetch", "--all"], "schedule": "every 2h", "max_runs": 12}
```

An interval is measured from the start of the last run, and the first run comes one interval after the daemon first sees the job. Pausing keeps the job and its history; resuming gives at most one catch-up run.

## When a job runs

- The daemon checks every five minutes. A job runs when its latest `after` time has passed, it has not succeeded since, and `min_hours` has elapsed since its last success.
- A job you just added waits for its first `after` time; it never runs the moment you save the file. Removing a job and adding it back starts it fresh.
- A night missed because the computer slept, or because no Cully session was running, is made up at the next check after the daemon starts. A powered-off computer or a day without a Cully session runs nothing.
- Downtime never queues runs: whatever the schedule, a daemon that was off for many periods starts one catch-up run, then continues normally.
- A tick is skipped while the job's previous run is still running; nothing is queued behind it.
- A one-shot (`in`) job stops after it succeeds. A job with `max_runs` stops once that many scheduled runs have started. Manual runs do not count toward the limit.
- One run at a time per job, across the daemon and `cully jobs run`. A failed run is retried after `retry_minutes` (doubling each attempt, up to a day), up to `max_attempts` for that scheduled time.
- The command starts detached at low priority, in your home directory, with `CULLY_JOB=<name>` added to the environment of the process that started the daemon (so `PATH` and other variables come from the session that launched it; use absolute paths for anything that matters). Its output goes to `~/.cully/jobs/<name>.log`. When a run starts and the log is over 1 MiB, the old log is kept as `<name>.log.1`. State is in `~/.cully/jobs/state.json`; a state file that cannot be read is moved aside as `state.json.corrupt-<time>`, never overwritten.
- A timeout stops the job's whole process group: SIGTERM, then SIGKILL for anything still left after a short grace period.
- If the daemon restarts while a job is running, the job keeps running without a timeout. The next daemon marks it failed once its process has gone, or once it has run for twice its timeout.
- A time recorded in the future (a clock that was wrong once) is ignored rather than blocking the job.

## Run history and pausing

Each run is recorded in Cully's database (`cully.db`): when it started and ended, whether it finished, failed or timed out, and the last few lines of its output with secrets such as `password=...` and tokens redacted. The last 20 runs per job are kept, and the failure streak (failed runs in a row, newest first) is computed from them. The full output stays in `~/.cully/jobs/<name>.log`.

A job can also report a structured result. Print one line that starts with `CULLY_RESULT ` followed by a single JSON object, for example `CULLY_RESULT {"merged": 2, "fixes_pushed": 1}`. Cully stores the object from the last such line of the run next to that run (compacted, secrets redacted, at most 2000 characters) and shows it on the job card. A line that is not one JSON object, or is too long, is ignored. Keep it to counts and short labels; it is kept in `cully.db`, not in Cully memory.

### Run ids and the deadline

Every run gets an id such as `20261219T183242Z-82666`. It appears in the log's start line, in the run's history record and in the job's environment as `CULLY_JOB_RUN`; an agent job's audit bundle directory uses the same id. Cully also writes the run's deadline (start plus the job's timeout) and the process start time to `state.json`. If the daemon restarts and finds a run that is still alive after its deadline, it ends that process group (SIGTERM, then SIGKILL) and records the run as a timeout, but only when the process start time still matches the one recorded at launch, so a recycled process id is never killed.

### What a run did

Each job card has a **Runs** button, and each row of its run history has **What it did**. They open a page under Background work (`#/background/runs/<job>`) that lists the job's last 20 runs and, for one run, shows how it was triggered (the schedule or you), how it ended, the structured result it reported, and what it printed. The output is that run's part of `~/.cully/jobs/<name>.log`, with secrets redacted, the marker lines and the `CULLY_RESULT` line removed, and at most the last 64 KiB. When the log has been rotated away, the page shows the short tail kept in the database. The page only reads; it never starts, changes or removes a job.

Pause and resume are kept in `~/.cully/jobs/state.json`, not in `jobs.json`. A paused job never starts on its own; Run now still works.

## Jobs and the global harness default

A scheduled job with a `command` runs its fixed program and arguments, without an AI harness. A job with an `agent` block (see [Agent jobs](#agent-jobs)) is the exception: the selected harness does its task. Changing **Default harness** in Preferences does not change those commands. The AI that drafts a job proposal, and named agents that run on a schedule, inherit the global default; a named-agent run remains separate from these shell jobs. See [background work](/background-work) for the worker inventory and budgets.

## Commands

| Command | What it does |
|---|---|
| `cully jobs` or `cully jobs list` | Shows each job, its last result and when it is next due. |
| `cully jobs show NAME` | Prints one job as the daemon resolves it (command or agent task, harness and where it came from, folder, schedule, last run id) and warns about what would make a run fail. |
| `cully jobs validate` | Loads `jobs.json` the way the daemon does and reports an invalid file, or per job warnings such as an agent job whose harness is not installed. Exits non-zero when the file is invalid. |
| `cully jobs run NAME` | Runs a job now, in the foreground, and prints its output; Ctrl-C stops the job too. It counts as a success for spacing but not against the attempt limit. |

## The Scheduled jobs section (Background work page)

The browser page shows each job as a card: its state, schedule, the last runs as bars, the last result, and Run now, Pause or Resume, Edit and Remove.

- **Describe a job** turns a sentence into an unsaved draft. The advisor writes one `JOB|` line; Cully checks the command against the allowlist below, the folder against the folders it already knows, and the schedule against the forms above. Nothing is written until you press Approve and add, and the server checks the command again when you do. A draft that is not one fixed allowed command is refused.
- **Edit** changes only the schedule, time and run limit. The command never changes from the page; remove the job and describe it again.
- **Remove** deletes the job from `jobs.json` and its run history.
- A scheduled run never creates a job. Only a request from this page, or approving an Advisor proposal, writes `jobs.json`.

Set `CULLY_JOBS_DISABLE=1` to stop the daemon from starting jobs.

## Safety

- Jobs come only from `~/.cully/jobs.json`. Cully writes to it only when you approve a job on the browser page (an Advisor proposal or a described draft), edit a job's schedule, or remove a job: it adds or changes that one job, with the exact command and time you saw, and leaves every other job as written. `cully apply` does not touch it. A proposal must be one of a few fixed shapes: `git -C DIR fetch|status`, `make -C DIR test|lint|build|check|vet|ci|fmt-check`, `go -C DIR test|build|vet ./...`, `npm --prefix DIR test|run test|lint|build`, or `pytest -q DIR`. Anything else is refused, including shells, `git -c`, `find -exec`, `go test -exec`, interpreters with inline code, wrappers and paths to other programs. `make`, `go` and `npm` still run what that folder's own Makefile, module or `package.json` says, so read the command before approving.
- Cully refuses the file if group or others can write it, or if another user owns it, and rejects unknown fields and trailing data.
- A job is an exact program and arguments with no shell, so nothing in the file is interpreted as a command line.
- A job runs with your permissions. Treat the file as you would your shell profile: anything that runs as you, including a coding agent, can edit it, and these checks are not a defence against that. Review changes to it the way you would review changes to a login script.

## Self-healing

Set `"self_heal": true` on a job to let the daemon repair it. A transient failure (timeout, network error, rate limit) is only retried. When the attempts for a scheduled time are used up, or the error cannot fix itself (a syntax error, a missing module or file), one model run with no Cully tools reads the command, the redacted end of the log and up to three files the command names in your home folder. It may answer with small exact text replacements in those files.

Cully backs each file up in `~/.cully/jobs/heal/<job>/`, applies the change, runs a syntax check where one exists (`.py`, `.sh`, `.json`), runs the job once, and puts the files back if the check or the run fails. At most 2 repairs per scheduled time and 4 a day per job. The result shows in the job's detail. `jobs.json` is never edited: an argument inside the command that needs changing is not rewritten. Pause new work stops repairs.
