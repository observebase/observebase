package cli

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

type described struct{ typ, data, line string }

var describedEvents = []described{
	{"annotation.created", `{"title":"Deploy","tags":["a","b"]}`, `added an annotation "Deploy" (a, b)`},
	{"annotation.created", `{}`, `added an annotation`},
	{"annotation.updated", `{"tags":["a"]}`, `edited an annotation (a)`},
	{"annotation.updated", `{}`, `edited an annotation`},
	{"annotation.deleted", `{"title":"D"}`, `deleted an annotation "D"`},
	{"finding.created", `{"title":"F"}`, `saved the finding "F"`},
	{"alert.opened", `{"title":"A"}`, `reported the alert "A"`},
	{"alert.resolved", `{"title":"A"}`, `resolved the alert "A"`},
	{"alert.verdict_given", `{"title":"A"}`, `gave a verdict on the alert "A"`},
	{"alert.recovery_checked", `{"title":"A"}`, `checked the recovery from the alert "A"`},
	{"knowledge.created", `{"version":1}`, `added a knowledge entry`},
	{"knowledge.updated", `{"version":2,"changed":["body"]}`, `changed a knowledge entry`},
	{"knowledge.deleted", `{"version":2}`, `deleted a knowledge entry`},
	{"proposal.merged", `{"subject":"knowledge"}`, `merged a knowledge proposal`},
	{"service.created", `{"title":"cart"}`, `added the service "cart"`},
	{"service.updated", `{"title":"cart","changed":["owner","links"]}`, `changed the owner and links of the service "cart"`},
	{"service.deleted", `{"title":"cart"}`, `deleted the service "cart"`},
	{"saved_search.created", `{"title":"S","kind":"traces"}`, `saved the trace search "S"`},
	{"saved_search.created", `{"title":"S","kind":"metrics"}`, `saved the metrics search "S"`},
	{"saved_search.created", `{"title":"S","kind":"logs"}`, `saved the logs search "S"`},
	{"saved_search.updated", `{"title":"S","changed":["title","query","columns"]}`, `changed the query, columns of the saved search "S"`},
	{"saved_search.updated", `{"title":"S","changed":["title"]}`, `renamed the saved search to "S"`},
	{"saved_search.moved", `{"title":"S"}`, `moved the saved search "S"`},
	{"saved_search.deleted", `{"title":"S"}`, `deleted the saved search "S"`},
	{"dashboard.created", `{"title":"D"}`, `created "D"`},
	{"dashboard.version_created", `{"title":"D","version":3,"replaced_version":2}`, `saved version 3 of "D" from its file, replacing version 2`},
	{"dashboard.version_created", `{"version":3}`, `saved version 3 of a dashboard`},
	{"dashboard.restored", `{"title":"D","restored_from":1,"version":4}`, `restored version 1 of "D" as version 4`},
	{"dashboard.moved", `{"title":"D"}`, `moved "D"`},
	{"dashboard.deleted", `{"title":"D"}`, `deleted "D"`},
	{"folder.created", `{"title":"F"}`, `created the folder "F"`},
	{"folder.renamed", `{"title":"G","from_title":"F"}`, `renamed the folder "F" to "G"`},
	{"home_dashboard.set", `{"dashboard_id":"d"}`, `set the home dashboard`},
	{"home_dashboard.cleared", `{"dashboard_id":"d"}`, `cleared the home dashboard`},
	{"custom_agent.created", `{"name":"A"}`, `created the custom agent "A"`},
	{"custom_agent.updated", `{"name":"A","changed":["instructions","cost_cap_usd"],"version":3}`, `changed the instructions, cost cap usd of the custom agent "A" (version 3)`},
	{"custom_agent.updated", `{"name":"A","changed":["triggers"],"trigger_kind":"rule","trigger_state":"paused"}`, `paused the rule trigger of the custom agent "A"`},
	{"custom_agent.updated", `{"name":"A","changed":["triggers"],"trigger_kind":"event","trigger_state":"active"}`, `turned on the event trigger of the custom agent "A"`},
	{"custom_agent.paused", `{"name":"A"}`, `paused the custom agent "A"`},
	{"custom_agent.resumed", `{"name":"A"}`, `resumed the custom agent "A"`},
	{"observation.created", `{"title":"O"}`, `started the observation "O"`},
	{"observation.updated", `{}`, `edited an observation`},
	{"observation.follow_up_changed", `{"title":"O"}`, `changed a follow-up of the observation "O"`},
	{"observation.moved", `{}`, `moved an observation`},
	{"observation.resolved", `{}`, `resolved an observation`},
	{"observation.reopened", `{}`, `reopened an observation`},
	{"observation.published", `{"title":"O","revision":2}`, `published revision 2 of the observation "O"`},
	{"observation.block_added", `{"block_kind":"panel","state":"requested"}`, `requested a panel block on an observation`},
	{"observation.block_added", `{"block_kind":"text","state":"live"}`, `added a text block to an observation`},
	{"observation.block_updated", `{"block_kind":"text"}`, `changed a text block on an observation`},
	{"observation.block_kept", `{"block_kind":"text"}`, `kept a text block on an observation`},
	{"observation.block_discarded", `{"block_kind":"text"}`, `discarded a text block on an observation`},
	{"observation.block_removed", `{"block_kind":"text"}`, `removed a text block from an observation`},
	{"observation.change_suggested", `{"block_kind":"text","action":"remove"}`, `suggested a change to a text block on an observation`},
	{"observation.change_rejected", `{"block_kind":"text"}`, `rejected a suggested change to a text block on an observation`},
	{"observation.change_withdrawn", `{"block_kind":"panel"}`, `withdrew a suggested change to a panel block on an observation`},
	{"observation.version_restored", `{"block_kind":"text"}`, `restored an earlier version of a text block on an observation`},
	{"observation.version_restored", `{"title":"O"}`, `restored an earlier version of the observation "O"`},
	{"observation.deleted", `{}`, `observation.deleted`},
	{"proposal.opened", `{"title":"P"}`, `opened the proposal "P"`},
	{"proposal.updated", `{"revision":2}`, `updated a proposal (revision 2)`},
	{"proposal.merged", `{"title":"P","version":4}`, `merged the proposal "P" as version 4`},
	{"proposal.merged", `{}`, `merged a proposal, already in the dashboard`},
	{"proposal.discarded", `{"title":"P"}`, `discarded the proposal "P"`},
	{"thread.opened", `{"object":{"kind":"dashboard"}}`, `commented on a dashboard`},
	{"thread.opened", `{"object":{"kind":"annotation"}}`, `commented on an annotation`},
	{"thread.opened", `{"object":{"kind":"observation"}}`, `commented on an observation`},
	{"thread.opened", `{}`, `commented on an object`},
	{"thread.replied", `{}`, `replied to a thread`},
	{"thread.edited", `{}`, `edited a comment`},
	{"thread.deleted", `{}`, `deleted a comment`},
	{"thread.resolved", `{"resolved_by_version":3}`, `resolved a thread (fixed by version 3)`},
	{"thread.resolved", `{}`, `resolved a thread`},
	{"thread.reopened", `{}`, `reopened a thread`},
	{"thread.mentioned", `{"mentioned":{"kind":"agent"}}`, `mentioned @observer`},
	{"thread.mentioned", `{"mentioned":{"kind":"user","name":""}}`, `mentioned someone`},
	{"thread.mentioned", `{"mentioned":{"kind":"user","name":"Bo"}}`, `mentioned Bo`},
	{"run.queued", `{}`, `run queued`},
	{"run.started", `{}`, `run started`},
	{"run.succeeded", `{"result_version":5}`, `run succeeded (saved version 5)`},
	{"run.succeeded", `{}`, `run succeeded`},
	{"run.failed", `{"failure_code":"timeout"}`, `run failed (timeout)`},
	{"run.failed", `{}`, `run failed`},
	{"run.canceled", `{}`, `run canceled`},
	{"run.canceling", `{}`, `run canceling`},
	{"run.released", `{}`, `run released back to the queue`},
	{"run.input_requested", `{}`, `run waiting for an answer to its agent's question`},
	{"run.kept", `{"result_version":2}`, `kept the build of a stopped run as version 2`},
	{"run.kept", `{}`, `kept the build of a stopped run`},
	{"user.role_changed", `{"name":"Bo","from_role":"viewer","to_role":"editor","source":"oidc"}`, `had the role of Bo changed from viewer to editor by the sign-in policy (oidc)`},
	{"user.role_changed", `{"name":"Bo","from_role":"editor","to_role":"viewer","manual":false}`, `cleared the role override of Bo; the role is now viewer (was editor)`},
	{"user.role_changed", `{"name":"Bo","from_role":"viewer","to_role":"editor","manual":true}`, `changed the role of Bo from viewer to editor`},
	{"user.signed_out_everywhere", `{"name":"Bo","sessions":2,"grants":1}`, `signed Bo out everywhere (2 sessions, 1 connected agents)`},
	{"service_account.created", `{"name":"ci","role":"editor"}`, `created the service account "ci" (editor)`},
	{"service_account.updated", `{"role":{"from":"viewer","to":"editor"},"takes_runs":{"from":false,"to":true},"takes_a2a_tasks":{"from":false,"to":true}}`, `changed a service account: role viewer to editor, takes runs false to true, takes a2a tasks false to true`},
	{"service_account.updated", `{"name":"ci2","renamed":{"from":"ci","to":"ci2"},"description_changed":true}`, `changed the service account "ci2": renamed ci to ci2, description`},
	{"service_account.key_updated", `{"name":"ci","key_name":"k2","renamed":{"from":"k","to":"k2"},"expiry":{"from":null,"to":"2027-01-02T03:04:05Z"}}`, `changed the key "k2" of the service account "ci": renamed k to k2, expiry never to 2027-01-02T03:04:05Z`},
	{"service_account.deleted", `{"name":"ci"}`, `deleted the service account "ci"`},
	{"service_account.key_created", `{"name":"ci","key_name":"k"}`, `created the key "k" for the service account "ci"`},
	{"service_account.key_revoked", `{"name":"ci","key_name":"k"}`, `revoked the key "k" of the service account "ci"`},
	{"user.invited", `{"email":"a@b.c","role":"viewer"}`, `invited a@b.c as viewer`},
	{"user.invite_updated", `{"email":"a@b.c","role":{"from":"viewer","to":"admin"}}`, `changed the invite of a@b.c: role viewer to admin`},
	{"user.invite_withdrawn", `{"email":"a@b.c"}`, `withdrew the invite of a@b.c`},
	{"user.identity_changed", `{"name":"Kim","changed":["user_id","email"]}`, `changed the user id, email of Kim to what the identity provider says`},
	{"user.provisioned", `{"name":"Kim"}`, `added Kim from the identity provider`},
	{"user.deactivated", `{"name":"Bo","sessions":1,"grants":0}`, `deactivated Bo (1 sessions, 0 connected agents)`},
	{"user.reactivated", `{"name":"Bo"}`, `reactivated Bo`},
	{"user.removed", `{"name":"Bo"}`, `removed Bo`},
	{"public_link.created", `{"title":"D"}`, `created a public link to the dashboard "D"`},
	{"public_link.updated", `{"title":"D"}`, `changed the expiry of a public link to the dashboard "D"`},
	{"public_link.revoked", `{"object":{"kind":"observation"}}`, `revoked a public link to a RCA`},
	{"access_request.opened", `{"title":"D"}`, `asked for comment access to the dashboard "D"`},
	{"access_request.granted", `{"object":{"kind":"observation"},"title":"O","requested_by":{"name":"Bo"}}`, `granted comment access to the observation "O" asked for by Bo`},
	{"access_request.granted", `{}`, `granted comment access to a dashboard asked for by someone`},
	{"datasource_access.requested", `{"uid":"prom"}`, `asked Admins for read access to the datasource prom`},
	{"datasource_access.granted", `{"name":"Prom","requested_by":{"name":"Bo"}}`, `granted read access to the datasource "Prom" asked for by Bo; everyone can read it now`},
	{"datasource_access.declined", `{}`, `declined read access to a datasource asked for by someone`},
	{"datasource_access.canceled", `{"name":"prom"}`, `canceled their request for read access to the datasource "prom"`},
	{"webhook.created", `{"name":"W","host":"h"}`, `created the webhook "W" to h`},
	{"webhook.updated", `{"name":"W","changes":{"enabled":{"from":true,"to":false},"event_types":{"from":["a"],"to":["a","b"]}}}`, `changed the webhook "W": enabled true to false, event types 1 to 2`},
	{"webhook.secret_rotated", `{"name":"W"}`, `rotated the secret of the webhook "W"`},
	{"webhook.deleted", `{"name":"W"}`, `deleted the webhook "W"`},
	{"mcp_client.connected", `{"client":"Claude","user_name":"Bo"}`, `connected the agent "Claude" for Bo`},
	{"mcp_client.disconnected", `{"client":"Claude","user_name":"Bo","reason":"revoked"}`, `disconnected the agent "Claude" of Bo (revoked)`},
	{"outbound_domain.added", `{"domain":"x.com"}`, `allowed the outbound domain x.com`},
	{"outbound_domain.removed", `{"domain":"x.com"}`, `removed the outbound domain x.com`},
	{"grafana_connection.created", `{"name":"G","host":"g"}`, `connected Grafana g as the connection "G"`},
	{"grafana_connection.updated", `{"name":"G","token_changed":true,"url_changed":true}`, `changed the Grafana connection "G" (token replaced)`},
	{"grafana_connection.updated", `{"name":"G"}`, `changed the Grafana connection "G"`},
	{"grafana_connection.deleted", `{"name":"G"}`, `removed the Grafana connection "G"`},
	{"datasource.created", `{"name":"P","host":"h"}`, `added the datasource "P" at h`},
	{"datasource.updated", `{"name":"P","changes":{"name":"P2"},"credentials_changed":true,"address_changed":true,"settings_changed":true}`, `changed the datasource "P": name P2 (credentials replaced, address changed, settings changed)`},
	{"datasource.audience_changed", `{"name":"P","from":"admins","to":"everyone"}`, `changed the audience of the datasource "P" from admins to everyone`},
	{"datasource.deleted", `{"name":"P"}`, `deleted the datasource "P"`},
}

func activityEventJSON(seq int, typ, data string) string {
	return `{"seq":` + strconv.Itoa(seq) + `,"type":"` + typ + `","actor":{"label":"Ada"},"data":` + data + `,"created_at":"` + at1 + `"}`
}

func TestActivity(t *testing.T) {
	t.Parallel()
	events := make([]string, len(describedEvents))
	var lines strings.Builder
	for i, d := range describedEvents {
		events[len(events)-1-i] = activityEventJSON(i+1, d.typ, d.data)
		lines.WriteString("2026-01-02T03:04:05Z  Ada  " + d.line + "\n")
	}
	page := func(next string, events ...string) string {
		return `{"activity":[` + strings.Join(events, ",") + `],"next_cursor":` + next + `}`
	}
	one := activityEventJSON(7, "run.queued", `{}`)
	two := activityEventJSON(8, "run.started", `{}`)
	since := "2026-01-01T00:00:00Z"
	esc := func(s string) string { return strings.ReplaceAll(s, ":", "%3A") }
	runCases(t, []cliCase{
		{
			name:  "activity describes every kind of event, oldest first",
			args:  []string{"activity", "--limit", "100", "--all"},
			calls: []call{{req: "GET activity?limit=100", reply: page(`"n"`, events[:50]...)}, {req: "GET activity?cursor=n&limit=100", reply: page("null", events[50:]...)}},
			out:   lines.String(),
		},
		{
			name:  "activity sends its filters and points to the next page",
			args:  []string{"activity", "--dashboard", id1, "--folder", id2, "--observation", id3, "--actor", id4, "--type", "run.failed,run.canceled", "--since", since, "--until", at1, "--cursor", "c"},
			calls: []call{{req: "GET activity?actor_id=" + id4 + "&cursor=c&dashboard_id=" + id1 + "&folder_id=" + id2 + "&limit=20&observation_id=" + id3 + "&since=" + esc(since) + "&type=run.failed&type=run.canceled&until=" + esc(at1), reply: page(`"n"`, one)}},
			out:   "2026-01-02T03:04:05Z  Ada  run queued\n",
			err:   "Showing 1, and more exist. More: --cursor n, or --all for every page.\n",
		},
		{name: "activity --json prints the page", args: []string{"activity", "--json"}, calls: []call{{req: "GET activity?limit=20", reply: page("null", one)}}, out: "{reply:0}\n"},
		{name: "activity says when there is none", args: []string{"activity"}, calls: []call{{req: "GET activity?limit=20", reply: page("null")}}, err: "No activity yet\n"},
		{name: "activity -q says nothing when there is none", args: []string{"-q", "activity"}, calls: []call{{req: "GET activity?limit=20", reply: page("null")}}},
		{name: "activity prints an unreadable time as sent", args: []string{"activity"}, calls: []call{{req: "GET activity?limit=20", reply: `{"activity":[{"seq":1,"type":"run.queued","actor":{"label":"Ada"},"data":{},"created_at":"soon"}],"next_cursor":null}`, loose: true}}, out: "soon  Ada  run queued\n"},
		{name: "activity reports an unreadable event", args: []string{"activity"}, calls: []call{{req: "GET activity?limit=20", reply: `{"activity":[{"seq":"x"}]}`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "activity reports an unreadable page", args: []string{"activity"}, calls: []call{{req: "GET activity?limit=20", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "activity reports an unreadable cursor", args: []string{"activity"}, calls: []call{{req: "GET activity?limit=20", reply: `{"activity":[],"next_cursor":5}`, loose: true}}, err: "No activity yet\n"},
		{name: "activity reports an unreadable cursor after events", args: []string{"activity"}, calls: []call{{req: "GET activity?limit=20", reply: `{"activity":[` + one + `],"next_cursor":5}`, loose: true}}, code: 1, out: "2026-01-02T03:04:05Z  Ada  run queued\n", err: "the server sent a next_cursor the CLI cannot read; check that the CLI and the server versions match\n"},
		{name: "activity refuses a bad limit", args: []string{"activity", "--limit", "101"}, code: 2, err: "--limit must be 1 to 100\n"},
		{name: "activity refuses --follow with --all", args: []string{"activity", "--follow", "--all"}, code: 2, err: "--follow prints the newest events and then new ones, so it cannot be combined with --all or --cursor\n"},
		{name: "activity refuses a bad id", args: []string{"activity", "--actor", "a"}, code: 2, err: "\"a\" is not a valid id\n"},
		{name: "activity refuses a bad time", args: []string{"activity", "--since", "yesterday"}, code: 2, err: "--since \"yesterday\" is not a duration such as 24h or an RFC 3339 time such as 2026-11-01T10:00:00Z\n"},
		{name: "activity refuses arguments", args: []string{"activity", "x"}, code: 2, err: "unexpected argument \"x\" for observebase activity\n"},
		{name: "activity needs a key", bare: true, args: []string{"--server", "{server}", "activity"}, code: 1, err: msgSignIn + "\n"},
		{
			name: "activity --follow reconnects from the last event until the stream keeps failing",
			args: []string{"activity", "--follow", "--type", "run.queued", "--since", since},
			calls: []call{
				{req: "GET activity?limit=20&since=" + esc(since) + "&type=run.queued", reply: page("null", one)},
				{req: "GET activity/stream?since=" + esc(since) + "&type=run.queued", sent: map[string]string{"Last-Event-ID": "7", "Accept": "text/event-stream"}, reply: ": hello\n\nretry: 1\n\nevent: activity\nid: 8\ndata: " + two + "\n\nevent: reset\ndata: {}\n\nevent: other\nunknown: x\ndata: {}\n\n"},
				{req: "GET activity/stream?since=" + esc(since) + "&type=run.queued", sent: map[string]string{"Last-Event-ID": "8"}, status: 503, reply: `{"error":"busy","code":"unavailable"}`},
				{req: "GET activity/stream?since=" + esc(since) + "&type=run.queued", sent: map[string]string{"Last-Event-ID": "8"}, reply: ": nothing\n\n"},
				{req: "GET activity/stream?since=" + esc(since) + "&type=run.queued", status: 429, reply: `{"error":"too many streams","code":"too_many_streams"}`},
			},
			code: 1,
			out:  "2026-01-02T03:04:05Z  Ada  run queued\n2026-01-02T03:04:05Z  Ada  run started\n",
			err:  "Some activity may have been missed.\ntoo many streams (too_many_streams)\n",
		},
		{
			name: "activity --follow --json prints each event and stops at an unreadable one",
			args: []string{"activity", "--follow", "--json"},
			calls: []call{
				{req: "GET activity?limit=20", reply: page("null")},
				{req: "GET activity/stream", sent: map[string]string{"Last-Event-ID": "0"}, reply: "event: activity\ndata: " + one + "\n\nevent: activity\ndata: {\"seq\":\"x\"}\n\n"},
			},
			code: 1,
			out:  one + "\n",
			err:  `{"error":"the server sent a response the CLI cannot read; check that the CLI and the server versions match","code":"failed"}` + "\n",
		},
		{
			name:  "activity --follow stops at a refused stream",
			args:  []string{"activity", "--follow"},
			calls: []call{{req: "GET activity?limit=20", reply: page("null")}, {req: "GET activity/stream", status: 403, reply: `{"error":"no","code":"forbidden"}`}},
			code:  1,
			err:   "no (forbidden)\n",
		},
	})
}

func TestParseTimeFlag(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, c := range []struct{ raw, want, err string }{
		{"", "", ""},
		{" 24h ", "2026-01-01T03:04:05Z", ""},
		{at1, at1, ""},
		{"-1h", "", `--since "-1h" is not a duration such as 24h or an RFC 3339 time such as 2026-11-01T10:00:00Z`},
	} {
		got, err := parseTimeFlag("--since", c.raw, now)
		if got != c.want || errText(err) != c.err {
			t.Errorf("parseTimeFlag(%q) = %q, %v; want %q, %q", c.raw, got, err, c.want, c.err)
		}
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
