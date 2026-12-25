<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/logo/lockup-dark.svg">
    <img src=".github/logo/lockup-light.svg" alt="Observebase" width="360">
  </picture>
</h1>

<p align="center">
  <strong>The open-source observability workspace for humans and agents.</strong>
</p>

<p align="center">
  <a href="https://observebase.com">Website</a> ·
  <a href="https://docs.observebase.com/">Docs</a> ·
  <a href="CHANGELOG.md">Changelog</a> ·
  <a href="CONTRIBUTING.md">Contributing</a>
</p>

<p align="center">
  <a href="https://github.com/observebase/observebase/actions/workflows/ci.yml"><img src="https://github.com/observebase/observebase/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/observebase/observebase/releases"><img src="https://img.shields.io/github/v/release/observebase/observebase?sort=semver" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="License: Apache-2.0"></a>
</p>

---

Observebase is where a team and its agents work through questions about their systems and keep what they learn.
Describe a dashboard and the built-in agent, Observer, builds it, with every query run by the server before it saves.
Ask why something changed and it investigates, then writes a finding whose figures are checked against what it read.
Agents you already use, such as Claude Code, connect over MCP and work with the same tools and the same checks.

It reads the stores you already run, so your telemetry stays where it is: Prometheus, ClickHouse, Loki, Tempo, Jaeger, Elasticsearch and OpenSearch.

## Quick start

You need Docker with Compose v2.24.4 or newer, `make`, `git`, `curl`, `jq` and `openssl`.
The demo uses about 4 GiB of memory and 12 GB of disk, most of it images that the first run pulls.

```sh
git clone https://github.com/observebase/observebase && cd observebase
export OBSERVEBASE_LLM_PROVIDER=anthropic OBSERVEBASE_LLM_API_KEY='your Anthropic API key'
make demo
```

`make demo` runs the latest released image beside the [OpenTelemetry Astronomy Shop](https://opentelemetry.io/docs/demo/), a shop that sends real telemetry.
To build the image from your checkout instead, run `make demo-build`.
If a busy machine reports a container as unhealthy, run the same command again.

1. Open http://localhost:8080 and sign in as `admin@example.com` with the password `password`.
2. On **Home**, ask `checkout health by service, last hour`.
3. Break something with `make demo-fault FLAG=paymentFailure VARIANT=50%`, then ask why checkout is failing.
4. Stop the demo with `make demo-down`, or stop it and remove its data with `make demo-reset`.

Without a model the demo still starts, with the agent off.
The [quick start guide](https://docs.observebase.com/get-started/quick-start/) covers local models, other ports and more.

> [!WARNING]
> The demo has fixed passwords and secrets and binds only to 127.0.0.1.
> Do not expose it to a network.

## What you can do

- **Ask.** Get a dashboard, or an answer whose claims cite numbered evidence, from the web app, the CLI or an MCP client.
- **Investigate.** The agent tests hypotheses across your datasources and ranks the causes it finds with their confidence.
- **Keep dashboards.** Every change is a version you can compare and restore, and a dashboard is one JSON document in the [ObserveSpec](https://docs.observebase.com/concepts/observespec/) format.
- **Move from Grafana.** Import dashboards from JSON or from a running Grafana, with a report of what carried over.
- **Work together.** Comment, mention `@observer`, review proposals, and see in one activity log what users and agents changed.

Observebase receives alerts from Alertmanager and opens alerts from its own rules, but pages nobody; read the [known limitations](https://docs.observebase.com/get-started/known-limitations/) before you adopt it.

## How it works

```
  Web app ── HTTP API ─┐
  observebase CLI ─────┤                      ┌── Prometheus, ClickHouse, Loki,
  MCP clients ─ MCP ───┼── Observebase ──────┤   Tempo, Jaeger, Elasticsearch,
  Observer ────────────┘    server (Go)       │   OpenSearch
  (agent process)               │             └── MCP sources you approve
                                │
                            Postgres
                   (dashboards, runs, findings,
                    comments, audit; no telemetry)
```

One Go server serves the web app, the API and the MCP endpoint, and is the only part that talks to your datasources.
Observer is another MCP client of that server, so it meets the same checks and limits as the agents you bring.

Observebase sends no telemetry and checks for no updates.
The agent does send what its tools return, such as metric names, label values and sampled rows, to the model provider you choose.
The [security model](https://docs.observebase.com/operate/security-model/) says what the server protects.

## Documentation

| To | Read |
| --- | --- |
| Run your own server | [Install](https://docs.observebase.com/get-started/install/), [Kubernetes](https://docs.observebase.com/operate/kubernetes/), [Production](https://docs.observebase.com/operate/production/) |
| Choose a model | [LLM providers](https://docs.observebase.com/connect/llm-providers/), [Local models](https://docs.observebase.com/connect/local-models/) |
| Work from a terminal or an agent | [CLI](https://docs.observebase.com/use/cli/), [MCP](https://docs.observebase.com/use/mcp/) |
| Upgrade | [Upgrades and backups](https://docs.observebase.com/operate/upgrades-and-backups/), [Changelog](CHANGELOG.md) |

Observebase is pre-1.0: a release can change the dashboard format, the API, the settings and the database schema.
Read the changelog and back up Postgres before every upgrade.

## Contributing

Bug reports, feature requests and pull requests are welcome; start with [CONTRIBUTING.md](CONTRIBUTING.md).
Everyone who takes part follows the [code of conduct](CODE_OF_CONDUCT.md).
Report a vulnerability privately, as [SECURITY.md](SECURITY.md) describes.

## License

Everything outside `ee/` is open source under the [Apache License 2.0](LICENSE).
Code under `ee/` is source-available under the [Observebase Enterprise License](ee/LICENSE), and using it in production needs a license file.
It adds managing several workspaces on one server, a signed record that shows changes to the audit trail, and the Auditor role, and it holds the code that issues and checks licenses.
The open edition builds and runs without `ee/`.

[NOTICE](NOTICE) credits third-party material, and [TRADEMARKS.md](TRADEMARKS.md) says how you may use the name and logo.
Grafana is a trademark of Grafana Labs, Elasticsearch of Elasticsearch B.V. and OpenSearch of LF Projects, LLC; Observebase is not affiliated with them.
