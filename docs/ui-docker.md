# Run the Cully UI with Docker

This Compose project builds two containers. The browser frontend serves static assets and forwards API and session events to the private Cully UI server. The server runs the worktrees, tasks, and Claude Code. Only the frontend is published, on host loopback port 7793 by default. Existing Cully MCP and memory services are configured separately.

1. Copy `deploy/ui.env.example` to a private configuration file. Set the UID and GID from `id -u` and `id -g`, the absolute path to your existing Claude subscription token file, and the absolute path to a directory for repositories used by Cully. These two source paths must already exist. The token file is mounted read-only. The workspace is writable and worktrees created by the container use container paths, so use a dedicated directory for these clones.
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
