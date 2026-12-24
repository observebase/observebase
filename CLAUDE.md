# Observebase

Observebase is an open-source observability workspace where a team and its agents query Prometheus, ClickHouse, Loki, Tempo, Jaeger, Elasticsearch and OpenSearch, and keep what they learn.
This repository holds the Go server, the web app, the CLI and the built-in agent.
Everything outside `ee/` is Apache-2.0 and must work without `ee/`.

## Layout

- `api/`: the OpenAPI document of `/api/v1`.
- `bench/` and `loadtest/`: the performance baseline and the load generator.
- `benchmarks/`: adapters for external agent benchmarks.
- `cmd/`: the server and the `observebase` CLI.
- `deploy/`: Compose files, the demo and the Helm chart.
- `e2e/`: the end-to-end tests of the API, behind the build tag `e2e`, and the recorded model answers that they and `web/e2e` play.
- `ee/`: the Enterprise edition, under its own license.
- `harness/`: the process that runs the built-in agent.
- `internal/`: the server's packages; `internal/app` puts them together.
- `pkg/`: packages that the Enterprise edition may import.
- `reference/`: generated data that the docs are built from.
- `scripts/`: the scripts behind the `make` targets and CI.
- `spec/`: the dashboard schema, its defaults and examples.
- `tools/`: pinned development tools.
- `web/`: the web app.

## Commands

- `make build`: build everything into `bin/`.
- `make test`: run every unit and integration test; Docker must be running.
- `make lint`: run the linters, type checks and format checks.
- `make generate`: regenerate code and `reference/` after you change a query, a migration, the schema, `api/`, an MCP tool or a CLI command.
- `make quick`: compile everything, and lint and test only what changed since `main`; CI runs it on a pull request.
- `make ci`: run the full checks that a change must pass before it merges.
- `make e2e` and `make e2e-browser`: run the end-to-end tests of `e2e/` and `web/e2e`.
- `make e2e-up`, then `go test -tags e2e ./e2e -run <name>`: run one of them; `scripts/e2e.sh down` removes the stack.
- `make demo-build`: run the demo from this checkout on port 8080; `make demo-down` stops it.

For one package, run `go test ./internal/<package>`.

## Rules

- Make the smallest change that solves the problem, and delete what it replaces.
- Write no comments: a name, a test or the commit message carries the reason. The lint and `internal/surface` refuse them, except directives and license lines.
- Cover a change with unit tests, and add an end-to-end check only when a maintainer asks for one.
- Agree on a change to `spec/schema/observespec.v0.json` in an issue first.
- Copy no code, prompts or test data from AGPL projects, such as Grafana.

Tests don't catch every break of these safety rules:

- Never log a secret, a prompt, query text, a variable value or a tool result, or put one in an error; log a failure with `logattrs.Failure`.
- Never put prompt, comment, finding or query text in the `data` of an activity event.
- Store a token only as its hash, and any other secret only through `internal/sealed`.
- Answer a request for something that the caller can't see exactly like one for an unknown ID, and leave it out of lists and counts.
- Check the caller's access again at every ping of a stream.
- Register a route that changes a credential, a grant, a role or a security setting as `auth.BrowserOnly`, and do the same when you're unsure.
- Give agents no MCP tool that deletes, administers the server or reads a secret.
- Let no new route accept query text without a maintainer's agreement.
- Put a variable's value into a query only through `internal/datasource/macros`, which quotes it.
- Keep in-memory state that holds a workspace's data in a `workspace.Keyed`, and register a job over such data with `scheduler.PerWorkspace`.
- Fetch an address that a user supplied only through `internal/egress`.
