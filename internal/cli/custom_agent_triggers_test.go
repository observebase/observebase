package cli

import "testing"

func TestCustomAgentTriggers(t *testing.T) {
	t.Parallel()
	woke := func(kind string) string {
		return `{"id":"` + id2 + `","trigger_id":"` + id3 + `","trigger_kind":"` + kind + `","fired_at":"` + at1 + `","resolved_at":null,"outcome":"woke","reason":null,"reason_text":null,"summary":"every 5m0s","run_id":"` + id1 + `","hop":1}`
	}
	refused := `{"id":"` + id2 + `","trigger_id":"` + id3 + `","trigger_kind":"rule","fired_at":"` + at1 + `","resolved_at":null,"outcome":"refused","reason":"paused","reason_text":"the agent is paused","summary":"error_rate for checkout above 5 (now 9)","run_id":null,"hop":1}`
	trigger := func(kind, fields, last string) string {
		return `{"id":"` + id3 + `","agent_id":"` + id1 + `","kind":"` + kind + `","state":"active","cooldown_seconds":0,"event":null,"rule":null,"schedule":null,"rule_status":null,"next_due_at":null,"last_woke_at":null,"last_firing":` + last + `,"created_at":"` + at1 + `","updated_at":"` + at1 + `"` + fields + `}`
	}
	schedule := trigger("schedule", `,"schedule":{"interval_seconds":300}`, woke("schedule"))
	nightly := trigger("schedule", `,"schedule":{"cron":"0 2 * * *","time_zone":"Asia/Kolkata"}`, "null")
	rule := `{"id":"` + id3 + `","agent_id":"` + id1 + `","kind":"rule","state":"paused","cooldown_seconds":1800,"event":null,"rule":{"datasource_uid":"prom","signal":"error_rate","service":"checkout","comparison":"above","threshold":5,"hold_seconds":0,"interval_seconds":60},"schedule":null,"rule_status":{"state":"firing","since":null,"value":9,"checked_at":null},"next_due_at":null,"last_woke_at":null,"last_firing":` + refused + `,"created_at":"` + at1 + `","updated_at":"` + at1 + `"}`
	event := `{"id":"` + id3 + `","agent_id":"` + id1 + `","kind":"event","state":"active","cooldown_seconds":1800,"event":{"types":["dashboard.version_created","observation.created"],"dashboard_id":null,"folder_id":null,"observation_id":null},"rule":null,"schedule":null,"rule_status":null,"next_due_at":null,"last_woke_at":null,"last_firing":null,"created_at":"` + at1 + `","updated_at":"` + at1 + `"}`
	backtest := func(fields string) string {
		return `{"kind":"rule","from":"` + at1 + `","to":"` + at1 + `","matching":4,"would_wake":3,"truncated":false,"no_data":false,"series":[],"threshold":5,"estimated_spend_usd":0.6,"upper_bound_spend_usd":4.5` + fields + `}`
	}
	runCases(t, []cliCase{
		{
			name:  "list shows each trigger with its last firing",
			args:  []string{"agents", "triggers", "list", id1},
			calls: []call{{req: "GET custom-agents/" + id1 + "/triggers", reply: `{"triggers":[` + schedule + `,` + nightly + `,` + rule + `,` + event + `]}`}},
			out: tab("ID\tKIND\tSTATE\tWHEN\tLAST FIRING",
				id3+"\tschedule\tactive\tevery 300s\twoke 2026-01-02T03:04Z",
				id3+"\tschedule\tactive\tevery day at 02:00 (Asia/Kolkata)\t-",
				id3+"\trule\tpaused\terror_rate for checkout above 5 (firing)\trefused 2026-01-02T03:04Z: the agent is paused",
				id3+"\tevent\tactive\tdashboard.version_created, observation.created\t-"),
		},
		{name: "list refuses a bad id", args: []string{"agents", "triggers", "list", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{
			name: "create sends a rule",
			args: []string{"agents", "triggers", "create", id1, "--kind", "rule", "--datasource", "prom", "--signal", "error_rate", "--service", "checkout", "--comparison", "above", "--threshold", "5", "--hold", "300", "--cooldown", "600"},
			calls: []call{{
				req:  "POST custom-agents/" + id1 + "/triggers",
				body: `{"cooldown_seconds":600,"kind":"rule","rule":{"comparison":"above","datasource_uid":"prom","hold_seconds":300,"service":"checkout","signal":"error_rate","threshold":5}}`, status: 201, reply: rule,
			}},
			out: id3 + "  paused\n", err: "Added trigger " + id3 + "\n",
		},
		{
			name:  "create sends an event filter",
			args:  []string{"agents", "triggers", "create", id1, "--kind", "event", "--event-type", "dashboard.version_created", "--folder", id2},
			calls: []call{{req: "POST custom-agents/" + id1 + "/triggers", body: `{"event":{"folder_id":"` + id2 + `","types":["dashboard.version_created"]},"kind":"event"}`, status: 201, reply: event}},
			out:   id3 + "  active\n", err: "Added trigger " + id3 + "\n",
		},
		{
			name:  "create sends a schedule",
			args:  []string{"agents", "triggers", "create", id1, "--kind", "schedule", "--interval", "300"},
			calls: []call{{req: "POST custom-agents/" + id1 + "/triggers", body: `{"kind":"schedule","schedule":{"interval_seconds":300}}`, status: 201, reply: schedule}},
			out:   id3 + "  active\n", err: "Added trigger " + id3 + "\n",
		},
		{
			name:  "create sends a cron schedule with its time zone",
			args:  []string{"agents", "triggers", "create", id1, "--kind", "schedule", "--cron", "0 2 * * *", "--time-zone", "Asia/Kolkata"},
			calls: []call{{req: "POST custom-agents/" + id1 + "/triggers", body: `{"kind":"schedule","schedule":{"cron":"0 2 * * *","time_zone":"Asia/Kolkata"}}`, status: 201, reply: nightly}},
			out:   id3 + "  active\n", err: "Added trigger " + id3 + "\n",
		},
		{name: "create needs a kind", args: []string{"agents", "triggers", "create", id1, "--interval", "60"}, code: 2, err: "--kind event, rule or schedule is required\n"},
		{
			name:  "create reports an active trigger a real provider refuses",
			args:  []string{"agents", "triggers", "create", id1, "--kind", "schedule", "--interval", "60", "--state", "active"},
			calls: []call{{req: "POST custom-agents/" + id1 + "/triggers", body: `{"kind":"schedule","schedule":{"interval_seconds":60},"state":"active"}`, status: 422, reply: `{"error":"a new trigger starts paused on a server with a real model provider; create it paused, then a user turns it on with an update (state active)","code":"invalid_trigger"}`}},
			code:  1, err: "a new trigger starts paused on a server with a real model provider; create it paused, then a user turns it on with an update (state active) (invalid_trigger)\n",
		},
		{
			name:  "create reports a refused trigger",
			args:  []string{"agents", "triggers", "create", id1, "--kind", "schedule", "--interval", "60"},
			calls: []call{{req: "POST custom-agents/" + id1 + "/triggers", body: `{"kind":"schedule","schedule":{"interval_seconds":60}}`, status: 422, reply: `{"error":"an agent has at most 20 triggers","code":"trigger_limit"}`}},
			code:  1, err: "an agent has at most 20 triggers (trigger_limit)\n",
		},
		{
			name:  "update sends only what changed",
			args:  []string{"agents", "triggers", "update", id1, id3, "--state", "active", "--cooldown", "0"},
			calls: []call{{req: "PATCH custom-agents/" + id1 + "/triggers/" + id3, body: `{"cooldown_seconds":0,"state":"active"}`, reply: rule}},
			out:   "Updated trigger " + id3 + "\n",
		},
		{
			name:  "update clears an event scope with an empty value",
			args:  []string{"agents", "triggers", "update", id1, id3, "--event-type", "run.failed", "--folder", ""},
			calls: []call{{req: "PATCH custom-agents/" + id1 + "/triggers/" + id3, body: `{"event":{"folder_id":null,"types":["run.failed"]}}`, reply: event}},
			out:   "Updated trigger " + id3 + "\n",
		},
		{name: "update needs a change", args: []string{"agents", "triggers", "update", id1, id3}, code: 2, err: "give at least one thing to change, such as --state, --cooldown or a filter flag\n"},
		{name: "update refuses a bad trigger id", args: []string{"agents", "triggers", "update", id1, "x", "--state", "paused"}, code: 2, err: "\"x\" is not a valid id\n"},
		{
			name:  "backtest prints the count and the spend",
			args:  []string{"agents", "triggers", "backtest", id1, "--kind", "rule", "--datasource", "prom", "--signal", "error_rate", "--service", "checkout", "--comparison", "above", "--threshold", "5"},
			calls: []call{{req: "POST custom-agents/" + id1 + "/triggers/backtest", body: `{"kind":"rule","rule":{"comparison":"above","datasource_uid":"prom","hold_seconds":0,"service":"checkout","signal":"error_rate","threshold":5}}`, reply: backtest("")}},
			out:   "matched 4, would have woken the agent 3 times since 2026-01-02T03:04Z\nestimated model spend: $0.60  upper bound: $4.50\n",
		},
		{
			name:  "backtest without an id tests a draft for an agent that is not saved",
			args:  []string{"agents", "triggers", "backtest", "--kind", "rule", "--agent-datasource", "prom", "--budget", "2", "--datasource", "prom", "--signal", "error_rate", "--service", "checkout", "--comparison", "above", "--threshold", "5"},
			calls: []call{{req: "POST custom-agents/backtest", body: `{"cost_cap_usd":2,"datasource_uids":["prom"],"trigger":{"kind":"rule","rule":{"comparison":"above","datasource_uid":"prom","hold_seconds":0,"service":"checkout","signal":"error_rate","threshold":5}}}`, reply: backtest("")}},
			out:   "matched 4, would have woken the agent 3 times since 2026-01-02T03:04Z\nestimated model spend: $0.60  upper bound: $4.50\n",
		},
		{
			name:  "backtest replays the window it is given",
			args:  []string{"agents", "triggers", "backtest", id1, "--kind", "schedule", "--interval", "60", "--window", "30d"},
			calls: []call{{req: "POST custom-agents/" + id1 + "/triggers/backtest?window_seconds=2592000", body: `{"kind":"schedule","schedule":{"interval_seconds":60}}`, reply: backtest("")}},
			out:   "matched 4, would have woken the agent 3 times since 2026-01-02T03:04Z\nestimated model spend: $0.60  upper bound: $4.50\n",
		},
		{
			name:  "backtest without an id sends the window too",
			args:  []string{"agents", "triggers", "backtest", "--kind", "schedule", "--interval", "60", "--window", "24h"},
			calls: []call{{req: "POST custom-agents/backtest?window_seconds=86400", body: `{"trigger":{"kind":"schedule","schedule":{"interval_seconds":60}}}`, reply: backtest("")}},
			out:   "matched 4, would have woken the agent 3 times since 2026-01-02T03:04Z\nestimated model spend: $0.60  upper bound: $4.50\n",
		},
		{name: "backtest refuses a window it cannot read", args: []string{"agents", "triggers", "backtest", id1, "--kind", "schedule", "--interval", "60", "--window", "a week"}, code: 2, err: "--window must be a duration from 1h to 30d, such as 24h, 7d or 30d\n"},
		{name: "backtest refuses a window past 30 days", args: []string{"agents", "triggers", "backtest", id1, "--kind", "schedule", "--interval", "60", "--window", "100000000d"}, code: 2, err: "--window must be a duration from 1h to 30d, such as 24h, 7d or 30d\n"},
		{name: "backtest refuses a window under an hour", args: []string{"agents", "triggers", "backtest", id1, "--kind", "schedule", "--interval", "60", "--window", "30m"}, code: 2, err: "--window must be a duration from 1h to 30d, such as 24h, 7d or 30d\n"},
		{name: "backtest without an id reports a refusal", args: []string{"agents", "triggers", "backtest", "--kind", "schedule", "--interval", "60"}, calls: []call{{req: "POST custom-agents/backtest", body: `{"trigger":{"kind":"schedule","schedule":{"interval_seconds":60}}}`, status: 403, reply: `{"error":"no","code":"forbidden"}`}}, code: 1, err: "no (forbidden)\n"},
		{name: "backtest without an id needs a kind", args: []string{"agents", "triggers", "backtest", "--interval", "60"}, code: 2, err: "--kind event, rule or schedule is required\n"},
		{
			name:  "backtest says when there is no data",
			args:  []string{"agents", "triggers", "backtest", id1, "--kind", "schedule", "--interval", "60"},
			calls: []call{{req: "POST custom-agents/" + id1 + "/triggers/backtest", body: `{"kind":"schedule","schedule":{"interval_seconds":60}}`, reply: `{"kind":"rule","from":"` + at1 + `","to":"` + at1 + `","matching":0,"would_wake":0,"truncated":true,"no_data":true,"series":[],"threshold":null,"estimated_spend_usd":null,"upper_bound_spend_usd":0}`}},
			out:   "the datasource holds no span metrics for this rule\n",
		},
		{
			name:  "delete deletes it",
			args:  []string{"agents", "triggers", "delete", id1, id3},
			calls: []call{{req: "DELETE custom-agents/" + id1 + "/triggers/" + id3, status: 204}},
			out:   "Deleted trigger " + id3 + "\n",
		},
		{name: "delete --json prints nothing", args: []string{"--json", "agents", "triggers", "delete", id1, id3}, calls: []call{{req: "DELETE custom-agents/" + id1 + "/triggers/" + id3, status: 204}}},
		{name: "delete refuses a bad id", args: []string{"agents", "triggers", "delete", "x", id3}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "delete refuses a bad trigger id", args: []string{"agents", "triggers", "delete", id1, "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{
			name:  "wakes lists newest first with the reason",
			args:  []string{"agents", "wakes", id1, "--trigger", id3, "--limit", "2"},
			calls: []call{{req: "GET custom-agents/" + id1 + "/wakes?limit=2&trigger_id=" + id3, reply: `{"wakes":[` + refused + `,` + woke("rule") + `],"next_cursor":"n"}`}},
			out: tab("ID\tTRIGGER\tWHEN\tOUTCOME\tREASON\tCAUSE",
				id2+"\t"+id3+"\t2026-01-02T03:04Z\trefused\tthe agent is paused\terror_rate for checkout above 5 (now 9)",
				id2+"\t"+id3+"\t2026-01-02T03:04Z\twoke\t-\tevery 5m0s"),
			err: "Showing 2, and more exist. More: --cursor n, or --all for every page.\n",
		},
		{name: "wakes refuses a bad limit", args: []string{"agents", "wakes", id1, "--limit", "101"}, code: 2, err: "--limit must be 1 to 100\n"},
		{name: "wakes refuses a bad trigger id", args: []string{"agents", "wakes", id1, "--trigger", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "list needs a key", bare: true, args: []string{"--server", "{server}", "agents", "triggers", "list", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "create needs a key", bare: true, args: []string{"--server", "{server}", "agents", "triggers", "create", id1, "--kind", "schedule", "--interval", "60"}, code: 1, err: msgSignIn + "\n"},
		{name: "delete needs a key", bare: true, args: []string{"--server", "{server}", "agents", "triggers", "delete", id1, id3}, code: 1, err: msgSignIn + "\n"},
		{name: "wakes needs a key", bare: true, args: []string{"--server", "{server}", "agents", "wakes", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "list reports a refusal", args: []string{"agents", "triggers", "list", id1}, calls: []call{{req: "GET custom-agents/" + id1 + "/triggers", status: 404, reply: `{"error":"no","code":"not_found"}`}}, code: 1, err: "no (not_found)\n"},
		{name: "backtest reports a refusal", args: []string{"agents", "triggers", "backtest", id1, "--kind", "schedule", "--interval", "60"}, calls: []call{{req: "POST custom-agents/" + id1 + "/triggers/backtest", body: `{"kind":"schedule","schedule":{"interval_seconds":60}}`, status: 403, reply: `{"error":"no","code":"forbidden"}`}}, code: 1, err: "no (forbidden)\n"},
		{name: "update reports a refusal", args: []string{"agents", "triggers", "update", id1, id3, "--state", "paused"}, calls: []call{{req: "PATCH custom-agents/" + id1 + "/triggers/" + id3, body: `{"state":"paused"}`, status: 403, reply: `{"error":"no","code":"forbidden"}`}}, code: 1, err: "no (forbidden)\n"},
		{name: "delete reports a refusal", args: []string{"agents", "triggers", "delete", id1, id3}, calls: []call{{req: "DELETE custom-agents/" + id1 + "/triggers/" + id3, status: 403, reply: `{"error":"no","code":"forbidden"}`}}, code: 1, err: "no (forbidden)\n"},
		{name: "wakes reports a refusal", args: []string{"agents", "wakes", id1}, calls: []call{{req: "GET custom-agents/" + id1 + "/wakes?limit=50", status: 404, reply: `{"error":"no","code":"not_found"}`}}, code: 1, err: "no (not_found)\n"},
		{name: "wakes refuses a bad agent id", args: []string{"agents", "wakes", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{
			name:  "create sends every event scope and a rule interval",
			args:  []string{"agents", "triggers", "create", id1, "--kind", "event", "--event-type", "run.failed", "--dashboard", id2, "--observation", id2, "--alert-rule", id2},
			calls: []call{{req: "POST custom-agents/" + id1 + "/triggers", body: `{"event":{"alert_rule_id":"` + id2 + `","dashboard_id":"` + id2 + `","observation_id":"` + id2 + `","types":["run.failed"]},"kind":"event"}`, status: 201, reply: event}},
			out:   id3 + "  active\n", err: "Added trigger " + id3 + "\n",
		},
		{
			name:  "update changes how often a rule is read",
			args:  []string{"agents", "triggers", "update", id1, id3, "--datasource", "prom", "--signal", "error_rate", "--service", "checkout", "--comparison", "above", "--threshold", "5", "--interval", "120"},
			calls: []call{{req: "PATCH custom-agents/" + id1 + "/triggers/" + id3, body: `{"rule":{"comparison":"above","datasource_uid":"prom","hold_seconds":0,"interval_seconds":120,"service":"checkout","signal":"error_rate","threshold":5}}`, reply: rule}},
			out:   "Updated trigger " + id3 + "\n",
		},
		{
			name:  "backtest notes a truncated count and an unknown estimate",
			args:  []string{"agents", "triggers", "backtest", id1, "--kind", "schedule", "--interval", "60"},
			calls: []call{{req: "POST custom-agents/" + id1 + "/triggers/backtest", body: `{"kind":"schedule","schedule":{"interval_seconds":60}}`, reply: `{"kind":"event","from":"` + at1 + `","to":"` + at1 + `","matching":1000,"would_wake":9,"truncated":true,"no_data":false,"series":[],"threshold":null,"estimated_spend_usd":null,"upper_bound_spend_usd":null}`}},
			out:   "matched 1000, would have woken the agent 9 times since 2026-01-02T03:04Z (counted up to the first 1000 events)\nestimated model spend: unknown, the agent has no priced run yet  upper bound: no limit\n",
		},
	})
}
