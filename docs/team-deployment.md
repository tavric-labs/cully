---
title: Deploy Cully for individual contributors
description: Run one Cully stack for multiple people with private, per-user memory.
---

# Deploy Cully for individual contributors

::: info Solo is the product focus
Cully is a single-developer product today. Team mode is a conditional future product, pursued only if adoption and community demand show a clear need; it has no promised launch date. Shared infrastructure and private memory across machines are distinct from Team coordination. This guide is an operator reference; using hosted memory does not turn private notes into team records.
:::

This guide is for the ops team running Cully for several people. For your own laptop, use the [quickstart](/quickstart). Everyone connects to the same public MCP endpoint and signs in using the configured methods: LDAP, Google, GitHub or an OIDC/OAuth provider. IC mode keeps memory private to each signed-in contributor. Services and the embedding model can be shared; notes cannot. Existing Team workflows use separate authorized project records and explicit sharing actions.

The memory services and the advisor are installed in different places:

| Location | Components |
| --- | --- |
| Each user's machine | Cully CLI, local advisor daemon, coding agent, Cully skill and session hooks. No local Mem0 or Docker stack is needed. |
| Remote deployment | Public HTTPS endpoint for Cully MCP; private Cully data API, Mem0, source-note PostgreSQL and Mem0's pgvector database. These can run on different hosts. |

The coding agent calls the remote MCP endpoint for their private memory. Its local hooks send session signals to the local advisor. Users' machines reach the public MCP and sign-in endpoints; the data API, Mem0 and databases communicate through private network connections.

```mermaid
flowchart LR
  subgraph Laptop["Each user's machine"]
    Agent[Coding agent] -->|Session signals| Advisor[Local Cully advisor]
    Skill[Cully skill and hooks] --> Agent
  end
  subgraph Remote[Remote deployment]
    MCP[Cully MCP] -->|Private service token| Data[Cully data API]
    Data --> PG[(PostgreSQL source notes)]
    Data --> Mem0[Self-hosted Mem0]
    Mem0 --> Vector[(pgvector database)]
  end
  Agent -->|OAuth sign-in| Auth[MCP Auth or compatible server]
  Auth -->|OIDC or OAuth 2.0| IdP[Google, GitHub or configured provider]
  Auth -->|LDAPS or StartTLS| Directory[LDAP directory]
  Agent -->|MCP tools and bearer token| MCP[Cully MCP]
```

## Choose how to run the stack

The [Docker Compose setup](/oauth#self-hosted-docker-with-mcp-auth) starts Cully, PostgreSQL, Mem0, MCP Auth and Caddy on one machine. It is the shortest deployment path.

Cully releases provide the CLI and installer for users, plus matching `ghcr.io/tavric-labs/cully-mcp`, `ghcr.io/tavric-labs/cully-data` and `ghcr.io/tavric-labs/cully-mem0` images for operators. Run the images with Compose, Kubernetes or another suitable platform, together or on separate hosts. The [Compose file](https://github.com/tavric-labs/cully/blob/main/deploy/self-hosted/compose.yaml) is a reference, not a required layout. Run the data image's `migrate` command before serving traffic. Give Mem0 its pgvector-enabled PostgreSQL database and persistent history volume. Keep both databases, Mem0 REST and the data API on private networks; expose only MCP through HTTPS.

### Connect the components

| Connection | Configure |
| --- | --- |
| Agent → Cully MCP | Give each user the public HTTPS MCP URL with `--mcp-url`. For a team endpoint, set `CULLY_MCP_AUTH_MODE=oauth` and configure the exact public URL as `CULLY_AUTH_RESOURCE`, plus `CULLY_AUTH_ISSUER` and `CULLY_JWKS_URL`. |
| Cully MCP → data API | Set `CULLY_DATA_API_URL` to the private data API base URL. Put the same `CULLY_DATA_API_TOKEN` on both services. |
| Data API → source PostgreSQL | Set `CULLY_DATABASE_URL` to the private database connection URL and run the data image's `migrate` command. |
| Data API → Mem0 | Set `CULLY_MEM0_URL` to the private Mem0 REST base URL. Set `CULLY_MEM0_API_KEY` to the same value as Mem0's `ADMIN_API_KEY`. |
| Mem0 → pgvector PostgreSQL | Set Mem0's `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_DB`, `POSTGRES_USER` and `POSTGRES_PASSWORD`. Give Mem0 a `JWT_SECRET`; persist its database and history volume. |

These connections are the deployment requirement; choose the hosts, platform and private network that fit your environment. The [configuration reference](/configuration) has the full variable list and credential boundaries. Agents receive only the public MCP URL and their own OAuth sign-in; service secrets stay with the deployment.

### Quick path with Docker Compose

After installing the Cully CLI, open a new terminal and create `~/.cully/self-hosted/config/` with a `.env` file. Set the public MCP and authorization hostnames and the upstream identity-provider client secret in `.env`; setup adds the generated credentials. Add the provider's `connectors.json` and a persistent signing key as shown in the [OAuth setup](/oauth#self-hosted-docker-with-mcp-auth). Then start the stack:

```sh
cully setup --all --oauth
```

This starts PostgreSQL, Mem0, the data API, Cully MCP, MCP Auth and Caddy. Each person then connects their agent to the public MCP URL; the [agent guide](/agents) gives the client commands.

### Example: run Cully with MCP Runtime

The Cully maintainer runs a personal Cully MCP endpoint on [MCP Runtime](https://mcpruntime.org). Its [deployment workflow](https://github.com/tavric-labs/cully/blob/main/.github/workflows/deploy.yml) builds and publishes the MCP image, then deploys the [server manifest](https://github.com/tavric-labs/cully/blob/main/.mcp/servers.yaml). Cully's data API, PostgreSQL and Mem0 run separately. The [MCP Runtime publishing guide](https://docs.mcpruntime.org/publish-mcp-server/) shows the build, push and deploy flow.

A company can use this pattern to run Cully's MCP container as an `MCPServer` workload on its Kubernetes cluster. MCP Runtime manages the container rollout, service and workload status; Cully supplies the memory tools and owner-scoped storage. The [MCP Runtime API reference](https://github.com/tavric-labs/mcp-runtime/blob/main/docs/api.md#mcpserver-surface) lists the workload image, port and secret environment fields. The company ingress publishes Cully's OAuth and MCP routes.

1. Deploy Cully's PostgreSQL, Mem0 and private data API in the cluster. Keep those services on private networking and run `cully-data migrate` before starting the API. Use the [Compose file](https://github.com/tavric-labs/cully/blob/main/deploy/self-hosted/compose.yaml) to map the service dependencies and volumes.
2. Publish `ghcr.io/tavric-labs/cully-mcp:<matching-release-tag>` through MCP Runtime as a workload listening on Cully's configured port. Set `CULLY_DATA_API_URL` to the private data API and set `CULLY_MCP_AUTH_MODE=oauth`, `CULLY_AUTH_ISSUER`, `CULLY_AUTH_RESOURCE` and `CULLY_JWKS_URL` as described below. Give `CULLY_DATA_API_TOKEN` through a Kubernetes Secret with the same value used by the private data API. The maintainer's manifest expects `cully-data-api-token` in `mcp-servers` with key `CULLY_DATA_API_TOKEN`; provision it before rollout and keep the value out of Git. Do not set a fixed `CULLY_MCP_OWNER` for a multi-person server.
3. Route a dedicated HTTPS host, for example `https://cully.example.com/mcp`, to the Cully service. Forward its OAuth discovery and MCP paths as well as the `Authorization` header to Cully. Connect the company's identity provider through MCP Auth or a compatible authorization server, then sign in from each person's agent.

Keep MCP Runtime's OAuth gateway **off for this Cully route** in the current integration. Its gateway [strips the client bearer token before forwarding](https://github.com/tavric-labs/mcp-runtime/blob/main/docs/api.md#security-and-auth), while Cully currently validates that token to identify each memory owner. Use Cully's OAuth mode at the service boundary until an explicit, verified identity handoff is implemented. This example uses MCP Runtime's workload management; it does not claim its grant and session policy for Cully.

After deployment, check that the Cully Deployment's updated and ready replicas match its desired replicas and that its pod runs the new image tag. The CLI can report Ready while an older pod serves traffic during a failed rollout ([Runtime issue #636](https://github.com/tavric-labs/mcp-runtime/issues/636)).

When the data API is outside the cluster, declare its hostname and TCP port in the server metadata's `egress` block. The maintainer's manifest declares `workspace.mcpruntime.org` on port `443`. Use an MCP Runtime CLI and operator that support `egress`, then have a platform administrator run `mcp-runtime server egress approve cully --namespace mcp-servers-org --use-kube` for the hosted deployment. Confirm the `ExternalEgressReady` condition reports `Applied` and check data API connectivity from the Cully pod. A healthy pod alone does not prove that memory requests can reach the API. The current operator permits approved ports to public addresses generally; declared hostnames are recorded for review, not enforced by name. See the [external egress guide](https://docs.mcpruntime.org/publish-mcp-server/#external-egress-for-mcp-servers).

<div class="related-product">
  <p class="related-product__eyebrow">Another product from the Cully maintainer</p>
  <h3>MCP Runtime</h3>
  <p>An open source Kubernetes platform for deploying and operating MCP servers. The Cully maintainer uses it to publish Cully's MCP workload and route, while Cully keeps its owner-scoped memory and token validation.</p>
  <div class="related-product__links">
    <a href="https://mcpruntime.org">Explore MCP Runtime ↗</a>
    <a href="https://docs.mcpruntime.org/publish-mcp-server/">Read the publishing guide ↗</a>
  </div>
  <p class="related-product__contact">If your team needs a platform for MCP servers, <a href="mailto:princekrroshan01@gmail.com?subject=MCP%20Runtime%20for%20our%20team">contact the maintainer</a>.</p>
</div>

## Upgrade services

`cully update` upgrades the CLI on the machine where you run it and restarts an already running local advisor. It does not deploy services or infer whether your stack uses local Compose, a remote VM or Kubernetes. Each user can update their CLI independently; features requiring newer MCP tools also need an operator to upgrade the service stack.

For a service upgrade, review the target release notes and take backups of your databases, persistent volumes and deployment configuration. Select matching release tags for Cully MCP, the data API and Mem0. Use your existing deployment tooling to pull or publish those images, run `cully-data migrate` against the source database, and roll out the services. Preserve your existing environment, secrets, owner/auth settings and volumes. Verify container health, the public MCP route, sign-in where enabled, and a memory read/write with a test owner before declaring the upgrade complete. Retain the prior images and backups; database migrations may require a restore rather than an image-only rollback.

For a stack created by `cully setup --all`, review the generated files under `~/.cully/self-hosted` and the [reference Compose deployment](https://github.com/tavric-labs/cully/tree/main/deploy/self-hosted) before changing service versions. `cully setup` remains the command for local service startup and managed agent integrations; the CLI updater leaves that configuration in place.

## Connect sign-in

1. Choose the public MCP URL, such as `https://mcp.example.com/mcp`, and an authorization-server URL. The exact MCP URL must be the token's resource audience.
2. Choose LDAP, Google, GitHub or generic OIDC/OAuth through [MCP Auth's login-method configuration](https://github.com/tavric-labs/mcp-auth/blob/main/docs/login-methods.md), or use a compatible authorization server. For CLI-managed setup, [pass your config directory and provider env file to `cully setup`](/oauth#plug-in-your-mcp-auth-configuration). Grant `tools:read` and `tools:write` for the MCP resource.
3. Configure Cully MCP with `CULLY_MCP_AUTH_MODE=oauth`, the issuer, exact resource URL and JWKS URL. The [configuration reference](/configuration#manual-mcp-service-settings) lists the service variables.
4. Give each person the public MCP URL. They pick their agent and install and connect with:

   <InstallCommand template="curl -fsSL https://cully.net/install.sh | sh -s -- --agent {agent} --mcp-url https://mcp.example.com/mcp --oauth" />

   Then they sign in; for Codex, run `codex mcp login cully`. See [connect an agent](/agents) for its sign-in step.

MCP uses a private service token to call the data API. The data API holds database and Mem0 credentials. Keep those credentials in the deployment's secret store; agents need only the public MCP URL and their own OAuth sign-in. The [architecture](/architecture) shows the service flow.

## Private contributor boundary

Set `CULLY_MCP_AUTH_MODE=oauth` on the MCP service. IC requires OAuth and rejects a fixed shared owner. Each request uses its verified subject for PostgreSQL reads/writes and Mem0's hashed user namespace. Source notes, sessions and projection jobs all carry that owner. Do not put names, email addresses or manually supplied owners in agent notes to select access.

Private memory tools stay owner-scoped. Workspace tools require OAuth and project authorization; they do not expose private notes. Keep the deployment issuer stable: one MCP deployment trusts one issuer, and its subject IDs define ownership. Changing issuer or identity mapping requires an explicit owner migration.

The current schema is version 14. Version 8 removed project/classification metadata and queued a Mem0 projection rebuild; later versions add optimization and agent records (9-11), entry quality fields and their constraint validation (12-13) and owner-private encrypted UI state (14). Follow the [schema upgrade steps](/memory#upgrade-the-private-schema), use matching service versions and refresh agent skills. A service-image rollback alone cannot restore dropped columns; keep a database backup.

## Enable the team workspace

Apply the current schema migration (version 14, which includes the workspace tables from version 6) before starting the updated data service. Gate `cully_workspace_read` with `tools:read` and `cully_workspace_write` with `tools:write`; both require OAuth even though they are discoverable in no-OAuth mode. Existing owners and note content remain private; schema 8 removed obsolete private metadata as described above.

Each person calls `whoami` to obtain their workspace principal, bound to the verified issuer and subject. The team creator becomes its first admin. Admins explicitly add team members and projects; project maintainers or team admins grant project roles. Team membership alone does not grant project reads. See [team workflows](/team-workflows).

Changes and audit events commit together in PostgreSQL. Limits per team are 100 members, 50 projects, 500 tasks, 500 lessons, 200 playbooks and a 1 MiB serialized aggregate. Per-team writes serialize under a row lock. Scale and normalize storage before raising these limits. Audit events are operator-accessible database records; there is no user-facing audit export or web board yet.
