# Development

Use Go 1.27 or newer. All Cully production entry points build from the root module; upstream Mem0 is deployed separately.

Run `make build` from the repository root to download the required Go modules and build `cully`, `cully-data`, `cully-mcp`, and `cully-web` in `./build/`.
Run `make install` to build and install them in `~/.local/bin`, or set `PREFIX` to use another installation directory.

```sh
go fmt ./...
go vet ./...
go build ./...
go test ./... -race -count=1
```

Unit and transport tests run without a database. PostgreSQL tests require `CULLY_TEST_DATABASE_URL` pointing to a disposable plain PostgreSQL database. They create and remove generated schemas; use a separate test database, never production.

```sh
CULLY_TEST_DATABASE_URL=postgresql://test:test@localhost:5432/cully_test \
  go test ./internal/store/postgres -race -count=1 -v
```

Database coverage includes every memory operation, owner isolation, full-text search, personal records, fresh schema creation, Mem0 retries/deletion and authenticated MCP-to-data-API-to-PostgreSQL E2E.

Separate workflows provide independent checks and badge targets:

| Workflow | Check |
| --- | --- |
| Lint | Go formatting and vet, shell syntax, Compose configuration |
| Unit Test | Go and deployment-controller unit tests |
| Integration Test | PostgreSQL-backed owner isolation and OAuth MCP tests |
| E2E Test — Solo | Install/setup/uninstall, live private memory and Mem0 recall, session task linking; local connections cannot create a Team workspace |
| E2E Test — Team | Production CLI/MCP/data binaries, signed OAuth via JWKS, disposable PostgreSQL, cross-agent handoff, review gates, lesson sharing/withdrawal, concurrent claims and revocation |
| Trivy | MCP, data, website and docs container vulnerability reports |
| CodeQL | Go, Python and JavaScript/TypeScript analysis |

These run on pushes and pull requests. The website and docs retain separate build/deploy workflows for their own paths. Release tags publish CLI, MCP and data archives plus matching service images. Personal VM deployment is triggered manually with a published tag through the `Personal Cully deployment` workflow; it checks the published images before updating services.

Build server images with `docker build -t cully-mcp .` and `docker build -f Dockerfile.data-api -t cully-data .`. GoReleaser builds independent CLI, MCP and data archives from a Cully release tag.

Run Team E2E locally against a disposable PostgreSQL database:

```sh
CULLY_E2E_TEAM_DATABASE_URL=postgresql://test:test@localhost:5432/cully_test \
  go test ./tests/e2e -run '^TestTeam$' -race -count=1 -v
```

The test builds the current CLI, MCP and data binaries with the race detector, applies migrations in an isolated schema, starts loopback services and a temporary JWKS provider, and removes its schema and processes on completion. Solo's complete installation flow runs with `bash tests/e2e/setup.sh` on an isolated CI runner; `TestSolo` targets the local stack through `CULLY_E2E_MCP_URL`. Ordinary Go test runs skip each mode unless its environment variable is set. The published-CLI workflow option applies to Solo; Team always exercises the current checkout.

### Evals

`cully eval` scores setup, the harness audit, the advisor and memory retrieval against planted ground truth; [evaluate Cully](/evals) explains the method and its limits. The scoring and dataset live in `internal/evals` and `internal/cully/eval.go`. `go test ./internal/evals ./internal/cully` runs them with fakes and fixtures, and checks that each suite fails when given wrong ground truth. `TestRetrievalEval` runs the memory suite against a live stack:

```sh
CULLY_E2E_MCP_URL=http://127.0.0.1:3393/mcp go test ./tests/e2e -run '^TestRetrievalEval$' -count=1 -v
# Also fail when semantic recall drops below 0.5:
CULLY_EVAL_SEMANTIC_MIN=0.5 CULLY_E2E_MCP_URL=... go test ./tests/e2e -run '^TestRetrievalEval$' -count=1 -v
```

After a release's archives and service images are published, verify the real distribution path from the matching checkout:

```sh
gh workflow run e2e-test.yml --ref main -f published_cli=true
```

Published mode keeps the downloaded CLI; candidate mode replaces it with the checkout's binary and stack scripts. Both run `cully setup --all` in a disposable home, check that direct agent launches stay native, and drive `cully run` with the session sidebar in a pseudo-terminal. The published CLI's version must match the checkout's newest stable tag.

Keep private-memory validation in `internal/memory`, Team policies in `internal/workspace`, SQL in `internal/store/postgres`, protocol handlers in `internal/transport`, and initialization in `internal/app`. Workspace access, projections, task lifecycle, evidence/review and learning/playbook handlers have separate responsibilities; a shared operation table defines routing, authorization scope and read/write status. Follow the [architecture](architecture.md) and [roadmap](roadmap.md) when extending session capture or synchronization.
