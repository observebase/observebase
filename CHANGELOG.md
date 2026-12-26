# Changelog

This file lists what changes for people who run or use Observebase, in the format of [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).
Before 1.0, a minor release can change the dashboard format, the HTTP API and the settings.
Each such change is listed under "Breaking changes" with what to do.

## [Unreleased]

### Added

- An agent can propose an action: one exact call of an MCP source's tool that may write, with `propose_action`.
  An Editor or an Admin reads the tool, the server and the arguments under Action requests or in the chat, and approves or rejects it. An approved call is sent once.
  A request waits for an hour, and only a user who is signed in to the web app can decide on it.
  Ten minutes after an approved action succeeds, the server checks the alert that its run was about, and the firing alerts of a service that the run was about, and writes the result on the alert and on the timelines that follow it.
- An Admin can approve a tool that its MCP server marks destructive. It never runs by itself: each call waits until a user approves it as an action request, which says that the tool is destructive.
- An agent that writes code can check a change before it is merged, with the MCP tool `check_change`.
  It gives the repository's address and the changed paths, not the code, and reads which services they touch, with the callers, latest alerts, runbooks and lessons of each.
  A service is matched by its links to the repository or to a folder in it.
- Agents read the workspace's runbooks and lessons.
  A run starts with the titles of those that fit its services and its request, and an agent can suggest a new one, which a user merges.
- Set the SMTP server that sends the workspace's email, and send a test email to a user or a user group.
  The server tries a failed email again for 24 hours and lists what became of each one.
  In the API these are `/mail-server` and `/notifications`; in the CLI, `observebase mail-server` and `observebase notifications`.
- When an alert opens on a service that has an owner, the owner gets an email about it, once the workspace has a mail server.
  Where a user group owns the service, each of its members gets one.
  Alerts that open within 30 seconds of each other come in one email.
- Add follow-ups to an observation, each with a user or a user group as its owner, and mark them done.
  In the API these are `/observations/{id}/follow-ups`.
- Services have a directory.
  The server finds the services in your logs, traces and metrics about once an hour, and you add an owner, a user or a user group, and links such as a runbook.
- A service map shows which services call each other, with when each call was first and last seen.
  Agents and the `observebase services` commands read the same map.
- Alert rules open an alert when a service signal from Prometheus, or a number in a saved panel of any datasource, passes a threshold.
  Editors manage them under Alerts, or at `/alert-rules` in the API, and a custom agent can wake on the alerts of one rule.
  A rule reads only what everyone in the workspace can read, and its alerts reach a service's owner by email like any other alert.
  An alert on a panel opens its dashboard at that panel.
- On an Enterprise server whose license covers `datasource_access`, choose the user groups that can use an Admins only datasource.
  Their members can explore it and ask agents about it. Dashboards that use it stay in Admins only folders.
- On an Enterprise server whose license covers `action_approvals`, set how many users approve an action and from which user groups, for one MCP source or all of them.
  An action runs once every rule that covers it has its approvals. The rules stay in force when the license ends.
- Let a webhook reach a private address, use plain HTTP and use any port, with `allow_private`.
  The domain must still be on the outbound allowlist.
  On a server with several workspaces, only a Superuser can save a private address outside `OBSERVEBASE_PRIVATE_NETWORKS`.
- Load MCP sources from the Helm chart, with `mcpSources`.
- Connect a Kubernetes cluster as a read-only MCP source, with the recipe in `deploy/mcp/`.
- Connect an AWS account as a read-only MCP source, with the recipe in `deploy/mcp/`.
- Connect GitHub or GitLab as a read-only MCP source, with the recipes in `deploy/mcp/`.
- Connect Azure or Google Cloud as a read-only MCP source, with the recipes in `deploy/mcp/`.
- Set the mail server, send yourself a test email and see what became of each notification under Settings, Notifications.
- Keep runbooks and lessons in the workspace.
  The Knowledge page is where users read, add and edit them, and search finds them for everyone who can view the General folder.
  Users and agents can also suggest entries, and agents read a suggestion only after a user merges it.
  In the API these are `/knowledge` and `/knowledge/proposals`.
- Load runbooks and lessons from Markdown files in the provisioning directory, and read them with `observebase knowledge`.

### Changed

- The open edition's web app no longer speaks of a workspace.
  Its name is gone from the General settings; the CLI and the API still show and change it. The Enterprise edition keeps the name in its settings.
- An agent's reply shows all of its evidence open, one below the other. You can collapse each item, or all of them.
  A number in the text opens its item and moves to it.
- The sidebar groups its pages by task, under Respond, Explore, Agents and Manage.
  Items with a list under them can be closed and so can Manage, and the browser remembers it. A closed item shows how many things it holds, and a mark if one of them has a problem.
  The search button is gone from the sidebar; Ctrl+K or Cmd+K opens the search on every page.
  Only the Enterprise edition shows the workspace's name there.
- On the Alerts page, a service links to its place in the service directory, and an alert's labels and annotations link the web addresses in them, such as a runbook's.
- Folder access given to a user group now follows the group, not its name, so renaming a group keeps its members' access.
  Access that was given by a group's name moves to the group when the server is updated.
  Where users also bring a group of the same name from the identity provider, both keep their access.
- Deleting a user group removes its folder access.
  A folder that listed only that group is then open to Admins alone.
- The app, the CLI and the messages of the API say "user group" where they said "team".
  In the CLI, `observebase user-groups` and `--tell-user-group` are the new names; `observebase teams` and `--tell-team` still work.
  The API keeps its addresses and fields, such as `/teams` and `team_id`.
- Observer, the built-in agent, introduces itself as an SRE agent, not as a dashboard agent.

### Fixed

- In a node graph with the layered layout, connections no longer run through the services and names between their ends, and the lowest service keeps a margin.
- A call to a tool that wants some of its parameters repeated in request headers, such as the tools of GitHub's MCP server, no longer fails as unreachable.
- A file that a tool of an MCP source returns as a text resource, such as `get_file_contents` of GitHub's MCP server, now reaches the agent.
  Before, it was left out as a part that is not text.
- An MCP source whose server supports only protocol versions before 2026-07-28, and says so when asked, no longer fails as unreachable.

### Breaking changes

- `call_mcp_tool` calls only tools that their server marks read-only, and refuses any other with `needs_approval`, for runs and for direct MCP clients.
  Before, an agent could call any tool that an Admin had approved.
  Ask for such a call with `propose_action`, and add `propose_action` and `get_action_request` to the tool list of a custom agent that has `call_mcp_tool` on it.
- `GET /folders/{id}/permissions` returns `team_id` beside `group` for a user group.
  Send `team_id` back in `PUT /folders/{id}/permissions` to keep the entry on the group.
  An entry with only `group` still reaches a user group by its name, unless users bring a group of that name from the identity provider: then it reaches the provider's group alone.

## [0.1.0]

Observebase v0.1 is the first public release.
Observebase is an open-source SRE Platform where a team and its AI agents ask questions about their systems and keep the answers.
It queries the stores you already run, so you move no telemetry into it.

### Ask and investigate

- Ask Observer, the built-in agent, a question in plain words.
  Its answer cites numbered evidence and says what it did not check.
- Ask why something changed, and Observer tests causes across your datasources and ranks them by confidence.
- Watch the answer as Observer writes it.
  An answer or draft keeps going when you close the tab.
- Build your own agents in Agent Studio, each with its own instructions, tools, scope and budget.
  They run by hand, on a schedule, or when an event or a rule starts them.
- Use Anthropic, or any server with the OpenAI Chat Completions API and tool calling, such as a local Ollama.
  You can cap what each run and each day may spend.
  The server also runs without a model, with the agent and plain-language search off.

### Dashboards

- Describe a dashboard and Observer builds it.
  The server runs every query first and refuses a panel whose query fails or returns nothing.
- Draw data in 21 panel types, with variables, filters, transformations and annotations.
- Compare and restore versions, because every save keeps one.
  People and agents who may not save send a proposal for an Editor to review.
- Keep dashboards in Git as JSON in the ObserveSpec format, and apply them from a CI job.
- Import dashboards from a Grafana JSON file or a running Grafana, with a report of what did not carry over.

### Logs, traces and metrics

- Query Prometheus, ClickHouse, Loki, Tempo, Jaeger, Elasticsearch and OpenSearch.
- Search logs and traces by hand or in plain words, follow logs live, group them into patterns, compare two traces and save a search.

### Work as a team

- Write observations, which are pages of text, live panels and frozen snapshots about one question, and publish one as a root cause analysis.
- Comment on dashboards, observations and proposals, and mention an agent to give it the work.
- See what waits for you in the Inbox, and what people and agents changed in the activity log.
- Share a dashboard through a read-only public link, or show it on a wall screen in TV mode.

### Connect your own agents and tools

- Connect Claude Code, Cursor and other MCP clients, which act with the access of the user who approved them.
- Work from a terminal or a script with the `observebase` command line client, which only reads unless you sign in with `--write`.
- Register other MCP servers and approve each tool that the agent may call.
- Take tasks from other agents over the A2A protocol, and send activity to other systems with webhooks.

### Security and access

- Sign in through an OpenID Connect provider, and give scripts a service-account key.
- Limit what people see and change with four roles, teams, and folders with access lists.
- See who did what in the audit trail, and export it to an OpenTelemetry collector.
- Observebase sends no telemetry.
  It connects only to the services you configure and to the hosts on an allowlist that starts empty.

### Run it

- Run one container and one Postgres database, with Docker Compose or the Helm chart.
- Set it up with environment variables or one settings file.
- Install it without internet access from a bundle with the images, the chart and the docs.
- Check the signature and the software bill of materials of every image and archive.
- Try it with `make demo`, a demo shop with faults that you can switch on.

### Enterprise edition

The code under `ee/` has its own license, and using it in production needs a license file.
It adds several workspaces on one server, a signed record that shows changes to the audit trail, and an Auditor role that can only read.

### Not in this release

There is no alerting, so keep your alerts where they run today.
The [known limitations](https://docs.observebase.com/get-started/known-limitations/) list what else is missing.

[Unreleased]: https://github.com/observebase/observebase/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/observebase/observebase/releases/tag/v0.1.0
