# Changelog

## Unreleased

- Fixed: the setup E2E test no longer fails with a 404 when it runs after a release tag is pushed but before that release's files are published.
- Docs: the website, README and documentation now open with "Find what slows your agents down. Fix it.", lead with session analysis and suggestions, then running, checking and remembering, and replace "solo meta-harness" with plain wording. The homepage is shorter and mentions the Cosign requirement next to the install command.

## 0.45.0

- `cully enable agents|memory|native-memory|advisor` enables skipped setup
  components without repeating the workflow interview, preserves conflicting
  MCP connections, and distinguishes installed configuration from verified
  memory authentication. Headless Claude/Cursor print and Codex exec sessions
  now activate Cully skill and memory guidance without adding a terminal panel.

- Fixed: the local Cully MCP server (SQLite, no sign-in) no longer lists eight tools that can only refuse there: the team workspace tools (`cully_workspace_read`, `cully_workspace_write`), the signed-in UI rows (`cully_ui_read`, `cully_ui_write`, `cully_ui_review`) and the optimization plans (`cully_optimization_save`, `cully_optimizations`, `cully_optimization_decide`). An agent in Solo mode used to try them and get "insufficient permission" or "needs the hosted Cully service". The server instructions mention the team workspace only on a signed-in server. A signed-in (OAuth) server lists everything as before. If a Cully UI is running, `cully mcp serve` forwards to it, so restart the UI after updating to see the shorter list.

- Added: `cully setup --local --no-mcp` and `cully enable memory --local --no-mcp` let Claude Code, Codex, and Cursor use direct CLI memory commands with the existing local SQLite database. Agents can recall, save, edit, and link notes without a Cully MCP connection.

- Fixed: saving a task graph now snapshots tool results independently of live task updates.

## 0.44.2

- Added: a message sent from the phone to a stopped task, or one left over from before a restart, now resumes it where it stopped, in the same folder and mode, as Resume does in the browser. The phone keeps one id for the task across resumes, so it is listed once. The iOS stopped footer says a reply resumes it.

- Changed: the webhook, and so the phone app, now lists only tasks that were started through the webhook or relay, not tasks started in the browser or from a terminal on the same machine. Tasks already started from the phone before this change are not marked and drop off the list.

## 0.44.1

- Fixed: after Cully restarted, the phone's task list was empty and every older task answered "no such task", because the webhook and relay listed only tasks running in the current process. They now include saved tasks from before the restart, read-only, with a note that the full history is in the browser UI.

## 0.44.0

- Added: the iOS task screen is redesigned. Agent replies render as Markdown (headings, lists, tables, code blocks with copy), tool calls group into an expandable timeline, plans show as a checklist card, and the composer grows with its text. A jump-to-latest button appears when you scroll away from new events, with haptics for send, stop and completion; it follows Dynamic Type, VoiceOver and Reduce Motion.
- Added: `cully ui webhook` enables a webhook on the machine running Cully, with its own secret separate from the UI sign-in code. `POST /webhook/task` starts a read-only planning task (or an edit task on request) with the Claude, Codex or Cursor harness; `GET /webhook/tasks` and `GET /webhook/task/ID` list tasks and read their events; `POST /webhook/task/ID/message` and `/stop` reply to and stop them. It cannot approve permission prompts. The iOS app now opens on a remote control for a webhook (secret in the device Keychain, plain HTTP only to local-network addresses) and makes no MCP connection. The iOS Self mode (Today, Advisor, local model, voice) and its bundled llama.cpp runtime were removed; Android is unchanged.
- Added: `cully relay` and `cully ui --relay URL`. A relay on a machine with a public HTTPS address queues the phone app's commands; each laptop or VM running Cully connects out to it, runs the commands with its own agent CLIs and pushes its tasks back, so no machine needs an open port, tunnel or VPN. Several machines can share one relay: the app does not choose, the relay picks an online machine, and commands wait while a machine is offline. `cully relay --oauth-issuer … --oauth-resource … --allow-subject …` accepts signed OAuth tokens from an mcp-auth/Keycloak login instead of an app secret, and the iOS app can sign in through the browser (PKCE, short-lived tokens in the Keychain).
- Fixed: OAuth tokens from Keycloak were always refused because the mcp-auth client could not read Keycloak's key list (its `x5c` array field); the verifier now reads only the string fields it needs.
- Added: approve or deny a task's waiting tool call from the iOS app. The task screen shows each call with its risk level and exact input, with Deny and Allow once (a high-risk call asks again before it is allowed); the answer goes through the webhook and relay (`POST /webhook/task/ID/permission/PID`, which accepts only `allow` or `deny` and an allow must quote the hash of what was shown, so "allow for the rest of the task" stays on the machine). Webhooks you no longer use can be removed from Settings with Edit, a swipe or a long press, after a confirmation. Fixed text overlap on the iOS task screen: the pinned status strip is now opaque, and a long message bubble no longer wraps narrower than it was measured for, which let the next card cover its last line.
- Changed: the browser UI's approval card shows its three answers as clear choices, Allow once, Allow for this task and Deny, each with a line saying what it does; for a high-risk call the card says why "for this task" is not offered. The y, n and Esc shortcuts are unchanged.
- Changed: iOS app usability. A task that finished its turn and waits for your next message now reads "Your turn" instead of "Waiting for approval" (Cully reports both as waiting; only a task with pending approvals is called that). The task list is grouped into Needs you, Running and Earlier with counts, and finished tasks can be hidden one by one or all at once and shown again. New task has quick starts, a Plan only / Can edit files choice with plain-language help, a keyboard that opens on the prompt and, through a relay, a line saying which machine will run it. The task header keeps the status and Stop on one row.
- Added: the `cully` skill now tells the agent to read the user's private `dev-workflow` skill before advising on how they work, ownership and infrastructure limits, and before a Cully call that changes something; it grants no access, and the same applies to tasks sent from the phone through a webhook. Tool settings gain two opt-in groups, "Cully team workspace: read" and "Cully team workspace: change" (never offered to plan-only tasks); with both off, a team-server task still asks before each workspace call, so it can be approved on the laptop or the phone. In Solo mode (the embedded local memory) the team workspace has nothing behind it, so the groups are not shown in Settings and tasks never see those two tools. `docs/directory-layout.md` now shows where the workflow skill is linked (`<agent>/.cully-runtime/skills/dev-workflow`).
- Changed: setup now installs two skills, `cully` and your private `dev-workflow`. The `cully` skill absorbs `cully-setup`, `cully-sessions` and the four starter skills (`cully-spec`, `cully-verify`, `cully-handoff`, `cully-repo-map`), so one skill covers memory, setup and repair, reading past sessions, and the short working practices. `dev-workflow-rules` is renamed `dev-workflow`: the next `cully` command renames your folder (SKILL.md and references/ are kept, only the `name:` line changes) and replaces the links in each agent, and never replaces a `dev-workflow` you already have. Setup and uninstall remove the retired skill copies Cully wrote and leave any copy you wrote.
- Fixed: a Claude task's Bash sandbox no longer makes ssh, the network and files outside the task impossible. When a command needs more than the sandbox allows, Claude can ask to run it outside the sandbox; that goes through the usual approval card (on the laptop or the phone), labelled "[outside the sandbox]" and rated at least medium risk, and each such command needs its own yes. Before, the sandbox refused every one with "Operation not permitted" however you answered.

## 0.43.1

- Release verification: checksum manifests now cover archives and plugin ZIPs and carry Sigstore bundles; service images are signed by immutable digest. Installation and CLI updates verify the exact GitHub release workflow identity with Cosign, with explicit overrides for older unsigned releases.
- Retrieval evals now include 42 cases, at least five per ability and mode, hard distractors and a default semantic recall/precision/isolation gate. The runner waits for every seeded note to index before scoring each query once and bounds cleanup after cancellation.
- Legacy UI imports retain every source file when a later database write fails, so earlier files are available for retry too.
- Tests now cover randomized owner/filter lifecycles and workspace ACL changes, closed PostgreSQL pools, graceful app shutdown and service command validation. Shared isolated-home, executable and server fixtures replace duplicated setup; runtime tests are split by feature and pure tests can run in parallel.
- Desktop browser smoke tests exercise sign-in, task creation, streamed replies and reload, including the Docker frontend/task-server flow. Synthetic PTY tests run explicitly on Ubuntu and macOS and cover wheel input, Unicode transport, advisor controls and divider resizing.
- Website benchmarks require built assets, create fresh requests, validate every response and measure complete isolated write lifecycles without per-operation timer toggling. CI runs every benchmark once; the sampling script uses CPU counts 1, 4 and 8 with ten samples.
- Base and deployment images, including CI PostgreSQL services, now use verified immutable registry digests.

- CI maintenance: synthetic macOS PTY checks use the explicit macOS 26 Intel runner, retaining every test while avoiding the ARM runner capacity queue.

## 0.43.0

- Release maintenance: changelog checks now accept promoting every pending entry into a new version while preserving prior release history.
- Test maintenance: local checks, CI and releases allow fifteen minutes per race-test package; the runtime suite can exceed Go's default ten-minute timeout on macOS.

- Added: `cully setup --local --native-memory` makes sessions started without `cully run` load and save local memory, through the session-start hook only.
- Fixed: local SQLite memory on a network home (NFS, SMB) failed to open with `disk I/O error`; it now detects network filesystems on Linux and macOS, uses a rollback journal there and keeps WAL on local disks. Uninstalling all agents also clears the native-memory opt-in.

- Updated docs diagrams to Mermaid 13 with a local VitePress renderer, replacing the plugin restricted to Mermaid 10 and 11. Invalid diagrams show their source instead of breaking the page.
- Updated local memory to go-sqlite3 0.39.0 (SQLite 3.55.0) with wasm2go-compatible sqlite-vec bindings; existing memory files and vector indexes stay readable.
- Dependency updates: Go 1.27.5 (toolchain and images), Node 26.15.1, Alpine 3.25.1, `actions/checkout` 7.0.1, `setup-node` 7.2.0, `setup-go` 7.1.0, `docker/login-action` 4.8.0, `goreleaser-action` 7.3.0, and the Go modules go-toml 2.4.3, `x/term` 0.49.0, `x/vt` 0.1.2 and `jsonschema-go` 0.4.4. Mermaid and SQLite follow-up upgrades are listed above.
- The changelog check no longer fails Dependabot pull requests, which only change dependency versions.
- Fixed: text sent to Cully memory from the task UI kept the body of a private key (only the BEGIN line was removed); the whole key block is now removed.
- Tests: added fuzz targets for the stream, Codex line, apply-plan, transcript-tail, team-file, teammate and mention parsers, generated-secret property tests for the redactors, a migration rollback and closed-store test, data API status-mapping tests, and embed checks for the skills and self-hosted assets. Process-group, absence and paused-queue tests now wait on real conditions, and e2e tests fail instead of skipping when `CULLY_E2E_REQUIRED=true`.
- Evals: knowledge-update cases can name superseded notes, reports show a stale count, per-mode and per-ability scores, and optional precision and stale gates; the eval run now reports failed cleanup and refuses results it cannot leak-check. `evals.Run` no longer takes the unused run tag.
- Benchmarks: the website benchmarks use `dist/site` when it is built, check status in read loops, and `BenchmarkServer` no longer fails on a stale page marker; the load and benchmark notes no longer cite a missing revision.
- Fixed: the Android app's private-context lookup no longer fails every call (it required an argument its own allow-list rejected), and it now advertises only the arguments it accepts.
- Browser UI: removed narrow-viewport and touch-only CSS (the UI is desktop-only), restored the keyboard focus ring on the agent rail filter, and the diagram frame now keeps its one-hour cache header instead of being reset to `no-cache`.
- Docs: Teammates page is linked from the sidebar, docs index and browser UI reference; Privacy now lists the session `.log` and `history.jsonl` files that stay after a session, what `secure_delete` does not cover, and revision retention.
- Memory writes now also refuse JSON-quoted credentials such as `"api_key": "..."`, AWS access key ids, `sk-` keys, Slack tokens, Bearer tokens and JWTs.
- `history.jsonl` is created mode 0600 (existing files are tightened). Session logs older than 30 days are deleted at session end, `history.jsonl` is bounded, `cully uninstall --purge-data` removes both, and `docs/privacy.md` describes them.
- `cully setup --agent NAME` in the interactive wizard now installs into that agent instead of ignoring the flag.
- Document that a team admin may grant themselves a project role (audited, needed to recover a project), with a test.
- `make build` and `make install` now stamp the git version into every binary instead of reporting `dev`; `cully-data version` and `cully-web version` were added, and `make check` runs gofmt, vet and race tests as CI does.
- `cully-data` now refuses to start when the PostgreSQL schema is newer than the binary, instead of serving against tables it does not know.
- `cully ui stack --host-server` now fails with a clear message off Linux and rejects Docker-only flags (`--file`, `--env-file`, `--project`, `--prebuilt`, `--ssh-agent`) instead of ignoring them.
- The Mem0 image now runs as a non-root user (UID 10001) with a fixed model cache path. An existing `mem0-history` volume is root-owned: run `docker compose run --rm --user root --entrypoint chown mem0 -R 10001:10001 /app/history` once before upgrading.
- Base and deploy images are pinned to specific version tags (PostgreSQL 17.12, pgvector 1.0.0-pg17, Caddy 2.11.9, nginx 1.30.9, Go 1.26.12 for the website, and others); distroless and the bundled mcp-auth image are pinned by digest. `CULLY_MCP_AUTH_REGISTRATION=false` turns off open dynamic client registration in the bundled mcp-auth.
- CI hardening: the release workflow now uses per-job permissions and a per-tag concurrency group, refuses a tag that is not `vX.Y.Z`, has no `CHANGELOG.md` section or is not on `main`, runs `go vet` and race tests, and builds the release notes from the changelog. PR workflows cancel superseded runs and every job has a timeout, and the Changelog check now requires a new line under Unreleased. The e2e jobs set `CULLY_E2E_REQUIRED=true` so a missing stack fails instead of skipping, and the published data API image receives the release version. Removed a duplicate changelog bullet.
- Build with Go 1.26.12 (`go.mod` toolchain and the Cully, data API and UI images) to pick up fixes for 19 Go standard-library vulnerabilities (`net/http`, `crypto/tls`, `crypto/x509`, `html/template` and others) that the new `govulncheck` check reports against 1.26.8, and fix every `npm audit` finding in the docs tooling (DOMPurify, KaTeX, Vite) with package overrides so `npm audit --audit-level=high` passes again, and make the Trivy scan fail only on HIGH/CRITICAL findings (it counted every severity) after patching Alpine packages in the docs and website images and FastAPI, Starlette and Pillow in the Mem0 image.
- Security: eval command checks no longer inherit server credentials, MCP app HTTP connections no longer follow redirects or use plain http to remote hosts, and a world-readable UI token file now triggers a warning.
- Claude tasks now run Bash inside Claude Code's OS sandbox where the host supports it, and ask before every Bash command where it does not; the sandbox state shows in run info and the capability matrix.
- Bash risk rating now catches `git -C x push`, absolute-path commands such as `/usr/bin/ssh` and `/bin/rm -rf`, and wrapped commands as high risk.
- UI checkpoints no longer snapshot secret files (.env, keys, tokens), revert cannot touch files outside the worktree through symlinks, and the privacy docs now describe checkpoints.
- Failed sign-ins to the UI, /mcp and the data API are now throttled per client with backoff and logged, and the UI sign-in cookie holds a signed session value instead of the login token and is marked Secure behind a trusted HTTPS proxy. Existing browser sessions must sign in once more.
- CI now runs govulncheck, npm audit and a scheduled Trivy scan that fails on fixable HIGH/CRITICAL findings, Dependabot tracks Go, npm, Docker and Actions dependencies, and workflow actions are pinned to commit SHAs.
- Setup and uninstall now back up agent config privately (0600, bounded to 5 copies), keep a user's own /cully command, remove empty hooks.json files and the staged Cursor AppArmor profile.
- Fixed: `cully uninstall` now removes agent and MCP configuration before stopping Docker, and reports a Docker failure last instead of aborting early.
- Handoff now reports when git fails or times out instead of claiming a clean tree, and shows changed file names unquoted and sanitized.
- The installer no longer edits ~/.zshrc over SSH and backs it up before adding its PATH line.
- Fix the Claude plugin README's `cully mcp add --agent claude` flag and remove links to mobile-only reference files from the installed Cully skill.
- Fix advisor harness being dropped from session snapshots, make snapshot and journal rotation writes atomic, and always run the forwarded statusLine command in the usage feed.
- Fixed: the task diff view now shows git's error instead of "No changes yet." when reading the change fails, no longer cuts a long diff in the middle of a character, and a data race in the cached API answers is fixed.
- Fix: a Stop-hook check that times out is now always stopped, even when a child process escaped its process group, and it no longer inherits Cully credential variables.
- Fix: disk quota, context-limit and similar ordinary errors no longer mark a Codex or Cursor harness as out of usage.
- Fixed queued messages being lost when delivering them to the agent fails; they now stay in the queue in their original position.
- Fixed: a failed local UI database open is now logged once and reported with its cause instead of silently dropping writes.
- Fixed: stopping the advisor daemon now verifies the pid belongs to it and force-kills it if it ignores SIGTERM.
- Fixed: a team reply containing only a STANCE line is now reported as an empty reply instead of showing as a live empty one.
- Data API and remote store errors are now logged and distinguished (credentials rejected, payload too large), and bearer-token clients require https for non-loopback hosts unless `CULLY_ALLOW_INSECURE_HTTP=true` is set.
- Fix: listener startup errors now name the address and cause; OAuth issuer and JWKS URLs must use https (loopback http only with `CULLY_AUTH_ALLOW_INSECURE_LOOPBACK=1`); the UI's `/mcp` endpoint refuses cross-origin requests.
- MCP tool parameters now carry descriptions and bounds, list limits clamp consistently, `max_tokens` counts record metadata, and workspace read/write mix-ups name the right tool.
- Fix two Cully processes opening the same older memory file at once sometimes failing with "database is locked": the open now waits and retries (up to 20 seconds) while the file is locked.
- Local memory now overwrites deleted records, keeps only the newest 20 saved versions per record, and no longer treats an unreadable schema version as a fresh database.
- Mem0 projection worker no longer holds a database connection during HTTP calls, and projection updates now write the new copy before removing the old one.
- Fixed: workspace task checkpoints no longer clear the branch or session reference when omitted, and project maintainers can unshare or delete published learnings after the author leaves.
- Fixed: token verifiers and local owner configuration now share one owner-subject check that rejects padded and control-character subjects.
- Local recall now updates its search index incrementally instead of rebuilding it at every task start.
- Docs now state the correct private schema version (14), describe migrations 12-14, and a test keeps them in step with the code.
- Fix a race in the Codex task runner where several messages sent at once could each start their own turn: a second send now queues behind the running turn. `TestCodexRunnerConcurrentSendStartsOneTurn` failed about half the time before this.
- Give every scheduled job run an id (in the log, the history record, the `CULLY_JOB_RUN` variable and an agent job's bundle), persist its deadline, and have the daemon end a run that is still alive past that deadline after a restart, only when the process start time matches. Add `cully jobs show NAME` and `cully jobs validate`. See [scheduled jobs](docs/scheduled-jobs.md#run-ids-and-the-deadline).
- Add agent jobs: a scheduled job can have an `agent` block (a prompt, a folder, an optional harness and subscription token file) instead of a `command`, and the selected harness does the task read-only. Claude gets only Read, Glob and Grep, Codex keeps its read-only sandbox and Cursor its ask mode, with no Cully memory, web, edits or commands. Each run writes a sealed audit bundle (manifest written before the model starts, redacted output, result) under `~/.cully/jobs/runs/`, and the job card shows its `CULLY_RESULT`. Agent jobs are created by editing `jobs.json`; older binaries refuse a file that contains one. The full design, review findings and what is not built yet are in `docs/superpowers/specs/2026-12-19-agent-jobs-design.md`.
- Move **Background** to the top navigation bar (`#/background`) and **Memory** under Insights (`#/insights/memory`). The old `#/insights/background...` and `#/memory...` addresses redirect, so saved links keep working.
- Add a page for what a scheduled job did each time it ran. Each job card has a **Runs** button, and each row of its run history links to **What it did**: how the run was triggered, how it ended, the result it reported, and its redacted output. See [scheduled jobs](docs/scheduled-jobs.md#what-a-run-did).
- Fix `TestMCPConfigWritePreservesSymlinkAndMode` failing under a restrictive umask such as `077`: the test's fixture file now has its mode set explicitly instead of depending on the umask. No change to Cully itself.
- Keep one copy of each Cully-managed skill (`cully`, `cully-setup`, `cully-sessions` and the starter skills) in `~/.cully/skills/` and link it from `~/.claude`, `~/.codex` and `~/.cursor` under `.cully-runtime`, instead of writing a copy per agent. Links stay out of the agents' native `skills` folders, so plain sessions are unchanged; a skill you wrote or edited is never replaced, a plain copy from an earlier version becomes a link on the next `cully setup`, and uninstall removes only that agent's links.
- Tell you when the move of old state into `~/.cully/` skips a file because one already exists there. The skipped names are written to `~/.cully/MIGRATION-SKIPPED.txt` instead of being left behind silently.
- Make background workers and Claude tasks recover on their own: a dead-lettered worker is tried once more after a day (waiting longer each time it dies again, up to a week) instead of staying dead until you press Resume, and a Claude task that hits an overloaded service or a network error continues itself up to 3 times (after 5 seconds, 20 seconds and a minute) before it fails.
- Keep all Cully state in `~/.cully/`. Runtime state, logs and the UI database no longer sit in `~/.claude/cully-logs/`; the first run moves existing entries across without replacing anything already in `~/.cully/` (`CULLY_STATE_DIR` still overrides it). Tests now run with a throwaway `HOME`. A new Directory layout page documents what Cully saves, where skills go and how to link one into `~/.claude`, `~/.codex` and `~/.cursor`.
- Add opt-in self-healing for scheduled jobs: with `"self_heal": true`, a job that uses up its attempts or fails in a way that cannot fix itself is repaired by a tool-less model run that makes small exact replacements in the script and prompt files it names, backs them up, runs the job once to prove it and rolls back otherwise (2 repairs per slot, 4 a day; `jobs.json` is never edited). Retries of a failed job now back off (the retry time doubles each attempt, up to a day).
- Improve "Ways to work better": the coach now runs with no Cully memory tools (session text is untrusted), asks for patterns seen in at least 2 sessions and skips generic or already-suggested advice, and drops suggestions with no reason or step. A failed or empty run is no longer retried every tick, two runs cannot overlap, and a load error shows instead of looking like an empty card. "Apply" is now "Use suggestion…", with a repo note and a double-click guard.
- Document how to write a scheduled job script: where to keep it, how to add it to `jobs.json`, how to test it, and that Cully neither creates nor reads a scripts folder. See [scheduled jobs](docs/scheduled-jobs.md#write-a-job-script).
- Teach the Cully skill to create background work: it now picks between a scheduled shell job and a scheduled agent, adds a job to `~/.cully/jobs.json` only after the user approves the exact entry, drafts agents with explicit merge and push limits, and explains that a missed run is made up once when Cully next runs. Includes a Dependabot PR triage example.
- Use the selected Claude credentials for Cully's browser jobs, including session analysis, scouts and MCP checks. Subscription jobs try another available account when a token is rejected or reaches its limit.
- Count current session analyses consistently in the progress total and per-agent breakdown, and show older saved results separately. Missing transcripts no longer hold up the queue, and Cully can analyse them again if they reappear.
- Browser UI Inbox: the Snoozed filter now says "Nothing is snoozed" instead of showing a blank page, snoozed items have an Open link, and the snooze button reads "Until tomorrow" instead of the ambiguous "Tomorrow".
- Browser UI Team page: keyboard focus now returns to the Pause/Resume, Edit or Add teammate button after an action or Cancel instead of being lost on redraw, and the roster counters say Active and Paused to match the card badges.
- Browser UI Preferences: choosing a shortcut to rebind no longer swallows the next key you type after you click or Tab away (it now cancels), and the empty state says whether the search or "Changed only" caused it.
- Browser UI: choosing a mode in Setup no longer shows a validation error twice. A missing or malformed MCP URL now moves focus to the URL field, errors are announced to screen readers, and the two MCP checkboxes sit beside their labels.
- Improve code blocks in task conversations. A collapsed block now says how many lines it holds, Wrap is disabled while it is collapsed, a find match reopens it with the button state kept in sync, and screen readers no longer hear the Wrap, Collapse and Hide others state twice.
- Browser UI composer: pressing Enter while the `@` file list is still loading no longer sends a half-typed mention from the in-task box, deleting a template or clearing recent prompts now offers Undo, and the composer help lists the key that actually sends in each box.
- Browser UI: the first-run "Get started" checklist now actually appears on the New task page (it never mounted), the palette's `/` pages filter includes the Sessions pages, and its empty-search hint no longer mentions a Board page that does not exist.
- Browser UI: the Background work page now shows a Try again button when loading fails and recovers on its own once the server answers again (the error used to stay up), and the History of changes "Roll back" buttons are named after the change for screen readers.
- Browser UI: at a 1024px-wide window the top bar no longer overflows and clips the theme button; it tightens its section links and spacing as a last step.
- Fix shared transcripts and task call text leaking secrets. They now redact `client_secret` and other compound key names, Cookie and Set-Cookie values, npm `_authToken`, Stripe `sk_live_` keys, `curl -u user:pass`, Slack webhook URLs, short passwords and whole quoted passphrases. The transcript and call-parameter redactors now share one rule set.
- Fix setup and uninstall edge cases. `cully uninstall claude|codex|cursor|all` now also removes the Cully MCP entry it created (foreign entries stay). Setup checks every agent file and the existing MCP entry before writing, so a conflicting entry or an invalid Codex `config.toml` leaves nothing half-installed and no longer prints "Installed". `setup --answers` with a bad file fails before changing anything, settings backups are only made when `settings.json` changes, `setup --local` with no coding agent installed no longer creates `~/.claude` or `~/.claude.json`, and `cully ui --repo` rejects a folder that does not exist.
- Opening a corrupt memory database now says it is corrupt and suggests restoring a backup, instead of "invalid _pragma". Memory text containing NUL bytes or invalid UTF-8 is rejected with a clear error on every transport, and the private data API answers an oversized request body with 413 instead of 400.
- Browser UI: the Preferences page now has its own tab title instead of "Setup · Cully", and a bare `#/sessions/live` address goes to the Sessions list instead of calling a missing API. `docs/setup.md` now gives the real local memory path (`~/.claude/cully-logs/memory.db`, or `CULLY_STATE_DIR`) and says `uninstall --purge-data` leaves `cully.db`.
- Fixed repeated-work detection: a one-word goal no longer matches unrelated long goals, and real sessions that merely mention "advisor" are no longer dropped.
- `install.sh` now refuses to install when `checksums.txt` cannot be fetched or has no entry for the downloaded archive, instead of skipping verification. Set `CULLY_INSTALL_SKIP_CHECKSUM=1` to opt out with a warning.
- `cully eval advisor --max` with a value below 1 no longer crashes the replay with a slice panic. `cully eval` now rejects `--days` or `--max` below 1 and a negative `--live` with a clear message.
- Fix the advisor daemon. It rewrote every recent session snapshot every 3 seconds, which refreshed the file time, so an ended session never aged out and was rewritten for good; it now writes only when a rate changed. `cully _internal daemon` stop no longer deletes the pid file and reports success while the daemon is still running after SIGTERM; it returns an error instead.
- Fix two task bugs. Closing a task that had been continued no longer reopens it when its last run finishes stopping, and the first checkpoint in a folder with no commits (every non-git folder) now lists its files against the real empty tree instead of showing no changes.
- Fix the Savings page so the totals and the daily bars cover the same days (the totals reached into a day the bars did not show), and stop tasks with no folder being captured into memory under the project name ".".
- Make `--help` and `-h` exit 0 for every command that parses flags (`setup`, `workspace`, `ui`, `mcp serve`, `apply`) instead of exiting 1 with "flag: help requested". `cully status --help` now prints usage instead of treating `--help` as a directory, and `cully status --bogus` is an error.
- Fix two Codex and Cursor task problems. A message sent while Codex was refusing the current turn was never delivered; it now goes out after the refusal. A Cursor task that continues in a folder where Cully already wrote its block-rules file (`.cursor/cli.json`) no longer drops to read-only plan mode, and the file is listed once in `info/exclude`.
- Website: one damaged or just-reviewed testimonial no longer makes `/testimonials.json` return 500 for everyone, `cully-web` now finishes in-flight requests on SIGTERM instead of exiting at once, and the data API marks responses `Cache-Control: no-store`.
- Stop a double click on "Send to task" (review comments) or "Send to" (advisor advice) from sending the same message to the agent twice. The button now locks until the request ends.
- Fix two hook and permission hangs. A Stop-hook check that ran past five minutes was only half stopped: its child processes kept the output open, so the hook never returned; the whole process group is now killed. A task with more than 30 questions waiting for permission lost the oldest from the list, so it could not be answered and the task stayed blocked until it expired; waiting questions are now kept.
- Fix server settings: an IPv6 `CULLY_HOST` such as `::1` now gives a valid listen address, and a trailing newline or space in `CULLY_MEM0_URL`, `CULLY_MEM0_API_KEY`, `CULLY_DATABASE_URL`, `CULLY_DATA_API_URL`, `CULLY_DATA_API_TOKEN` or `CULLY_JWKS_URL` (common when a value comes from a secret file) no longer breaks startup or every Mem0 call.
- Fix `cully jobs` listing a weekdays job's next run on a Saturday or Sunday, and a next run for a one-shot job that has used up its attempts. Fix two job saves at once (two requests, or the page and another Cully process) losing one job, because `jobs.json` is now edited under a lock.
- Stop `cully mcp serve --url` and the CLI's connection to a running UI from following HTTP redirects. The sign-in token was attached to every hop, so a redirecting upstream could send it to another host.
- Fix two capture bugs in the memory store. A capture that changed a record's text without sending a new vector left the old vector in place, so the record kept ranking by words that were gone; the vector is now dropped and the record is listed as unembedded. A capture whose key was only whitespace passed the key check, was trimmed to empty and wrote a new unkeyed record on every call; it is now rejected.
- Fix two memory-sync bugs. Copying memory between modes now keeps a record's status, so closed and superseded records no longer come back as active on the target. A stopped backfill run now reports how many records are still to write; it used to subtract the unchanged and skipped sessions and could show 0 left.
- Fix `cully replay` counting checks with no recorded outcome as passed in its footer, and command labels such as `-u` for `sudo -u root go test`. Transcript measurement no longer drops a whole session because one line is over 8 MB; that line is skipped.
- Fix `cully replay` counting checks with no recorded outcome as passed in its footer, and command labels such as `-u` for `sudo -u root go test`. Transcript measurement no longer drops a whole session because one line is over 8 MB; that line is skipped.
- Fix three agent bugs. Two quick clicks on Run no longer start two runs of one agent. Approving an agent that is already approved no longer marks it unsaved. An agent edited while its save to Cully memory was running (mode, tools, schedule or scope) is no longer marked saved, so the change is sent on the next pass.
- Fix `cully apply` and `cully improve` skipping a second rule whose suggestion shared its first 48 bytes with an earlier one; long suggestions now get a hash in their marker, and clipped text no longer splits a multi-byte character. Rules written under the old truncated marker are added once more on the next apply.
- Fix session analysis bookkeeping: a re-analysis shared from an identical copy now clears the provisional flag (it was re-picked every tick and starved older sessions), the library counts an entry from an older analysis version as pending, and the Stop-hook signal reader skips one oversized transcript line instead of dropping every signal.
- Fix three setup config bugs. A symlinked MCP config (for example a dotfiles-managed `~/.codex/config.toml`) was replaced by a regular file and lost its permissions; it is now updated in place. `cully setup` no longer crashes on a Claude `settings.json` that contains only `null`. Replacing a Codex `cully` MCP entry that has a trailing comment on its header or a `[mcp_servers.cully.env]` sub-table now removes the whole old entry instead of failing.
- Fix `cully run` account selection: a damaged `~/.cully/run-account` file no longer exports an empty token, `export NAME=value` lines in the token file are read, and `--mode login` no longer fails on an unreadable token file.
- Fix three UI server edge cases. Two `cully ui` processes starting together could each create a different sign-in code and leave one with a code the file no longer held; the code file is now written atomically. The diagram frame was sent `no-store` instead of its intended one-hour cache. The `Authorization` scheme is now matched without regard to case (`bearer`).
- Fix the local UI store: a state folder whose path holds `?`, `#` or `%` now opens its own `cully.db`; a failed write during the legacy JSON import no longer sets the file aside or marks the import done; eval runs without an id no longer overwrite each other; recall on an unavailable store returns an error instead of panicking.
- Fix two Background work faults. A cached answer dated in the future (the clock moved back) made the result cache spin forever while holding the worker lock. A manual Run on a worker that was over its daily budget started silently instead of answering 409 while background analysis was paused.
- Stop `cully install` from making world-readable backups of `settings.json`. The `.bak.*` copy now keeps the original file mode (0600 when the mode is unknown), because `env` in settings can hold secrets.
- Make the desktop Memory page easier to scan with a compact storage summary, clearer search and filters, a record browser and editor, and expandable capture and import settings. Refresh backfill status when capture changes.
- Stop the Claude Stop hook from blocking every reply. `cully _internal continuity claude stop` returned a block decision after each useful answer, which forced an extra turn and printed "Stop hook blocking error" text into the chat each time. It now returns nothing, so installs that still have the hook stop blocking as soon as the binary updates. `cully setup` no longer registers it and removes an older copy, and the Claude plugin hooks and the setup status checks no longer expect it. The agent still gets the "save one record before finishing" instruction when the session starts.
- Fix the `cully run` account examples in `docs/agents.md`: `--mode`, `--token-file` and `--account` go before the agent name, because everything after it goes to the agent. Document the four memory tables that `docs/memory-store.md` left out: `entry_revisions`, `entry_refs`, `entry_links` and `embeddings`.
- Add opt-in, owner-private encrypted UI storage and two-way copy in Setup. Hosted memory supports browsing, revisions, pinning, forgetting and health checks through MCP (#141).
- Resume local uploads from Setup’s Sync page or `cully ui sync` with checkpoints for each machine and account.
- Session analysis skips token and hourly charges when the model cannot start, explains agent failures and daily limits, and tries another installed agent when no default is set and the first is signed out or over its limit.
- Add a CI job for the Mac app (`.github/workflows/macos-app.yml`): when `apps/macos` changes it runs the Swift unit tests, builds `Cully.app` with `scripts/build-app.sh` and checks the bundle's executable, icon and signature on a macOS runner. It has not run on GitHub yet, so the first run may need adjustments.
- Tighten the local memory store's vector handling and correct its docs. A vector with no model name sent to an index made by a named model is no longer stored, so two models' vectors cannot be mixed that way; the record is still saved and is listed as unembedded for the named model. An index of unnamed vectors can still move to a named model. Also fix a quoted phrase containing a one-letter word (`"open a file"`), which found nothing because the word was dropped from the phrase. A new vector clears any stale vector left at its record's rowid. `docs/memory-store.md` now describes `cully mcp serve` forwarding to a running UI (or `--url`), WAL mode, and a new warning not to run `VACUUM` on `memory.db`. Still open: a deletion that bypasses the store can leave an orphan vector (SQLite does not allow a trigger on a virtual table without relaxing `trusted_schema`, so there is no database-level guard; `cully_verify` reports orphans), and rowids are not protected against `VACUUM` beyond that warning.
- Fix several problems found in a review of the local memory store. Quoted and backticked queries are now exact phrases (words adjacent and in order) instead of an OR of their words, and identifier-like tokens such as `ERR_CODE_77` also match as a phrase. A filtered semantic search now searches exactly the records that pass the filter (up to 5,000; beyond that it examines the 4,096 nearest, the sqlite-vec maximum) instead of filtering the 1,000 nearest neighbours, which in a measured test at 50,000 records found about 3 of 118 matching records. File stores use WAL mode, so the UI and an `mcp serve` process sharing `memory.db` no longer block each other (a scratch test measured worst-case operation latency of about 0.6 to 0.8 seconds without it and about 1 to 2 milliseconds with it). Opening an older file from two processes at once no longer fails with "duplicate column name". Editing a record's text drops its old vector so it is embedded again. Search ties break by record order, the identifier weight for the meaning side rises from 0.3 to 0.5 and no longer applies to a bare four-digit number, and a new migration adds indexes for browse, forget and project lookups and limits the full-text trigger to text edits. Not changed: vectors are still removed by application code only (the health check reports orphans), entry rowids are not guarded against `VACUUM`, `docs/memory-store.md` still describes per-session `mcp serve` in places, and RRF k and the new weight are not tuned on real data.
- `cully run claude` (and `cully claude`) now take the UI's Claude account settings in the terminal: `--mode subscription|api|login`, `--token-file FILE` and `--account N`. With a token file, each run uses the next `CLAUDE_CODE_OAUTH_TOKEN_<N>` in turn, or the one you name; the file is the UI's `~/.cully/tokens.env` unless you pass another. Without these flags nothing changes. Messages name the account by number and never print a token, and Cully warns when the file is readable by other users. The terminal does not yet switch accounts by itself when one reaches its limit: exit and start the next one.

## 0.42.0

- Fix the memory store accepting empty, NaN, infinite and wrong-length embedding vectors; they are now rejected, and `Nearest` reports an invalid vector instead of returning nothing.
- Fix deleting a memory record leaving superseded-by, supersedes and link references to it on other records.
- Fix `cully_logs` failing with a schema validation error whenever the UI server had recent worker runs; MCP tests now also check every tool against another owner's records and against its declared output schema.
- Slash menu, harness info and `cully setup` share one table of where Claude, Codex and Cursor look for skills; Codex's `~/.agents/skills` and Cursor's project `.cursor/skills` now appear in the menu. `cully setup` prints where the Cully skill was installed for each agent and warns when that agent does not scan the location.
- Session analysis now spots alternating tool-call loops (A, B, A, B) as well as identical repeats, and names the looping call and count in its advisory.
- Each task shows a Verified, Unverified or Unknown chip in its header and in the task list, based on whether checks ran after its last edit; tool output in a task's stream carries a visible "tool output" label and accent.
- The `/` menu labels Cully's built-in commands that share a name with an agent command, and the Codex and Cursor menus say entries are inserted as plain text.
- The terminal health bar shows whether tests ran after the last edit (passed, failed, none since the edit, or unknown).
- Maintenance: CI fails when docs name a `CULLY_*` variable the code never uses or when eval gold data could be reachable from Docker task mounts; unit-test, lint and Trivy jobs have timeouts and the Trivy action is pinned to a commit SHA.
- MCP tools now declare destructive, idempotent and closed-world hints, so clients stop treating additive writes such as `cully_log` as destructive.
- Fix `cully doctor` and memory health never noticing records missing from the full-text search index; the check now uses SQLite FTS5's own integrity check.
- Fix the local memory database opening the wrong file, or failing to open, when its path contains `?`, `#` or `%`.
- Fix the Codex `/` menu not listing project skills from `.agents/skills`.
- Fix continuing a task with a message over the prompt limit being silently shortened; it is now rejected.
- Fix `cully_logs` returning a truncated first line when `ui.log` is large, and match open sessions started with `--resume=<id>` or `--session-id=<id>` to their transcript.
- Task feed: tool calls and their output now state running, done or failed, and are labelled as tool output, in text for screen readers and not by colour alone.
- New-task box: Effort is disabled with an explanation for Codex and Cursor, the `/` menu shows the agent's note about commands that may do nothing in chat, and a failed command load is retried instead of staying empty.
- Terminal health bar now names the repeated command in its loop warning (for example `Loop 3x go test`).
- Docs: remove the unimplemented `CULLY_ALERT_CHIME` setting and add a per-agent signal comparison (Claude Code, Codex, Cursor) to Connect an agent.
- Maintenance: CI now lints MCP tools for annotations and schemas, scans shipped skills and docs for hidden text, container-scans the UI image, and checks that the canonical Cully skill keeps portable frontmatter.
- Bring more of the agent windows into the Cully chat. The `/` menu in the new-task box and in a task's message box now also lists your own and the project's slash commands and skills for the task's harness (Claude Code, Codex or Cursor) plus the commands Claude Code reported, and inserts the one you pick. Options has a Model box (an alias such as `opus` or `sonnet`, or a full name) and an Effort menu (`low` to `max`, Claude Code only, checked before the task starts). A task's "How this task runs" dialog lists the tools each connected server offered. `GET /api/harness/commands` serves the menu.
- Fix session analysis stopping for good when the agent is signed out or over its usage limit. Claude Code prints those messages on stdout, so Cully only saw "agent exited unsuccessfully", counted each as a failed try and gave up on a session after three. It now reads both outputs and names the cause ("agent authentication required", "agent usage limit reached"); such account-level failures pause analysis for 30 minutes without using up a session's tries, and sessions that were given up on with the generic message are retried once.
- Give Cully for Mac an app icon: the Cully "C" on green, built from `apps/macos/icon/AppIcon.svg` with `apps/macos/scripts/make-icon.sh` and copied into the app bundle.
- Add two read-only MCP tools (#141): `cully_browse` pages through your records with the Memory page's filters (at most 50 whole records a page) and returns the facets, and `cully_revisions` lists the saved versions of one record. Both are scoped to the signed-in owner and work with the local SQLite store only. Pinning and deleting records stay in the browser UI and are not offered to agents.
- `cully mcp serve` with no `--db`, `--owner` or `--addr` now forwards to a Cully UI running on this computer instead of opening `memory.db` beside it, so agents registered by `cully setup` no longer add a second process on the memory file. With no UI running it opens the file as before. Checked against a real running UI: records written over stdio landed in the UI's database and only the UI process held the file.
- Stop a second process from opening the memory database while the UI serves it (#141, phase 2). `cully memory backfill` now writes through the running UI's MCP endpoint (using the UI's sign-in code) and opens `memory.db` itself only when no UI answers; the memory copy inside the UI reuses the UI's own service instead of opening the file again.
- Put the UI's own database behind a small store interface (#141, phase 3). Every caller now saves and reads documents, logs, settings and the session recall index through that interface and none reaches the SQLite handle, so a remote store can later replace the local `cully.db` without touching them. Behavior is unchanged: the local file is still the only store.
- Add `cully mcp serve --url URL [--token-file FILE]`, a stdio MCP server that forwards every tool call to a running Cully MCP server (the UI's built-in `/mcp`, or a hosted deployment) and opens no database itself, so an agent's stdio connection and the UI share one data path. The sign-in code comes from `--token-file` or `CULLY_MCP_TOKEN`. Without `--url`, `cully mcp serve` still opens the SQLite memory file as before.
- Stop showing the yellow "Cully MCP needs sign-in" chip in a task's header in Local mode, where the memory service is built in and has no sign-in. The chip and the `cully: needs-auth` server chip are shown only when memory runs through an MCP server.
- Show why session analysis is not progressing. When the model call that names and judges sessions failed (for example `claude advisor failed: agent exited unsuccessfully`), the Background page said "Never run. Last checked … nothing was due" and nothing was logged. The worker now reports "N tries failed and will be retried: <reason>" until a later check is quiet, and each failed try is written to the server log with its session and try number.
- Add three read-only MCP tools (#138): `cully_verify` checks that your records, full-text rows, vectors and embedding provenance agree, `cully_stats` counts your records by kind and status, and `cully_logs` returns recent local UI server log lines and worker runs, optionally for one boot id. All are scoped to the signed-in owner; the hosted backend reports `cully_verify` and `cully_stats` as unavailable, and `cully_logs` works only with the local UI server.
- Add Cully for Mac (`apps/macos`): a native macOS window around the browser UI, so the app has the same pages and features as the website. It starts or reuses the local UI and signs in automatically, adds native menus and shortcuts, and bridges what a web view lacks: desktop notifications, file downloads with a Save panel, file pickers, the microphone for hold-to-talk and report windows. Settings (⌘,) choose how Claude agents sign in: automatic, a running Cully, installed tools' own login, subscription tokens or an API key from a file, or one token or key kept in the Keychain; installed tools are listed. Built with `apps/macos/scripts/build-app.sh`. Launch and server start were checked on macOS; the window contents, notifications, downloads and microphone were not exercised by hand, and the launcher unit tests could not run without Xcode.
- Stop running the Android and iOS build checks in CI while the mobile clients are on hold. The client code under `apps/` is kept; restore `.github/workflows/mobile.yml` from Git history when mobile work resumes. This also drops the check that the bundled skill assets match `skills/cully`.
- Make the local UI server log and databases easier to verify (#138). Every line the background UI server writes to `ui.log` now carries the time, process id and a boot id; the boot id is also stored in the server record (`ui-server-<pid>.json`) and in each worker run, so a log line can be matched to the run that wrote it. `ui.log` is rotated at 1 MiB, records of dead servers are removed, failed `cully.db` writes are logged instead of dropped, and `cully.db` records a `schema_version`. The memory store gains a `Verify` check for orphaned vectors, missing provenance, stale text hashes and owner mismatches.
- Stop the local memory store from using a stale vector dimension. The dimension was cached in the process, so a rolled-back first embedding left it set with no vector table behind it (later deletes and semantic searches failed with "no such table" until restart), and a second process sharing `memory.db` (the UI and an MCP stdio server) kept the old value after the other created or reset the vector table. It is now read from the database inside each transaction. Filtered semantic searches still examine only the 1000 nearest neighbours, so a narrow filter on a large index can return fewer semantic matches than exist; that is not changed here.
- Join the Claude Code and Codex sign-in labels with a comma.
- Let a scheduled job report a structured result. A line `CULLY_RESULT {...}` in a job's output is stored with that run (redacted, up to 2000 characters), kept out of the output tail, and shown on the job card and in its run history. See [scheduled jobs](docs/scheduled-jobs.md).
- Run Claude Code and Codex tasks side by side with `ANTHROPIC_API_KEY` and `OPENAI_API_KEY`, or use an OpenAI key alongside Claude subscriptions. The browser shows each harness's sign-in mode and Codex keeps its saved CLI login.
- Build all four Cully executables with `make build` and install them in `~/.local/bin` with `make install`.
- Add role-based advisory teammates (#129): create, edit, pause and remove read-only personas with `cully team` or the browser Team panel, run them on the existing advisor workers with per-teammate and overall request budgets, talk to one with `@name` or run a multi-teammate discussion with deduplication and side-by-side disagreements, save a discussion summary to memory only on request, and hear replies through local open-source Kokoro text to speech (set up from the panel or `cully voice setup`, read aloud by default, with a speaker on every reply and hold-to-talk input; a clear unavailable state otherwise). Teammates with memory `none` get no memory tools and never receive your workflow profile. The panel has a technical console look. Includes a design doc and a recorded noise eval.

## 0.41.0

- Stop showing "Could not draw this diagram: it took too long" for a diagram that had not started loading. The 15-second limit now starts when the diagram frame has loaded, so a diagram below the fold or in a background tab is drawn once it is shown.
- Fix the **Subscription** chip in the header opening "There is no page called \"prefs\"". It now opens Preferences, and an old `#/prefs` address is sent to `#/preferences`. A new test checks that every `#/...` address written in the page starts with a route the page handles.
- Search memory by keywords and meaning together in Local mode. `cully_search` and `cully_recall` now merge the keyword ranking (BM25) with the nearest-vector ranking by reciprocal rank fusion (k=60, up to 50 candidates from each side) whenever the query has a vector from the model that made the stored ones, either sent as `embedding` or made by the UI-embedded service with the local model set up (`cully embed setup`), then apply the filters and `max_tokens` as before. Quoted strings skip the meaning side and identifier-like queries (error codes, paths, flags) give it a small weight. Each result gains `match` (`lexical`, `semantic` or `both`); with no model or no vectors the search is the keyword search it was, and MCP-mode retrieval is unchanged. No reranker yet. A built-in evaluation reports recall@5 and MRR on a small fixture with a fake embedder; real-model quality has not been measured.
- Stop showing "could not send the task" when Claude refuses a token and exits before it reads the task. The failed send is now reported only when no rejected token or spent quota explains it, so a task that moves to another token no longer shows a stray error, and the token failover tests no longer depend on timing.
- Add soft sounds for more of what happens in the UI. A finished task now chimes even while you are looking at it (quieter), a new agent or job proposal, a confirm dialog and a message with a button each get a short note, and error messages the lower pair; plain confirmations stay silent. Three switches in the Inbox settings (**Finished tasks**, **Problems and approvals**, **Proposals and dialogs**) choose what plays, at most one sound plays every 1.2 seconds, and nothing already on the page at load makes a sound. Audio is switched on at the first click or key press, so browsers no longer keep the chime silently muted, and the settings say so until then and have a **Test sound** button.
- Show what is going on inside a task. A task with subagents, workflows or background shell jobs running gets a live line under its title in the task list (counts and the latest action), a count chip in its header that opens an Inside this task panel, and an entry in a new Working inside tasks section on the Overview and Background work pages. Claude reports all three kinds; Codex and Cursor report only the tool calls in flight, so that is all they show, and the panel says so. It is built from lines the harness already sends: no model calls, no conversation text stored, commands never copied.
- Let agents narrow memory lookups and preview writes. `cully_search`, `cully_recall`, `cully_recent` and `cully_context` accept optional `kind`, `area`, `project` and `status` filters (invalid values list the allowed ones) and a `max_tokens` cap on the returned text, results show each record's kind, key, status, rev, updated time and confidence, and `cully_log` and `cully_capture` accept `dry_run` to report created, updated, unchanged, locked or duplicate-candidate without writing. Both modes behave alike and Mem0 metadata is unchanged.
- Move to the next subscription token when Claude rejects one. A task no longer fails on an expired or revoked token while another token in the file works: Cully notes which token it skipped, keeps the work so far, continues on the next account, and does not try the refused token again until restart. A task fails only when every token is rejected (the message says how many). Tokens that have only hit their usage limit are still waited for, as before.
- Stop proposing an agent that already exists. The proposal check and the "update instead of add" filter now see every agent, including ones in folders hidden from the session library, so a same-name idea becomes an update of that agent. A proposal already waiting under the name of an existing agent is shown as an update of it, and creating an agent with a taken name now says to edit that agent or pick another name.
- Give memory records a richer, versioned schema in both modes. The SQLite file now migrates through numbered steps (0002 adds a stable `key`, `kind`, `area`, `project`, `status`, `refs`, supersession, a revision history and a lock, and notes each vector's provenance) and PostgreSQL gets the same columns in migrations 012 and 013. A new capture operation upserts by key, skips an unchanged source fingerprint, and never overwrites a locked or hand-edited record. `cully_log` accepts the new fields as optional extras, invalid `entry_type`, `kind` or `status` errors list the allowed values, and a new `cully_schema` tool reports them with the backend's capabilities. Existing records and callers are unchanged.
- Capture what Cully learns into memory automatically. The memory-sync worker now records each analysed session (`session/<id>`: goal, outcome, problems, lesson), each finished task (`task/<id>`) and each approved agent (`agent/<id>`: name, role, folder name) by key through a new `cully_capture` tool, so a repeat updates one record instead of adding a copy, an unchanged source writes nothing and a locked or hand-edited record is never overwritten. Text is redacted first and no transcript is stored. **Setup, Your mode, Memory capture** pauses it or leaves folders out (default on, kept in `cully.db`); a hosted server older than the schema keeps the earlier plain notes and is asked again after an hour.
- Add a **Memory** page (`#/memory`) to review what Cully remembers. In Local mode it lists records with filters (kind, area, project, status, source, pinned) and text search, shows a record's revision history, edits its text (which marks it yours so capture never overwrites it), pins it, deletes one record or forgets a whole session or folder, exports everything as JSON, and carries the capture pause and folder opt-out beside a line naming the mode and the database file. In MCP mode it says plainly that the server's tools cannot list, pin or export and shows no records.
- Notice duplicates by meaning, locally. In Local mode `cully embed setup` installs BAAI/bge-small-en-v1.5 (fastembed, a private Python environment, no new Go dependency; `CULLY_EMBED_MODEL=all-MiniLM-L6-v2` selects the smaller one) and the UI then checks agent and job proposals by meaning as well as by wording, saying which decided, and reports records a capture resembles without merging them (a locked or hand-edited record is never merged into). Vectors are stored with their model name and thresholds are kept per model (`cully embed calibrate`); a model change clears and rebuilds the index. Without the model, or in MCP mode where Mem0 owns embeddings, the checks fall back to word overlap and say so. The default thresholds are unmeasured guesses and real-model quality has not been measured.
- Backfill memory from sessions Cully already analysed, so you do not start empty. `cully memory backfill` (and **Setup, Your mode, Backfill memory from past sessions**) previews first: it counts the sessions, estimates tokens and lists what would be created, updated or unchanged, and writes nothing. A run then captures newest first by key with no token limit unless you set one: it goes on until memory is complete or, with a hosted server, every Claude account is out of budget, then stops and says when one comes back. It reuses the stored analysis with no new analysis call, honouring the capture pause and the folders left out, and is stoppable, resumable and safe to repeat. The same page can copy memory between Local and MCP mode after a preview and an explicit confirmation, by key (`legacy/<hash>` for records without one), never automatically.
- Update the WebAssembly runtime (wazero 1.8.2 to 1.12.0) that runs the local SQLite memory store. CI saw an occasional "wasm error: out of bounds memory access" panic while the first vector table was created; the cause was not reproduced locally, so this upgrade is a likely but unproven fix.

## 0.40.0

- Add a live card to **Sessions, Session insights** that keeps itself current while session analysis runs: the session being analysed now, done out of total, rate and time left, an hourly chart, progress by agent and recent results. It no longer disappears once recommendations exist, and the **Naming and judging sessions** worker on **Background work** gains a **Watch live** link to it.
- Make the Setup mode step clear and changeable. Once a mode is chosen, the step shows **Your mode** in full: the database files in use with their full paths, sizes and what each holds, row counts, how each of Claude Code, Codex and Cursor is connected right now, how recall works, what leaves this computer, and whether other computers share the memory. **Change mode** reopens the choice.
- Fix switching modes failing with "already has a different cully server". Setup now lists each agent and what it currently points at, and **Replace and switch** copies each configuration file to a `.cully-backup-` file first and replaces only the `cully` entry. Nothing is written until you confirm.
- Correct the Local mode description, which said it registers no MCP server: it registers the local one the cully program runs.

## 0.39.0

- Show your words as you speak. While the microphone is listening, the text box fills in about every second and a half from what has been said so far, then the final pass replaces it when you stop. Text already in the box is kept, and a recording that catches nothing puts the box back as it was.
- Make the Setup session-analysis panel live. It refreshes every few seconds and shows the session being analysed now, how many are done out of the total with a progress bar, how many are waiting, the rate over the last hour and the time left, a 24-hour chart of sessions analysed per hour, progress by agent, the sessions finished lately, any that could not be read and why, and the token budget used today. When nothing is running it says why: analysis is off, paused, at its limit, between checks, finished, or run by another Cully process.

## 0.38.2

- Set up voice from a popup. Clicking the microphone before the speech model is installed now opens a **Set up voice** popup that explains the one-time download, lists the three steps (Python environment, faster-whisper, speech model) and shows a progress bar with how much of the model has arrived. When setup finishes, the popup closes itself and the microphone starts listening. Closing it early leaves setup running and the Speak button shows its progress, and a failed setup shows the reason with a **Try again** button.
- Make a failure in the loop recipes test report the real `start` error instead of crashing on a nil task, so an intermittent CI failure shows its cause.

## 0.38.1

- Add `cully ui --memory local|mcp|auto` to pin how the UI keeps memory at startup: `local` uses SQLite files on this machine, `mcp` uses the Cully MCP, and `auto` (the default) detects it from the agents' MCP setup. The flag wins over `CULLY_MEMORY`.

## 0.38.0

- `cully ui --mode subscription|api|login|auto` chooses how Claude agents sign in, with `--token-file` for an env file that holds `CLAUDE_CODE_OAUTH_TOKEN_N` subscription tokens and an `ANTHROPIC_API_KEY` under commented headings. A chosen mode fails fast when its secret is missing and ignores the others. `--tokens` still works.

- Make buttons, icon buttons and tabs the same height across the board, team, task views, modals and composer, including compact density, by using the shared control sizes.

## 0.37.1

- Add the Tavric Labs contact email, admin@tavric-labs.net, to the website footer, the Team mode roadmap card and the product direction page.
- Make the website say where local mode keeps your data: SQLite files on disk (`cully.db` for the UI and `memory.db` for notes), with keyword search and sqlite-vec recall by meaning from agent-supplied vectors, and correct the memory section, which described semantic recall as Mem0-only.

## 0.37.0

- Rework the website homepage around the browser product: one task can span many sessions across Claude Code, Codex and Cursor, with a short explanation of how Cully reads a task first. Say plainly that Cully is a solo meta-harness today and that Team mode is a possible future direction, pursued only if community adoption shows a clear need.
- Audit the documentation against the UI screens, terminal commands and setup: correct the UI tour's first screen and stale storage and harness descriptions, document local setup paths, and note that hosted-memory exact-call saves run on Claude only, with a guard so a Codex or Cursor default no longer silently launches Claude for them.
- Show how agents sign in and the default harness in a chip at the top right of the browser UI (Subscription, API key or CLI login, plus Claude Code, Codex or Cursor), linked to Preferences. When `cully ui` starts with a subscription token file and no default harness has been chosen, tasks and background work default to Claude Code, because the tokens only sign in Claude; an explicit default still wins.

## 0.36.0

- Stabilize release checks by waiting for scheduled-job workers before restoring the test clock and isolating setup tests from cached harness-version probes.

- Add a server-wide default harness picker for Claude Code, Codex and Cursor. New tasks, named agents and background AI work inherit the selected harness; tasks can override it, running work keeps its harness, and Preferences and Background work show the current choice.

## 0.35.3

- Refresh the documentation and website against the current CLI: document Claude subscription and API credentials for `cully ui`, `cully task`, `cully curator` and newer `replay`, `impact` and `eval` flags, correct stale schema versions, Codex setup notes and roadmap items, lead the website with `cully ui` and `cully setup --local`, make the browser UI the documented primary path with the terminal wrapper as an advanced option, and remove the dated harness review and token-efficiency plan pages.
- Resolve symlinks in the task worktree directory so agents that report their physical path, as on macOS temp and home paths, show project-relative file paths and resume correctly, and make the Go test suite start from a resolved temporary directory so it passes on macOS.

## 0.35.2

- Keep advisor reports owned by their harness when `cully apply` or a task suggestion rewrites them from an unwrapped terminal, and make the harness a required argument across the advisor APIs. Start only one advisor daemon per state directory, with an atomic pid file that is removed only by its owner. Keep session reports, snapshots, logs and the state directory private to the user (0600/0700).
- Keep the advisor inside the harness that launched the session. Panes, reports, hooks, queued jobs and panel status now carry the owning harness (Claude, Codex or Cursor), so one harness's skills, agents, plugins, MCP servers and advice no longer appear in another's. Codex MCP servers are read from `config.toml`, disabled servers are skipped, and Codex no longer inherits Claude's project `.mcp.json`.
- Store SQLite memory timestamps in a fixed-width UTC format so time-range filters and ordering stay chronological within a single second.

## 0.35.1

- Fix task creation for Codex and Cursor when Claude is not in use, recognize Python unittest checks across browser and terminal feedback, and avoid duplicated Cursor progress messages.
- Keep redacted task report summaries available after a UI restart, and keep composer Options clear of the desktop header. Make the Makefile guard regression deterministic on case-insensitive filesystems and session-count fixtures independent of the current hour.

## 0.35.0

- Detect AppArmor restrictions on Linux user namespaces during Cursor setup and explain sandbox startup failures. `cully setup --cursor-sandbox` prepares a profile for the actual helper path under user-local Cully data and prints validation and administrator install/load commands, without changing kernel settings or disabling Cursor's sandbox.
- Match the task Board to List with flat task rows, shared search styling, quieter status columns and consistent primary actions and empty states.

## 0.34.2

- Simplify top-level CLI help around `cully ui` and essential commands; move the detailed command list to `cully help --all`, keeping existing commands available. Start the README quickstart with the browser UI.

## 0.34.1

- Remove unused styles for the browser header's retired More menu.

## 0.34.0

- Task rail, Requests: each message is listed by a short summary written in the background (one cheap advisor call for up to 12 messages), never the plain prompt, which no longer leaves the server for this list. While a summary is being made the row says "Summarising…"; if the advisor is unavailable or fails twice, a trimmed first clause is shown instead. Automatic "You have gone quiet" nudges are no longer listed as requests.
- Hook suggestions can no longer write through a symbolic link: a linked `.claude` folder, settings file or backup file is refused.
- Hook suggestions: when many sessions in a project that changed files ended without a check and the project's build files say how to check it, the Advisor proposes a Stop hook that runs the check when the agent finishes and sends a failure back. **Add the hook** writes it to the project's `.claude/settings.local.json` after a backup and keeps other settings; **Hooks Cully added** on Harness removes it. Adds `GET /api/hook-suggestions`, `POST /api/hook-suggestions/{id}/{accept|dismiss|remove}`, `GET /api/hooks-added` and the internal `cully _internal hook-check`.
- AGENTS.md suggestions: the task rail has an AGENTS.md section for the task's project, and Harness lists them for your busiest projects, from the research on context files: a commands-only starter when there is no file, a line naming the check command, removing a structure tour or README repeats, and trimming long rule lists. Adds `GET /api/agents/{id}/instructions`.
- Harness roadmap from failure logs: failed tool calls seen in at least 3 sessions on 2 days are grouped by project and kind of call and turned into suggestions (the working command for AGENTS.md, a read-before-edit rule, an MCP server to check).
- Docs: the 0.33 features are now documented (question card, task rail Requests and Health, goal rules, task names, agent proposals, using and improving agents, eval repeats, cost by kind of request), along with self and hosted memory modes in Setup, Choose a mode, Configuration, Privacy and the Quickstart, and a Memory store page in the sidebar.
## 0.33.0

- Self-hosted memory service: `cully mcp serve` runs the same MCP tools as the hosted deployment over a SQLite file (`~/.cully/memory.db`) instead of PostgreSQL and Mem0, on stdio for a coding agent or on streamable HTTP with `--addr`. Text search uses FTS5, and recall ranks by meaning with sqlite-vec when the coding agent passes an `embedding` on `cully_log` and `cully_recall` (Cully never runs an embedding model; without one it falls back to text search). Adds `cully_tasks` to list accepted tasks in both modes. Releases stay `CGO_ENABLED=0`. See docs/memory-store.md.
- `cully start` (same as `cully ui`) now embeds the memory service: without `--mcp-url` it serves the self-hosted SQLite service at `/mcp` on the UI's own address behind the sign-in code, and with `--mcp-url` (or `CULLY_MCP_URL`) it uses a hosted deployment instead. `cully setup --local` now registers a stdio MCP (`cully mcp serve`) in each agent instead of none; setup never overwrites a different `cully` entry and `cully uninstall` removes only the one it made. In self mode the UI's own saves (agents, task and session links, and the records you consent to sync) go to the embedded service in-process, with no model call, and are visible to an agent running `cully mcp serve`. See docs/memory-store.md for the design.
- The self-hosted memory file waits for other writers (the UI and an agent's `cully mcp serve` share it) instead of failing with "database is locked"; `cully start --mcp-url` checks the address before starting (https, or http to this machine only); `cully uninstall --purge-data` now also deletes `memory.db`.
- Chat: when the agent needs an answer from you, the task shows a question card with the question, its choices as buttons and a box to write your own answer (Cmd/Ctrl+Enter sends); the generic Yes / No chips are hidden while a question waits. Claude tasks are told to end such a message with a single `Question:` line.
- Task rail: a Health section gathers the counts Cully already keeps (edits, edits since the last check, checks passed and failed, the same command failing) under one word: On track, Edits not checked, Checks are old, Last check failed or Repeating a failure.
- Task box: when what you type is the job one of your agents does, a hint under the box offers Ask @name instead (a click puts the name in front). It matches words, so it costs no tokens.
- Insights, Savings: a new "What each kind of request cost" list splits tokens, tasks and the average per task by what the task was asked to do (feature request, debugging, question and so on).
- A task's goal now only grows on its own: a message can add a requirement and the goal updates at once, but rewording the job, dropping a requirement or changing what done means is held until you press Update the goal or Keep the goal, whatever the model called the change. Cully checks this in code, so a model that mislabels a removal as small no longer deletes anything.
- Agent evals can run each case several times: "Run each 3 times" on the Evals page runs every approved case three times and marks each case Passed all, Flaky (passed some) or Failed all, so a lucky pass no longer looks like a working agent. An attempt that errors because the agent could not run is not counted either way. It uses three times the tokens.
- Continuing a session that belongs to a task (Resume on Sessions, Continue from a session) now carries on that task: same name instead of "Continue: ...", and the new session joins the task's list of sessions. "Start a new task with a handoff" keeps the task's name too.
- Task names follow what the session analysis found without being changed behind your back: a weak name (a bare id, a "Continue:" name) is still replaced at once, but when the analysis says the work was something else, the task rail offers the better name and description once for each analysed session, with Use this name and Keep mine. Adds `GET /api/agents/{id}/rename` and `POST /api/agents/{id}/rename/{accept|dismiss}`.
- Background job proposals use the same by-meaning look at your sessions as agent proposals (one set of advisor calls, kept for 6 hours and shared), try the next pattern when the strongest is held, and see the commands the repeated sessions really ran, so a chore worded differently each time can still become a fixed-command job.
- Task rail: a new Requests section lists every message you sent the task, sorted by kind (feature request, debugging, question, review, refactor, tests, docs, deploy and release, other) with a count per kind; clicking one scrolls to it in the chat. The kind comes from a keyword score, so it costs no tokens. Adds `GET /api/agents/{id}/requests`.
- Agents page: cards in a row now share one height, the role text keeps a common size (the full text is in its tooltip) and every card's actions sit on the same line at the bottom. The empty recommendation box no longer says nothing was found while agents it proposed are listed below it.
- A reviewed agent's proposed update can no longer ask for more tools than the agent has or change its schedule other than switching it off, whatever its notes or run summaries said; only the instructions can change.
- Agent proposals find repeated work by meaning, not shared words. The advisor reads one short line per recent session (across all folders, then at each of your busiest folders on its own) and names the jobs you keep doing, such as deploy and verify, reviewing a handoff or diagnosing the same failure; Cully checks each against the sessions it cites (at least 3, on at least 2 days) before it can become a proposal. Before, goals worded differently never matched, so most machines saw no agent at all. It also tries the next pattern when the strongest is held, checks every 12 hours (after 5 new sessions), and the proposal can be an agent you hand work to mid-session with `@name`.
- Agents learn from how you use them: Send to this task and a new Not useful button on an `@agent` answer are counted, kept as a short note the agent reads before its next answer (only your question is saved, never the answer), and every 5 runs or answers Cully reviews the agent's instructions against how its runs ended and your verdicts and proposes an improved version as an update you accept or dismiss.
- Agent answers from the task chat are now checked: when an answer names files, Cully looks for each one in the task's worktree and says under the answer whether they all exist or which were not found. Each agent on the Agents page shows how many answers it gave, how many named only real files and how many you passed on to the task.
- Task chat nudges: when a task's turn ends with the same command failing twice or more, or four or more edits and no check run, Cully adds one note saying so (once per kind per task). It uses counts Cully already keeps, so it costs no tokens.
- Agent proposals now read what the repeated sessions actually ran: the proposer is given a short excerpt of the real calls from the evidence sessions (failures first, secrets removed) instead of only titles and summaries.

## 0.32.0

- Voice (the mic button): every recording failed with "could not read that recording" because `pip install faster-whisper` now pulls PyAV 19, which no longer accepts a keyword faster-whisper passes when it opens audio. Setup now pins `av<17`, an existing install is repaired automatically the first time it hits that error, and the message now says what went wrong.

- Harness, Overview: a new "Your workflow" card. It lists the size and per-request cost of your CLAUDE.md and AGENTS.md files and flags long ones; when many sessions that changed files never ran a check, it shows a Claude Code Stop hook you can paste (Cully changes none of your files or settings); and "Find habits missing from your files" reads your recent prompts once and lists repeated habits no instruction file states yet.

- Harness: its page styling had stopped applying since Harness moved into Setup (the rules were keyed to a page id that no longer exists). The tab now carries that id again, so the cards, server rows and switches use their designed layout and the On/Off word no longer overlaps the "Check again" button.

- Harness, Connected servers: a new "What your servers cost, and whether you use them" table sets each MCP server's estimated tokens per request against how often your own Claude Code and Codex sessions called it in the last 30 days, and says which servers are unused or rarely used. Session scans now count MCP calls per server (sessions are rescanned once, locally, with no new model calls).

- Task chat: ask any of your agents with `@name question` (the `@` menu lists them first). The agent runs read-only on the task's worktree and its answer appears in the chat with a "Send to this task" button; nothing reaches the task agent until you press it.

- Each task now keeps a living goal built from your own messages: small changes (an added or dropped requirement) update it and show in the chat with Undo, big ones (a contradiction, a different job) ask you to update or keep the goal. The advisor reads the goal and says once when the work has outgrown it. One advisor call per message that could change the goal, at most 30 an hour.

- Agent suggestions can now also come from a stage of the engineering process you keep doing by hand (deploy and verify, review, release notes, dependency checks), named for its role so it is easy to `@` mention.

- Background analysis can finish its first pass without limits: turning analysis on from Agents or Background work, or choosing "Finish faster, skip the limits", skips the hourly limit and daily token budget for session analysis and the agent and job proposals until every session is analysed, then the limits return. Pausing or turning analysis off ends it.

- Agents and Background work now say what is happening while there is nothing to recommend yet: analysis off (with a button to turn it on), "Setup is analysing your sessions" with a progress bar toward the 20 sessions needed, or "Nothing to recommend yet" once they are analysed. The recommendations appear on those pages themselves. Adds `GET /api/sessions/analysis` for the status.

- Scout: when Claude is not signed in or is at its usage limit, the run now fails with that reason instead of being saved as a finished scout whose "result" is the text "Not logged in"; other failures also say what went wrong. An empty task-graph box no longer shows as a stray outlined pill under the New task button, illustrated empty states on Insights and Improve are centred as a whole, and the rules interview no longer offers hidden folders such as .claude as something you work on.

- Even out the Sessions list: every row now has the same width of action button, time column and eye icon (the button used to be 177 to 183px wide depending on its label), and the Sort drop-down no longer cuts off "Best match or newest". Setup sections use the same underlined tabs as Sessions and Insights, and the Preferences storage list and buttons start and end on the settings' own edges. Every text box and drop-down now shares one height (36px), text size and inner padding, including the sync card's machine-name box, which was 26px tall with browser-default padding.

- Stretch the empty-state boxes on Tasks, Agents, Sessions, Setup and the Inbox to the page frame instead of leaving a 520px box floating in the middle or on the left (the Agents one also no longer overhangs the page margins).

- Make the Setup rules interview a general questionnaire about what you work on and how you like agents to behave (what you work on, tests, new dependencies, scope, docs, tone, plus the existing ones), saved as the `dev-workflow-rules` skill. Analyse my sessions now also reads your own recent prompts (scrubbed, in memory only, never stored), suggests up to six repeated habits as a "Habits seen in your prompts" question or says "No change", and starts a background redraft of `dev-workflow-rules` that you approve before anything is written. Habits that look like links, secrets or instructions are dropped.

- Line up the contents of Insights and Preferences with the page frame: rows inside a card (Biggest tasks, Advisor suggestions, each setting) start and end at the card's own edges instead of sitting 14-16px inside them, the Scout empty-state box spans the panel, the Preferences settings fill the page width with every control ending at the right margin, and the Overview's sync box only appears when sync is in use (it was a box holding one sentence saying MCP mode only).

- Give Insights, the Inbox and Setup the same left and right page margins as Tasks, Sessions and the other pages: Insights ended 43px (144px on a 1920px screen) closer to the right edge, the Inbox applied its padding twice, and the Setup checklist was an 880px column on the left. The Insights content now ends at the shared right edge on every screen width.

- Play the soft two-note chime for notifications by default (it was off), and always chime for a request to approve a tool call, even with Play a sound switched off (quiet hours, a muted task, or switching approval alerts off still silence it). Settings you have already saved are kept.

- Stop the New task box ignoring a pasted image and a dropped file: a pasted image now says images cannot be sent from this page yet, a small dropped text file is added to the prompt as a fenced block, and an image, an over-large or a binary file is refused with a message naming it (before, the box did nothing and the browser could open the dropped file in place of the page).

- Speaking into the follow-up box of a running task no longer sends what was heard by itself: the words go into the box to read first, because that box has no visible "Start as soon as I stop talking" setting. The microphone button's tooltip also goes back to "Speak the task" after a recording instead of keeping "Turning it into text…" or "Listening".

- Tidy the Advisor page: style the suggestion filter chips (they were unstyled grey square buttons with the count glued to the label), keep each suggestion's buttons on one line so every row stacks the same way, and make the task groups and the list of quiet tasks panels like the Suggestions card, with the advice cards nested inside them without a second shadow.

- Give every panel, stat tile and worker card on the Insights, Sessions, Harness, Setup, Improve, Agents and Inbox pages one design (same border, radius, shadow, padding, title and stat-number size). Lay the Insights Overview out as two equal columns instead of three boxes of three different heights, make the Usage limits card one short block per account, line up the three harness tiles, and use one padding for empty-state boxes.

- Stop cutting the agent's messages off at 2000 characters in the task chat: a long answer is now shown whole (up to 30,000 characters, and a longer one says it was shortened). Tool calls and results keep their short previews.

- Update the task panel snapshot test for the rail sections that were removed, so it no longer expects "Other harnesses".

- Show "Open now" on Sessions as soon as the sessions answer arrives instead of waiting behind the rest of the page's first refresh (it stayed on "Looking for open sessions…" for seconds on a slow load).

- Hold the place of the task graph steps in the left rail while they load, so the cards below no longer drop about 120px when they arrive.

- Clear the "Running …" line above the chat box (and the spinning tool row) when the agent moves on without an answer for a call, such as a denied or timed-out approval, instead of leaving it on a command that is no longer running.

- Make the UI read as one system: Tasks, Setup and Inbox page titles now match the other pages, the Agents header buttons share one height, number fields in forms follow the standard control height, and "Tasks tab" is now "Tasks page".

- Setup: choosing MCP mode now checks the MCP URL and says what is wrong instead of saving a blank or malformed address; Build my rules, Use MCP mode and the Check now buttons show progress and cannot be double-clicked, a failed Check now re-enables its button and names the cause, a failed Analyse my sessions says so, and keyboard focus moves to the next interview answer.

- Sessions list: the three-dot menu on the last row is no longer cut off at the list edge, the time and quick-look eye line up on every row, "Show more" keeps keyboard focus on the first new row, and Summarize in the Resume dialog no longer fails with a script error. The Sync progress bar now shows its real width, a failed fetch of other machines' sessions says so with Try again, and choosing "Other machines" keeps this machine's list hidden after a redraw.

- Fix Start a scout turning the Advisor page into "Page not found"; refreshing Overview, Savings or scheduled jobs (Refresh, period buttons, Run now, Pause) now keeps the page on screen instead of flashing a skeleton, and keyboard focus and a half-typed scout question stay put through any redraw, including Background work. A usage limit above 60% or 80% now shows amber or red instead of green, and the account chip no longer stretches across the card.

- Polish the shell overlays: closing the command palette with Esc returns focus to the Search button instead of the page body, Enter on an empty result list no longer closes it, Esc in a palette opened over the About dialog closes only the palette, the Inbox popover's Esc listener no longer lingers after it closes, the bell and theme buttons announce expanded or collapsed, and plain toasts show one at a time so they stop covering the Tasks page's New task button.

- New task composer: the Options, tool, "How should it work?" and Templates/Recent/slash menus now stay inside the window at any height (opening upward or scrolling when there is no room below), Start shows a spinner while it starts and ignores a second Ctrl+Enter, the busy-slots message says where to queue, the unsent prompt survives a page reload, the follow-up box leaves more of the conversation visible in a short window, and dismissing the setup banner returns focus to the prompt.

- Polish the task detail pages: the Summary, Checkpoints, Changes and Graph tabs show a loading state instead of a blank panel while they load; the header buttons stay put when a task finishes while you watch; the Changes match count no longer pushes Hand off and More left as you type a filter; the diff refreshes at most every two seconds while a task works; the plan head and an opening checkpoint show where focus and loading are.

- Make the task chat follow a streaming answer exactly: new messages now land at the bottom at once instead of gliding there, which left the view up to 60 px short and one step from losing its place; the running-tools dot no longer restarts its pulse on every call, Latest, Home and End respect reduced motion, the Stop and Resume bars are not redrawn under a click, and a stopped marker no longer pulls you away from older messages.

- Tidy the Tasks screens: long titles on board cards stop at two lines instead of running to seven, the list shows a loading placeholder and, when empty, a New task button.

- Keep the Tasks board and list steady while they update: a refresh now changes only the lanes and rows that changed, so hover, focus, an open row and selections stay put, and the Working lane no longer jumps for a moment as its over-limit note is redrawn. The list also refreshes itself every few seconds, relative times stay current, and its columns line up from row to row.

- Make page changes feel immediate and steady: following a nav link no longer freezes the page for most of a second before it cross-fades, the new page no longer dips to blank during the fade, hover and press feedback lands inside 100ms, and the 2-second refresh no longer rebuilds the whole task list or the task header (so a click or hover on Stop and More is not lost mid-press). The Home and End jump in a task honours reduced motion.

- Stop the task header from shifting when you click Stop: the button keeps the width of "Stop now", so Watching, Task details and More stay where they are.

- Fix the Advisor page failing to load ("The server sent data this page did not expect") whenever there was advice to show: a helper that a refactor had removed is back. A page that still cannot be drawn now says what went wrong and logs the cause to the browser console instead of a vague sentence, and a failing eval-facts card no longer takes the whole Advisor page down.

- Mark a tool call finished in the task chat as soon as its own result arrives, even when several calls run at once or the turn ends without an answer, so rows no longer spin forever and the group no longer says "Running" after everything is done.

- Show the Cully mark and the name "Cully" on the agent's messages in the task chat instead of the harness name; the harness stays in the tooltip.

- Sessions screens: draw the trend lines and the meter on the Session insights tiles (they were solid black blocks), give the filter menu plain rows instead of default button chrome, line up compact session rows, keep closed-terminal rows readable instead of faded, keep keyboard focus on the show/hide closed sessions link, align the session page's back link with the page, and fix unclear copy on the tiles, empty Evals and unsummarised sessions.

- Stop a long state chip such as "Waiting on a tool: Bash" from running over the time in the Tasks list; it now truncates with the full text on hover.

- Keep the "This task" label in the task rail on one line, and line the task graph card up with the rail's other cards.

- Show the Copy path, Copy diff and editor buttons in the Changes view at full contrast instead of half faded.

- Make the time on the selected task in the rail readable in light and dark mode.

- Keep the message actions (Copy, Link) from covering the first line of a message, and drop the doubled focus outline around the follow-up composer.

- Show toasts below the task header while a task is open so they no longer cover Stop, More and Details, and drop the success check from approval requests.

- Make the "New task" link on the "task is not running any more" page open the New task composer instead of the task list.

- Make links in task messages, the sorted Harness column heading, the share-link box, the numbered steps and the small accent links in task details readable in dark mode, Graphite and Harbor.

- Keep white labels on buttons and badges readable when you point at them, in dark mode, Graphite, Harbor and every accent colour.

- Show the full description under each Preference instead of cutting it off with an ellipsis.

- Make the large numbers on Session insights and the tab hover colour readable in dark mode.

- Keep the New task Options popover inside the window, scrolling within itself, instead of letting its lower half run off the bottom of the screen.

- Make the selected tab label (Sessions and Insights) and the counts on the Harness cards readable in dark mode and in the Graphite theme.

- Line the Setup pages up with the other pages' left margin and width, and keep tab and segmented-control widths from changing when you pick a different one.

- Stop the top navigation from shifting sideways when you switch pages by keeping the active tab at the same text weight.

- Keep the Go test suites independent of a `CULLY_STATE_DIR` set in the developer's environment, so fixtures no longer write to live Cully state.

- Drop the duplicate "New task" button from the empty task list; the header already has one.

- Record in the contributor guide that the browser UI supports desktop browsers only, not mobile or narrow layouts.

- Show the signed-in account name in the browser UI even when the server runs under a UID with no system account, as in the Docker task server.

- Add a native Linux service that serves the browser UI and runs tasks with the host user’s agent logins, Git configuration and toolchains.

- Document Docker task SSH access, live rollout checks, and host-side Git handoffs for agent worktrees.

- Make buttons, icon buttons and tabs the same height across the board, team, task views, modals and composer, including compact density, by using the shared control sizes.

- Give prebuilt Docker task servers a local account entry for their configured UID and support forwarding an SSH agent to tasks.

- Restore Continue for saved tasks and let users choose an available workspace when the original folder is missing.

- Put session insights and evals under Sessions and replace the Insights Activity feed with a compact, responsive navigation panel.

- Give opt-in cross-machine sync its own background worker with pause controls and usage estimates.

- Retire the VS Code extension and its release package. Use the Cully browser UI for tasks, session history, and handoffs.

- Let Claude tasks use configured API credentials or subscription tokens directly. Ask for Claude Code login only when the CLI reports missing authentication.

- Give task chat more room by removing the conversation toolbar and streamline the job and ledger test fixtures.

- Add opt-in cross-machine sync for reduced session records, agent drafts and workflow rules through the configured Cully MCP.

- Give the browser UI a sign-in form and keep sessions independent across Cully servers sharing the same host. Add a Docker UI stack with separately reloadable frontend and task server containers.

- Give task chat and its composer the full workspace beside the left rail. Open the full graph, summary, checkpoints, and changes from Task details. Delivered messages disappear from the queue immediately and stay visible in chat.

- Prevent simultaneous slot releases from starting the same queued task twice and leaving another task waiting.

- Use fake command binaries in job suggestion tests so validation is independent of tools installed on the test machine.

- Keep browser UI requests within Cully's API, normalize all tabs in checkpoint file labels, and update tests for the redesigned navigation and task views.

- Show sent messages only once in task chat and let users remove a message that is still queued.

- Make Tasks, its buttons, and the surrounding workspace adapt to narrower windows. Keep task search focused while filtering, show task details inline, and make the task sidebar available on small screens.

- Make the Tasks list and the task rail compact. Each task in the Tasks list is one row (state, title, one line of what happened, time, the same buttons) with a caret that opens the details, and a group shows 8 rows at a time. The rail beside an open task shows only the state dot, the title and a time.

- Make pop-up messages small: they sit at the top right under the bell, show two lines at most, and a long one has a Read more link that opens the rest. The Insights page is now at `#/insights` and the old addresses and redirects (`#/dashboard`, `#/board`, `#/tasks`, `#/background`, `#/agent/`) are gone.

- Remove the More menu from the top bar. The bar is now Tasks, Sessions, Agents, Insights and Setup. Dashboard is renamed Insights (its address `#/dashboard` still works), and Preferences is now a tab of Setup next to Checklist, Harness and Improve. `#/preferences` still opens it.

- Redesign the browser UI for desktop and drop the phone layouts. The top bar is Tasks, Sessions, Agents, Dashboard and More. Tasks and the Board are one page with a List and Board switch, and New task has its own page at `#/new`. The Dashboard sidebar goes from nine pages to five: Savings is a tab of Overview, Scout of Advisor, Evals of Session library and History of changes of Activity. Setup now holds Harness and Improve Cully as tabs, with a checklist that leads with what is not done. Agents and Preferences are simpler. The task window has a quieter title row, a compact Calls table, a shorter Graph and a cleaner Changes tab. Old addresses such as `#/board`, `#/harness` and `#/dashboard/evals` still open the right page.

- Remove the task window's Queue tab: a message waiting for the task shows in the chat as a plain dimmed message, without queue labels, buttons or a note. Fix Background work showing "Could not load the background work list" on an install with no runs or workers yet.

- Maintenance: two event-paging tests no longer wait 90 seconds for a task that was already finished, and the Background jobs page wording left in worker descriptions and the suggestion button now points to Background work.

- Simplify the task window's side panel. The Queue tab shows only while messages are waiting, the Graph tab drops its colour key and lists each step as one compact row (the phase, the tool's name, the time, and a small icon that opens the step on the large graph) with the reason for a step as quiet text on the connector.

- Move the browser UI's pop-up messages to the bell. They now appear as small cards at the top right under the bell instead of a wide card in the middle of the page, and the bell shows how many came in since you last opened it. Everything said is still kept in the bell's Recent list.

- Add a `session-advisor` skill (`skills/session-advisor/SKILL.md`): it reads a session's instruments (context, loops, checks, files, errors, cost, time, queue) and replies with one to three lines in one fixed format, `LEVEL|instrument: reading -> control`, using the advisor's existing WARN, CAUT, ADV and HANDOFF levels. It is read only: it never edits a file and never runs, resumes or finishes the task it advises on. It is not installed by setup yet.

- Make the Session library less crowded. It opens on "Sessions to look at first" (5 at first, Show more for the rest) and the full list. The totals, the two-week chart, where the time went, the good-session habits and how sessions ended moved to an Insights tab. The analysis card shows on the first tab only when analysis is off or unfinished.

- Simplify the browser UI's Board. The "Open in your terminals" table is gone because Sessions already shows those sessions, with a link there when any are open. The "Background work" list shows only while something is actually running, under "Cully is also working on", and links to the Background work page. The search box is wider, the syntax hint and scope note show only while you use the search or the filters, and the task count is no longer repeated beside the "All tasks" pill.

- Fold two Dashboard pages into pages that already show the same thing. Session health now lives on the Session library (how sessions ended, which to look at first, Make an eval, and the good-session habits), and the duplicate copies of those on the library's insights card are gone. Background jobs now sit under the workers on Background work as a Scheduled jobs section. The old `#/dashboard/health` and `#/dashboard/jobs` addresses still open the right page, and the sidebar goes from 11 pages to 9.

- Make the task graph easier to read: the large window opens on the whole trace when it stays readable, and otherwise on the latest state with the steps before it in view instead of an empty canvas. Arrow labels sit above the steps so the next step no longer covers them, and the Graph tab cards no longer say the phase twice or label a Claude run "Session Code".

- Move Agents and Dashboard out of the browser UI's More menu into the header. They fold back into More, after search and the inbox label, when the header is too narrow, and More keeps their badge. An open task window no longer lists the tasks a restart interrupted; they stay on the Tasks home and the All tasks page.

- Fix the browser UI on a phone: the Sessions list controls (Group, Sort, Compact) wrap instead of forcing a sideways scroll, a long folder path in Open now wraps instead of being cut off, and the Get started counter stays on one line.

- Make browser UI unit tests independent of the calendar and speed them up by limiting large transcript fixtures to prompt-size coverage and marking completed task fakes as finished.

- In the browser UI, Claude subscription tasks skip accounts with exhausted quota and resume in the same worktree on an available account when a turn hits a limit. Tasks wait for quota when every configured account is exhausted.

- Make the browser UI's API faster on a large library: heavy answers (library, setup, harness versions) are built ahead and served from a kept copy that refreshes in the background, JSON answers carry an ETag and answer 304 to a client that revalidates, and JSON is compressed after it is hashed. A task keeps at most 5000 events and a capped number of sessions, tool calls are forgotten once answered, and `GET /api/agents/{id}?tail=N&before=SEQ` and `/events?tail=N` serve a window of a task's events. API answers stay `no-store`.

- Opening a long task in the browser UI no longer replays its whole history. The page draws the latest 200 messages, streams from there, resumes after a reconnect without repeating anything, and offers "Show earlier messages" to page back. The conversation and tool records the page keeps are bounded however long the task runs. The Sessions search box now has a short prompt that fits on a phone, and the "Summary so far" card no longer pushes the message you are reading when it appears.

- Fix a data race in the scheduled-jobs test clock that failed the Unit Test workflow.

- Declare HTTPS egress to the Cully data API in MCP Runtime server metadata so memory calls can reach the remote service after administrator approval; update deployment CLI pins to preserve the egress metadata.

- Session analysis counts first and asks the model second. How a session ended (Finished, Partly done, Failed, Stuck, Limit reached, Abandoned, Running, Nothing asked, Unclear) is now worked out from the record at no cost (last check result, loops, interrupts, a limit message, unanswered last request) with a confidence and the evidence behind it, shown as a chip with a "why" tooltip; the model writes the title and story and judges only what the facts leave open. Cursor outcomes say "not recorded" instead of guessing. Titles are checked (60 characters, not generic, no secrets) and fall back to the owner's own request. Prompts are scrubbed of keys, .env lines, auth headers, URL passwords and emails and capped at 24000 bytes; analysis follows a daily token budget (150000 estimated, `CULLY_ANALYSIS_DAILY_TOKENS`) shown on the Session library, retries back off and end in a dead-letter state with the reason, an unchanged session is never sent again (including after a touch), identical resumed copies share one analysis, and Reanalyse on the session page forces a new read. Version 2 analyses migrate without a model call. See [the browser UI](docs/ui.md).

- Background work page (More menu, palette, `#/background`): every automatic worker with what it does, cost class, last and next run, tokens against a daily budget, Pause, Resume, dry run and Run now. Adds a shared worker registry with single-flight, daily budgets, backoff and dead letter, and a result cache so identical model inputs cost nothing. Pause background analysis is separate from Pause new work. Overlapping coach remarks are folded into agent, job and rules suggestions, rules overlaps are flagged, and a near-copy of a dismissed rules draft is no longer shown again. See docs/background-work.md.

- Agent proposals pass a gate before anyone sees them: at least 3 sessions on 2 days, a similarity check against agents, jobs, rules, skills, waiting and dismissed proposals ("Similar to agent X (82%)"), simplest-tool routing to a job, rule or skill, an expected-value line with a stop rule, a cap of 3 waiting, a 30 day rest for dismissed ideas (sooner with new evidence), and expiry when the sessions go stale. Held-back ideas are listed with their reason. New Housekeeping card on the Agents page and `GET /api/agents/health` flag overlapping, never-run, failing, empty, repeating, idle and one-off agents; it only suggests, and pause and archive can be undone.

- Add an eval quality report to the Evals page: a suite health score with plain parts, near-duplicate clusters with a suggested keeper, no-signal (always pass), always-fail, flaky, stale, never-run and judge-only flags, cost against value, regressions with the commit range, and pass^k for repeated runs. Infrastructure errors and timeouts are now separate from failures, a run whose counts already settle the verdict skips the judge, session cases run on the program they came from, and suite runs follow a budget (per run, per day, 20% sample of saturated cases). Housekeeping suggestions retire or restore cases only when you click; nothing is deleted. See [the browser UI](docs/ui.md).

- Add `cully ui status` to list the browser URLs of running Cully UI servers without starting one.

- Add task recipes, chosen when you start a task: Factory, Test first, Debug, Fix and Best of N. A recipe is a brief plus, for some, a loop around the agent, so it works on Claude, Codex and Cursor; the list is `GET /api/recipes` and a task names one with the `recipe` field. Best of N runs 2 to 4 options of the same task, needs a Done when, and marks which options passed but never picks a winner. The judge runs on Claude, and Cursor runs edit recipes without permission cards. [The research page](docs/research.md) says which paper each recipe rests on, how strong that evidence is (abstracts read, not full papers), and what Cully does not offer (role-based agent teams, debate, self-critique with no external check) and why. See [the browser UI](docs/ui.md).

- Polish and audit the browser UI: a shared look across pages, keyboard and screen-reader support (skip link, labelled landmarks, a command palette that is a combobox, dialogs that keep focus), a banner and automatic recovery when the server goes offline, a signed-out banner, drag handles for the task list and side panel that also work from the keyboard, segmented controls and listboxes for filters, and queued messages that fold into one line. A contrast check (`node scripts/ui-contrast.js`) covers the key colour pairs.

- Add a Queue tab to the task window's right-hand panel: the messages waiting for the model, in delivery order, with Send now and Remove, beside Graph, Calls, Changes and Summary.

- Add MCP Apps, a read-only viewer behind `CULLY_MCP_APPS=1`. Expanding a finished call to an MCP tool that declares a `ui://` app shows Open app; Cully reads the app from the server itself and shows it in a sandboxed frame with the call's input and result, with no access to the page, the network or the model. Apps cannot call tools in this release. See [the browser UI](docs/ui.md).

- Add `cully curator`, a background process that keeps the session library up to date with no browser open: it names and summarises sessions, retitles tasks with weak names, refreshes suggestions and saves summaries to memory, following the analysis switch on the Sessions page. `cully curator --once` does one pass, for a schedule. Only one process indexes at a time (a lock decides), and a UI that is not the indexer re-reads what the curator wrote. A task in a folder with no git now gets checkpoints, diffs and revert too, from a private git repository under Cully's own folder; nothing is added to the folder, and Cully refuses folders that are too broad or too large. The session page replaces the tool list with a playable graph of every tool call, and task cards on the home page share one size.

- Add Factory mode, a choice beside Edit and Plan only when you start a task: you describe the goal and the acceptance scenarios, the agent specifies, plans small tasks, builds and verifies, and a reviewer that holds your scenarios decides when it is done. Scenarios can be kept hidden from the agent (any task with Done when has a Keep these checks hidden option), so it cannot write to them. Setup now installs the `cully-sessions` skill (how to read Claude, Codex and Cursor sessions and what to capture), four short starter skills (`cully-spec`, `cully-verify`, `cully-handoff`, `cully-repo-map`), and offers ready-made agents (Independent reviewer, Handoff keeper, Loop breaker) and a nightly checks job before there is any history, each with the sources it rests on. A copy of a skill you edited is never overwritten or removed. See [the research behind Cully](docs/research.md), which also lists what is Cully's own choice with no source behind it. Also: session search that matches several words, a tool call's parameters on the session page with an export, a new Improve Cully section, a redesigned Advisor, tokens by kind of work, and background retitling of tasks with weak names.

- Open a dedicated page from Sessions, Session library, or Session health to review the goal, summary, health, tool calls and results, edited files, and available usage. Search recent sessions and continue from a session handoff. Generate or refresh more specific titles and summaries from the session page.

- Add a guided Setup page and an interactive `cully setup` wizard, a dev-workflow rules interview with approval before anything is written, the shared rules skill linked into every harness (Claude Code, Codex, Cursor), suggestions of agents and background jobs from your sessions, and a guide to choosing local or MCP mode. See [Set up Cully](docs/setup.md) and [One machine or many?](docs/choose-a-mode.md).

- Add `cully ui`, a browser UI for running agents. Give it a task and Cully gathers context from the project journal, optionally recalls memory and scouts the web, then starts a Claude agent in its own git worktree on the next OAuth token from your tokens file; you keep talking to the agent while it works. Agents appear on a shared board that flags two agents editing the same file and tells each new agent what the others are doing. Each agent has a full-branch diff against its starting commit and a handoff you can continue in a new agent, and agent tool activity lands in the Cully journal so status, replay and handoff see it. The Dashboard tab shows status, timeline, replay, handoff, suggestions, impact, jobs and rescue. It listens on 127.0.0.1 by default and always requires a login token; token values are never shown or logged. The header shows whether the Cully MCP is connected for Claude, Codex and Cursor, and an Authenticate MCP dialog runs each agent's own login command and takes the pasted redirect address when the browser is on another machine. `cully run --ui AGENT` (or `cully claude --ui`, `codex`, `cursor`) prints a link to the UI before the agent starts, starting a localhost-only background server per repository on first use, and `cully ui url` prints that link on demand; set `CULLY_UI=1` to show it on every run. Agents can work together through Cully: it warns both agents when they edit the same file (`--no-conflict-alerts` turns this off), lets you send one agent's latest reply or diff to another, and starts a read-only review agent for any agent's change. The Sessions tab lists every Claude, Codex and Cursor session open on the machine across folders (`--hide-sessions-in` keeps chosen folders out), the Dashboard has Advisor and Scout sections with live progress and a button that sends advice to its agent, handoff is a plain summary, and the header shows how agents sign in or that Cully is in local mode, where one SQLite database holds everything and a notice explains it is less efficient than the Cully MCP. The page can also do what the terminal does: set up an agent, connect the Cully MCP, start the advisor, run a job now and start a scout, and a bell turns on tab, sound and desktop notifications for anything that needs attention. The Sessions list defaults to the agents you started Cully with. See [the browser UI](docs/ui.md). The page also has a folder chooser that starts an agent in any writable folder (and can set up git there), a board with a task queue, comments on diff lines that are sent to the agent, Markdown replies with tables and code blocks, an Harness permissions page for the tools headless agents may use, Resume and Fork for past Claude sessions, a session library that names every past session, a health score with loop and unverified-change signals, evals made from completed sessions and run with a judge, a workflow coach, a persistent scout and advice history with an hourly advisor-driven scout, and an optional loop that verifies, steers and judges an agent until its checks are met. What Cully starts for one job is now called a task; Agents are named workers with a role, instructions, tools, a folder, notes they keep between runs and an optional hourly or daily schedule. Each task shows the tokens it used and how much came from the prompt cache, and the Harness permissions page can limit tasks to chosen connected MCP servers, which saves tokens, a Harness page with what each of Claude, Codex and Cursor has set up (servers, skills, hooks, plugins, commands) and, for the harness tasks run in, its permissions, a panel beside every task with its context window, usage limits, tokens and cost, Cursor and Codex sessions in the library with a badge for the harness they ran in, agents saved to Cully memory in Postgres through three new MCP tools (`cully_agent_save`, `cully_agents`, `cully_agent_delete`, with migration 011), connected servers as cards with their tools, prompts and resources in a popup, a Board that redraws only when something changes, a Workflow rules page that drafts the global dev-workflow-rules skill from your sessions, shows the diff, asks you to approve it with a notification and writes it for each harness that has a skills folder, agents that review a finished task's work and send their concerns back into it, an Advisor inbox that gathers every suggestion (agents, background jobs, tips, workflow rules, scout digests) where you approve or reject them, background-job proposals that add one fixed command at a time you choose to `~/.cully/jobs.json` only when you approve, an Evals page that explains evals and tests your agents (drafted cases you approve, answer-only runs, a judge, a flag when an agent changed), an Activity feed of what happened across Cully, a scout that gives at most one search an hour while you work and a merged digest every 12 hours, keyword recall from past sessions in local mode (SQLite FTS5, no model call), Continue as a task on every session of any harness (Claude, Codex, Cursor) using its handoff, Resume and Fork of a session in a folder with no git, a Speak button that starts a task by voice (a speech model on the server, audio never kept or sent anywhere), tasks in any folder with or without git, a card in the task window that asks you before a task uses a tool it is not allowed to yet (allow once, allow for the task, or deny), a clearer Harness page (what to look at, the three harnesses side by side, server cards by state with tool counts and filters, and a server popup with grouped, searchable tools marked by what they do), tasks kept in the database across restarts with every session from any harness and a Continue button, a kanban Board, a plan checklist and live activity line in the task window, agent and job proposals that are rare, strong and one at a time, a task overview with the sessions each task spawned, Close and Continue, tasks and session summaries saved to Cully memory (PostgreSQL, indexed by Mem0), a Needs you button that answers any task's permission question from anywhere, a shareable task report, a first-run summary of your own sessions, stuck detection with a Nudge button, a risk label on every permission card, risky commands that ask instead of being blocked, per-task cost and turn limits, a checked list of what Cully can do with each harness, and the Savings page now shows what finished tasks really used and what the prompt cache and that choice saved.

## 0.31.1

- Remove a leftover Claude status line on setup. Releases before 0.27 wrote `cully _internal statusline` into Claude's `settings.json`; that command is gone, so plain `claude` showed an empty bar and `cully run claude` forwarded every refresh to it. `cully setup` and `cully uninstall claude` now remove only that exact entry, `cully run claude` stops forwarding to it, and a status line you wrote yourself is never touched.

## 0.31.0

- Add scheduled jobs. The Cully daemon starts a command you list in `~/.cully/jobs.json` once a day after a local time you choose, detached and at low priority, with no `launchd`, `cron` or `systemd` entry. A night missed while the computer slept or no Cully session was running is made up at the next check; a new job waits for its first scheduled time, runs one at a time, is retried after a failed attempt up to a limit, and is stopped with its child processes after its timeout. `cully jobs` lists jobs and when each is due, and `cully jobs run NAME` runs one now. Jobs are exact argument lists with no shell, started in your home directory, and Cully refuses a file that group or others can write; Cully itself never creates or edits it. State updates are locked across the daemon and `cully jobs run`, a timeout also kills descendants that ignore SIGTERM, and a corrupt state file is moved aside rather than overwritten. See [scheduled jobs](docs/scheduled-jobs.md). Set `CULLY_JOBS_DISABLE=1` to stop the daemon from starting jobs.

## 0.30.0

- Stop `cully apply` from writing into the repository. Rules and skills now go to Cully's own notes for the project, `~/.cully/skills/projects/<name>_<id>/`; no instruction file, skill folder or `.mcp.json` is written in the repo and no command is run. MCP servers and commands in a suggestion are listed as manual steps. One folder serves every worktree and clone of a repository and survives an owner or organisation rename, and a session started in the project is pointed at its notes. `cully improve` is unchanged.
- Change the advisor's Apply request to the same rule: do not edit the repository, save rules or a skill through `cully apply`, and describe MCP servers as steps for you. The Cully skill and its plugin and mobile copies say the same.
- Add optional `risks` and `undo` to optimization proposals, ask the advisor to fill them, and have the plan request explain benefit, risks and undo before you accept. Plans saved without them stay valid.
- Cut an oversized `dev-workflow-rules` skill at a line with a notice, instead of ignoring it whole, and add the newest 2 KiB of its `references/lessons.md`, within the existing 12 KiB limit.
- Fix the published-CLI retrieval E2E fixture to use opaque session references, and check its inputs against the memory contract offline.

## 0.29.1

- Restore model, context, token and quota instruments inside `cully run codex` and `cully run claude` after the status-line removal. Request native feeds only for the wrapped child, preserve saved settings and explicit overrides, and keep Claude's existing user callback working.
- Show Cursor's selected model from native hooks and label context/token samples reported before compaction. Keep unavailable input/output totals unknown, clear stale samples, and isolate callbacks by live pane and native session. Add CLI pseudo-terminal and regression tests for all three agents.

## 0.29.0

- Add a VS Code extension beside Agent Chat with a live Cully dashboard, theme-aware section colors, harness readiness, session health and MCP details. Keep Advisor, Scout and extra details collapsed, and let users add advisor suggestions as editable chat prompts.
- Launch Claude Code, Codex and Cursor through `cully run`; show session risk in the status bar and provide read-only status, replay, handoff, harness, impact and improvement views without changing agent or terminal configuration.

## 0.28.0

- Support Warp for `cully run claude` and other agents. `WarpTerminal` now passes the terminal check; setup gives manual Nerd Font guidance (Settings → Appearance → Text) instead of rewriting Warp settings.

## 0.27.1

- Restore trackpad and wheel scrolling for alternate-screen agents that do not request mouse reports. Cully now turns each wheel notch into arrow keys for them instead of dropping it; agents that request the mouse still receive real wheel events.

## 0.27.0

- Make the session sidebar opt-in with `cully run --sidebar AGENT` (`CULLY_SIDEBAR=1` still opts in); the list costs 24 columns, so plain runs keep the full width.
- Support Ghostty, iTerm2, Kitty, WezTerm and Alacritty in the Cully terminal. They speak the mouse, keyboard and sync protocols Cully needs, so the brand allowlist is now capability-based; Warp stays unsupported with its own guidance. Ghostty's embedded Nerd symbols are accepted as-is, while the other added terminals get manual Nerd Font guidance instead of a rewrite of their settings.
- Reject session renames that duplicate another session's name, keeping the numbered sidebar unambiguous; session creation already guaranteed unique names.
- Add a left sidebar of named sessions to the Cully terminal. Start a new session, switch between them and rename them from the window; each keeps its own agent, input and scroll position, and they end with the window.
- Activate Cully only through `cully run`. Hooks (including plugin hooks and the PreToolUse guard) are gated on the run marker, the skill and workflow skill move out of the agents' skill folders, and setup no longer writes Codex `AGENTS.md` guidance, so direct `claude`, `codex` and `cursor-agent` launches stay native.
- Remove the Cully status line and its `_internal statusline` command; the Cully panel is the one display. Preserve native TUI behavior: unknown modified keys such as Shift+Right reach the agent whole, Cully shortcuts are opt-in with `CULLY_SHORTCUTS=1`, the Codex footer is no longer overridden, and native terminal modes, cursor and clipboard integrations pass through.
- Remove `cully setup --all --prepare`; setup starts the stack in one command, and OAuth deployments create their configuration directory before the first run. Rework the end-to-end tests for the new product: setup leaves direct agent launches native (checked by running every installed hook outside `cully run`), and a pseudo-terminal test drives `cully run` through Shift+Right passthrough and the session sidebar.
- Support macOS and Linux only; remove the Windows stubs and build tags.
- Keep headless/SSH service setup from installing desktop fonts or changing the account's login shell; direct users to local terminal setup. Verify the installer's quoted absolute setup commands.
- Focus the supported UI on macOS/Linux native terminals with required zsh + Oh My Zsh. Remove Warp's preference adapter, custom scrollbar and conditional mouse workarounds; identified third-party terminals receive native-terminal guidance.
- Apply the required shell and Nerd Font preset automatically during setup, with private backups and restore instructions. Select MesloLGS Nerd Font Mono at 14 pt on macOS or 12 pt on Linux to render icons such as the home glyph U+F015. Preserve unrelated preferences and reuse existing shell installations.
- Add terminal-only setup and check/configure/shell/test/restore commands. Verify Unicode/icons and colors through explicit visual confirmation; observe wheel, divider and advisor gestures and report incomplete checks honestly. Keep SGR/legacy wheel routing, modified gestures, ordered input and Page Up/Down history access. Preserve Esc immediately followed by mouse input so closing the advisor cannot swallow the next scroll gesture.

## 0.26.0

- Analyse completed user-prompt windows every 12 prompts by default, then scout current Claude Code, Codex or Cursor documentation, practical articles and primary research papers. Filter findings against the task and remembered workflows; keep immediate local warnings active between analyses.

- Remember repeated procedures across sessions with owner-scoped optimization evidence and saved skill, workflow, plugin, tool, process or harness plans. Add `cully_optimization_save`, `cully_optimizations` and versioned `cully_optimization_decide`; deduplicate observations by session/window, preserve user decisions and project source notes through Mem0. Schema version 10 adds pattern/evidence storage; migrate before starting matching data/MCP services.

- Restore Warp conversation scrolling before and after opening the advisor, including over the compact panel. Scope Codex workers to real Cully MCP registrations instead of creating an invalid synthetic server, isolate public scouts from configured MCP tools, and report pattern recall alongside memory and research.

- Stop creating duplicate plugin marketplace submission issues on every release; keep one ongoing checklist in #72 for the latest release.

## 0.25.1

- Refresh the README and docs for 0.25.0: list technique discovery in the README capability table, add `CULLY_DISCOVERY=off` to the advisor controls table and mention discovery in the docs index and on the website advisor card.

## 0.25.0

- Add periodic advisor discovery of recent coding-agent releases, model updates, articles, workflows, skills and hooks through the active agent's web tools. Filter dated public findings against the accepted task, bound searches to one attempt per hour, and turn selected workflow ideas into prompts that continue the agreed work. Keep private task context out of the public scout and allow opting out with `CULLY_DISCOVERY=off`.

- Simplify the terminal panel to two sections, Harness and Session. Combine project, context, tokens, quota, Fast mode, Git changes and observed Cully activity in the right Session column; keep Harness unchanged and rename the expanded Cully impact heading to Cully activity.

## 0.24.0

- Replace the docs homepage's narrow handoff-workflow tagline with session intelligence, private memory, recovery, evaluation and harness improvement; describe Solo and IC as private usage patterns and distinguish existing Team workflows from future enhancements.

- Color the terminal health bar and remove lower-panel duplicates only when those metrics are visible in the bar. Retain clipped metrics on narrow terminals and all instruments in the expanded view. Recognize Cursor's native MCP sign-in request and explicitly label agents without connection-check support.

- Name missing setup components beside the readiness count, for example `Setup 6/7 ready · missing: Skills`, and color incomplete setup yellow. Keep configuration gaps distinct from live MCP service health.

- Keep Solo and IC memory private on local or shared infrastructure. Setup discovers an existing deployment's OAuth challenge without a client mode flag; verified sign-in assigns contributor ownership. Solo and IC are high-level descriptions, with no mode flag. Source notes, sessions and Mem0 projections stay owner-scoped, and existing Team workflows retain their separate project authorization and explicit sharing controls.

- Simplify private memory in schema version 8: remove project/repository identity, section, category, theme and tags; retain authenticated ownership, authoring agent, session IDs, task links, timestamps and useful task notes. Add native agent session IDs to session records, scope retrieval evaluations by session, refresh mobile clients and bundled skills, and queue owner-scoped Mem0 metadata rebuilds. Upgrade matching MCP/data services and agent integrations together after a database backup; an image-only rollback cannot restore the removed columns.

- Turn advisor workflow warnings into concrete prompts for the active agent: narrow searches using known paths and symbols, or inspect changes and run a focused check. The user reviews and sends the prompt. Suppress current token-waste advice after newer output moves on, without letting duplicate transcript entries refresh it.

- Clarify Google-only sign-in and how to add LDAP only when another login option is wanted.

- Refocus the homepage on catching stalled work, evaluating and improving the harness, and carrying private context across agents. Replace repeated replay and Team marketing sections with concrete workflows, and update history measurement coverage for Codex.

- Check all Codex Cully registrations before reporting MCP failure, including across status pages, so an expired registration cannot hide another working connection. Distinguish a failed check from authentication that needs sign-in, and remove the first-call hint after a connection check has already supplied status.

- Let `cully setup --all --oauth` accept provider config files and a private environment file, automatically selecting the latest stable mcp-auth release. Mount the config directory read-only, remember input paths for reruns, and keep image overrides limited to the current testing invocation. Document the setup with links to mcp-auth's LDAP, Google and OIDC guides.

## 0.23.0

- Run the test suite in a clean Cully environment. Two statusline tests failed for anyone running them from inside a Cully terminal, because `CULLY_PANE_SESSION` and related variables made the statusline correctly print nothing; the suite now clears them.

- Make savings, advisor replay and the impact transcript comparison follow the agent selected by `cully run`, with Codex history support and explicit unavailable results for unsupported agents. Check MCP connections through the selected Claude Code, Codex or Cursor CLI without a model turn, and keep replay tool/result counts consistent across checkpoints.

- Prepare a separate Cully deployment example for native LDAP, Google and other mcp-auth login methods. The example requires an explicitly selected mcp-auth release containing pluggable login support; the existing Keycloak setup is unchanged.

## 0.22.0

- Describe Cully as a self-improving harness on the website, README and docs: a new Self-improving section, the improve window, task and impact evaluation, and which agents each measurement reads. Capabilities lists the scheduled self-evaluation and task efficiency evaluation as partial where they are not yet observed over a long run or not controlled.
- Make measurements follow the agent you use. The panel's Waste row read only Claude transcripts, so Codex showed "no recent Claude sessions". The Harness column and `cully harness` now read the running agent's own sessions (Claude Code, or Codex from `~/.codex/sessions`), name it, and say "not measured for Cursor yet" where Cully cannot read the history. `cully harness --agent` and automatic detection choose the agent. `cully improve` plans with the running agent, or any installed one, instead of only Claude.

- Count each tool call and result once when measuring transcripts. Some Claude transcripts repeat entries, which made the harness waste, whole-file read and Bash estimates, delegation counts and `cully savings` cost figures up to about twice too high. On one project the oversized-output estimate fell from 149,504 to 127,151 tokens and Cully's measured injected cost from 82,640 to 63,087.
- `cully impact --explain` now shows what Cully's own calls injected in your Claude transcripts, which the net figure does not subtract, so it no longer reads as more favorable than `cully savings`.

- Scroll back through the agent's output with the mouse wheel. Cully draws the agent from its own emulator, so the host terminal had no scrollback of it and the wheel did nothing. The emulator's 10,000 lines are now readable: the wheel moves three lines a notch, the panel says how far back you are, new output does not move what you are reading, and typing returns to the live screen. An agent on the alternate screen still receives the wheel.

- Color the panel: the 5h and weekly limits turn green, yellow or red by what remains; the Harness, Project & usage and Cully impact columns get their own header colors, with colored token counts, waste and MCP call counts.
- Strip terminal escape sequences and control characters from model-written plan text and evaluation details before the improve window or `cully improve` prints them, and from rules and skills before they are written.

- Open `cully improve` as a window: select a suggestion, read its failing checks, then Apply (the plan is shown first and written only on `y`) or Drop (confirmed, and the only way a suggestion is dropped). Cancelling, a failed plan and quitting keep it pending. `--list` prints instead.
- Count lines in new, untracked files in the panel's Git row, so `+N` reflects uncommitted work and not only tracked changes.
- Show the Cully MCP connection and authentication in the panel from `claude mcp list`, checked every ten minutes without a model call, whenever tool responses have not established them. The row notes "(connection check)". Hook-observed values still win.

- Add a self-improvement loop. The advisor daemon runs `cully eval` every five hours (`CULLY_EVAL_INTERVAL` changes it, `off` disables it), keeps the history, and turns failing checks into proposals. `cully improve` shows the trend and proposals; `cully improve --apply N` writes an approved change, limited to rules and one skill under `~/.cully`, and never adds MCP servers or runs commands. Skill names that escape their folder are now rejected by `cully apply` too.
- Add a `tasks` eval suite that scores sessions as tasks: verified or not, time, steps, orientation before the first edit, rework and loops, with rules checked against hand-worked sessions and your own history reported as measurements. Cully now records when `cully apply` and `cully improve --apply` change something, and `tasks` compares median time and steps for tasks before and after each change in the same project, without a verdict when the sample is thin.
- Add an `improve` eval suite that scores the loop against planted failures, and `cully eval --repeat N`, which runs the deterministic suites N times and fails when their results differ.

## 0.21.0

- Replace the workflow questionnaire with a starter `dev-workflow-rules` skill. The installer and first launch install `SKILL.md` with hint comments plus example `references/` files under `~/.cully/skills/dev-workflow-rules/`; Cully asks nothing, never replaces an existing skill, and strips hint comments before the advisor reads it.
- Recognize instruction files used by other coding agents in the harness audit: `GEMINI.md`, Aider `CONVENTIONS.md`, `.windsurfrules`, `.github/copilot-instructions.md` and `.openhands/microagents`, so a project that serves several agents no longer looks uninstructed. Print a feature table after installation.
- Show new files in the panel's Git row (for example `3 tracked, 5 new`), since a diff against HEAD cannot see files Git does not track yet. Explain that MCP health and authentication stay unknown until the first Cully tool call. Let divider drag follow motion that a terminal reports without a button code, which stopped the drag in Warp even though the divider highlighted.
- Add `cully impact --explain`, which itemizes how the Net token figure is built (skipped analyses × estimated tokens each, memory hits, lookup cost), marks each figure as estimated, observed or measured, and lists what is not counted.

## 0.20.0

- Add evidence-based “are we still on track?” checkpoints for failure loops, prolonged exploration and unchecked edits, with deduplicated pre-tool nudges and task boundaries. Warn before redundant full reads of unchanged files. Limit automatic advisor requests to six per rolling hour per Cully session, with a two-minute cooldown and unchanged-evidence suppression; explain deferrals while keeping local warnings available. Extend the canonical skill with scope, verification and user-budget guardrails.

- Report incomplete journal history and missing agent signals across session reports and the terminal. Keep Cursor shell outcomes unknown instead of treating them as successful checks. Run bounded advisor jobs across sessions with per-session ordering, coalesced refreshes and cancellation; route advice through the active agent.
- Test evaluators against deliberately broken installers, audits, monitors and retrieval stores. Reject duplicate retrieval results, include unseeded results in scoring, and fail explicit live evaluations that cannot run.
- Position Solo as the coding-agent harness runtime and Team as the project management harness runtime across the website, CLI, docs and bundled agent skills. Guide agents through task planning, approval, implementation, advisor consultation and verification; pass only accepted task titles to the advisor. Document the harness review and proposed enforcement workflow.

- Fix the release workflow so each release's notes include the tag-pinned plugin install commands. The goreleaser footer that was meant to add them is ignored when a notes file is supplied, so v0.19.0 shipped without them until its notes were edited by hand; the workflow now composes the notes itself.

## 0.19.0

- Publish the plugins through each release: the release notes carry tag-pinned install commands for the Claude Code and Codex marketplaces, one tracked issue per release lists the directory submissions that need a person (Anthropic's directory and the Cursor Marketplace), and a CI job validates the Claude plugin with the real Claude Code CLI. Each plugin gains a README, and a test checks the manifests against both directories' checklists. The manifests still omit a version, which Anthropic's strict validation asks for; that decision is left open.

- Add a PreToolUse guard for Claude Code and Codex: a hook that adds one line of context before a whole-file read of a file over 32 KB, or a shell command that already failed twice in the Cully terminal's journal. It never blocks or changes a permission, fails open, nudges once per file or failure count, and has `CULLY_GUARD=off`. Setup installs and uninstalls it, the plugins carry it, `cully eval advisor` checks it against planted file sizes and command histories, and the release now attaches each plugin as a zip and runs the plugin drift tests first.

## 0.18.0

- Ship a Cully plugin for Claude Code, Cursor and Codex with marketplace manifests for each, carrying the same hooks and skill as `cully setup` (plus the `/cully` command for Claude Code and Cursor). Files are generated from the setup definitions; tests fail if a plugin's hooks or skill drift from setup, and Claude Code's own `plugin validate` checks the Claude plugin and marketplace. The Claude plugin is validated; Cursor and Codex follow their documented formats and are not yet installed in a live agent.

- Add `cully suggestions --request N`, which prints the guarded setup request for a numbered advisor suggestion, so agents in T3 Code or any client without the Cully terminal can offer the same one-step setup. The Cully skill tells agents to use it when asked to carry a suggestion out.

- Add `cully eval`, which scores Cully as one agent against ground truth instead of a model judge: `setup` installs every agent into a scratch home and checks the skills, hooks, harness-audit view, untouched project, repeatability and uninstall; `harness` checks planted setups; `advisor` checks planted waste and loop sessions, replays your transcripts, and with `--live` fails on figures the advisor was never given; `memory` scores text search and semantic recall on recall, precision, F1, ranking, abstention and cross-project leakage. Metrics follow ContextBench, LongMemEval and LivePlan; `docs/evals.md` states the method and its limits. This replaces `cully advisor-eval`, and the end-to-end setup check now runs it.

- Make Enter in the advisor drawer add a ready-made request to the coding agent's input, without submitting it or replacing your draft. For configuration advice, such as a tool the advisor found by analysing the session and researching the web, the request carries the measured signals and source link and asks the agent to set it up in the repository: inspect first, smallest repository-scoped change, ask before installing or using the network or credentials, never touch secrets, verify and explain how to undo. Remove the background model preview and Cully-written file changes from the drawer; `cully apply` is unchanged.

- Make agent setup and uninstall user-wide across projects: install Codex instructions and Cursor commands in user configuration, detect agents independently of repository files. Remove the tracked generated project skill, ignore local `.cully` state, and update setup documentation and website guidance.

- Shorten the README around Cully’s value, first-run setup and core capabilities, with detailed behavior linked to the guides.

- Fix the published-CLI end-to-end check to use the required `cully setup --all` mode, including its preparation check.

## 0.17.0

- Add `cully harness`, a read-only setup audit with named gaps and a historical oversized-output baseline from recent local Claude sessions. Detect project/shared skills and supported agent config, and recognize actual subagent delegations.
- Replace the panel’s leftmost activity counters with Harness readiness, gaps, historical estimates, model and verification state. Keep MCP health/authentication visible in compact layouts, omit unavailable quota/Git fields and label the Claude measurement source.
- Stream harness transcript measurements for the exact project, exclude nested subagent histories, reject nonpositive limits and prevent stale background results from replacing the current project’s data.
- Require measured signal figures in advisor token-spend recommendations and token tool-gap evidence; remain quiet when those figures are unavailable.
- Expand docs and the website for harness auditing, impact/savings reports, advisor evaluation, workflow profiles, CLI updates, divider controls and the mobile Self developer preview. Correct stale measurement, privacy and verification claims.

## 0.16.0

- Add `cully update` with release checks, version selection, checksum verification and atomic CLI replacement; keep existing agent links, restart a running local advisor and direct service upgrades to deployment docs.
- Offer a skippable first-run `dev-workflow-rules` skill with a reviewed private profile of codebases, workflow, infrastructure aliases and access boundaries; use bounded, redacted context in advisor analysis and support later creation with `cully workflow`.
- Connect terminal mouse hover and drag handling to the divider highlight and resize-cursor request; restore the default cursor when leaving the bar or opening the advisor.
- Add `deploy/migrate-registry-namespace.sh` to move an installed VM's website, docs and personal-data controllers to the `ghcr.io/tavric-labs` image namespace: dry-run report, snapshot, local image retag and controller install, with sandbox tests.

## 0.15.0

- Add optional T3 Code support as a multi-agent surface, with a setup hint and documentation in `docs/t3code.md`.
- Add `cully advisor-eval` to test the advisor on past sessions: it replays each transcript at 30, 60 and 90 percent through the live signal pipeline and judges token-waste advice in hindsight (useful, low-value, missed, correct-quiet, with precision and recall proxies). `--live N` also runs the real two-phase advisor, memory recall and web research on a tool gap, on N checkpoints and scores whether it cites numbers and finds a tool. It reads only personal-project transcripts by default and keeps no transcript text.
- Replace the panel's raw Cully MCP call counters and "last observed" timestamp with a Cully impact column: memory used, analyses avoided, loops caught and net tokens for this terminal session, plus one compact MCP health and authentication line.
- Add an impact ledger and `cully impact [--days N] [--json] [--log]`: memory lookups that returned prior work or came back empty, advisor analyses skipped (with the tokens not sent), loops caught and oversized output flagged, against the measured token cost of Cully's own lookups. A memory saving is claimed only when `cully savings` has enough sessions to compare; otherwise the report says it is not claimed.
- Teach the advisor to find token waste: it now sees how much tool output the session spent on oversized results, whole-file reads, noisy Bash output and Cully's own calls. When the waste is significant it suggests the single most important fix, with the numbers, and may ask the research step to look for a published tool; it stays quiet otherwise.
- Keep the native agent session ID in the compact `cully_log`/`cully_update` acknowledgement so a saved note can still be used to resume its conversation.
- Add `cully savings` to measure whether Cully costs more tokens than it saves: measured tokens injected by Cully calls and schemas, plus an observational, confidence-labelled estimate of exploration avoided when a lookup returned prior work. It reads local Claude Code transcripts and keeps counts only.
- Return a compact acknowledgement from MCP `cully_log` and `cully_update` instead of echoing the saved record back into the agent's context. Add the token-efficiency plan in `docs/token-efficiency-plan.md`.
- Make the Cully panel divider an obvious drag handle: a heavy tinted bar with a grip chip at rest, a brighter bar under the pointer, and a solid band while dragging. The pointer becomes a vertical-resize cursor (OSC 22) over the bar where the terminal supports it; button-less motion is tracked only to highlight the bar and is not forwarded to the agent.
- Give mobile Self a dated Today briefing: last 24 hours, a sampled seven-day review, projects, recorded learnings and explicit continuation drafts. Add optional read-only time-window filters with timestamp/project evidence, clear coverage and older-server states, and local AI reflection in Today and Advisor. Promote last-planned continuations, expand the saved approach/outcome in Recall how/why, and draft learning practice questions from recorded lessons; keep personal task changes explicit.
- Update repository, installer, mobile SDK and container publishing/deployment references for the Tavric Labs organization rename. MCP Runtime remains the product name and existing Go module imports remain stable.

## 0.14.0

- Add native Android and iOS Cully Self clients under `apps/`: Today briefs, personal task/focus management, Advisor handoffs, and a shared Ask Cully composer with microphone input. Reuse the Cully icon and the released mcp-mobile native SDKs; browser sign-in keeps service credentials on the server.
- Add explicit local-model Setup downloads with pinned checksums, on-device Qwen inference, Android Whisper speech and iOS on-device speech capture. The model follows the canonical Cully skill's short mobile profile and chooses bounded read-only context lookups; task changes remain explicit UI actions. Add mobile build CI and document preview/device-verification limits. Build the iOS app against the unsigned device SDK because the pinned upstream inference framework has no simulator slice.

## 0.13.0

- Save the coding agent's native session ID with Cully work notes, alongside the opaque reference, so a later lookup can reopen the original Codex, Claude Code or Cursor conversation without storing its transcript.
- Add website handler allocation benchmarks using verified site fixtures and isolated successful submission and profile-import requests.

## 0.12.0

- Forward agent utility commands and redirected streams without requiring a panel or changing arguments, diagnostics or exit status; keep the panel for interactive coding sessions.
- Resize the Cully panel by dragging its divider, keeping the chosen height across refreshes and terminal resizes. Warp offers an explicit resize mode with `Ctrl+\` so normal host scrolling remains available.

- Centralize website limits and validation errors while preserving optional-photo submissions and rate limiting. Build LinkedIn profile imports from a fixed HTTPS origin and reject unsafe profile paths and lookalike hosts.

## 0.11.3

- Refuse to start `cully-data serve` until schema version 6 is applied (sessions/tasks and Team workspaces), instead of accepting a database that only reached version 3. Migration tests assert the required version stays current.

## 0.11.2

- Let a task owner cancel their own active/blocked work after lease expiry without reclaiming first. Mark expired review packets stale. Allow project maintainers to force-release someone else's review (or their expired active/blocked claim) back to ready. Delete dependent playbooks when a lesson is deleted. Treat unknown workspace actions as non-writes for CLI/MCP tool selection.

## 0.11.1

- When a Team member is removed from the team or project, or demoted to viewer, their owned open tasks return to ready so incomplete reviews and live claims are not stranded. Keep checkpoint/next step for handoff and clear evidence. Align `task_get` stale with inbox/reclaim at the exact lease expiry instant.

## 0.11.0

- Harden Team workspace invariants: keep a project maintainer when removing a team member, reject cancelled dependencies and canceling tasks that still have open dependents, allow project writers to cancel ready tasks, require completed tasks before lesson drafts, prefer published lessons over drafts in `lessons`, and keep team-scoped audit events free of client `project_id`. Restore installer setup without a default `--agent codex`. Fold implemented design pages into team workflows and product vision; remove the standalone team-workspace and shared-learning design docs.
- Add optional T3 Code support: a guide for running several agents from one T3 Code window with shared Cully memory and handoffs, and a `cully setup` hint when `t3` is installed. Cully stays independent of T3 Code and works the same in a plain terminal.
- Split E2E coverage into Solo setup/memory/session checks and an authenticated Team handoff, review, sharing and revocation workflow using production binaries. Refactor workspace routing into focused access, task, review and learning handlers with one shared action contract; fix the Go formatting failure.
- Introduce the manual-launch Team workspace alongside Solo's agent copilot: OAuth-scoped project roles, stable tasks/dependencies, atomic claims, board/inbox, portable checkpoints, revision-pinned reported evidence and noncontributing-maintainer acceptance. Add transactional audit events, private lesson drafts, explicit project publication/edit/withdrawal and source-validated playbook adoption through MCP and `cully workspace`; private memory and journals stay separate. Update the website tagline, product vision, mode guides, architecture, privacy, deployment and capability docs. Migration 006 is required; managed execution and automatic learning remain planned.
- Fix two macOS test harness issues: resolve temporary-directory symlinks when checking child working directories, and drain terminal output during the hangup test.
- Install one Cully binary at `~/.local/bin/cully` and link agent command paths to it, migrating older Cully copies. Installer logs show versions, paths, migrations and terminal refresh instructions; full uninstall removes managed agent links.
- Require `cully setup --all` for a full local setup or `--mcp-url URL` for a deployed server, reject positional agent names, and verify MCP initialization and Cully tool discovery. Local setup streams build progress and identifies failed stages; OAuth verification remains pending until agent sign-in.

## 0.10.2

- In Warp, the Cully terminal no longer enables mouse tracking at startup. That mode was consuming Warp scroll mode and the host mouse wheel. Mouse tracking turns on only while the advisor drawer is open (Ctrl+] / F6) and turns off again when it closes. Other terminals keep click-to-open on the compact panel.

## 0.10.1

- In the Cursor (and other no-usage-feed) terminal panel, show Model and Context as unavailable instead of "waiting for agent". Cursor has no Codex footer or Claude statusline feed for those instruments; Tokens and rate limits already said unavailable. Claude and Codex still wait for their real feeds.

## 0.10.0

- Define explicit session task-link semantics: omitting the task keeps the current link, a new name links it, and `clear_task` in `cully_session` unlinks it while keeping the task record. Repeating a task name after a clear relinks the kept record instead of adding a duplicate. `cully_update` can no longer move a linked task entry to another section, and deleting a task entry clears only the link. The deployment manifests now gate all eleven registered tools, and a contract test keeps registration, manifests and the skill in agreement.
- Refactor the terminal core without changing behavior: one agent catalog replaces the scattered per-agent switches, shared Codex-named panel types use neutral names, and footer/snapshot feeds parse through explicit updates with a documented merge contract. On-disk paths, hook commands, panel output and goldens are unchanged.
- Show researched tool suggestions only when the advisor's web scout reports a successful search.
- Fix the compact panel in Claude and other non-Codex agents: it no longer shows a Fast row, and a Cully MCP result sent as a string of JSON text now counts as healthy and authenticated.
- Add Subagents, Web and Commits counters to the panel's activity rows. Subagent (`Task`/`Agent`) calls, web fetches and searches, and `git commit` commands are counted from tool events without recording their arguments.
- Fix the panel's Cully MCP health and Auth rows in Claude Code: a successful tool result sent as an array of content blocks now counts as healthy and authenticated instead of staying "unknown".
- Add sessions and tasks to the memory schema (migration 004): a `cully_sessions` table with project, branch, assistant and a linked task, a `task` entry type, and the MCP tools `cully_session` (start or update a session, optionally with a task) and `cully_session_get`. The migration is additive; existing records, tools and the `entry_type` values `work`, `issue`, `learning` and `decision` are unchanged.
- Make the terminal panel agent-neutral: in Claude it now shows Claude's model, tokens, limits and line changes from its statusline feed, says "waiting for Claude" instead of "waiting for Codex" when data is missing, and hides the Codex-only Fast row.
- Fix review findings on sessions and tasks: the capabilities page now lists the session task as partial instead of planned, task names are capped at 60 characters in both the CLI and `cully_session`, `cully_log` rejects `entry_type: task` in favour of `cully_session`, the task file uses owner-only permissions, task suggestions wait for three edits, concurrent `cully_session` calls serialize per session with a PostgreSQL-safe lock key, and constraint validation runs after the exclusive migration lock is released. Session updates reject section changes, and advisor refreshes retain Claude's panel metrics.
- Add a Task row to the health panel. When a session has edits and no task, Cully suggests one from the Git branch ("Looks like you're working on ... Add it as the task to Cully"); accept it with `cully apply <n>`, or set it with `cully task NAME`. The Cully skill then records the accepted task through the new `cully_session` tool and links it to the session. Progress is not shown yet because the journal has no measured source for it.
- Keep free-form command arguments out of session journal labels, count `create_file` and `notebookedit` as edits, and reconcile individual untracked files and rename destinations in replay.
- Reposition Cully as the intelligent workspace around coding agents ("Your coding agents need a copilot too"): rewrite the README, homepage, docs introduction, agents guide and Cully skill, and add how-it-works, terminal, session intelligence, privacy, capabilities and product-direction pages. Remove the "better work and everyday life" tagline from the CLI help, MCP instructions and skill metadata.
- Add `cully run AGENT [ARGS...]`, which starts Claude Code, Codex, `cursor-agent` or any executable in the same Cully terminal that `cully codex` used. `cully claude`, `cully codex` and `cully cursor` are shortcuts. Cully still needs macOS or Linux for the terminal.
- Add an Agent Health bar to the terminal: agent, project and branch, session time, context, loops and unchecked edits. Segments with no data are omitted.
- Add a local session journal fed by asynchronous tool-event hooks for Claude Code, Codex and Cursor. It records time, agent, kind of tool, pass or fail and a one-way command hash, and never prompts, file contents, command arguments or output. Run `cully setup` again to install the new Claude Code and Cursor hooks.
- Add loop detection (the same command failing three times, or three edit and failed-check cycles) and a project workflow hint when edits have not been checked.
- Add `cully replay`: a step player, file activity with hotspots, a reconcile check against `git status`, `--json` output and a self-contained offline `--html` export. File paths come from structured file tools. A shell command records its program and recognized subcommand only. Set `CULLY_JOURNAL_PATHS=0` to stop recording paths and command labels.
- Keep session risk on a loop that is still happening. A resolved loop stays in the count and no longer marks the session HIGH. Journal pruning keeps the newest sessions per project, and journal writes lock the file.
- Add `cully timeline`, `cully handoff` and `cully rescue`, and a measured session health block with a rule-based risk label in `cully status`.
- Add a [use cases](docs/use-cases.md) page positioning the shipped primitives as a flight recorder for agent sessions, audit-grade session review and replayable playbooks, with a matching section on the homepage.
- Claude Code's status line stays silent inside the Cully terminal and feeds the panel instead. It behaves as before outside the terminal.

## 0.9.1

- Run a single end-to-end CI check that follows the documented path: install, `cully setup`, MCP use and uninstall, replacing the separate compose-only job.
- Describe Cully in the docs introduction as a companion for work and everyday life, not only session resume and guidance.

## 0.9.0

- `cully setup` now runs the local stack without OAuth on port 3393 for Cully MCP and fixed uncommon loopback ports for the data API, Mem0 and both databases, picks the next free port when one is busy, saves the choice in `.env`, and keeps ports of an already running stack.

## 0.8.3

- Preserve richer Cully MCP counts when an older running wrapper rewrites its earlier state schema during an upgrade, using a private thread-scoped counter snapshot.
- Add an opt-in live check confirming an advisor's actual semantic Cully call reaches its linked session counter without increasing foreground activity.

## 0.8.2

- Count every observed Cully MCP tool by name across foreground, advisor and startup calls, with saved combined and per-source totals restored on resume.
- Show all Cully tool counts in expanded session instruments and distinguish semantic context recall from direct recall calls.
- Preserve earlier category totals during telemetry upgrades, without inventing names for previously grouped Other calls.

## 0.8.1

- Reduce panel row spacing: adjacent metric rows, one blank row after section titles and between major sections; keep the three-column gap.
- Restore saved same-thread instruments before the first panel frame when resuming an explicit Codex thread ID, while the resume picker loads them on SessionStart.
- Check Cully MCP through the coding agent's configured identity after opening a thread; only actual response hooks update health/authentication, without adding probe calls to foreground counters.

## 0.8.0

- Organize the Codex pane into Model & activity, Project & usage, and Cully MCP groups, with aligned columns on wide screens and consistent spacing when stacked.
- Add a small uniform gap between wide-panel metric rows and a larger break before the advisor, shedding optional spacing first on short screens.
- Count directly observed Cully MCP calls per session, including log/context/recall/search/get, and show last-observed health/authentication with explicit unknown and failure states.
- Show verified MCP health as a green Healthy or red Unhealthy heading badge, with a clear awaiting-response startup state and no duplicate Health row.
- Save private thread-scoped MCP and tool totals, verification state and native model/context/token/quota instruments locally; restore them when resuming the same Codex thread and keep different threads isolated.
- Keep the last observed native token totals when a narrow footer omits them, and replace cumulative totals without double counting.
- Omit Codex cost/cache placeholders when reliable billable cost is unavailable; retain model, context and token usage.

## 0.7.0

- Make the Codex pane's row spacing consistent within each section, with a single separator row between identity, instruments, advice and controls.
- Require a changelog update in every PR through repository instructions, a PR checklist and a dedicated CI check.
- Add a compact full-width Codex pane with two prioritized comments, suggestion/tip counts and an interactive advisor opened by mouse or Ctrl+] / F6.
- Preview and accept advice with mouse/arrow selection and Enter; apply supported shared instruction/skill changes locally or hand task actions to the current coding input without discarding its draft.
- Share owner-scoped memory recall and targeted research across Claude, Codex and Cursor advisor workers, with isolated native CLI adapters and clear startup/source status.
- Add an evidence-based red Messy phase, terminal-aware command guidance, native-background styling and adaptive group spacing while retaining full session instruments.
- Release Codex sessions and process descendants when the wrapper exits or loses its terminal.

## 0.6.1

- Bind Codex pane signals to their SessionStart session when hooks run through a persistent app server, without saving prompts or tool output.
- Document the distinct Claude, Codex and Cursor surfaces, live signal checks, and local CLI setup with a remote MCP/data/Mem0 stack.

## 0.6.0

- Replace `cully agent setup` with one `cully setup` command for local services, detected agent integrations and the advisor; use `--mcp-url` for existing servers.
- Log startup stages and return errors when the advisor or another component fails; keep `--prepare` configuration-only.
- Install project hooks in the caller's directory, and have the installer direct local users to the complete setup command.

## Earlier changes

- Accept GitHub source archives with global PAX headers so the published CLI can download and start its matching self-hosted stack.
- Clarify that `cully setup` prepares configuration and starts the full local stack; `--prepare` stops before starting services for team configuration.
- Add `cully uninstall` for local Docker and agent cleanup, with explicit `--purge-data` for memory deletion.
- Combine local agent guidance and shared memory as Cully.
- Rename the local command, agent integrations, MCP tools and configuration to Cully.
- Port the MCP and private memory data services from Python to Go.
- Add self-hosted Mem0 semantic recall with transactional indexing retries, source hydration and deletion propagation.
- Store authoritative records in plain PostgreSQL with owner isolation, full-text search and IST timestamps; use Mem0 for semantic recall.
- Add an explicit fresh-database schema, VM cutover documentation, separate CI checks, database E2E and server container builds.
- Add separate website/docs delivery and a gated personal-service release workflow.
