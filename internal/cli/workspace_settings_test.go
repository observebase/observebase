package cli

import "testing"

const workspaceSettingsReply = `{"id":"7f1a2b3c-0000-4000-8000-000000000001","slug":"default","name":"Acme","settings":[` +
	`{"key":"activity_retention","value":"4320h","default":"4320h","source":"environment","environment":"OBSERVEBASE_ACTIVITY_RETENTION"},` +
	`{"key":"agent_run_timeout","value":"45m","default":"0","source":"workspace","environment":null},` +
	`{"key":"agent_run_max_cost_usd","value":"0","default":"0","source":"default","environment":null}],` +
	`"limits":{"datasources":50,"agent_runs_per_day":0,"daily_spend_usd":100},"can_change_limits":true}`

func workspaceSettingsTable() string {
	return tab(
		"Name\tAcme",
		"Slug\tdefault",
	) + tab(
		"Setting\tValue\tSource",
		"activity_retention\t4320h\tSet by the server (OBSERVEBASE_ACTIVITY_RETENTION)",
		"agent_run_timeout\t45m\tSet here",
		"agent_run_max_cost_usd\t0\tDefault",
		"limit.datasources\t50\t",
		"limit.agent_runs_per_day\t0\t",
		"limit.daily_spend_usd\t100\t",
	)
}

func TestWorkspaceSettings(t *testing.T) {
	t.Parallel()
	runCases(t, []cliCase{
		{name: "settings shows the name, settings and limits", args: []string{"workspace", "settings"}, calls: []call{{req: "GET workspace/settings", reply: workspaceSettingsReply}}, out: workspaceSettingsTable()},
		{name: "settings --json prints the body", args: []string{"--json", "workspace", "settings"}, calls: []call{{req: "GET workspace/settings", reply: workspaceSettingsReply}}, out: "{reply:0}\n"},
		{
			name:  "set sends settings and limits together",
			args:  []string{"workspace", "settings", "set", "agent_run_timeout", "45m", "limit.datasources", "50"},
			calls: []call{{req: "PATCH workspace/settings", body: `{"limits":{"datasources":50},"settings":{"agent_run_timeout":"45m"}}`, reply: workspaceSettingsReply}},
			out:   "Changed the settings of Acme\n" + workspaceSettingsTable(),
		},
		{
			name:  "reset sends null for a setting and a limit",
			args:  []string{"workspace", "settings", "reset", "agent_run_timeout", "limit.daily_spend_usd"},
			calls: []call{{req: "PATCH workspace/settings", body: `{"limits":{"daily_spend_usd":null},"settings":{"agent_run_timeout":null}}`, reply: workspaceSettingsReply}},
			out:   "Changed the settings of Acme\n" + workspaceSettingsTable(),
		},
		{name: "set needs pairs", args: []string{"workspace", "settings", "set", "agent_run_timeout"}, code: 2, err: "observebase workspace settings set takes pairs of a key and a value\n"},
		{name: "set refuses a limit that is not a number", args: []string{"workspace", "settings", "set", "limit.datasources", "many"}, code: 2, err: "limit.datasources takes a number, not \"many\"\n"},
		{name: "reset needs a key", args: []string{"workspace", "settings", "reset"}, code: 2, err: "observebase workspace settings reset takes one or more keys\n"},
		{
			name:  "set shows the plain reason for an environment setting",
			args:  []string{"workspace", "settings", "set", "activity_retention", "24h"},
			calls: []call{{req: "PATCH workspace/settings", body: `{"settings":{"activity_retention":"24h"}}`, status: 409, reply: `{"error":"activity_retention is set by the server (OBSERVEBASE_ACTIVITY_RETENTION); change it there and restart","code":"set_by_environment"}`}},
			code:  1,
			err:   "activity_retention is set by the server (OBSERVEBASE_ACTIVITY_RETENTION); change it there and restart (set_by_environment)\n",
		},
		{name: "settings needs a key", bare: true, args: []string{"--server", "{server}", "workspace", "settings"}, code: 1, err: msgSignIn + "\n"},
		{name: "rename sends the name", args: []string{"workspace", "rename", "Platform"}, calls: []call{{req: "PATCH workspace", body: `{"name":"Platform"}`, reply: `{"id":"7f1a2b3c-0000-4000-8000-000000000001","slug":"default","name":"Platform","settings":[],"limits":{"datasources":0,"agent_runs_per_day":0,"daily_spend_usd":0},"can_change_limits":true}`}}, out: "Renamed the workspace to Platform\n"},
		{name: "rename takes one name", args: []string{"workspace", "rename"}, code: 2, err: "observebase workspace rename takes the new name\n"},
	})
}
