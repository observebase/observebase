package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCustomAgents(t *testing.T) {
	t.Parallel()
	agent := func(fields string) string {
		return `{"id":"` + id1 + `","name":"Checkout","state":"active","owner":{"kind":"service_account","id":"` + id2 + `","name":"bot"},"instructions":"Watch it","datasource_uids":["loki"],"folder_ids":[],"tools":["query_range"],"model":null,"effort":null,"cost_cap_usd":1.5,"monthly_cap_usd":40,"spent_this_month_usd":12.4,"state_changed_at":"` + at1 + `","observation_id":"` + id2 + `","updated_at":"` + at1 + `"` + fields + `}`
	}
	post := func(verb string) call {
		return call{req: "POST custom-agents/" + id1 + "/" + verb, body: `{}`, reply: agent("")}
	}
	file := filepath.Join(t.TempDir(), "instructions.md")
	if err := os.WriteFile(file, []byte("  Watch checkout\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	triggersFile := filepath.Join(t.TempDir(), "triggers.json")
	if err := os.WriteFile(triggersFile, []byte(`[{"kind":"schedule","schedule":{"interval_seconds":300}}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	bareFile := filepath.Join(t.TempDir(), "bare.json")
	if err := os.WriteFile(bareFile, []byte(`{"number":1,"name":"Checkout","instructions":"Watch.","datasource_uids":["prom"],"folder_ids":[],"tools":[],"triggers":[],"cost_cap_usd":1,"monthly_cap_usd":50,"acts_as":{"kind":"user","id":"u","name":"Ed"},"writes_to":{"observation_title":"Checkout"},"changed":[],"left_out":[],"build_new":false,"run_id":"r1","tell_user_ids":[],"tell_team_ids":[],"model":null,"effort":null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	noDraftFile := filepath.Join(t.TempDir(), "nodraft.json")
	if err := os.WriteFile(noDraftFile, []byte(`{"draft":null,"existing":[{"id":"x","name":"Checkout","state":"active","trigger_kind":"rule"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	notJSON := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(notJSON, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	badTriggersFile := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badTriggersFile, []byte(`{"kind":"schedule"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	previousFile := filepath.Join(t.TempDir(), "previous.json")
	if err := os.WriteFile(previousFile, []byte(`{"draft":{"number":1,"name":"Checkout","instructions":"Watch.","datasource_uids":["prom"],"folder_ids":[],"tools":[],"triggers":[],"cost_cap_usd":1,"monthly_cap_usd":50,"acts_as":{"kind":"user","id":"u","name":"Ed"},"writes_to":{"observation_title":"Checkout"},"changed":[],"left_out":[],"build_new":false,"run_id":"r1","tell_user_ids":[],"tell_team_ids":[],"model":null,"effort":null},"existing":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runCases(t, []cliCase{
		{
			name: "list prints every agent with its kind, owner, last run and month cost",
			args: []string{"agents", "list", "--q", "check", "--kind", "custom", "--owner", id2, "--state", "active", "--limit", "2"},
			calls: []call{{req: "GET agents?kind=custom&limit=2&owner=" + id2 + "&q=check&state=active", reply: `{"observebase_agent":{},"agents":[` +
				`{"id":"` + id1 + `","kind":"custom","name":"Checkout","state":"active","owner":{"kind":"user","id":"` + id2 + `","name":"bot"},"last_run":{"id":"` + id2 + `","state":"succeeded","created_at":"` + at1 + `"},"month_cost_usd":1.5,"month_unpriced_runs":0},` +
				`{"id":"` + id2 + `","kind":"mcp","name":"Claude","state":"active","owner":null,"last_run":null,"month_cost_usd":null,"month_unpriced_runs":2}` +
				`],"next_cursor":"n","total_count":3}`}},
			out: tab("ID\tKIND\tNAME\tOWNER\tSTATE\tLAST RUN\tMONTH COST",
				id1+"\tcustom\tCheckout\tbot\tactive\tsucceeded 2026-01-02T03:04Z\t$1.50",
				id2+"\tmcp\tClaude\t-\tactive\t-\tunknown (2 without a cost)"),
			err: "Page 1 of 2 (3 total). Next: --page 2.\n",
		},
		{name: "list refuses an unknown kind", args: []string{"agents", "list", "--kind", "robot"}, code: 2, err: "--kind must be builtin, custom, mcp, service_account or a2a, not \"robot\"\n"},
		{name: "list refuses an owner that is not an id", args: []string{"agents", "list", "--owner", "bob"}, code: 2, err: "\"bob\" is not a valid id\n"},
		{name: "list refuses an unknown state", args: []string{"agents", "list", "--state", "x"}, code: 2, err: "--state must be active, paused, paused_budget, paused_admin, stopped_lost_access or unreachable, not \"x\"\n"},
		{name: "list refuses a bad limit", args: []string{"agents", "list", "--limit", "101"}, code: 2, err: "--limit must be 1 to 100\n"},
		{name: "list needs a key", bare: true, args: []string{"--server", "{server}", "agents", "list"}, code: 1, err: msgSignIn + "\n"},
		{
			name:  "get shows the agent and its runs",
			args:  []string{"agents", "get", id1},
			calls: []call{{req: "GET custom-agents/" + id1, reply: agent(`,"runs":[{"id":"` + id2 + `","state":"failed","created_at":"` + at1 + `","failure_code":"custom_agent_refused"}]`)}},
			out: id1 + "  Checkout  active\nowner: bot\ninstructions: Watch it\ndatasources: loki\nfolders: everything the owner can read\ntools: query_range\nmodel: -  effort: -  budget per run: $1.50  budget per month: $40.00  spent this month: $12.40\nobservation: " + id2 + "\n" +
				tab("RUN\tSTATE\tSTARTED\tFAILURE", id2+"\tfailed\t2026-01-02T03:04Z\tcustom_agent_refused"),
		},
		{
			name:  "get names why an agent reads as paused",
			args:  []string{"agents", "get", id1},
			calls: []call{{req: "GET custom-agents/" + id1, reply: agent(`,"state_reason":"builtin_agent_off"`)}},
			out:   id1 + "  Checkout  active (builtin_agent_off)\nowner: bot\ninstructions: Watch it\ndatasources: loki\nfolders: everything the owner can read\ntools: query_range\nmodel: -  effort: -  budget per run: $1.50  budget per month: $40.00  spent this month: $12.40\nobservation: " + id2 + "\n",
		},
		{
			name:  "get prints only the summary to someone who may not read the agent's detail",
			args:  []string{"agents", "get", id1},
			calls: []call{{req: "GET custom-agents/" + id1, reply: `{"id":"` + id1 + `","name":"Checkout","state":"active","state_reason":null,"owner":{"kind":"user","id":"` + id2 + `","name":"bot"},"allowed_actions":[],"may_ask":true,"updated_at":"` + at1 + `"}`, loose: true}},
			out:   id1 + "  Checkout  active\nowner: bot\n",
		},
		{
			name:  "get says that an agent without tools still has the ones every run has",
			args:  []string{"agents", "get", id1},
			calls: []call{{req: "GET custom-agents/" + id1, reply: strings.Replace(agent(""), `"tools":["query_range"]`, `"tools":[]`, 1)}},
			out:   id1 + "  Checkout  active\nowner: bot\ninstructions: Watch it\ndatasources: loki\nfolders: everything the owner can read\ntools: none besides save_answer, note_hypotheses, list_more_tools, react, unreact and whats_changed\nmodel: -  effort: -  budget per run: $1.50  budget per month: $40.00  spent this month: $12.40\nobservation: " + id2 + "\n",
		},
		{name: "get refuses a bad id", args: []string{"agents", "get", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "get reports a missing agent", args: []string{"agents", "get", id1}, calls: []call{{req: "GET custom-agents/" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "create saves an agent",
			args:  []string{"agents", "create", "--name", "Checkout", "--instructions", "Watch it", "--datasource", "loki", "--tool", "query_range", "--tool", "list_dashboards", "--budget", "2", "--monthly-budget", "30"},
			calls: []call{{req: "POST custom-agents", body: `{"name":"Checkout","instructions":"Watch it","datasource_uids":["loki"],"tools":["query_range","list_dashboards"],"cost_cap_usd":2,"monthly_cap_usd":30}`, status: 201, reply: agent("")}},
			out:   "Checkout\n",
			err:   "Custom agent " + id1 + "\n",
		},
		{
			name:  "create tells a user group with --tell-user-group",
			args:  []string{"agents", "create", "--name", "Checkout", "--instructions", "Watch it", "--tell-user-group", id2},
			calls: []call{{req: "POST custom-agents", body: `{"name":"Checkout","instructions":"Watch it","tell_team_ids":["` + id2 + `"]}`, status: 201, reply: agent("")}},
			out:   "Checkout\n",
			err:   "Custom agent " + id1 + "\n",
		},
		{
			name:  "create tells a user group with --tell-team",
			args:  []string{"agents", "create", "--name", "Checkout", "--instructions", "Watch it", "--tell-team", id2},
			calls: []call{{req: "POST custom-agents", body: `{"name":"Checkout","instructions":"Watch it","tell_team_ids":["` + id2 + `"]}`, status: 201, reply: agent("")}},
			out:   "Checkout\n",
			err:   "Custom agent " + id1 + "\n",
		},
		{
			name:  "create reads the instructions from a file",
			args:  []string{"agents", "create", "--name", "Checkout", "--instructions-file", file},
			calls: []call{{req: "POST custom-agents", body: `{"name":"Checkout","instructions":"Watch checkout"}`, status: 201, reply: agent("")}},
			out:   "Checkout\n",
			err:   "Custom agent " + id1 + "\n",
		},
		{
			name:  "create reads the instructions from standard input",
			args:  []string{"agents", "create", "--name", "Checkout", "--instructions-file", "-", "--effort", "high", "--tell-user", id2},
			stdin: "  Watch checkout\n",
			calls: []call{{req: "POST custom-agents", body: `{"name":"Checkout","instructions":"Watch checkout","effort":"high","tell_user_ids":["` + id2 + `"]}`, status: 201, reply: agent("")}},
			out:   "Checkout\n",
			err:   "Custom agent " + id1 + "\n",
		},
		{name: "create refuses instructions that are too long", args: []string{"agents", "create", "--name", "n", "--instructions-file", "-"}, stdin: strings.Repeat("x", maxInstructionBytes+1), code: 2, err: fmt.Sprintf("cannot read the instructions: more than %d bytes\n", maxInstructionBytes)},
		{
			name:  "create saves the agent with its triggers in one call",
			args:  []string{"agents", "create", "--name", "Checkout", "--instructions", "Watch it", "--triggers-file", triggersFile},
			calls: []call{{req: "POST custom-agents", body: `{"name":"Checkout","instructions":"Watch it","triggers":[{"kind":"schedule","schedule":{"interval_seconds":300}}]}`, status: 201, reply: agent("")}},
			out:   "Checkout\n",
			err:   "Custom agent " + id1 + "\n",
		},
		{
			name:  "create records that a draft was built although an agent already watched the rule",
			args:  []string{"agents", "create", "--name", "Checkout", "--instructions", "Watch it", "--build-new"},
			calls: []call{{req: "POST custom-agents", body: `{"build_new":true,"instructions":"Watch it","name":"Checkout"}`, status: 201, reply: agent("")}},
			out:   "Checkout\n",
			err:   "Custom agent " + id1 + "\n",
		},
		{name: "create refuses a missing triggers file", args: []string{"agents", "create", "--name", "n", "--instructions", "x", "--triggers-file", triggersFile + ".none"}, code: 2, err: "cannot read " + triggersFile + ".none: open " + triggersFile + ".none: no such file or directory\n"},
		{name: "create refuses a triggers file that is not a list", args: []string{"agents", "create", "--name", "n", "--instructions", "x", "--triggers-file", badTriggersFile}, code: 2, err: "--triggers-file must hold a JSON list of trigger bodies: json: cannot unmarshal object into Go value of type []map[string]interface {}\n"},
		{
			name:  "draft prints the draft and saves nothing",
			args:  []string{"agents", "draft", "tell me when checkout errors pass 2%"},
			calls: []call{{req: "POST custom-agents/draft", body: `{"request":"tell me when checkout errors pass 2%"}`, draft: `{"draft":{"number":1,"name":"Checkout errors","instructions":"Watch checkout.","datasource_uids":["prom"],"folder_ids":[],"tools":[],"triggers":[{"kind":"rule","rule":{"datasource_uid":"prom","signal":"error_rate","service":"checkout","comparison":"above","threshold":0.02,"hold_seconds":300,"interval_seconds":60}}],"cost_cap_usd":null,"monthly_cap_usd":50,"acts_as":{"kind":"user","id":"` + id2 + `","name":"Ed"},"writes_to":{"observation_title":"Checkout errors"},"changed":[],"left_out":["datasource loki"],"build_new":false},"existing":[]}`}},
			out:   "Draft 1: Checkout errors\nreads: prom\nwakes on: checkout error_rate above 0.02\nbudget per run: no limit  budget per month: $50.00\nleft out: datasource loki\n",
		},
		{
			name:  "draft lists the agents that already watch the same rule",
			args:  []string{"agents", "draft", "checkout errors", "--build-new"},
			calls: []call{{req: "POST custom-agents/draft", body: `{"build_new":true,"request":"checkout errors"}`, draft: `{"draft":null,"existing":[{"id":"` + id1 + `","name":"Checkout","state":"active","trigger_kind":"rule"}]}`}},
			out:   "Custom agents that already watch this (use --build-new to draft another):\n" + id1 + "  Checkout  active\n",
		},
		{
			name:  "draft sends the previous draft from the whole answer in a file",
			args:  []string{"agents", "draft", "raise it", "--previous-file", previousFile},
			calls: []call{{req: "POST custom-agents/draft", body: `{"previous":{"number":1,"name":"Checkout","instructions":"Watch.","datasource_uids":["prom"],"folder_ids":[],"tools":[],"triggers":[],"cost_cap_usd":1,"monthly_cap_usd":50,"acts_as":{"kind":"user","id":"u","name":"Ed"},"writes_to":{"observation_title":"Checkout"},"changed":[],"left_out":[],"build_new":false,"run_id":"r1","tell_user_ids":[],"tell_team_ids":[],"model":null,"effort":null},"request":"raise it"}`, draft: `{"draft":null,"existing":[]}`}},
			out:   "Custom agents that already watch this (use --build-new to draft another):\n",
		},
		{
			name:  "draft sends the previous draft from a file holding only the draft",
			args:  []string{"agents", "draft", "raise it", "--previous-file", bareFile},
			calls: []call{{req: "POST custom-agents/draft", body: `{"previous":{"number":1,"name":"Checkout","instructions":"Watch.","datasource_uids":["prom"],"folder_ids":[],"tools":[],"triggers":[],"cost_cap_usd":1,"monthly_cap_usd":50,"acts_as":{"kind":"user","id":"u","name":"Ed"},"writes_to":{"observation_title":"Checkout"},"changed":[],"left_out":[],"build_new":false,"run_id":"r1","tell_user_ids":[],"tell_team_ids":[],"model":null,"effort":null},"request":"raise it"}`, draft: `{"draft":null,"existing":[]}`}},
			out:   "Custom agents that already watch this (use --build-new to draft another):\n",
		},
		{
			name:  "draft prints event and schedule triggers, the changes and an open datasource list",
			args:  []string{"agents", "draft", "raise it"},
			calls: []call{{req: "POST custom-agents/draft", body: `{"request":"raise it"}`, draft: `{"draft":{"number":2,"name":"Deploys","instructions":"Watch.","datasource_uids":[],"folder_ids":[],"tools":[],"triggers":[{"kind":"event","event":{"types":["dashboard.created","dashboard.moved"]}},{"kind":"schedule","schedule":{"interval_seconds":600}},{"kind":"schedule","schedule":{"cron":"0 9 * * 1-5","time_zone":"UTC"}}],"cost_cap_usd":1,"monthly_cap_usd":50,"changed":["budget","triggers"],"left_out":[],"build_new":false},"existing":[]}`}},
			out:   "Draft 2: Deploys\nreads: everything you can read\nwakes on: dashboard.created, dashboard.moved\nwakes on: every 600 seconds\nwakes on: every weekday at 09:00 (UTC)\nbudget per run: $1.00  budget per month: $50.00\nchanged: budget, triggers\n",
		},
		{name: "draft refuses a previous file that holds an answer without a draft", args: []string{"agents", "draft", "x", "--previous-file", noDraftFile}, code: 2, err: "--previous-file holds an answer with no draft, because custom agents already watch this; draft again with --build-new to get one\n"},
		{name: "draft refuses a missing previous file", args: []string{"agents", "draft", "x", "--previous-file", file + ".none"}, code: 2, err: "cannot read " + file + ".none: open " + file + ".none: no such file or directory\n"},
		{name: "draft reports a refusal", args: []string{"agents", "draft", "x"}, calls: []call{{req: "POST custom-agents/draft", body: `{"request":"x"}`, status: 403, reply: `{"error":"no","code":"forbidden"}`}}, code: 1, err: "no (forbidden)\n"},
		{name: "draft needs a request", args: []string{"agents", "draft", " "}, code: 2, err: "the request must not be empty\n"},
		{name: "draft refuses a previous file that is not JSON", args: []string{"agents", "draft", "x", "--previous-file", notJSON}, code: 2, err: "--previous-file must hold a draft as JSON: invalid character 'o' in literal null (expecting 'u')\n"},
		{name: "create needs a name", args: []string{"agents", "create", "--instructions", "x"}, code: 2, err: "--name <name> is required\n"},
		{name: "create needs instructions", args: []string{"agents", "create", "--name", "n"}, code: 2, err: "--instructions <text> or --instructions-file <path> is required\n"},
		{name: "create refuses both instruction sources", args: []string{"agents", "create", "--name", "n", "--instructions", "x", "--instructions-file", file}, code: 2, err: "--instructions and --instructions-file exclude each other\n"},
		{name: "create refuses a missing file", args: []string{"agents", "create", "--name", "n", "--instructions-file", file + ".none"}, code: 2, err: "cannot read the instructions: open " + file + ".none: no such file or directory\n"},
		{name: "create reports a refused agent", args: []string{"agents", "create", "--name", "n", "--instructions", "x"}, calls: []call{{req: "POST custom-agents", body: `{"name":"n","instructions":"x"}`, status: 422, reply: `{"error":"a custom agent named \"n\" already exists","code":"custom_agent_name_taken"}`}}, code: 1, err: "a custom agent named \"n\" already exists (custom_agent_name_taken)\n"},
		{name: "update sends only what changed", args: []string{"agents", "update", id1, "--budget", "5", "--model", "", "--tool", "query_range"}, calls: []call{{req: "PATCH custom-agents/" + id1, body: `{"cost_cap_usd":5,"model":"","tools":["query_range"]}`, reply: agent("")}}, out: "Updated custom agent " + id1 + "\n"},
		{name: "update turns both limits off", args: []string{"agents", "update", id1, "--budget", "", "--monthly-budget="}, calls: []call{{req: "PATCH custom-agents/" + id1, body: `{"cost_cap_usd":null,"monthly_cap_usd":null}`, reply: agent("")}}, out: "Updated custom agent " + id1 + "\n"},
		{name: "update refuses a budget that is not a number", args: []string{"agents", "update", id1, "--budget", "lots"}, code: 2, err: "invalid argument \"lots\" for \"--budget\" flag: must be a number of US dollars, or empty for no limit\n"},
		{name: "update clears a list", args: []string{"--json", "agents", "update", id1, "--folder", ""}, calls: []call{{req: "PATCH custom-agents/" + id1, body: `{"folder_ids":[]}`, reply: agent("")}}, out: "{reply:0}\n"},
		{name: "update needs a change", args: []string{"agents", "update", id1}, code: 2, err: "give at least one field to change, such as --name, --instructions, --tool, --budget or --monthly-budget\n"},
		{name: "update refuses a bad id", args: []string{"agents", "update", "x", "--name", "n"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "pause pauses it", args: []string{"agents", "pause", id1}, calls: []call{post("pause")}, out: "Paused custom agent " + id1 + "\n"},
		{name: "resume resumes it", args: []string{"agents", "resume", id1}, calls: []call{post("resume")}, out: "Resumed custom agent " + id1 + "\n"},
		{name: "pause reports a refusal", args: []string{"agents", "pause", id1}, calls: []call{{req: "POST custom-agents/" + id1 + "/pause", body: `{}`, status: 409, reply: `{"error":"pause is not allowed while the custom agent is paused","code":"invalid_transition"}`}}, code: 1, err: "pause is not allowed while the custom agent is paused (invalid_transition)\n"},
		{name: "pause-all pauses every agent", args: []string{"agents", "pause-all"}, calls: []call{{req: "POST custom-agents/pause-all", body: `{}`, reply: `{"changed":2}`}}, out: "2 custom agents changed\n"},
		{name: "resume-all resumes them", args: []string{"--json", "agents", "resume-all"}, calls: []call{{req: "POST custom-agents/resume-all", body: `{}`, reply: `{"changed":0}`}}, out: "{reply:0}\n"},
		{name: "pause-all reports a refusal", args: []string{"agents", "pause-all"}, calls: []call{{req: "POST custom-agents/pause-all", body: `{}`, status: 403, reply: `{"error":"no","code":"forbidden"}`}}, code: 1, err: "no (forbidden)\n"},
		{name: "pause refuses a bad id", args: []string{"agents", "pause", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "run starts a run and prints its id", args: []string{"agents", "run", id1}, calls: []call{{req: "POST custom-agents/" + id1 + "/run", body: `{}`, status: 202, reply: `{"run_id":"` + id2 + `","state":"queued"}`}}, out: id2 + "\n", err: "Started run " + id2 + "\n"},
		{name: "run reports a stopped agent", args: []string{"agents", "run", id1}, calls: []call{{req: "POST custom-agents/" + id1 + "/run", body: `{}`, status: 409, reply: `{"error":"Checkout is stopped","code":"custom_agent_stopped"}`}}, code: 1, err: "Checkout is stopped (custom_agent_stopped)\n"},
		{name: "delete deletes it", args: []string{"agents", "delete", id1}, calls: []call{{req: "DELETE custom-agents/" + id1, status: 204}}, out: "Deleted custom agent " + id1 + "\n"},
		{name: "delete --json prints nothing", args: []string{"--json", "agents", "delete", id1}, calls: []call{{req: "DELETE custom-agents/" + id1, status: 204}}},
		{name: "delete refuses a bad id", args: []string{"agents", "delete", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
	})
}

func TestABudgetReadsBackAsItWasGiven(t *testing.T) {
	t.Parallel()
	for given, want := range map[string]string{"2": "2", "2.50": "2.5", "": ""} {
		var limit dollarLimit
		if err := limit.Set(given); err != nil || limit.String() != want {
			t.Errorf("%q reads back as %q, %v, want %q", given, limit.String(), err, want)
		}
	}
}
