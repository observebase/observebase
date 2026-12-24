# Contributing

This page covers how to report a problem, set up a build and send a change.

## Before you start

- Search the [issues](https://github.com/observebase/observebase/issues) first.
- For a new feature or a large change, open an issue before you write code, so we can agree on the approach.
- Report a security problem privately, as [SECURITY.md](SECURITY.md) describes, never in a public issue.
- Everyone taking part follows the [code of conduct](CODE_OF_CONDUCT.md).

A Grafana dashboard that imports badly is a useful report.
Use the "Grafana import failure" issue template and attach the JSON, with credentials, hostnames and private query text removed.

## Set up

You need Go 1.27.5 (a Go 1.21 or newer toolchain downloads it automatically), Bun 1.4.2, uv 0.11.19, Docker with Compose v2.24.4 or newer, `make`, `git`, `curl`, `jq`, `openssl` and `perl`.
Docker must be running for `make test`, which starts real databases through testcontainers, and for the demo.
`make test` runs the benchmark adapter tests with uv.

    git clone https://github.com/observebase/observebase
    cd observebase
    make build
    make demo-build

`make build` installs the web dependencies, builds the web app, and builds `bin/observebase-server`, `bin/observebase` and `bin/observebase-harness`.
`make demo-build` builds the server image from your working tree and starts the demo with it; `make demo` pulls the published image instead.
The demo is for local use only; see the [quick start](https://docs.observebase.com/get-started/quick-start/).

[CLAUDE.md](CLAUDE.md) lists the folders, the daily commands and the rules that tests can't fully check.
[web](web/CLAUDE.md), [harness](harness/CLAUDE.md), [ee](ee/CLAUDE.md) and [internal/db](internal/db/CLAUDE.md) have a short file of their own.

## Check your change

| Command | What it does |
| --- | --- |
| `make lint` | Go, web and agent linters, formatting and type checks, checks that generated files match their sources, and the Helm chart checks. |
| `make test` | Go tests with the race detector, the web unit tests, the `harness/` tests, the benchmark adapter tests (they need `uv`) and the script tests. |
| `make quick` | What CI runs on a pull request: it compiles everything, and lints and tests only what you changed since `main`. |
| `make ci` | `lint`, `test` with the coverage floors, a `go mod tidy` check, the dependency audit, `make build` and a check that `make generate` changes nothing. [Testing](https://docs.observebase.com/contributing/testing/#check-your-change-before-you-push) lists what only CI runs. |
| `make generate` | Regenerates the sqlc code, the Spec types and validator for the web app, and the API types, after you edit migrations, queries, the schema or `api/`. |

`make e2e` boots the demo shop with a recorded model and runs the Go tests in `e2e/` against it; `make e2e-browser` runs the Playwright tests in `web/e2e`.
To run one Go test, start the stack once with `make e2e-up`, then run `go test -tags e2e ./e2e -run TestARevokedKeyIsRefused`; `scripts/e2e.sh down` removes the stack.

[Testing](https://docs.observebase.com/contributing/testing/) covers the end-to-end suites, the load test and what CI runs for each change.
CI also runs `make generate` and fails when it changes any file, so commit generated files with their sources and never edit them by hand.
A change to how the Grafana importer converts a dashboard needs `make golden`; read every changed golden file before you commit it.

## Conventions

- Add a unit test for every change in behavior.
  Integration tests run against real Postgres, Prometheus and ClickHouse through testcontainers, not mocks.
- Write no comments or docstrings: a name, a small helper or a type carries the reason, or else the commit message.
  Only license, copyright and SBOM notices and the directives that tools read stay (`TestNoCommentsOutsideTheAllowedOnes` and the ESLint rule `comments/none`).
- Configuration is an environment variable named `OBSERVEBASE_*`, read only in `internal/config`.
- Never edit a migration that has been merged; add a new one.
  CI starts the previous release, writes data, and fails when this server does not keep it; run `scripts/upgrade-check.sh` to do the same.
- A change to the name of a setting, to the HTTP API or to a flag of the CLI ships with a migration path.
  Say in the pull request what stops working and what to use instead, so the release notes list it under "Breaking changes".
- Do not edit `spec/schema/observespec.v0.json` without agreeing the change in an issue first.
- The server never logs secrets, prompt text, query text or tool results.
- A user-visible change says in its pull request which docs page changes and how; the docs live in their own repository.
  Docs pages have `title` and `description` front matter, no `#` heading, and one sentence per line.
- Write plain prose, and use a plain dash instead of an em dash.
- Core never imports `ee/` and works without it; [Open-core rules](https://docs.observebase.com/contributing/open-core/) lists the guards.

## Send a pull request

1. Fork the repository and branch from `main`.
   Name the branch for what it changes, such as `add-top-limit`.
2. Make atomic commits.
   Each commit is one complete change that builds and passes on its own.
   The subject describes the change; the body explains any decision the code cannot show.
3. Run `make quick` while you work, and `make ci` once before you open the pull request.
   CI runs the full suite only when the pull request is about to merge.
4. Open a pull request and fill in the template.

## Your first pull request

A workflow adds the label `unvouched` to a pull request from an account that has no merged pull request here and is not in [`.github/VOUCHED`](.github/VOUCHED).
The label is not a judgment of the change: it tells the maintainer to read the diff before they let CI run on it.
Owners and members of the project are exempt.

To be vouched for before you send code, say in an issue what you want to change.
A maintainer vouches by adding your GitHub login to `.github/VOUCHED`, one login per line.
[`.github/CODEOWNERS`](.github/CODEOWNERS) names who is asked to review each pull request.

## Keep a change reviewable

Something that did not write the change reads it before it merges: another person, or an agent session that starts from the diff and not from the author's reasoning.
Say in the pull request who or what read it, and what it found.

The `size` job in CI fails a pull request that adds and deletes more than 1,000 lines together.
Generated files, lockfiles, goldens and fixtures do not count; `.gitattributes` marks them `linguist-generated` or `test-data`.
Split a larger change into pull requests that each stand on their own.
When a tool made the change, such as a rename across the repository, a maintainer adds the label `mechanical`; re-run the failed job after that.

## Sign off your commits

Contributions are accepted under the Apache License 2.0, the [license](LICENSE) of everything outside `ee/`.
Sign off each commit to state that you wrote the change or have the right to submit it under that license, as the [Developer Certificate of Origin](https://developercertificate.org/) says.
`git commit -s` adds the line for you, with your name and email address:

    Signed-off-by: Ada Lovelace <ada@example.com>

If you forgot it, `git rebase --signoff main` signs off every commit on your branch.
The `dco` job in CI fails a pull request that has a commit without the line.
It skips pull requests opened by the project's owners and members, who need no sign-off.

## Enterprise code

`ee/` holds Enterprise code under its [own license](ee/LICENSE), and it takes no outside changes for now.
To report a problem there or ask for a feature, open an issue.
