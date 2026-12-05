# Cully development

- One Go module, with CLI, MCP and private data API entry points.
- Keep memory validation and authenticated owner scoping shared across transports.
- Preserve user-owned agent configuration; apply managed changes explicitly.
- `cully setup` owns local services, agent integrations and advisor startup; use `--mcp-url` for an existing server. Keep setup scripts, installer and docs on this single command.
- Run Go formatting, vet and race tests before publishing changes.
- Every PR must update `CHANGELOG.md` with a concise entry under `Unreleased` describing the final user-visible change, fix, docs or maintenance work. At release time, move those entries into the versioned section and keep `Unreleased` ready for the next PR. Follow `.github/PULL_REQUEST_TEMPLATE.md`; the changelog CI check enforces the file update.
- Keep credentials, transcripts and personal memory out of Git.
- See docs/architecture.md for the current system design.
- Setup and uninstall configure agents in user-level directories, independent of the current project. Never generate project `.cully` folders or agent instructions during ordinary setup.
- `cully setup --cursor-sandbox` only stages a profile for the installed Cursor helper under user-local Cully data. Loading AppArmor policy is an explicit administrator action; do not disable global namespace restrictions or silently run Cursor edit tasks without its sandbox.
- The canonical Cully skill is `skills/cully/SKILL.md`. Agent installations live in their user-level configuration; keep project identity and authenticated memory scoping intact across projects.
- Terminal preference changes belong to explicit setup/configure commands, must back up existing settings, and must preserve appearance and unrelated keys. Never rewrite client preferences on an SSH host. Live terminal checks must distinguish observed gestures from untested features and unavailable agent statistics.
- Preserve both normal-screen emulator history and alternate-screen agents' own input handling. Terminal changes require PTY checks for wheel, advisor, Unicode transport and divider behavior; synthetic checks do not prove a physical terminal delivered real gestures.
- The browser UI does not support mobile or narrow-viewport layouts. Design, fix and verify for desktop browsers only; do not add mobile breakpoints, touch adaptations or mobile checks.
- Terminal UI support targets macOS Terminal, Ghostty, iTerm2, Kitty, WezTerm, Alacritty, Warp or native Linux terminals with required zsh + Oh My Zsh. Setup applies the backed-up Nerd Font/shell preset automatically; do not add Warp-specific input adapters or claim that a successful text write proves the glyph rendered.

## Docker task access and Git handoffs

- Use `cully ui stack --host-server` to serve the browser and tasks from one native systemd user service. Bind it to loopback behind the existing HTTPS ingress. Verify host Git and harness access from a fresh task before switching traffic.

- Run tasks with the operator-selected UID and GID. A prebuilt task server must resolve its configured UID through `getent passwd "$(id -u)"`. Tasks use the host account’s permissions on mounted workspaces. Remote accounts, including `root`, require authorization on the destination host.
- For authenticated Git over SSH, use the Docker stack’s `--ssh-agent` option with a host-owned agent socket and trusted host keys. Keep the agent scoped to the destinations the task needs. Private keys stay on the host. See [Run the Cully UI with Docker](docs/ui-docker.md).
- A running task inherits the task server’s environment. After enabling forwarding or changing the socket path, reload the task server once pending approvals and unsent messages are clear. Verify the build, account entry, socket, and remote access from inside the live server using `git ls-remote` and `git push --dry-run`.
- If a task worktree lacks Git credentials, the authenticated host can `git fetch origin` in the main checkout. Linked worktrees see the updated remote refs. For an authorized push, confirm the local branch and commit, push that branch from the host checkout, and confirm the exact commit with `git ls-remote --exit-code origin refs/heads/<branch>`.
- Before reporting a failed or successful push, check GitHub’s branch ref. For browser UI changes, exercise the affected controls in a browser and report any checks still pending. Identify failed tests by name and distinguish a verified environment failure from an unexplained failure.
