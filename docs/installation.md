---
title: Installer options
description: Choose an agent, set up PATH, pin a release or build Cully from source.
---

# Installer options

Not sure whether you need Postgres and Mem0? Read [One machine or many?](/choose-a-mode), then follow [Set up Cully](/setup) to finish setup from `cully ui` or `cully setup`.

For one machine, start with `cully setup --local` and `cully ui`; no Docker is required. Use `cully setup --all` for a local Docker memory stack or `cully setup --mcp-url URL` for an existing deployment. Hosted memory can connect your own machines while keeping one private owner. Team product work is conditional on adoption and community demand; see [product direction](/product-direction).

Follow the [quickstart](/quickstart) for the local browser workspace, or [connect to a remote MCP server](#connect-to-a-remote-memory-stack) to keep only the agent integration and advisor on your machine. The installer accepts `--agent claude`, `--agent codex`, `--agent cursor` or `--agent all`; every agent uses the single binary at `~/.local/bin/cully`. After a bare installation, choose `cully setup --local` for SQLite memory without services, or `cully setup --all` for the local Docker memory stack and advisor daemon.

## Verify release downloads

Starting with v0.43.1, binary installation and `cully update` require [Cosign](https://docs.sigstore.dev/cosign/system_config/installation/). They verify the signed checksum manifest against GitHub's OIDC issuer and the exact Cully release workflow identity before extracting or running a download. `latest` is resolved once to an explicit tag so all assets belong to the same release. A missing bundle, wrong signer or invalid signature aborts the operation.

For an explicitly trusted older unsigned release, use `CULLY_INSTALL_ALLOW_UNSIGNED=1` with the installer or `cully update --allow-unsigned --version v0.43.0`. This bypasses signature verification while retaining checksum verification. `CULLY_INSTALL_SKIP_CHECKSUM=1` is the separate opt-out for a missing checksum manifest; it installs an unverified download and prints a warning. A checksum mismatch always aborts.

To verify archives or plugin ZIPs manually, download the assets, `checksums.txt` and `checksums.txt.sigstore.json` into one directory, then run the repository's `scripts/verify-release.sh v0.43.1 /path/to/downloads`. The signed manifest covers both CLI/service archives and all three plugin ZIPs. Service images carry Cosign signatures on their immutable registry digests; verify against `https://token.actions.githubusercontent.com` and the identity `https://github.com/tavric-labs/cully/.github/workflows/publish-images.yml@refs/tags/v0.43.1`. An image republished manually from main has that workflow's `@refs/heads/main` identity instead.

## One setup across projects

Run setup once for your user account, from any directory. It configures selected agents in their user-level directories. `--all` and the hosted setup path start the shared advisor daemon; `--local` installs integrations without starting services. Open any project and run `cully run AGENT`; no per-project Cully folder, setup command or Git changes are needed. Sessions still derive their project identity from the active repository, so installing globally does not combine unrelated project memory or change access controls.

| Files | Default location |
| --- | --- |
| Cully deployment settings and optional workflow profile | `~/.cully/` |
| Claude hooks, command, skill and MCP registration | `~/.claude/` and Claude's user MCP configuration |
| Codex hooks, prompt, runtime skills and MCP registration | `~/.codex/`; your `AGENTS.md` and `AGENTS.override.md` remain user-owned |
| Cursor hooks, command, skill and MCP registration | `~/.cursor/` |

Agent paths honor `CLAUDE_CONFIG_DIR`, `CODEX_HOME` and `CURSOR_CONFIG_DIR`. Existing instructions, unrelated settings, and commands or skills owned by the user are preserved. Cully's runtime guidance is activated for wrapped sessions; setup does not add instructions to native Codex `AGENTS.md` files. Setup detects installed agents from executables and user configuration, rather than files in the current repository. See [agent integration](/agents) for which hooks and runtime skills each client loads.

For self-hosted sign-in with LDAP, Google, OIDC or other provider files, pass
`--mcp-auth-config-dir` and `--mcp-auth-env` to `cully setup --all --oauth`. See [plug in mcp-auth](/oauth#plug-in-your-mcp-auth-configuration)
for automatic latest-release selection, file paths, examples and links to mcp-auth's provider configuration guides.

## macOS

For the full local memory stack, install and start Docker Desktop before running the installer from the [quickstart](/quickstart). The [remote MCP path](#connect-to-a-remote-memory-stack) does not need Docker. The installer clears the download quarantine flag on the `cully` binary. Run setup to install the required zsh + Oh My Zsh and Nerd Font preset, then reopen macOS Terminal.

## Linux

For the full local memory stack, install Docker Engine with the Compose plugin and make sure your user can run `docker` without `sudo`. The [remote MCP path](#connect-to-a-remote-memory-stack) does not need Docker. Run the installer and setup, then reopen your native terminal using the configured zsh login shell. Bash and other shells are outside the supported terminal setup.

Windows is not supported by the installer.

## Binary location and PATH

The only installed binary is `~/.local/bin/cully`. Agent paths are symlinks:

| Agent | Symlink target |
| --- | --- |
| Claude Code: `~/.claude/bin/cully` | `~/.local/bin/cully` |
| Codex: `~/.codex/bin/cully` | `~/.local/bin/cully` |
| Cursor: `~/.cursor/bin/cully` | `~/.local/bin/cully` |

The installer creates links for selected agents and existing agent directories, honoring `CLAUDE_CONFIG_DIR`, `CODEX_HOME` and `CURSOR_CONFIG_DIR`. Recognized older Cully copies become links; old Cully links are repointed without modifying their previous targets. Custom wrappers and system installations are preserved and reported. Later upgrades replace only the canonical binary, so all linked agents use the same version.

Install logs show the previous PATH selection, downloaded version, each link created or migrated, preserved paths, and the next setup command. The installer verifies the signature and checks the download against the release `checksums.txt` and fails closed: a checksum mismatch, a `checksums.txt` that cannot be fetched, or one with no entry for the asset aborts the install and leaves existing installations in place. For older unsigned releases or missing manifests, see the explicit verification overrides above.

The installer adds `~/.local/bin` to the zsh startup file (`${ZDOTDIR:-$HOME}/.zshrc`), preserving existing settings. A piped installer cannot change its parent terminal's PATH or command cache. It explicitly prints the refresh and verification commands:

```sh
export PATH="$HOME/.local/bin:$PATH"
hash -r
command -v cully
cully version
```

Expected path: `~/.local/bin/cully`; expected version: the version printed by the installer.

## Connect to a remote memory stack

Your team can host Cully MCP, the private Cully data API, Mem0 and their databases on remote infrastructure. These services can run on separate hosts. Your machine needs only the Cully CLI, your coding agent, and the local advisor, skill and hooks installed by setup. Give the installer the public Cully MCP URL:

<InstallCommand template="curl -fsSL https://cully.net/install.sh | sh -s -- --agent {agent} --mcp-url https://mcp.example.com/mcp --oauth" />

The installer downloads the latest released CLI and runs setup with that URL. Setup registers the remote MCP connection, installs the selected agent's Cully skill and hooks, and starts the local advisor daemon. It does not start a local Docker stack or install Mem0 on your machine. Your agent sends memory tool calls to the remote MCP server; the advisor reads local session signals.

`--mcp-url` selects the remote server. Keep `--oauth` for an OAuth-protected team endpoint, as shown above; omit it for a trusted private single-user endpoint. `--agent` selects the integration; if omitted, setup detects installed coding agents. If the CLI is already installed, run `cully setup --agent AGENT --mcp-url URL --oauth` for a team endpoint. See [connect an agent](/agents) for sign-in and the [connection map](/team-deployment#connect-the-components) for remote services.

## Optional workflow skill

The installer, and your first interactive Cully launch, install a starter `dev-workflow-rules` skill with hint comments and example reference files. Cully asks nothing: open the skill and fill in what you know about your responsibilities, codebases, build/test/release habits, infrastructure aliases, intended read/write boundaries and advisor preferences, and add the rest later. An existing skill is never replaced. Run `cully workflow` to see where it is, or `cully workflow --skip` to skip it in advance.

The skill lives at `~/.cully/skills/dev-workflow-rules/SKILL.md` with private permissions and is linked into already configured agents' skill directories. Existing skills with that name are preserved. Edit the skill directly as your work changes. The advisor reads up to 12 KiB of `SKILL.md` for its next analysis, with hint comments removed and common credential patterns redacted, and supplies it to your configured coding agent/model. Cully does not automatically save it to memory or add it to web research queries.

Use safe repository references, VM/cluster aliases and references to existing tool configuration. Do not include passwords, API tokens, private keys or credential-bearing URLs. The skill records your intended boundaries; it does not grant tool access or enable writes. The advisor remains read-only. Redirected commands, help/version queries and internal hooks do not prompt.

## Update Cully

```sh
cully update                     # install the latest stable CLI
cully update --check             # check without changing anything
cully update --version v0.15.0   # select a release, including a rollback
```

The updater verifies the signed manifest, release checksum and version before atomically replacing the CLI you invoked. Existing agent symlinks keep using that binary. A running local advisor restarts on the new version; open a new Cully terminal to use the updated wrapper. If the CLI is already at the selected version, nothing changes. If your installation directory requires administrator access, use the installer or package manager that owns it.

`cully update` updates the local CLI and running advisor. Refresh hooks and skills by rerunning `cully setup` with your original options. It preserves agent settings and MCP connections. It does not upgrade services, whether hosted locally or remotely: follow your deployment procedure for Cully MCP, the data API, Mem0 and databases. See [service deployment](/team-deployment) for component compatibility and upgrade steps.

Versions before this command was added can upgrade by rerunning the installer shown above.

## Build the CLI from source

If a prebuilt release cannot be downloaded, check GitHub release access or install from source with Go 1.27 or newer:

<InstallCommand template="curl -fsSL https://cully.net/install.sh | sh -s -- --from-source --agent {agent}" />

A source build can take several minutes while Go downloads its toolchain and dependencies. You can [inspect the installer](https://github.com/tavric-labs/cully/blob/main/install.sh) before running it.

## If the download stalls

The default installer downloads a prebuilt CLI from GitHub Releases and shows progress. It stops a binary download after two minutes or when the connection stalls, then prints a retry message; it does not silently switch to a source build. Check access to GitHub Releases and retry, or choose `--from-source` explicitly. Set `CULLY_VERSION` to a release tag when you need a particular version; a source build otherwise uses the current main branch.

## Check and adjust the installation

Run `cully status` to see the advisor, agent integration, MCP connection and continuity hooks. Run `cully setup --all` for the full laptop setup, or `cully setup --agent AGENT --mcp-url URL` to install integrations and start the advisor with an existing server. If only the server connection is missing, use `cully mcp add --agent AGENT --url URL`; add `--oauth` when that server requires sign-in. Cully keeps unrelated agent settings. For client-specific sign-in and commands, see [connect an agent](/agents).
