# Run the Cully UI with Docker

This Compose project builds two containers. The browser frontend serves static assets and forwards API and session events to the private Cully UI server. The server runs the worktrees, tasks, and Claude Code. Only the frontend is published, on host loopback port 7793 by default. Existing Cully MCP and memory services are configured separately.

1. Copy `deploy/ui.env.example` to a private configuration file. Set the UID and GID from `id -u` and `id -g` and the absolute path to an existing directory for repositories used by Cully. For Claude subscription mode, set `CULLY_UI_TOKENS_FILE` to an existing subscription file. Cully mounts it read-only. Otherwise set `ANTHROPIC_API_KEY` in the private configuration or sign into Claude Code inside the server container. Cully reports CLI sign-in instructions if Claude requires authentication. The workspace is writable and worktrees created by the container use container paths, so use a dedicated directory for these clones.
2. Build the Cully CLI from this checkout. Start the containers from the checkout root with `cully ui stack --env-file /path/to/ui.env up`.
3. Open `http://127.0.0.1:7793/` and enter the access code printed by `cully ui stack --env-file /path/to/ui.env code`. For access off the Docker host, publish the frontend through your HTTPS ingress and keep the Cully UI server on its private network.
4. If your tasks use an existing remote Cully MCP server, open Setup in the browser and connect Claude to that endpoint. The endpoint must be reachable from the `cully-server` container.

Run these actions with the same `--env-file`.

| Action | Result |
| --- | --- |
| `status` | List the frontend and server containers. |
| `reload-ui` | Rebuild and replace the frontend. The task server continues running. Reload the browser when the new version appears. |
| `reload-server` | Rebuild and replace the task server. Active sessions are interrupted and can be resumed through Cully. |
| `logs` | Show recent logs from each container. |
| `stop` | Stop both containers. The task state volume and the workspace directory are kept. |

The image installs Claude Code. Set `CULLY_UI_CLAUDE_VERSION` in the configuration to select another release. This deployment keeps its own browser sign-in code and task state in its Compose project volume.

## Deploy prebuilt binaries

Use `cully ui stack --prebuilt --env-file /path/to/ui.env up` to run the UI on a host where Docker image builds happen elsewhere. Build the Go binary with `CGO_ENABLED=0`. Provide executable copies named `cully-frontend` and `cully-server` in `CULLY_UI_RELEASE_DIR`, a persistent directory in `CULLY_UI_STATE_DIR`, and the path to a compatible Linux Claude Code executable in `CULLY_UI_CLAUDE_BIN`. The directories must be accessible to the UID and GID configured for the stack.

To upgrade one component, replace its binary in the release directory and run the matching `reload-ui` or `reload-server` action with `--prebuilt`. The other container keeps running on its existing binary.
