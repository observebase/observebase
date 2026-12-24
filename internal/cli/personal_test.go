package cli

import (
	"strings"
	"testing"
)

func TestCommandsAboutThePersonUseTheirSignIn(t *testing.T) {
	xdg := map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg"}
	both := savedLogin(`"token":"` + testKey + `",`)
	stars := `{"items":[{"id":"` + id1 + `","title":"Checkout","folder_id":"` + id2 + `","folder_title":"Shop","starred_at":"` + at1 + `"}]}`
	account := `{"id":"` + id1 + `","name":"ci","description":"","role":"editor","takes_runs":true,"presence":"offline","last_seen_at":null,"created_at":"` + at1 + `"}`
	runCases(t, []cliCase{
		{
			name: "stars reads with the sign-in although a key is saved", bare: true, env: xdg, files: both,
			args:  []string{"stars"},
			calls: []call{{req: "GET stars", asUser: true, reply: stars}},
			out:   tab("ID\tTITLE\tFOLDER\tPINNED", id1+"\tCheckout\tShop\t2026-01-02T03:04Z"),
		},
		{
			name: "stars --json prints the body", bare: true, env: xdg, files: both,
			args:  []string{"stars", "--json"},
			calls: []call{{req: "GET stars", asUser: true, reply: stars}},
			out:   "{reply:0}\n",
		},
		{
			name: "no stars", bare: true, env: xdg, files: both,
			args:  []string{"stars"},
			calls: []call{{req: "GET stars", asUser: true, reply: `{"items":[]}`}},
			err:   "You have pinned no dashboard\n",
		},
		{
			name: "a key alone never answers for a person", bare: true, env: xdg,
			files: map[string]string{personalConfig: `{"server":"{server}","token":"` + testKey + `"}`},
			args:  []string{"stars"}, code: 1, err: msgUserSignIn + "\n",
		},
		{
			name: "a named key is sent, and the server refuses it", args: []string{"stars"},
			calls: []call{{req: "GET stars", status: 403, reply: `{"error":"only signed-in users have stars","code":"user_session_required"}`}},
			code:  1, err: "only signed-in users have stars (user_session_required)\n",
		},
		{
			name: "home-dashboard shows the choice", bare: true, env: xdg, files: both,
			args:  []string{"home-dashboard"},
			calls: []call{{req: "GET me/home-dashboard", asUser: true, reply: `{"status":"ok","dashboard":{"id":"` + id1 + `","title":"Checkout","folder_id":"` + id2 + `","folder_title":"Shop"},"set_at":"` + at1 + `"}`}},
			out:   tab("ID\t"+id1, "Title\tCheckout", "Folder\tShop"),
		},
		{
			name: "home-dashboard without a choice", bare: true, env: xdg, files: both,
			args:  []string{"home-dashboard"},
			calls: []call{{req: "GET me/home-dashboard", asUser: true, reply: `{"status":"none","dashboard":null,"set_at":null}`}},
			err:   "You have chosen no home dashboard\n",
		},
		{
			name: "home-dashboard the user can no longer see", bare: true, env: xdg, files: both,
			args:  []string{"home-dashboard"},
			calls: []call{{req: "GET me/home-dashboard", asUser: true, reply: `{"status":"unreadable","dashboard":null,"set_at":"` + at1 + `"}`}},
			err:   "You chose a home dashboard, but you can no longer see it\n",
		},
		{
			name: "inbox lists what asks something", bare: true, env: xdg, files: both,
			args: []string{"inbox", "--view", "mentions", "--filter", "unread", "--limit", "1"},
			calls: []call{{req: "GET inbox?filter=unread&limit=1&view=mentions", asUser: true, reply: `{"items":[{"seq":7,"type":"thread.mentioned","target":{"kind":"dashboard","id":"` + id1 + `"},"dashboard_id":"` + id1 + `","folder_id":null,"actor":{"kind":"user","id":"` + id2 + `","name":"Bo","label":"Bo"},"data":{},"created_at":"` + at1 +
				`","reason":"mention","unread":true,"state":"unread","target_title":"Checkout","excerpt":"@Ada look","question":null,"chat_id":null,"thread_id":null}],"next_cursor":"c1","unread_count":1}`}},
			out: tab("WHEN\tSTATE\tREASON\tFROM\tABOUT\tTARGET\tTEXT", "2026-01-02T03:04Z\tunread\tmention\tBo\tCheckout\tdashboard/"+id1+"\t@Ada look"),
			err: "Showing 1, and more exist. More: --cursor c1, or --all for every page.\n",
		},
		{
			name: "an empty inbox", bare: true, env: xdg, files: both, args: []string{"inbox"},
			calls: []call{{req: "GET inbox?filter=open&limit=50&view=for_you", asUser: true, reply: `{"items":[],"next_cursor":null,"unread_count":0}`}},
			err:   "Nothing in your inbox\n",
		},
		{name: "inbox refuses an unknown view", args: []string{"inbox", "--view", "x"}, code: 2, err: "--view must be for_you, proposals, mentions, everything, not \"x\"\n"},
		{name: "inbox refuses an unknown filter", args: []string{"inbox", "--filter", "x"}, code: 2, err: "--filter must be open, unread, done, not \"x\"\n"},
		{name: "inbox refuses a bad limit", args: []string{"inbox", "--limit", "0"}, code: 2, err: "--limit must be 1 to 100\n"},
		{
			name: "service-accounts list", bare: true, env: xdg, files: both, args: []string{"service-accounts", "list"},
			calls: []call{{req: "GET service-accounts?limit=50", asUser: true, reply: `{"items":[` + account + `],"next_cursor":null,"total_count":1}`}},
			out:   tab("ID\tNAME\tROLE\tTAKES RUNS\tTAKES A2A TASKS\tPRESENCE\tLAST SEEN", id1+"\tci\teditor\tyes\tno\toffline\t-"),
			err:   "Page 1 of 1 (1 total)\n",
		},
		{
			name: "no service accounts", bare: true, env: xdg, files: both, args: []string{"service-accounts", "list"},
			calls: []call{{req: "GET service-accounts?limit=50", asUser: true, reply: `{"items":[],"next_cursor":null,"total_count":0}`}},
			err:   "No service accounts\n",
		},
		{name: "service-accounts list refuses a bad limit", args: []string{"service-accounts", "list", "--limit", "0"}, code: 2, err: "--limit must be 1 to 250\n"},
		{
			name: "service-accounts show", bare: true, env: xdg, files: both, args: []string{"service-accounts", "show", id1},
			calls: []call{{req: "GET service-accounts/" + id1, asUser: true, reply: strings.Replace(account, `"last_seen_at":null`, `"last_seen_at":"`+at1+`"`, 1)}},
			out: tab("ID\t"+id1, "Name\tci", "Description\t-", "Role\teditor", "Takes runs\tyes", "Takes A2A tasks\tno", "From the server's file\tno", "Presence\toffline",
				"Last seen\t2026-01-02T03:04Z", "Created\t2026-01-02T03:04Z"),
		},
		{name: "service-accounts show refuses a bad id", args: []string{"service-accounts", "show", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{
			name: "agents run-wait sets the hours", bare: true, env: xdg, files: both, args: []string{"agents", "run-wait", id1, "48"},
			calls: []call{{req: "PATCH agents/" + id1, asUser: true, body: `{"run_wait_hours":48}`, status: 204}},
			out:   "Runs wait up to 48 hours for agent " + id1 + "\n",
		},
		{
			name: "agents run-wait with a read-only sign-in says how to sign in", bare: true, env: xdg, files: both, args: []string{"agents", "run-wait", id1, "1"},
			calls: []call{{req: "PATCH agents/" + id1, asUser: true, body: `{"run_wait_hours":1}`, status: 403, reply: `{"error":"this CLI sign-in is read-only; run observebase login --browser --write to make changes","code":"user_token_scope","needed_sign_in":"write"}`}},
			code:  1, err: "this CLI sign-in is read-only; run observebase login --browser --write to make changes (user_token_scope)\n",
		},
		{name: "agents run-wait refuses a wait over a week", args: []string{"agents", "run-wait", id1, "169"}, code: 2, err: "the wait must be 1 to 168 hours, not \"169\"\n"},
		{name: "agents run-wait refuses a bad id", args: []string{"agents", "run-wait", "x", "1"}, code: 2, err: "\"x\" is not a valid id\n"},
	})
	for _, args := range [][]string{{"inbox"}, {"stars"}, {"home-dashboard"}, {"service-accounts", "list"}, {"service-accounts", "show", id1}, {"agents", "run-wait", id1, "1"}} {
		runCases(t, []cliCase{{
			name: strings.Join(args, " ") + " needs a sign-in", bare: true, env: xdg,
			files: map[string]string{personalConfig: `{"server":"{server}","token":"` + testKey + `"}`},
			args:  args, code: 1, err: msgUserSignIn + "\n",
		}, {
			name: strings.Join(args, " ") + " reports a refusal", bare: true, env: xdg, files: both,
			args:  args,
			calls: []call{{req: "*", asUser: true, status: 500, reply: `{"error":"internal error","code":"internal"}`}},
			code:  1, err: "internal error (internal)\n",
		}})
	}
}

func TestAPersonsCommandsReportAnUnusableServer(t *testing.T) {
	configIn(t, `{"server":"ftp://a.example","user":{"server":"https://a.example","token":"`+userTestToken+`"}}`)
	for _, args := range [][]string{{"stars"}, {"dashboards", "tags"}, {"workspaces", "list"}} {
		if got := runApp(t, &app{}, args...); got.failed == nil || !strings.HasPrefix(got.failed.Error(), "the server must be an absolute http or https URL") {
			t.Errorf("%v = %v", args, got.failed)
		}
	}
}
