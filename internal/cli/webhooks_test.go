package cli

import "testing"

func TestWebhooks(t *testing.T) {
	t.Parallel()
	hook := func(fields string) string {
		return `{"id":"` + id1 + `","name":"Failed runs","url":"https://hooks.example.com/x","format":"generic","event_types":["run.failed","run.canceled"],"state":"sending","owner":{"label":"Ada"}` + fields + `}`
	}
	shown := func(status string) string {
		return tab("ID\t"+id1, "Name\tFailed runs", "URL\thttps://hooks.example.com/x", "Format\tgeneric", "Events\trun.failed, run.canceled", "Owner\tAda", "Status\t"+status)
	}
	secretNotice := "The secret is shown only now; copy it. Rotate it with `observebase webhooks rotate-secret` to get a new one.\n"
	delivery := func(fields string) string {
		return `{"delivery_id":"` + id3 + `","event_type":"run.failed","activity_seq":4,"attempted_at":"` + at1 + `","duration_ms":12` + fields + `}`
	}
	runCases(t, []cliCase{
		{
			name:  "list prints each webhook with its status",
			args:  []string{"webhooks", "list"},
			calls: []call{{req: "GET webhooks?limit=250", reply: `{"webhooks":[` + hook("") + `,` + hook(`,"state":"disabled","disabled_reason":"failing"`) + `,` + hook(`,"state":"disabled","disabled_reason":null`) + `,` + hook(`,"state":"retrying","next_attempt_at":"`+at1+`","waiting_events":{"count":3,"more":true}`) + `,` + hook(`,"state":"retrying","next_attempt_at":"`+at1+`","waiting_events":{"count":1,"more":false}`) + `]}`}},
			out: tab("ID\tNAME\tURL\tEVENTS\tSTATUS",
				id1+"\tFailed runs\thttps://hooks.example.com/x\t2\tsending",
				id1+"\tFailed runs\thttps://hooks.example.com/x\t2\tdisabled (failing)",
				id1+"\tFailed runs\thttps://hooks.example.com/x\t2\tdisabled (-)",
				id1+"\tFailed runs\thttps://hooks.example.com/x\t2\tretrying (3+ waiting, next 2026-01-02T03:04Z)",
				id1+"\tFailed runs\thttps://hooks.example.com/x\t2\tretrying (1 waiting, next 2026-01-02T03:04Z)"),
		},
		{name: "list says when there are none", args: []string{"webhooks", "list"}, calls: []call{{req: "GET webhooks?limit=250", reply: `{"webhooks":[]}`}}, err: "No webhooks yet\n"},
		{name: "list reports a failing read", args: []string{"webhooks", "list"}, calls: []call{{req: "GET webhooks?limit=250", status: 403, reply: `{"error":"admins only","code":"forbidden"}`}}, code: 1, err: "admins only (forbidden)\n"},
		{
			name:  "add creates a webhook and prints its secret once",
			args:  []string{"webhooks", "add", "--name", "Failed runs", "--url", "https://hooks.example.com/x", "--event", "run.failed", "--event", "run.canceled", "--format", "slack"},
			calls: []call{{req: "POST webhooks", body: `{"name":"Failed runs","url":"https://hooks.example.com/x","event_types":["run.failed","run.canceled"],"format":"slack"}`, status: 201, reply: `{"webhook":` + hook("") + `,"secret":"whsec_abc"}`}},
			out:   "Created webhook " + id1 + "\n" + shown("sending") + "Secret  whsec_abc\n",
			err:   secretNotice,
		},
		{
			name:  "add limits a webhook to one agent's runs and shows it",
			args:  []string{"webhooks", "add", "--name", "Failed runs", "--url", "https://hooks.example.com/x", "--event", "run.failed", "--assigned-to", "agent:" + id2},
			calls: []call{{req: "POST webhooks", body: `{"assigned_to":"agent:` + id2 + `","name":"Failed runs","url":"https://hooks.example.com/x","event_types":["run.failed"]}`, status: 201, reply: `{"webhook":` + hook(`,"assigned_to":"agent:`+id2+`"`) + `,"secret":"whsec_abc"}`}},
			out:   "Created webhook " + id1 + "\n" + tab("ID\t"+id1, "Name\tFailed runs", "URL\thttps://hooks.example.com/x", "Format\tgeneric", "Events\trun.failed, run.canceled", "Assigned to\tagent:"+id2, "Owner\tAda", "Status\tsending") + "Secret  whsec_abc\n",
			err:   secretNotice,
		},
		{
			name:  "add allows a private address",
			args:  []string{"webhooks", "add", "--name", "Failed runs", "--url", "http://hooks.corp.example:8080/x", "--event", "run.failed", "--allow-private"},
			calls: []call{{req: "POST webhooks", body: `{"allow_private":true,"name":"Failed runs","url":"http://hooks.corp.example:8080/x","event_types":["run.failed"]}`, status: 201, reply: `{"webhook":` + hook(`,"allow_private":true`) + `,"secret":"whsec_abc"}`}},
			out:   "Created webhook " + id1 + "\n" + tab("ID\t"+id1, "Name\tFailed runs", "URL\thttps://hooks.example.com/x", "Format\tgeneric", "Events\trun.failed, run.canceled", "Private\tallowed", "Owner\tAda", "Status\tsending") + "Secret  whsec_abc\n",
			err:   secretNotice,
		},
		{name: "update turns the private address off", args: []string{"webhooks", "update", id1, "--allow-private=false"}, calls: []call{{req: "PATCH webhooks/" + id1, body: `{"allow_private":false}`, reply: hook("")}}, out: "Updated webhook " + id1 + "\n" + shown("sending")},
		{name: "update sets and clears the agent", args: []string{"webhooks", "update", id1, "--assigned-to", ""}, calls: []call{{req: "PATCH webhooks/" + id1, body: `{"assigned_to":""}`, reply: hook("")}}, out: "Updated webhook " + id1 + "\n" + shown("sending")},
		{name: "add needs a name, a url and an event", args: []string{"webhooks", "add", "--name", "x", "--url", "https://h"}, code: 2, err: "pass --name, --url and at least one --event\n"},
		{name: "add needs a key", bare: true, args: []string{"--server", "{server}", "webhooks", "add", "--name", "x", "--url", "https://h", "--event", "run.failed"}, code: 1, err: msgSignIn + "\n"},
		{name: "add reports a refused domain", args: []string{"webhooks", "add", "--name", "x", "--url", "https://h", "--event", "run.failed"}, calls: []call{{req: "POST webhooks", body: `{"name":"x","url":"https://h","event_types":["run.failed"]}`, status: 422, reply: `{"error":"not allowed","code":"invalid_webhook"}`}}, code: 1, err: "not allowed (invalid_webhook)\n"},
		{
			name:  "update changes what it is given and takes ownership",
			args:  []string{"webhooks", "update", id1, "--name", "N", "--url", "https://h2", "--format", "teams", "--event", "run.failed", "--take-ownership"},
			calls: []call{{req: "PATCH webhooks/" + id1, body: `{"name":"N","url":"https://h2","format":"teams","event_types":["run.failed"],"owner":"me"}`, reply: hook("")}},
			out:   "Updated webhook " + id1 + "\n" + shown("sending"),
		},
		{name: "update needs a change", args: []string{"webhooks", "update", id1, "--take-ownership=false"}, code: 2, err: "pass at least one of --name, --url, --format, --event, --assigned-to, --allow-private or --take-ownership\n"},
		{name: "update refuses a bad id", args: []string{"webhooks", "update", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "enable turns it on", args: []string{"webhooks", "enable", id1}, calls: []call{{req: "PATCH webhooks/" + id1, body: `{"enabled":true}`, reply: hook("")}}, out: "Enabled webhook " + id1 + "\n" + shown("sending")},
		{name: "disable stops it", args: []string{"--json", "webhooks", "disable", id1}, calls: []call{{req: "PATCH webhooks/" + id1, body: `{"enabled":false}`, reply: hook(`,"state":"disabled","disabled_reason":"manual"`)}}, out: "{reply:0}\n"},
		{name: "disable refuses a bad id", args: []string{"webhooks", "disable", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "disable needs a key", bare: true, args: []string{"--server", "{server}", "webhooks", "disable", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "disable reports a missing webhook", args: []string{"webhooks", "disable", id1}, calls: []call{{req: "PATCH webhooks/" + id1, body: `{"enabled":false}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "test prints a delivered event", args: []string{"webhooks", "test", id1}, calls: []call{{req: "POST webhooks/" + id1 + "/test", body: `{}`, reply: `{"delivery":` + delivery(`,"status_code":200,"outcome":"delivered","error_code":null`) + `}`}}, out: tab("Outcome\tdelivered", "Status\t200", "Duration\t12 ms", "Error\t-")},
		{name: "test exits 1 when the event was not delivered", args: []string{"webhooks", "test", id1}, calls: []call{{req: "POST webhooks/" + id1 + "/test", body: `{}`, reply: `{"delivery":` + delivery(`,"status_code":null,"outcome":"failed","error_code":"unreachable"`) + `}`}}, code: 1, out: tab("Outcome\tfailed", "Status\t-", "Duration\t12 ms", "Error\tunreachable"), err: "the test event was not delivered\n"},
		{name: "test --json prints the body", args: []string{"--json", "webhooks", "test", id1}, calls: []call{{req: "POST webhooks/" + id1 + "/test", body: `{}`, reply: `{"delivery":` + delivery(`,"status_code":200,"outcome":"delivered","error_code":null`) + `}`}}, out: "{reply:0}\n"},
		{name: "test reports an unreadable reply", args: []string{"webhooks", "test", id1}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "test refuses a bad id", args: []string{"webhooks", "test", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "test needs a key", bare: true, args: []string{"--server", "{server}", "webhooks", "test", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "test reports a failing call", args: []string{"webhooks", "test", id1}, calls: []call{{req: "POST webhooks/" + id1 + "/test", body: `{}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "skip passes over the stuck event", args: []string{"webhooks", "skip", id1}, calls: []call{{req: "POST webhooks/" + id1 + "/skip", body: `{}`, reply: `{"webhook":` + hook("") + `,"skipped":` + delivery(`,"status_code":null,"outcome":"skipped","error_code":null`) + `}`}}, out: "Skipped run.failed on webhook " + id1 + "\n" + shown("sending")},
		{name: "skip reports nothing to skip", args: []string{"webhooks", "skip", id1}, calls: []call{{req: "POST webhooks/" + id1 + "/skip", body: `{}`, status: 409, reply: `{"error":"not retrying","code":"nothing_to_skip"}`}}, code: 1, err: "not retrying (nothing_to_skip)\n"},
		{name: "skip refuses a bad id", args: []string{"webhooks", "skip", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "skip needs a key", bare: true, args: []string{"--server", "{server}", "webhooks", "skip", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "rotate-secret prints the new secret once", args: []string{"webhooks", "rotate-secret", id1}, calls: []call{{req: "POST webhooks/" + id1 + "/secret", body: `{}`, reply: `{"webhook":` + hook("") + `,"secret":"whsec_new"}`}}, out: "Rotated the secret of webhook " + id1 + "\n" + shown("sending") + "Secret  whsec_new\n", err: secretNotice},
		{name: "rotate-secret refuses a bad id", args: []string{"webhooks", "rotate-secret", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "rotate-secret needs a key", bare: true, args: []string{"--server", "{server}", "webhooks", "rotate-secret", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "rotate-secret reports a failing call", args: []string{"webhooks", "rotate-secret", id1}, calls: []call{{req: "POST webhooks/" + id1 + "/secret", body: `{}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "delete deletes it", args: []string{"webhooks", "delete", id1}, calls: []call{{req: "DELETE webhooks/" + id1, status: 204}}, out: "Deleted webhook " + id1 + "\n"},
		{name: "delete --json prints nothing", args: []string{"--json", "webhooks", "delete", id1}, calls: []call{{req: "DELETE webhooks/" + id1, status: 204}}},
		{name: "delete refuses a bad id", args: []string{"webhooks", "delete", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "delete needs a key", bare: true, args: []string{"--server", "{server}", "webhooks", "delete", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "delete reports a missing webhook", args: []string{"webhooks", "delete", id1}, calls: []call{{req: "DELETE webhooks/" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "deliveries lists the attempts",
			args:  []string{"webhooks", "deliveries", id1, "--limit", "2", "--cursor", "c"},
			calls: []call{{req: "GET webhooks/" + id1 + "/deliveries?cursor=c&limit=2", reply: `{"deliveries":[` + delivery(`,"status_code":500,"outcome":"failed","error_code":"status"`) + `],"next_cursor":"n","total_count":9}`}},
			out:   tab("WHEN\tEVENT\tOUTCOME\tSTATUS\tDURATION\tERROR", "2026-01-02T03:04Z\trun.failed\tfailed\t500\t12 ms\tstatus"),
			err:   "Showing 1 of 9. More: --cursor n, or --all for every page.\n",
		},
		{name: "deliveries says when there are none", args: []string{"webhooks", "deliveries", id1}, calls: []call{{req: "GET webhooks/" + id1 + "/deliveries?limit=20", reply: `{"deliveries":[],"next_cursor":null}`}}, err: "No deliveries yet\n"},
		{name: "deliveries refuses a bad limit", args: []string{"webhooks", "deliveries", id1, "--limit", "101"}, code: 2, err: "--limit must be 1 to 100\n"},
		{name: "deliveries refuses a bad id", args: []string{"webhooks", "deliveries", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "deliveries needs a key", bare: true, args: []string{"--server", "{server}", "webhooks", "deliveries", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "deliveries reports a failing read", args: []string{"webhooks", "deliveries", id1}, calls: []call{{req: "GET webhooks/" + id1 + "/deliveries?limit=20", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
	})
}
