---
title: Operations, tools and commands
description: Every API operation with the MCP tools and the CLI commands that reach it, and where agents and the CLI stop and why.
---

This page is generated from the API document, the MCP tools and the CLI commands by `make generate`, and a test fails when it falls behind them.

An operation that no tool or command reaches is one of two things:

- Human-only: a decision that a person keeps, with the reason under [Why some operations are human-only](#why-some-operations-are-human-only).
- Planned: nobody has built it yet.

A command counts as a person's own hands: a delete that no agent can make over MCP can still be a command.
A tool or command reaches an operation with the role that the operation needs, never with more.
An operation marked "Enterprise only" is missing from the open edition, so a command reaches it only on an Enterprise server.

## Why some operations are human-only

### Deletes and the trash

No MCP tool deletes anything, and none lists, restores from or empties the trash.
A person does, in the web app or with the CLI.

### Writing to the knowledge base

Agents read knowledge at the start of a run, so a person merges every entry and every change.
An agent suggests them with `suggest_knowledge`.

### Administration

Users, invites, user groups, service accounts, connected MCP clients, folder permissions, datasource and MCP source settings, outbound domains, provisioning, scheduled jobs and the audit export are for people.
An Admin works on them in the web app or with the CLI.

### Kept in the browser

These make or change a credential, a grant, a role or a security setting, or call another system for the person.
They refuse a service-account key, and the CLI sign-in of `observebase login --browser` too, with or without `--write`.

### Service accounts and their keys

A key cannot manage keys or the accounts that hold them, whatever its role, and the CLI sign-in of `observebase login --browser` only reads the accounts.
An Admin does the rest in the web app.

### Access decisions

Connecting an MCP client or a Grafana, and asking for or deciding read access to a datasource, are decisions of a signed-in user.

### The whole server

Only a Superuser manages workspaces, their members and other Superusers, or reads the audit trail of the server.

### The Enterprise license

Only a Superuser signed in with a browser loads an Enterprise license, and no agent or MCP tool reads it.

### The signed audit record

People read and check it in the browser or through the API, and the `observebase-ee audit verify` command checks it beside the database, so the check needs no trust in the running server.

### Workspace settings

Workspace settings and limits are an Admin's decision.

### Model providers

Only an Admin adds, changes or removes a model provider, and no tool reads its address or key.

### Webhooks

Only an Admin reads and manages webhooks.

### Notifications

Only an Admin sets the mail server and reads who was notified.

### MCP sources

Only an Admin registers, changes and approves the MCP servers that agents may call.

### A2A agents

Only an Admin adds, changes or removes an A2A agent, and that includes how long runs wait for it.

### Pausing every custom agent

Only an Admin pauses or resumes every custom agent at once.

### Secret key rotation

Only an Admin rotates the secret key of a workspace.

### Drafts of a run

Only the person who asked for a run saves or discards its draft.

### Drafts of a query or a custom agent

A tool call that asks for a draft waits for it, so ending the call cancels the draft and no tool needs to.

### CLI sign-in

A person signs the CLI in, in their own browser, and only they see where they are signed in.

### Time zone and model choice

A person sets their own time zone and picks their own model, in the web app.
A service-account key has neither, and no agent, MCP tool or CLI command changes them.

### Browser sessions

A person lists and ends their own browser sessions, in their signed-in browser.

### Approving an MCP client

A connection request is answered only in the browser that started it.

### Browser sign-in

The browser calls these to sign a person in and out.

### Images and maps

The web app loads the images and map files of a panel through these.

### Public links

Anyone who has a public link opens it without signing in, so no tool or command stands for it.

### Reporting alerts

The monitoring tool that raises an alert sends it, with the key of a service account.
No agent tool or CLI command raises one.

### Dashboard views

Only a person opening a dashboard counts as a view.

### Approving an action

A user approves or rejects an action in the browser, where they see the exact call.
No agent, key, MCP tool or CLI command decides on one, or changes which approvals it needs.

## Operations

Every path is under `/api/v1`.

| Operation | MCP tools | CLI commands |
| --- | --- | --- |
| `GET /access-requests` | `list_access_requests` | `observebase access requests` |
| `POST /access-requests` | `request_comment_access` | `observebase access request` |
| `GET /action-approval-rules` (Enterprise only) | Human-only: [Approving an action](#approving-an-action) | Human-only: [Approving an action](#approving-an-action) |
| `PUT /action-approval-rules` (Enterprise only) | Human-only: [Approving an action](#approving-an-action) | Human-only: [Approving an action](#approving-an-action) |
| `GET /action-requests` | Planned | Planned |
| `GET /action-requests/{id}` | `get_action_request` | Planned |
| `POST /action-requests/{id}/approve` | Human-only: [Approving an action](#approving-an-action) | Human-only: [Approving an action](#approving-an-action) |
| `POST /action-requests/{id}/reject` | Human-only: [Approving an action](#approving-an-action) | Human-only: [Approving an action](#approving-an-action) |
| `GET /activity` | `list_activity` | `observebase activity` |
| `GET /activity/stream` | `list_activity` | `observebase activity` |
| `GET /agent` | Planned | `observebase doctor` |
| `GET /agents` | `list_agents` | `observebase agents list` |
| `GET /agents/connected` | Planned | Planned |
| `GET /agents/runs` | Planned | Planned |
| `GET /agents/service-accounts` | Planned | Planned |
| `GET /agents/working` | Planned | Planned |
| `PATCH /agents/{id}` | `set_agent_run_wait`, but human-only for [A2A agents](#a2a-agents) | `observebase agents run-wait` |
| `GET /alert-rules` | `list_alert_rules` | Planned |
| `POST /alert-rules` | Planned | Planned |
| `DELETE /alert-rules/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | Planned |
| `GET /alert-rules/{id}` | Planned | Planned |
| `PATCH /alert-rules/{id}` | Planned | Planned |
| `GET /alerts` | `list_alerts` | `observebase alerts list` |
| `POST /alerts` | Human-only: [Reporting alerts](#reporting-alerts) | Human-only: [Reporting alerts](#reporting-alerts) |
| `GET /alerts/{id}` | `describe` | `observebase describe` |
| `GET /alerts/{id}/verdicts` | `describe` | `observebase describe` |
| `GET /annotations` | `list_annotations` | `observebase annotations list` |
| `POST /annotations` | `create_annotation` | `observebase annotate` |
| `DELETE /annotations/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase annotations delete` |
| `PATCH /annotations/{id}` | `update_annotation` | `observebase annotations update` |
| `GET /assets/geojson` | Human-only: [Images and maps](#images-and-maps) | Human-only: [Images and maps](#images-and-maps) |
| `GET /assets/image` | Human-only: [Images and maps](#images-and-maps) | Human-only: [Images and maps](#images-and-maps) |
| `GET /audit/aggregate` | `aggregate_audit_events` | `observebase audit aggregate` |
| `GET /audit/checkpoints` (Enterprise only) | Human-only: [The signed audit record](#the-signed-audit-record) | Human-only: [The signed audit record](#the-signed-audit-record) |
| `GET /audit/events` | `search_audit_events` | `observebase audit search` |
| `GET /audit/events/{id}` | `get_audit_event` | `observebase audit show` |
| `GET /audit/export` | Human-only: [Administration](#administration) | `observebase audit export` |
| `GET /audit/facets` | `list_audit_facets` | `observebase audit facets` |
| `GET /audit/fields` | `list_audit_fields` | `observebase audit fields` |
| `GET /audit/histogram` | `get_audit_histogram` | `observebase audit histogram` |
| `GET /audit/stream` | `search_audit_events` | `observebase audit search` |
| `GET /audit/verification` (Enterprise only) | Human-only: [The signed audit record](#the-signed-audit-record) | Human-only: [The signed audit record](#the-signed-audit-record) |
| `GET /auth/callback` | Human-only: [Browser sign-in](#browser-sign-in) | Human-only: [Browser sign-in](#browser-sign-in) |
| `GET /auth/cli/authorize` | Human-only: [CLI sign-in](#cli-sign-in) | `observebase login` |
| `GET /auth/cli/requests/{id}` | Human-only: [CLI sign-in](#cli-sign-in) | Human-only: [CLI sign-in](#cli-sign-in) |
| `POST /auth/cli/requests/{id}/approve` | Human-only: [CLI sign-in](#cli-sign-in) | Human-only: [CLI sign-in](#cli-sign-in) |
| `POST /auth/cli/requests/{id}/deny` | Human-only: [CLI sign-in](#cli-sign-in) | Human-only: [CLI sign-in](#cli-sign-in) |
| `POST /auth/cli/token` | Human-only: [CLI sign-in](#cli-sign-in) | `observebase login` |
| `POST /auth/link` | Human-only: [Browser sign-in](#browser-sign-in) | Human-only: [Browser sign-in](#browser-sign-in) |
| `GET /auth/login` | Human-only: [Browser sign-in](#browser-sign-in) | Human-only: [Browser sign-in](#browser-sign-in) |
| `POST /auth/logout` | Human-only: [Browser sign-in](#browser-sign-in) | Human-only: [Browser sign-in](#browser-sign-in) |
| `GET /auth/session` | Human-only: [Browser sign-in](#browser-sign-in) | Human-only: [Browser sign-in](#browser-sign-in) |
| `POST /auth/sso/callback` (Enterprise only) | Human-only: [Browser sign-in](#browser-sign-in) | Human-only: [Browser sign-in](#browser-sign-in) |
| `GET /auth/sso/login` (Enterprise only) | Human-only: [Browser sign-in](#browser-sign-in) | Human-only: [Browser sign-in](#browser-sign-in) |
| `DELETE /blocks/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase o remove-block` |
| `PATCH /blocks/{id}` | `update_block` | `observebase o edit-block` |
| `POST /blocks/{id}/dashboard` | `make_dashboard` | `observebase o dashboard` |
| `GET /blocks/{id}/data` | Planned | Planned |
| `POST /blocks/{id}/discard` | `discard_block` | `observebase o discard` |
| `POST /blocks/{id}/keep` | `keep_block` | `observebase o keep` |
| `POST /blocks/{id}/restore` | Planned | Planned |
| `POST /blocks/{id}/suggestions` | `suggest_block_change` | Planned |
| `GET /chats` | `list_chats` | `observebase chats list` |
| `POST /chats` | `open_chat` | `observebase chats new` |
| `GET /chats/{id}` | `get_chat` | `observebase chats show` |
| `POST /chats/{id}/archive` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase chats archive` |
| `GET /chats/{id}/events` | Planned | Planned |
| `GET /chats/{id}/messages` | `read_chat` | `observebase chats messages` |
| `POST /chats/{id}/messages` | `post_message` | `observebase chats post` |
| `GET /chats/{id}/pins` | Planned | Planned |
| `POST /chats/{id}/pins` | Planned | Planned |
| `DELETE /chats/{id}/queued-turn` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | Planned |
| `PUT /chats/{id}/queued-turn` | Planned | Planned |
| `GET /chats/{id}/responder` | Planned | Planned |
| `PUT /chats/{id}/responder` | Planned | Planned |
| `PUT /chats/{id}/scope` | `set_chat_scope` | `observebase chats scope` |
| `PUT /chats/{id}/state` | `set_chat_state` | `observebase chats pin`, `observebase chats unpin` |
| `GET /custom-agent-tools` | Planned | Planned |
| `GET /custom-agents` | `list_custom_agents` | `observebase agents list` |
| `POST /custom-agents` | `create_custom_agent` | `observebase agents create`, `observebase agents add` |
| `POST /custom-agents/a2a-card` | Human-only: [A2A agents](#a2a-agents) | Planned |
| `POST /custom-agents/backtest` | `backtest_agent_trigger` | `observebase agents triggers backtest` |
| `POST /custom-agents/draft` | `draft_agent` | `observebase agents draft` |
| `PATCH /custom-agents/drafts/{id}` | Planned | Planned |
| `POST /custom-agents/pause-all` | Human-only: [Pausing every custom agent](#pausing-every-custom-agent) | `observebase agents pause-all` |
| `POST /custom-agents/resume-all` | Human-only: [Pausing every custom agent](#pausing-every-custom-agent) | `observebase agents resume-all` |
| `DELETE /custom-agents/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase agents delete` |
| `GET /custom-agents/{id}` | `get_custom_agent` | `observebase agents get` |
| `PATCH /custom-agents/{id}` | `update_custom_agent` | `observebase agents update` |
| `POST /custom-agents/{id}/apply-draft` | `merge_agent_draft` | Planned |
| `POST /custom-agents/{id}/draft-change` | Planned | Planned |
| `POST /custom-agents/{id}/pause` | `pause_custom_agent` | `observebase agents pause` |
| `POST /custom-agents/{id}/resume` | `resume_custom_agent` | `observebase agents resume` |
| `POST /custom-agents/{id}/run` | `run_custom_agent` | `observebase agents run` |
| `GET /custom-agents/{id}/threads` | Planned | Planned |
| `GET /custom-agents/{id}/triggers` | `list_agent_triggers` | `observebase agents triggers list` |
| `POST /custom-agents/{id}/triggers` | `create_agent_trigger` | `observebase agents triggers create` |
| `POST /custom-agents/{id}/triggers/backtest` | `backtest_agent_trigger` | `observebase agents triggers backtest` |
| `DELETE /custom-agents/{id}/triggers/{trigger_id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase agents triggers delete` |
| `PATCH /custom-agents/{id}/triggers/{trigger_id}` | `update_agent_trigger` | `observebase agents triggers update` |
| `GET /custom-agents/{id}/versions` | `list_agent_versions` | `observebase agents versions` |
| `GET /custom-agents/{id}/versions/{version}` | Planned | Planned |
| `POST /custom-agents/{id}/versions/{version}/revert` | Planned | Planned |
| `GET /custom-agents/{id}/wakes` | `list_agent_wakes` | `observebase agents wakes` |
| `GET /dashboard-health` | `list_dashboard_health` | `observebase health` |
| `POST /dashboard-health/repairs` | Planned | `observebase health repair` |
| `POST /dashboard-health/run` | `run_dashboard_health` | `observebase health run` |
| `GET /dashboards` | `list_dashboards` | `observebase dashboards list` |
| `POST /dashboards` | `create_dashboard` | Planned |
| `GET /dashboards/tags` | Planned | `observebase dashboards tags` |
| `DELETE /dashboards/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase dashboards delete` |
| `GET /dashboards/{id}` | `get_dashboard`, `get_panels` | `observebase dashboards show` |
| `PATCH /dashboards/{id}` | `move_dashboard` | `observebase dashboards move` |
| `POST /dashboards/{id}/actions` | Planned | Human-only: [Kept in the browser](#kept-in-the-browser) |
| `GET /dashboards/{id}/diff` | `diff_dashboard_versions` | `observebase dashboards diff` |
| `POST /dashboards/{id}/duplicate` | `duplicate_dashboard` | `observebase dashboards duplicate` |
| `GET /dashboards/{id}/events` | Planned | Planned |
| `GET /dashboards/{id}/import` | Planned | Planned |
| `POST /dashboards/{id}/panels` | `update_panels` | `observebase dashboards panels` |
| `GET /dashboards/{id}/proposals` | `list_proposals` | `observebase proposals list` |
| `GET /dashboards/{id}/public-links` | `list_public_links` | `observebase dashboards public-links list` |
| `POST /dashboards/{id}/public-links` | `create_public_link` | `observebase dashboards public-links create` |
| `DELETE /dashboards/{id}/public-links/{link_id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase dashboards public-links revoke` |
| `PATCH /dashboards/{id}/public-links/{link_id}` | Planned | `observebase dashboards public-links update` |
| `POST /dashboards/{id}/restore` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase trash restore` |
| `GET /dashboards/{id}/revisions` | Planned | `observebase dashboards revisions` |
| `GET /dashboards/{id}/revisions/{revision_id}` | Planned | `observebase dashboards revisions` |
| `DELETE /dashboards/{id}/star` | `unpin_dashboard` | Planned |
| `PUT /dashboards/{id}/star` | `pin_dashboard` | Planned |
| `POST /dashboards/{id}/suggestions` | Planned | Planned |
| `GET /dashboards/{id}/suggestions/{suggestion_id}` | Planned | Planned |
| `GET /dashboards/{id}/versions` | `list_dashboard_versions` | `observebase dashboards versions` |
| `POST /dashboards/{id}/versions` | `update_dashboard`, `update_panels` | Planned |
| `GET /dashboards/{id}/versions/{version}` | `get_dashboard` | `observebase dashboards show` |
| `GET /dashboards/{id}/versions/{version}/panels/{panel_id}/data` | Planned | Planned |
| `POST /dashboards/{id}/versions/{version}/restore` | `restore_dashboard_version` | `observebase dashboards restore` |
| `GET /dashboards/{id}/versions/{version}/variables/{name}/values` | Planned | Planned |
| `GET /dashboards/{id}/viewers` | `list_dashboard_viewers` | `observebase dashboards viewers` |
| `POST /dashboards/{id}/viewers` | Planned | Planned |
| `GET /dashboards/{id}/views` | `get_dashboard` | `observebase dashboards show` |
| `POST /dashboards/{id}/views` | Planned | Human-only: [Dashboard views](#dashboard-views) |
| `DELETE /datasource-access-requests/{id}` | Human-only: [Access decisions](#access-decisions) | Human-only: [Access decisions](#access-decisions) |
| `POST /datasource-access-requests/{id}/decline` | Human-only: [Access decisions](#access-decisions) | Human-only: [Access decisions](#access-decisions) |
| `POST /datasource-access-requests/{id}/grant` | Human-only: [Access decisions](#access-decisions) | Human-only: [Access decisions](#access-decisions) |
| `GET /datasources` | `list_datasources` | `observebase doctor`, `observebase datasources list` |
| `POST /datasources` | Human-only: [Administration](#administration) | `observebase datasources add` |
| `POST /datasources/test` | Human-only: [Administration](#administration) | `observebase datasources test` |
| `DELETE /datasources/{uid}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase datasources remove` |
| `PATCH /datasources/{uid}` | Human-only: [Administration](#administration) | `observebase datasources edit` |
| `GET /datasources/{uid}/access-requests` | Human-only: [Access decisions](#access-decisions) | Human-only: [Access decisions](#access-decisions) |
| `POST /datasources/{uid}/access-requests` | Human-only: [Access decisions](#access-decisions) | Human-only: [Access decisions](#access-decisions) |
| `GET /datasources/{uid}/config` | Human-only: [Administration](#administration) | `observebase datasources get` |
| `POST /datasources/{uid}/draft-query` | `draft_query` | `observebase logs`, `observebase traces`, `observebase metrics query` |
| `GET /datasources/{uid}/labels` | `list_labels` | `observebase datasources labels` |
| `GET /datasources/{uid}/labels/{name}/values` | `list_label_values` | `observebase datasources label-values` |
| `POST /datasources/{uid}/lint` | `lint_query` | `observebase datasources lint` |
| `POST /datasources/{uid}/log-context` | `log_context` | `observebase logs` |
| `POST /datasources/{uid}/log-facets` | `log_facets` | `observebase logs` |
| `POST /datasources/{uid}/log-patterns` | `log_patterns` | `observebase logs` |
| `POST /datasources/{uid}/log-volume` | Planned | `observebase datasources log-volume` |
| `POST /datasources/{uid}/measure-aggregate` | `measure_aggregate` | `observebase metrics aggregate` |
| `POST /datasources/{uid}/measure-window` | `measure_window` | `observebase metrics measure` |
| `GET /datasources/{uid}/metrics` | `list_metrics` | `observebase datasources metrics` |
| `POST /datasources/{uid}/preview` | Planned | Planned |
| `POST /datasources/{uid}/query` | `query_instant`, `query_range` | `observebase logs`, `observebase traces`, `observebase metrics query` |
| `POST /datasources/{uid}/recheck` | `recheck_datasource` | `observebase datasources recheck` |
| `GET /datasources/{uid}/sample` | `sample_rows` | `observebase datasources sample` |
| `GET /datasources/{uid}/schema` | `get_schema` | `observebase datasources schema` |
| `GET /datasources/{uid}/services` | `list_services` | `observebase datasources services` |
| `GET /datasources/{uid}/tail` | Planned | `observebase logs` |
| `POST /datasources/{uid}/trace-compare` | `compare_traces` | `observebase traces` |
| `POST /datasources/{uid}/trace-error-origins` | `trace_error_origins` | `observebase traces error-origins` |
| `POST /datasources/{uid}/trace-logs` | `logs_for_trace` | `observebase datasources trace-logs` |
| `POST /datasources/{uid}/trace-slow-path` | `trace_slow_path` | `observebase traces slow-path` |
| `POST /datasources/{uid}/trace-stats` | `trace_stats` | `observebase datasources trace-stats` |
| `GET /datasources/{uid}/traces/{trace_id}` | `get_trace` | `observebase traces` |
| `GET /datasources/{uid}/user-groups` (Enterprise only) | Human-only: [Administration](#administration) | Planned |
| `PUT /datasources/{uid}/user-groups` (Enterprise only) | Human-only: [Administration](#administration) | Human-only: [Administration](#administration) |
| `DELETE /drafts/{id}` | Human-only: [Drafts of a query or a custom agent](#drafts-of-a-query-or-a-custom-agent) | `observebase logs`, `observebase traces`, `observebase metrics query`, `observebase agents draft` |
| `GET /drafts/{id}` | `draft_query`, `draft_agent` | `observebase logs`, `observebase traces`, `observebase metrics query`, `observebase agents draft` |
| `GET /folders` | `list_folders` | `observebase folders list` |
| `POST /folders` | `create_folder` | `observebase folders create` |
| `DELETE /folders/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase folders delete` |
| `GET /folders/{id}` | Planned | Planned |
| `PATCH /folders/{id}` | `rename_folder` | `observebase folders rename` |
| `GET /folders/{id}/permissions` | Human-only: [Administration](#administration) | `observebase folders permissions show` |
| `PUT /folders/{id}/permissions` | Human-only: [Administration](#administration) | `observebase folders permissions grant`, `observebase folders permissions revoke`, `observebase folders permissions open`, `observebase folders permissions admins-only` |
| `GET /grafana` | Human-only: [Access decisions](#access-decisions) | Planned |
| `POST /grafana` | Human-only: [Access decisions](#access-decisions) | Human-only: [Access decisions](#access-decisions) |
| `POST /grafana/link` | Human-only: [Access decisions](#access-decisions) | Human-only: [Access decisions](#access-decisions) |
| `GET /grafana/resolve/{uid}` | Human-only: [Access decisions](#access-decisions) | `observebase open` |
| `GET /grafana/syncs` | Human-only: [Access decisions](#access-decisions) | Planned |
| `DELETE /grafana/{id}` | Human-only: [Access decisions](#access-decisions) | Human-only: [Access decisions](#access-decisions) |
| `GET /grafana/{id}` | Human-only: [Access decisions](#access-decisions) | Planned |
| `PATCH /grafana/{id}` | Human-only: [Access decisions](#access-decisions) | Human-only: [Access decisions](#access-decisions) |
| `GET /grafana/{id}/datasources` | Human-only: [Access decisions](#access-decisions) | Planned |
| `GET /grafana/{id}/folders` | Human-only: [Access decisions](#access-decisions) | `observebase grafana import` |
| `POST /grafana/{id}/imports` | Human-only: [Access decisions](#access-decisions) | `observebase grafana import` |
| `GET /grafana/{id}/imports/{sync_id}` | Human-only: [Access decisions](#access-decisions) | `observebase grafana import` |
| `POST /grafana/{id}/imports/{sync_id}/cancel` | Human-only: [Access decisions](#access-decisions) | Planned |
| `POST /grafana/{id}/test` | Human-only: [Access decisions](#access-decisions) | Human-only: [Access decisions](#access-decisions) |
| `GET /grants` | Human-only: [Administration](#administration) | Planned |
| `DELETE /grants/{id}` | Human-only: [Access decisions](#access-decisions) | Human-only: [Access decisions](#access-decisions) |
| `GET /imports` | Planned | Planned |
| `POST /imports` | `import_grafana_dashboard` | `observebase import` |
| `POST /imports/preview` | Planned | `observebase import` |
| `GET /inbox` | `list_inbox` | `observebase inbox` |
| `PUT /inbox/items/{seq}` | `set_inbox_item_done` | Planned |
| `POST /inbox/read` | Planned | Planned |
| `DELETE /install-superusers/{id}` | Human-only: [The whole server](#the-whole-server) | `observebase install-superusers revoke` |
| `PUT /install-superusers/{id}` | Human-only: [The whole server](#the-whole-server) | `observebase install-superusers grant` |
| `GET /install/audit/events` (Enterprise only) | Human-only: [The whole server](#the-whole-server) | `observebase audit search` |
| `GET /install/audit/events/{id}` (Enterprise only) | Human-only: [The whole server](#the-whole-server) | `observebase audit show` |
| `GET /install/users` (Enterprise only) | Human-only: [The whole server](#the-whole-server) | `observebase install-superusers list` |
| `GET /instance` | Planned | `observebase doctor` |
| `GET /invites` | Human-only: [Administration](#administration) | `observebase users invites` |
| `POST /invites` | Human-only: [Administration](#administration) | `observebase users invite` |
| `DELETE /invites/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase users uninvite` |
| `GET /jobs` | Human-only: [Administration](#administration) | Planned |
| `GET /knowledge` | `list_knowledge` | `observebase knowledge list` |
| `POST /knowledge` | Human-only: [Writing to the knowledge base](#writing-to-the-knowledge-base) | Planned |
| `GET /knowledge/proposals` | Planned | `observebase knowledge proposals` |
| `POST /knowledge/proposals` | `suggest_knowledge` | Planned |
| `DELETE /knowledge/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | Planned |
| `GET /knowledge/{id}` | `get_knowledge` | `observebase knowledge show` |
| `PATCH /knowledge/{id}` | Human-only: [Writing to the knowledge base](#writing-to-the-knowledge-base) | Planned |
| `GET /license` (Enterprise only) | Human-only: [The Enterprise license](#the-enterprise-license) | Planned |
| `POST /license` (Enterprise only) | Human-only: [The Enterprise license](#the-enterprise-license) | Human-only: [The Enterprise license](#the-enterprise-license) |
| `GET /license/usage` (Enterprise only) | Human-only: [The Enterprise license](#the-enterprise-license) | Planned |
| `DELETE /mail-server` | Human-only: [Notifications](#notifications) | `observebase mail-server delete` |
| `GET /mail-server` | Human-only: [Notifications](#notifications) | `observebase mail-server show` |
| `PUT /mail-server` | Human-only: [Notifications](#notifications) | `observebase mail-server set` |
| `GET /mcp-sources` | Human-only: [Administration](#administration) | `observebase mcp-sources list` |
| `POST /mcp-sources` | Human-only: [MCP sources](#mcp-sources) | `observebase mcp-sources add` |
| `DELETE /mcp-sources/{uid}` | Human-only: [MCP sources](#mcp-sources) | `observebase mcp-sources remove` |
| `GET /mcp-sources/{uid}` | Human-only: [Administration](#administration) | `observebase mcp-sources list` |
| `PATCH /mcp-sources/{uid}` | Human-only: [MCP sources](#mcp-sources) | `observebase mcp-sources edit` |
| `POST /mcp-sources/{uid}/discover` | Human-only: [MCP sources](#mcp-sources) | `observebase mcp-sources discover` |
| `GET /mcp-sources/{uid}/tools` | Human-only: [Administration](#administration) | `observebase mcp-sources tools` |
| `POST /mcp-sources/{uid}/tools/approve-read-only` | Human-only: [MCP sources](#mcp-sources) | `observebase mcp-sources approve` |
| `POST /mcp-sources/{uid}/tools/{name}/approve` | Human-only: [MCP sources](#mcp-sources) | `observebase mcp-sources approve` |
| `POST /mcp-sources/{uid}/tools/{name}/revoke` | Human-only: [MCP sources](#mcp-sources) | `observebase mcp-sources revoke` |
| `GET /me` | Planned | `observebase login`, `observebase doctor` |
| `GET /me/cli-sessions` | Human-only: [CLI sign-in](#cli-sign-in) | `observebase sessions list` |
| `DELETE /me/cli-sessions/{id}` | Human-only: [CLI sign-in](#cli-sign-in) | `observebase logout` |
| `GET /me/grants` | Planned | Planned |
| `DELETE /me/grants/{id}` | Human-only: [Access decisions](#access-decisions) | Human-only: [Access decisions](#access-decisions) |
| `PATCH /me/grants/{id}` | Human-only: [Access decisions](#access-decisions) | Human-only: [Kept in the browser](#kept-in-the-browser) |
| `DELETE /me/home-dashboard` | `clear_home_dashboard` | Planned |
| `GET /me/home-dashboard` | `get_home_dashboard` | `observebase home-dashboard` |
| `PUT /me/home-dashboard` | `set_home_dashboard` | Planned |
| `PATCH /me/preferences` | Human-only: [Time zone and model choice](#time-zone-and-model-choice) | Human-only: [Time zone and model choice](#time-zone-and-model-choice) |
| `DELETE /me/sessions` | Human-only: [Browser sessions](#browser-sessions) | Human-only: [Browser sessions](#browser-sessions) |
| `GET /me/sessions` | Human-only: [Browser sessions](#browser-sessions) | Human-only: [Browser sessions](#browser-sessions) |
| `DELETE /me/sessions/{id}` | Human-only: [Browser sessions](#browser-sessions) | Human-only: [Browser sessions](#browser-sessions) |
| `GET /me/workspaces` | Planned | `observebase workspaces mine`, `observebase login` |
| `DELETE /messages/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase threads delete` |
| `PATCH /messages/{id}` | `edit_comment` | `observebase threads edit` |
| `DELETE /messages/{id}/reactions/{emoji}` | `unreact` | `observebase react` |
| `PUT /messages/{id}/reactions/{emoji}` | `react` | `observebase react` |
| `GET /model-providers` | Human-only: [Model providers](#model-providers) | `observebase models providers list` |
| `POST /model-providers` | Human-only: [Model providers](#model-providers) | `observebase models providers add` |
| `PUT /model-providers/default-model` | Human-only: [Model providers](#model-providers) | `observebase models default` |
| `POST /model-providers/refresh` | Human-only: [Model providers](#model-providers) | `observebase models providers refresh` |
| `DELETE /model-providers/{id}` | Human-only: [Model providers](#model-providers) | `observebase models providers remove` |
| `PATCH /model-providers/{id}` | Human-only: [Model providers](#model-providers) | `observebase models providers edit` |
| `PUT /model-providers/{id}/hidden-models` | Human-only: [Model providers](#model-providers) | `observebase models providers hide`, `observebase models providers show` |
| `GET /models` | `list_models` | `observebase models` |
| `GET /news` | Planned | Planned |
| `GET /notifications` | Human-only: [Notifications](#notifications) | `observebase notifications list` |
| `POST /notifications/test` | Human-only: [Notifications](#notifications) | `observebase notifications test` |
| `GET /oauth/requests/{id}` | Human-only: [Approving an MCP client](#approving-an-mcp-client) | Human-only: [Approving an MCP client](#approving-an-mcp-client) |
| `POST /oauth/requests/{id}/approve` | Human-only: [Approving an MCP client](#approving-an-mcp-client) | Human-only: [Approving an MCP client](#approving-an-mcp-client) |
| `POST /oauth/requests/{id}/deny` | Human-only: [Approving an MCP client](#approving-an-mcp-client) | Human-only: [Approving an MCP client](#approving-an-mcp-client) |
| `GET /objects/{kind}/card` | `describe` | `observebase describe` |
| `GET /observations` | `list_observations` | `observebase o list` |
| `POST /observations` | `create_observation` | `observebase o new` |
| `DELETE /observations/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase o delete` |
| `GET /observations/{id}` | `get_observation` | `observebase o show` |
| `PATCH /observations/{id}` | `update_observation` | `observebase o edit` |
| `POST /observations/{id}/blocks` | `add_block` | `observebase o add` |
| `POST /observations/{id}/blocks/preview` | Planned | Planned |
| `POST /observations/{id}/dashboard` | `make_dashboard` | `observebase o dashboard` |
| `POST /observations/{id}/edits` | Planned | Planned |
| `GET /observations/{id}/follow-ups` | Planned | Planned |
| `POST /observations/{id}/follow-ups` | Planned | Planned |
| `DELETE /observations/{id}/follow-ups/{follow_up_id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | Planned |
| `PATCH /observations/{id}/follow-ups/{follow_up_id}` | Planned | Planned |
| `GET /observations/{id}/history` | Planned | Planned |
| `POST /observations/{id}/history/restore` | Planned | Planned |
| `PUT /observations/{id}/layout` | `arrange_blocks` | `observebase o arrange` |
| `POST /observations/{id}/move` | `move_observation` | `observebase o move` |
| `POST /observations/{id}/pin` | `pin_observation` | `observebase o pin` |
| `POST /observations/{id}/postmortem-draft` | Planned | Planned |
| `DELETE /observations/{id}/public-links/{link_id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase o rca-links revoke` |
| `PATCH /observations/{id}/public-links/{link_id}` | Planned | `observebase o rca-links update` |
| `GET /observations/{id}/rcas` | `list_rcas` | `observebase o rcas` |
| `POST /observations/{id}/rcas` | `publish_rca` | `observebase o publish` |
| `DELETE /observations/{id}/rcas/{revision}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase o withdraw` |
| `GET /observations/{id}/rcas/{revision}` | `get_rca` | `observebase o rcas` |
| `GET /observations/{id}/rcas/{revision}/public-links` | `list_public_links` | `observebase o rca-links list` |
| `POST /observations/{id}/rcas/{revision}/public-links` | `create_public_link` | `observebase o rca-links create` |
| `POST /observations/{id}/rcas/{revision}/restore` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase trash restore` |
| `POST /observations/{id}/reopen` | `reopen_observation` | `observebase o reopen` |
| `POST /observations/{id}/resolve` | `resolve_observation` | `observebase o resolve` |
| `POST /observations/{id}/restore` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase trash restore` |
| `GET /observations/{id}/suggestions` | Planned | Planned |
| `GET /observations/{id}/timeline` | `get_observation_timeline` | `observebase o timeline` |
| `GET /outbound-domains` | Human-only: [Administration](#administration) | Planned |
| `POST /outbound-domains` | Human-only: [Administration](#administration) | Human-only: [Kept in the browser](#kept-in-the-browser) |
| `DELETE /outbound-domains/{domain}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | Human-only: [Kept in the browser](#kept-in-the-browser) |
| `GET /prompts` | Planned | `observebase run` |
| `POST /prompts` | Planned | Planned |
| `DELETE /prompts/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | Planned |
| `PATCH /prompts/{id}` | Planned | Planned |
| `GET /proposals/{id}` | `get_proposal` | `observebase proposals show` |
| `POST /proposals/{id}/discard` | `discard_proposal` | `observebase proposals discard` |
| `POST /proposals/{id}/merge` | `merge_proposal` | `observebase proposals merge` |
| `GET /proposals/{id}/panels/{panel_id}/data` | Planned | Planned |
| `GET /proposals/{id}/variables/{name}/values` | Planned | Planned |
| `GET /provision` | Human-only: [Administration](#administration) | Planned |
| `GET /provision/applied` | Planned | `observebase dashboards export` |
| `POST /provision/apply` | Planned | `observebase dashboards apply` |
| `POST /provision/run` | Human-only: [Administration](#administration) | Planned |
| `GET /public/{token}` | Human-only: [Public links](#public-links) | Human-only: [Public links](#public-links) |
| `GET /public/{token}/panels/{panel_id}/data` | Human-only: [Public links](#public-links) | Human-only: [Public links](#public-links) |
| `GET /public/{token}/rca` | Human-only: [Public links](#public-links) | Human-only: [Public links](#public-links) |
| `GET /public/{token}/rca/snapshots/{snapshot_id}` | Human-only: [Public links](#public-links) | Human-only: [Public links](#public-links) |
| `GET /public/{token}/variables/{name}/values` | Human-only: [Public links](#public-links) | Human-only: [Public links](#public-links) |
| `GET /repairs` | Planned | Planned |
| `POST /repairs` | Planned | Planned |
| `GET /runs` | `list_runs` | `observebase runs list` |
| `POST /runs` | `start_run` | `observebase`, `observebase investigate`, `observebase run` |
| `GET /runs/{id}` | `get_run` | `observebase status` |
| `PATCH /runs/{id}` | `pin_run`, `unpin_run`, `rename_run` | `observebase runs pin`, `observebase runs unpin`, `observebase runs rename` |
| `GET /runs/{id}/answer` | `get_run`, `describe` | `observebase answer` |
| `POST /runs/{id}/answer/dashboard` | Planned | `observebase answer dashboard` |
| `GET /runs/{id}/answer/panels/{panel_id}/data` | Planned | Planned |
| `POST /runs/{id}/archive` | `archive_run` | `observebase runs archive` |
| `DELETE /runs/{id}/build` | Human-only: [Drafts of a run](#drafts-of-a-run) | Planned |
| `GET /runs/{id}/build` | `get_run_build` | `observebase` |
| `GET /runs/{id}/build/panels/{panel_id}/data` | Planned | Planned |
| `POST /runs/{id}/build/save` | Human-only: [Drafts of a run](#drafts-of-a-run) | Planned |
| `GET /runs/{id}/build/variables/{name}/values` | Planned | Planned |
| `POST /runs/{id}/cancel` | `cancel_run` | `observebase cancel` |
| `POST /runs/{id}/conclude` | `conclude_run` | `observebase conclude` |
| `POST /runs/{id}/continue` | `continue_run` | `observebase continue` |
| `GET /runs/{id}/events` | Planned | `observebase status` |
| `POST /runs/{id}/observation` | `save_run_answer` | `observebase save-answer` |
| `POST /runs/{id}/proposal` | Planned | Planned |
| `POST /runs/{id}/question/answer` | `answer_question` | `observebase answer-question` |
| `POST /runs/{id}/rerun` | `rerun_run` | `observebase rerun` |
| `POST /runs/{id}/resume` | Planned | `observebase resume` |
| `POST /runs/{id}/retry` | `retry_run` | `observebase retry` |
| `POST /runs/{id}/unarchive` | `unarchive_run` | `observebase runs unarchive` |
| `GET /saved-searches` | `list_saved_searches` | `observebase saved-searches list` |
| `POST /saved-searches` | `save_search` | `observebase saved-searches save` |
| `DELETE /saved-searches/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase saved-searches delete` |
| `PATCH /saved-searches/{id}` | `update_saved_search` | `observebase saved-searches update`, `observebase saved-searches rename`, `observebase saved-searches move` |
| `GET /search` | `search_workspace` | `observebase search` |
| `GET /service-accounts` | Human-only: [Administration](#administration) | `observebase service-accounts list` |
| `POST /service-accounts` | Human-only: [Administration](#administration) | Human-only: [Service accounts and their keys](#service-accounts-and-their-keys) |
| `DELETE /service-accounts/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | Human-only: [Service accounts and their keys](#service-accounts-and-their-keys) |
| `GET /service-accounts/{id}` | Human-only: [Administration](#administration) | `observebase service-accounts show` |
| `PATCH /service-accounts/{id}` | Human-only: [Administration](#administration) | Human-only: [Service accounts and their keys](#service-accounts-and-their-keys) |
| `GET /service-accounts/{id}/keys` | Human-only: [Administration](#administration) | Human-only: [Service accounts and their keys](#service-accounts-and-their-keys) |
| `POST /service-accounts/{id}/keys` | Human-only: [Administration](#administration) | Human-only: [Service accounts and their keys](#service-accounts-and-their-keys) |
| `DELETE /service-accounts/{id}/keys/{key_id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | Human-only: [Service accounts and their keys](#service-accounts-and-their-keys) |
| `PATCH /service-accounts/{id}/keys/{key_id}` | Human-only: [Administration](#administration) | Human-only: [Service accounts and their keys](#service-accounts-and-their-keys) |
| `GET /services` | `get_service_map` | `observebase services list` |
| `POST /services` | `save_service` | `observebase services create` |
| `GET /services/map` | `get_service_map` | `observebase services map` |
| `GET /services/owners` | Planned | `observebase services owners` |
| `DELETE /services/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase services delete` |
| `GET /services/{id}` | `get_service_map` | `observebase services get` |
| `PATCH /services/{id}` | `save_service` | `observebase services update` |
| `GET /signals/changed` | Planned | Planned |
| `DELETE /signals/recent` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | Planned |
| `GET /signals/recent` | Planned | Planned |
| `POST /signals/recent` | Planned | Planned |
| `DELETE /signals/recent/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | Planned |
| `GET /signals/services` | Planned | Planned |
| `GET /signals/suggestions` | Planned | Planned |
| `GET /snapshots/{id}` | Planned | Planned |
| `GET /stars` | `list_pinned_dashboards` | `observebase stars` |
| `POST /suggestions/{id}/accept` | Planned | Planned |
| `POST /suggestions/{id}/reject` | Planned | Planned |
| `POST /suggestions/{id}/withdraw` | Planned | Planned |
| `GET /teams` | Human-only: [Administration](#administration) | `observebase user-groups list` |
| `POST /teams` | Human-only: [Administration](#administration) | `observebase user-groups create` |
| `DELETE /teams/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase user-groups delete` |
| `GET /teams/{id}` | Human-only: [Administration](#administration) | `observebase user-groups get` |
| `PATCH /teams/{id}` | Human-only: [Administration](#administration) | `observebase user-groups rename` |
| `DELETE /teams/{id}/members/{user_id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase user-groups remove` |
| `PUT /teams/{id}/members/{user_id}` | Human-only: [Administration](#administration) | `observebase user-groups add` |
| `GET /threads` | `list_threads` | `observebase threads list` |
| `POST /threads` | `open_thread` | `observebase threads open` |
| `GET /threads/mentionable` | `list_mentionable_users` | `observebase threads users` |
| `POST /threads/{id}/apply` | `apply_suggested_change` | `observebase threads apply` |
| `GET /threads/{id}/messages` | `read_thread` | `observebase threads show` |
| `POST /threads/{id}/messages` | `post_message` | `observebase threads reply` |
| `POST /threads/{id}/read` | Planned | Planned |
| `POST /threads/{id}/reopen` | `reopen_thread` | `observebase threads reopen` |
| `POST /threads/{id}/resolve` | `resolve_thread` | `observebase threads resolve` |
| `GET /trash` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase trash list` |
| `DELETE /trash/{kind}/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase trash delete` |
| `GET /users` | Human-only: [Administration](#administration) | `observebase users list` |
| `DELETE /users/{id}` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase users remove` |
| `PATCH /users/{id}` | Human-only: [Administration](#administration) | Human-only: [Kept in the browser](#kept-in-the-browser) |
| `POST /users/{id}/deactivate` | Human-only: [Administration](#administration) | `observebase users deactivate` |
| `DELETE /users/{id}/membership` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | Human-only: [Kept in the browser](#kept-in-the-browser) |
| `POST /users/{id}/reactivate` | Human-only: [Administration](#administration) | `observebase users reactivate` |
| `DELETE /users/{id}/sessions` | Human-only: [Deletes and the trash](#deletes-and-the-trash) | `observebase users sign-out` |
| `GET /webhooks` | Human-only: [Webhooks](#webhooks) | `observebase webhooks list` |
| `POST /webhooks` | Human-only: [Webhooks](#webhooks) | `observebase webhooks add` |
| `DELETE /webhooks/{id}` | Human-only: [Webhooks](#webhooks) | `observebase webhooks delete` |
| `PATCH /webhooks/{id}` | Human-only: [Webhooks](#webhooks) | `observebase webhooks update`, `observebase webhooks enable`, `observebase webhooks disable` |
| `GET /webhooks/{id}/deliveries` | Human-only: [Webhooks](#webhooks) | `observebase webhooks deliveries` |
| `POST /webhooks/{id}/secret` | Human-only: [Webhooks](#webhooks) | `observebase webhooks rotate-secret` |
| `POST /webhooks/{id}/skip` | Human-only: [Webhooks](#webhooks) | `observebase webhooks skip` |
| `POST /webhooks/{id}/test` | Human-only: [Webhooks](#webhooks) | `observebase webhooks test` |
| `PATCH /workspace` | Human-only: [Workspace settings](#workspace-settings) | `observebase workspace rename` |
| `POST /workspace/secret-key/rotate` | Human-only: [Secret key rotation](#secret-key-rotation) | `observebase workspace rotate-secret-key` |
| `GET /workspace/settings` | Human-only: [Workspace settings](#workspace-settings) | `observebase workspace settings` |
| `PATCH /workspace/settings` | Human-only: [Workspace settings](#workspace-settings) | `observebase workspace settings set`, `observebase workspace settings reset` |
| `GET /workspaces` (Enterprise only) | Human-only: [The whole server](#the-whole-server) | `observebase workspaces list` |
| `POST /workspaces` (Enterprise only) | Human-only: [The whole server](#the-whole-server) | `observebase workspaces create` |
| `DELETE /workspaces/{id}` (Enterprise only) | Human-only: [The whole server](#the-whole-server) | `observebase workspaces delete` |
| `PATCH /workspaces/{id}` (Enterprise only) | Human-only: [The whole server](#the-whole-server) | `observebase workspaces rename`, `observebase workspaces suspend`, `observebase workspaces resume` |
| `GET /workspaces/{id}/members` (Enterprise only) | Human-only: [The whole server](#the-whole-server) | `observebase members list` |
| `DELETE /workspaces/{id}/members/{user_id}` (Enterprise only) | Human-only: [The whole server](#the-whole-server) | `observebase members remove` |
| `PUT /workspaces/{id}/members/{user_id}` (Enterprise only) | Human-only: [The whole server](#the-whole-server) | `observebase members set` |

## Tools without an operation

These MCP tools have no API operation of their own.

| Tool | Why |
| --- | --- |
| `call_mcp_tool` | It calls a tool of an outside MCP server for an agent; a person calls that server directly. |
| `check_change` | It tells an agent that writes code what its change touches; a person reads the service map and each service's page. |
| `claim_run` | Only an agent claims a run and works on it, over MCP. |
| `find_existing` | It tells an agent that a dashboard already answers a request before it builds one; a person searches. |
| `find_mcp_tools` | It finds a tool of an outside MCP server for an agent to call. |
| `finish_run` | Only an agent claims a run and works on it, over MCP. |
| `get_run_brief` | Only an agent claims a run and works on it, over MCP. |
| `get_spec_guide` | It is the guide an agent reads before it writes a dashboard; a person reads the docs. |
| `list_mcp_sources` | It lists the outside MCP servers an agent may call; an Admin sees them with `observebase mcp-sources list`. |
| `propose_action` | It asks a user to approve one call of an outside MCP server's tool; a person calls that server directly. |
| `release_run` | Only an agent claims a run and works on it, over MCP. |
| `report_run` | Only an agent claims a run and works on it, over MCP. |
| `show_panel` | It draws a panel inside an MCP client's own window; a person opens the panel. |
| `whats_changed` | Planned. |

## Commands without an operation

These CLI commands ask the API for nothing.

| Command | Why |
| --- | --- |
| `observebase completion bash` | It prints a script for the shell it runs in. |
| `observebase completion fish` | It prints a script for the shell it runs in. |
| `observebase completion zsh` | It prints a script for the shell it runs in. |
| `observebase dashboards sample` | It prints an example dashboard that the CLI holds. |
| `observebase dashboards schema` | It prints the dashboard schema that the CLI holds. |
| `observebase skill install` | It writes the agent guide to the computer it runs on. |
| `observebase version` | It prints the version of the CLI itself. |
