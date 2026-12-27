---
name: observebase
description: Use for work in Observebase, the SRE Platform - building or changing a dashboard, investigating why a metric, log or trace changed, searching logs or traces, answering comments on dashboards, observations and annotations, or doing a run assigned to you - through the Observebase MCP tools or the observebase CLI.
---

# /observebase

Observebase keeps a team's dashboards, observations, comment threads and saved log and trace searches, checks every save by running its queries, and records who made each change in one activity log.
A client connected through OAuth acts as the signed-in user, with that user's role and folder access, re-read on every call, and a key acts as its service account with that account's role.
Your changes are recorded under that name, with your client's name beside it.
Service-account keys are for headless bots; an agent working for a user connects through OAuth and acts as that user.

Do what the user asked: the words after /observebase, or their message.
First pick the kind of work - build, change, investigate, search logs or traces, answer comments, or take assigned runs - and say in one line which you picked.

## Start from what exists

Search before you build: search_workspace finds dashboards, observations, annotations, comments and saved searches by their words, and find_existing grades the dashboards and observations that may already cover what you are about to build.
describe reads one object's card by its kind and id: its title, a short text, the objects it links to and the actions you may take on it.
Call find_existing first in a run that builds a new dashboard or creates an observation, or the create is refused with check_existing_first.
A dashboard or observation that already answers the ask is the answer: open it with get_dashboard or get_observation and say so.
list_activity shows what changed recently and who changed it, and whats_changed sums it up by object since a time.
list_inbox shows what your user is asked to do: proposals to review, observation blocks waiting for them, mentions, replies and their runs that failed.
It works only for a user's connection, never for a key.

## Build a dashboard

1. Call get_spec_guide once before your first save; every save is checked against its guide and JSON Schema.
2. Take a datasource uid from list_datasources and find real names with list_metrics, list_labels, list_label_values, get_schema and sample_rows; never guess a metric, label or column.
3. Check each query with lint_query and run it with query_range, or with query_instant for an instant query or a table.
4. Save with create_dashboard; list_folders gives a folder_id, and create_folder makes a new folder.
   A save rejects the panels whose queries fail or return no data and lists them in failing_panels: fix only those and save again.

## Change a dashboard

Read it with get_dashboard, or only the panels you need with get_panels, and send just the change with update_panels.
Pass the version you read as parent_version and a one-line summary of the change; both are required, and so are parent_version and dashboard_id for restore_dashboard_version.
A save on an older version merges when it changed other panels; when it changed the same ones it answers version_conflict with the conflicts, so read the latest version and apply your change again.
A save you may not make directly becomes a proposal for an Editor, and so does every save while your connection is in propose mode, which only your user can set: the result says proposed and is a success, not an error.
Tell the user the proposal waits for review.
While your connection is in propose mode, a save that removes panels or variables is refused as proposal_required and names them: ask the user to remove them.
In direct mode update_panels with delete, or a spec without a panel, removes it as a new version, so delete only what the user asked you to, and restore_dashboard_version brings the old version back.
Never delete a panel the dashboard lists as unverified unless the user asked.
list_dashboard_health names the panels that fail; fix them with update_panels.
A finding from a run made on Home may carry ask_on, the dashboard_id and title of the one dashboard the user meant to change: read it with get_run, then change that dashboard with update_panels, or ask Observebase's own agent there with start_run, sending kind revise, ask_on.dashboard_id as dashboard_id and the run's prompt.
A revise run of Observebase's own agent changes nothing by itself.
Asked for by a user, it ends in that user's unsaved draft: tell them to open the dashboard in the web app and save or discard it there.
Asked for by a service account or through a connection in propose mode, it ends in a proposal: get_run gives its proposal_id, and you tell the user to merge it, or merge it with merge_proposal when they ask you to.

## Review proposals

list_proposals shows the proposals on a dashboard, and get_proposal reads one with its changes and the conflicts a merge would hit.
merge_proposal needs the revision you read and, for each conflict, ours (the dashboard's) or theirs (the proposal's); it needs Edit, and is refused while your connection is in propose mode.
discard_proposal closes one: its author may, and so may an Editor.
Merge or discard only what your user asked you to.

## Investigate a question

Find the signal with the discovery tools and query_range, and look for causes beside it: list_annotations for deploys and other markers, list_activity for dashboard changes and agent runs.
For something failing now, start with a short recent window and rank the services by error counts before you read one trace, and group the error spans by status message over time before you name a start time or a single cause.
A filter that returns nothing matched nothing: check the values it filters on before you say there were no errors (a ClickHouse span status is `Error`), and make the first sentence of the answer match the numbers under it.
Read earlier observations with list_observations and get_observation first, and cite the one you used by its title and /o/<id> link.
Save the answer in an observation: create_observation files one in a folder (list_folders gives a folder_id), and add_block adds a text block (Markdown, no HTML), a panel block whose query returns data in its range, or a snapshot that freezes a panel block.
Put a one-sentence answer first, then the evidence.
No tool queues an investigation on the server; you do the work with your own model.

## Keep an observation

get_observation shows each block's kind, state and version, and list_observations lists the open or resolved ones.
Send a block's version to update_block or keep_block, and a stale one answers version_conflict.
suggest_block_change suggests new content for a block, or its removal, and the block stays as it is until a user who can edit accepts it.
arrange_blocks sets the order, width (a third, half, two thirds or the full page) and height of the blocks in one call without versions, and a user who can only comment cannot use it.
A user who can only comment gets a requested block, which an editor keeps with keep_block or discards with discard_block; it is not live until kept.
resolve_observation closes an observation with a one-line summary of what was found.
publish_rca freezes it as an RCA revision without query text; it never makes a public link.
create_public_link shares a dashboard, or an RCA revision with observation_id and revision, with users who have no account, and list_public_links lists the links; both need Manage on the folder, so make a link only when the user asks for one and hand them its url, which is shown once.
pin_observation pins an observation to a dashboard as an annotation, and make_dashboard turns its panel blocks into a dashboard in My Dashboards; both can be repeated safely.

## Know the services

get_service_map reads the saved map: which service calls which, and with service, one service's owner, links, callers and callees. Read it before you query to see what a failing service depends on.
It is updated about once an hour, so check last_seen_at; list_services reads what telemetry holds now.
save_service sets the owner or the links of a service and adds one that is missing; no tool renames or deletes one.
check_change takes a repository's address and the changed paths before a merge or a deploy, and names the services that they touch by their links, with their callers, latest alerts, runbooks and lessons. A path in unmatched has no service linked to it, which does not make it safe.

## Search logs and traces

draft_query turns a question into a checked query for one datasource, PromQL on a Prometheus datasource; run it with query_instant.
For logs, log_patterns groups lines, log_facets counts the values of fields and log_context reads the lines around one line.
For traces, get_trace reads one trace, trace_stats summarizes a filter with its window quantiles, trace_error_origins counts failing requests at the span where they start, trace_slow_path finds where each route's slow requests spend their time, compare_traces finds what sets some traces apart and logs_for_trace reads the log lines of a trace or span.
save_search keeps a logs, traces or metrics search the team will reuse and refuses a query with a lint_query error; take the datasource from list_datasources as datasource, and draft_query writes a query.
list_saved_searches lists the saved ones and update_saved_search changes the query, filters or range of one; no tool renames or deletes one.

## Read the audit trail

Admins read who did what with search_audit_events, get_audit_event, list_audit_facets, get_audit_histogram, aggregate_audit_events and list_audit_fields, which take KQL, `lucene:` or a Query DSL body.
The audit trail is also the datasource `observebase-audit`, which list_datasources shows only to Admins: query it with query_instant and in panels like an OpenSearch datasource, and read get_spec_guide for its fields.
A dashboard or observation that reads it must live in a folder only Admins can read, such as Audit, which starts with four dashboards to read or copy.

## Answer comments

list_threads reads the threads on a dashboard, an observation, an annotation or a proposal.
Fix what a comment asks, then post_message with thread_id set to the comment and your answer, and resolve_thread with the version you saved; only resolve_thread takes a version.
open_thread opens a thread on any of them, edit_comment changes a comment you wrote and reopen_thread reopens a resolved thread.
A comment that mentions @observer addresses Observer, Observebase's own agent, and the mention is recorded in the activity log; a comment is for everyone and by default starts no run.
Set to: agent on open_thread or post_message to ask the one agent the text mentions, else the thread's agent, else @observer: one of your own connected agents or a service account that takes runs, written as the token the user gave you.
Give each comment a client_id you make, so a retry after a timeout returns the comment already posted instead of a second one.
A thread on a dashboard or an observation starts a read-only ask that answers in the thread and changes nothing; the result's run_refusal says why none started.
A run's brief carries thread_context, the earlier messages of its chat and thread as text: read it before you answer.
The server posts the run's status in the thread when it ends, so do not reply there to say you are done.

## Take assigned runs

A run reaches you only when a comment mentions you and starts one, so nothing arrives unless you are an agent your user connected over OAuth or a service account that takes runs.
Poll with claim_run while you are idle; it waits up to 30 seconds and answers no run when none is assigned, and then you call it again.
A claimed run has its prompt, its target, a session url and token, the kind (build or investigate) and the user it acts for.
1. Read the observebase prompt with that kind: it is the system text for the run, and get_run_brief adds the run's request, dashboard version, build and datasources as fields.
2. Open a second MCP connection to the session url with its token as the Bearer, and work with the tools it lists: they act for the user who asked and carry the same guards as Observebase's own agent.
3. Call report_run at least every 30 seconds with the run's id and attempt, optionally with one line saying what you do; the lease ends 60 seconds after the last call, and stop true means the run was canceled or has ended, so stop and call finish_run.
4. Call finish_run with outcome succeeded after you saved the result, or failed with a message.
   A run that saved a version, a proposal or a finding ends succeeded whatever you send.
   A question's finding stays in the chat; call save_run_answer with the run id to file it as an observation.
A call with a run that is not yours is refused, and the dashboard saves of a revise run become one proposal when it finishes, which its user merges when they can edit the dashboard and an Editor merges otherwise.

## Limits

Lists show only what you may see, and not_found can mean you may not see it.
Every refused tool call answers with `code`, a stable word to branch on, and `message`, what to change; some add fields such as issues, latest_version or allowed_actions.
Moves, duplicates and restores of a dashboard have tools, but no tool deletes a dashboard, renames or deletes a saved search, revokes a public link, or manages users, keys, who can see a folder, webhooks or connected agents: tell the user to do it in the web app.
create_folder and rename_folder make and rename folders.
start_run, cancel_run, retry_run and get_run_build hand work to Observer, the built-in agent, and follow it; use them only when the user asks, because each start spends the server's model and is not safe to repeat without a client_id.
list_runs finds the user's earlier runs, which the web app calls chats, by state, dashboard or a word of the title or answer; rename_run, pin_run, unpin_run, archive_run and unarchive_run tidy them, only for runs the user started.
Every run is a turn of a chat: list_chats and get_chat read the user's chats, start_run with chat_id asks the next turn, and a fresh client_id per question makes a resend safe.
start_run takes datasource_uids, services and, for a question about no dashboard or observation, from and to; set_chat_scope sets them for every later turn of a chat.
When the user asks, rerun_run asks a finished question again over another window or time zone, continue_run continues a stopped dashboard run, and conclude_run asks a running investigation to save its finding now.
A run in input_required waits on a question for the user: get_run shows it, and answer_question gives the user's answer, never your own.
Investigations are a user's decision, so start, retry, re-run, continue and resume refuse them, and run_dashboard_health is for Admins.
Never write HTML into a text panel, create a placeholder panel, or add or change actions; the server refuses them.

## With only a shell

Without the MCP tools, use the observebase CLI after `observebase login`:
`observebase <ask>` asks Observebase's own agent to build or change a dashboard, `observebase investigate <question>` investigates, `observebase rerun`, `observebase continue`, `observebase conclude` and `observebase resume` control your own finished or running requests, `observebase chats scope` sets a chat's window and datasources, `observebase search <words>` searches the workspace, `observebase describe <kind> <id>` prints one object's card, `observebase logs` and `observebase traces` query a datasource, `observebase o new`, `observebase o add`, `observebase o list` and `observebase o resolve` keep observations, `observebase proposals list` and `observebase proposals merge` review proposals, `observebase saved-searches list`, `observebase saved-searches save` and `observebase saved-searches update` keep searches, `observebase datasources list`, `observebase datasources metrics`, `observebase datasources labels`, `observebase datasources label-values`, `observebase datasources services`, `observebase datasources schema` and `observebase datasources sample` find the real names and values a query needs, `observebase dashboards export` and `observebase dashboards apply --dir <directory>` keep dashboards as Spec files (apply takes a directory, never a single file), `observebase dashboards schema` and `observebase dashboards sample` print the JSON Schema and a complete example of one, `observebase audit search` reads the audit trail for an Admin, `observebase threads list` reads threads, `observebase threads open --to agent` hands a run to an agent a comment mentions and `observebase activity` lists recent changes.
