package cli

import "testing"

func TestFoldersCommands(t *testing.T) {
	t.Parallel()
	perms := `{"restricted":true,"entries":[{"kind":"user","user":{"id":"` + id2 + `","name":"Ada","email":"ada@example.com","role":"editor"},"level":"edit"},{"kind":"group","group":"ops","member_count":3,"level":"view"}]}`
	adaEntry := `{"user_id":"` + id2 + `","level":"edit"}`
	opsEntry := `{"group":"ops","level":"view"}`
	getPerms := call{req: "GET folders/" + id1 + "/permissions", reply: perms}
	putReply := `{"restricted":true,"admins_only":false,"entries":[]}`
	runCases(t, []cliCase{
		{
			name:  "list labels the folder kinds",
			args:  []string{"folders", "list"},
			calls: []call{{req: "GET folders", reply: `{"folders":[{"id":"` + id1 + `","title":"General","general":true,"dashboard_count":2,"level":"admin"},{"id":"` + id2 + `","title":"Mine","personal":true,"own":true,"level":"admin"},{"id":"` + id3 + `","title":"Audit","audit":true,"level":"view"},{"id":"` + id4 + `","title":"Secret","admins_only":true,"level":"admin"},{"id":"` + id4 + `","title":"Shop","level":"edit"}]}`}},
			out:   tab("ID\tTITLE\tDASHBOARDS\tLEVEL", id1+"\tGeneral (General)\t2\tadmin", id2+"\tMine (yours)\t0\tadmin", id3+"\tAudit (Audit folder)\t0\tview", id4+"\tSecret (Admins only)\t0\tadmin", id4+"\tShop\t0\tedit"),
		},
		{name: "list --json prints the body", args: []string{"folders", "list", "--json"}, calls: []call{{req: "GET folders", reply: `{"folders":[]}`}}, out: "{reply:0}\n"},
		{name: "list reports an unreadable body", args: []string{"folders", "list"}, calls: []call{{req: "GET folders", reply: `{"folders":1}`, loose: true}}, code: 1, err: "the server sent a response the CLI cannot read; check that the CLI and the server versions match\n"},
		{name: "create joins the title", args: []string{"folders", "create", "Shop", "team"}, calls: []call{{req: "POST folders", body: `{"title":"Shop team"}`, status: 201, reply: `{"id":"` + id1 + `","title":"Shop team"}`}}, out: "Created folder Shop team (" + id1 + ")\n"},
		{name: "create needs a title", args: []string{"folders", "create"}, code: 2, err: "observebase folders create takes a title\n"},
		{name: "rename joins the title", args: []string{"folders", "rename", id1, "New", "name"}, calls: []call{{req: "PATCH folders/" + id1, body: `{"title":"New name"}`, reply: `{"id":"` + id1 + `","title":"New name"}`}}, out: "Renamed folder to New name\n"},
		{name: "rename refuses a bad id", args: []string{"folders", "rename", "x", "y"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "delete confirms", args: []string{"folders", "delete", id1}, calls: []call{{req: "DELETE folders/" + id1, status: 204}}, out: "Deleted folder " + id1 + "\n"},
		{name: "delete -q is quiet", args: []string{"folders", "delete", id1, "-q"}, calls: []call{{req: "DELETE folders/" + id1, status: 204}}},
		{name: "delete refuses a bad id", args: []string{"folders", "delete", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "permissions show lists users and groups", args: []string{"folders", "permissions", "show", id1}, calls: []call{getPerms}, out: tab("KIND\tNAME\tEMAIL OR MEMBERS\tLEVEL", "user\tAda\tada@example.com\tedit", "group\tops\t3 signed in\tview")},
		{name: "permissions show says when the folder is open", args: []string{"folders", "permissions", "show", id1}, calls: []call{{req: "GET folders/" + id1 + "/permissions", reply: `{"restricted":false,"entries":[]}`}}, out: "Open to everyone by role: the folder has no access list.\n"},
		{name: "permissions show says when only Admins read it", args: []string{"folders", "permissions", "show", id1}, calls: []call{{req: "GET folders/" + id1 + "/permissions", reply: `{"restricted":true,"admins_only":true,"entries":[]}`}}, out: "Only Admins can read this folder.\n"},
		{name: "permissions show refuses a bad id", args: []string{"folders", "permissions", "show", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{
			name:  "grant changes the level of a matching email",
			args:  []string{"folders", "permissions", "grant", id1, "--email", "ADA@example.com", "--level", "admin"},
			calls: []call{getPerms, {req: "PUT folders/" + id1 + "/permissions", body: `{"entries":[{"email":"ADA@example.com","level":"admin"},` + opsEntry + `]}`, reply: putReply}},
			out:   "Granted admin on folder " + id1 + " to ADA@example.com\n",
		},
		{
			name:  "grant adds a new group",
			args:  []string{"folders", "permissions", "grant", id1, "--group", "pay", "--level", "view"},
			calls: []call{getPerms, {req: "PUT folders/" + id1 + "/permissions", body: `{"entries":[` + adaEntry + `,` + opsEntry + `,{"group":"pay","level":"view"}]}`, reply: putReply}},
			out:   "Granted view on folder " + id1 + " to pay\n",
		},
		{
			name:  "grant --json replaces a user and prints the body",
			args:  []string{"folders", "permissions", "grant", id1, "--user", id2, "--level", "view", "--json"},
			calls: []call{getPerms, {req: "PUT folders/" + id1 + "/permissions", body: `{"entries":[{"user_id":"` + id2 + `","level":"view"},` + opsEntry + `]}`, reply: putReply}},
			out:   "{reply:1}\n",
		},
		{
			name:  "grant changes the level of a user group and keeps its id",
			args:  []string{"folders", "permissions", "grant", id1, "--group", "SRE", "--level", "edit"},
			calls: []call{{req: "GET folders/" + id1 + "/permissions", reply: `{"restricted":true,"entries":[{"kind":"group","group":"SRE","team_id":"` + id3 + `","member_count":2,"level":"view"}]}`}, {req: "PUT folders/" + id1 + "/permissions", body: `{"entries":[{"team_id":"` + id3 + `","level":"edit"}]}`, reply: putReply}},
			out:   "Granted edit on folder " + id1 + " to SRE\n",
		},
		{name: "grant needs exactly one target", args: []string{"folders", "permissions", "grant", id1, "--user", id2, "--group", "g", "--level", "view"}, code: 2, err: "name exactly one of --user <id>, --email <address> and --group <name>\n"},
		{name: "grant refuses a bad user id", args: []string{"folders", "permissions", "grant", id1, "--user", "u", "--level", "view"}, code: 2, err: "\"u\" is not a valid id\n"},
		{name: "grant refuses an unknown level", args: []string{"folders", "permissions", "grant", id1, "--group", "g", "--level", "owner"}, code: 2, err: "--level must be one of view, comment, edit, admin\n"},
		{name: "grant refuses a bad folder id", args: []string{"folders", "permissions", "grant", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "grant reports a failing read", args: []string{"folders", "permissions", "grant", id1, "--group", "g", "--level", "view"}, calls: []call{{req: "GET folders/" + id1 + "/permissions", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "grant reports a failing write", args: []string{"folders", "permissions", "grant", id1, "--group", "g", "--level", "view"}, calls: []call{getPerms, {req: "PUT folders/" + id1 + "/permissions", body: `{"entries":[` + adaEntry + `,` + opsEntry + `,{"group":"g","level":"view"}]}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "revoke removes a group",
			args:  []string{"folders", "permissions", "revoke", id1, "--group", "ops"},
			calls: []call{getPerms, {req: "PUT folders/" + id1 + "/permissions", body: `{"entries":[` + adaEntry + `]}`, reply: putReply}},
			out:   "Removed ops from folder " + id1 + "\n",
		},
		{name: "revoke says when the target is not listed", args: []string{"folders", "permissions", "revoke", id1, "--email", "bob@example.com"}, calls: []call{getPerms}, code: 1, err: "bob@example.com is not on the access list of folder " + id1 + "\n"},
		{
			name:  "revoke of the last entry needs --yes",
			args:  []string{"folders", "permissions", "revoke", id1, "--user", id2},
			calls: []call{{req: "GET folders/" + id1 + "/permissions", reply: `{"restricted":true,"entries":[{"kind":"user","user":{"id":"` + id2 + `"},"level":"edit"}]}`}},
			code:  2,
			err:   id2 + " is the last entry, and removing it opens folder " + id1 + " to everyone by role; rerun with --yes\n",
		},
		{
			name:  "revoke of the last entry with --yes opens the folder",
			args:  []string{"folders", "permissions", "revoke", id1, "--user", id2, "--yes"},
			calls: []call{{req: "GET folders/" + id1 + "/permissions", reply: `{"restricted":true,"entries":[{"kind":"user","user":{"id":"` + id2 + `"},"level":"edit"}]}`}, {req: "PUT folders/" + id1 + "/permissions", body: `{"entries":[]}`, reply: putReply}},
			out:   "Removed " + id2 + " from folder " + id1 + "\n",
		},
		{name: "revoke needs a target", args: []string{"folders", "permissions", "revoke", id1}, code: 2, err: "name exactly one of --user <id>, --email <address> and --group <name>\n"},
		{name: "revoke refuses a bad folder id", args: []string{"folders", "permissions", "revoke", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "revoke reports a failing read", args: []string{"folders", "permissions", "revoke", id1, "--group", "g"}, calls: []call{{req: "GET folders/" + id1 + "/permissions", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "open needs --yes", args: []string{"folders", "permissions", "open", id1}, code: 2, err: "opening folder " + id1 + " removes its access list and shows it to everyone by role; rerun with --yes\n"},
		{name: "open clears the list", args: []string{"folders", "permissions", "open", id1, "--yes"}, calls: []call{{req: "PUT folders/" + id1 + "/permissions", body: `{"entries":[]}`, reply: putReply}}, out: "Folder " + id1 + " is open to everyone by role\n"},
		{name: "open refuses a bad id", args: []string{"folders", "permissions", "open", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "admins-only needs --yes", args: []string{"folders", "permissions", "admins-only", id1}, code: 2, err: "folder " + id1 + " will be readable by Admins only, its creator and access list included; rerun with --yes\n"},
		{name: "admins-only sends the flag", args: []string{"folders", "permissions", "admins-only", id1, "--yes"}, calls: []call{{req: "PUT folders/" + id1 + "/permissions", body: `{"entries":[],"admins_only":true}`, reply: putReply}}, out: "Only Admins can read folder " + id1 + "\n"},
		{name: "admins-only refuses a bad id", args: []string{"folders", "permissions", "admins-only", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
	})
}

func TestHealthCommands(t *testing.T) {
	t.Parallel()
	ids := make([]string, 51)
	for i := range ids {
		ids[i] = id1
	}
	runCases(t, []cliCase{
		{
			name: "health lists problems, the recheck note and the job",
			args: []string{"health", "--kind", "no_data", "--folder", id2, "--limit", "5"},
			calls: []call{{req: "GET dashboard-health?folder_id=" + id2 + "&kind=no_data&limit=5", reply: `{"dashboards":[` +
				`{"id":"` + id1 + `","title":"A","folder":{"title":"F"},"state":"outdated","checked_at":"` + at1 + `","problems":[{"kind":"no_data","panel_id":"p1","panel_title":"Lat"},{"kind":"variable_failed","variable":"pod"},{"kind":"query_failed","panel_id":"p2"},{"kind":"unopened"}],"repair":{"outcome":"repaired","version":3}},` +
				`{"id":"` + id2 + `","title":"B","folder":{"title":"F"},"state":"failing","problems":[],"repair":{"outcome":"still_failing","version":4}},` +
				`{"id":"` + id3 + `","title":"C","folder":{"title":"F"},"state":"failing","problems":[],"repair":{"outcome":"proposed"}},` +
				`{"id":"` + id4 + `","title":"D","folder":{"title":"F"},"state":"failing","problems":[],"repair":{"outcome":"failed","error":"no model"}},` +
				`{"id":"` + id4 + `","title":"E","folder":{"title":"F"},"state":"failing","problems":[],"repair":{"outcome":"queued"}}` +
				`],"next_cursor":"n","job":{"running":true}}`}},
			out: tab("ID\tDASHBOARD\tFOLDER\tSTATE\tKIND\tPANEL OR VARIABLE\tCHECKED\tREPAIR",
				id1+"\tA\tF\toutdated\tno_data\tLat (p1)\t2026-01-02T03:04Z\trepaired in version 3",
				id1+"\tA\tF\toutdated\tvariable_failed\t$pod\t2026-01-02T03:04Z\trepaired in version 3",
				id1+"\tA\tF\toutdated\tquery_failed\tp2\t2026-01-02T03:04Z\trepaired in version 3",
				id1+"\tA\tF\toutdated\tunopened\t-\t2026-01-02T03:04Z\trepaired in version 3",
				id2+"\tB\tF\tfailing\t-\t-\t-\trepair saved version 4, still failing",
				id3+"\tC\tF\tfailing\t-\t-\t-\trepair proposed, waiting to be merged",
				id4+"\tD\tF\tfailing\t-\t-\t-\trepair failed: no model",
				id4+"\tE\tF\tfailing\t-\t-\t-\trepair queued") +
				"outdated: the dashboard changed since it was checked and a recheck is pending, so its query, variable and no_data problems belong to an earlier version and may be fixed.\nA health check is running now.\n",
			err: "Showing 5, and more exist. More: --cursor n, or --all for every page.\n",
		},
		{name: "health says when nothing is wrong", args: []string{"health"}, calls: []call{{req: "GET dashboard-health?limit=50", reply: `{"dashboards":[],"next_cursor":null,"job":{"last_finished_at":"` + at1 + `","last_outcome":"succeeded"}}`}}, out: "No dashboard has a health problem.\nLast check finished 2026-01-02T03:04Z: succeeded.\n"},
		{name: "health names an unfinished check", args: []string{"health"}, calls: []call{{req: "GET dashboard-health?limit=50", reply: `{"dashboards":[],"job":{"last_started_at":"` + at1 + `"}}`}}, out: "No dashboard has a health problem.\nLast check started 2026-01-02T03:04Z and did not finish.\n"},
		{name: "health says no check has run", args: []string{"health"}, calls: []call{{req: "GET dashboard-health?limit=50", reply: `{"dashboards":[],"job":{}}`}}, out: "No dashboard has a health problem.\nNo health check has run yet.\n"},
		{name: "health refuses a bad folder", args: []string{"health", "--folder", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "health refuses a bad limit", args: []string{"health", "--limit", "101"}, code: 2, err: "--limit must be 1 to 100\n"},
		{name: "health reports a failing read", args: []string{"health"}, calls: []call{{req: "GET dashboard-health?limit=50", status: 400, reply: `{"error":"bad kind","code":"invalid_request"}`}}, code: 1, err: "bad kind (invalid_request)\n"},
		{
			name:  "repair prints a row per dashboard",
			args:  []string{"health", "repair", id1, id2, id3, id1},
			calls: []call{{req: "POST dashboard-health/repairs", body: `{"dashboard_ids":["` + id1 + `","` + id2 + `","` + id3 + `","` + id1 + `"]}`, status: 202, reply: `{"queued":[{"dashboard_id":"` + id1 + `","request_id":"` + id4 + `"}],"skipped":[{"dashboard_id":"` + id2 + `","reason":"nothing_to_repair"}]}`}},
			out:   tab("DASHBOARD\tRESULT\tRUN", id1+"\tqueued\t"+id4, id2+"\tnothing_to_repair\t-", id3+"\t-\t-"),
		},
		{
			name:  "repair exits 1 when nothing was queued",
			args:  []string{"health", "repair", id2, "--json"},
			calls: []call{{req: "POST dashboard-health/repairs", body: `{"dashboard_ids":["` + id2 + `"]}`, status: 202, reply: `{"queued":[],"skipped":[{"dashboard_id":"` + id2 + `","reason":"nothing_to_repair"}]}`}},
			out:   "{reply:0}\n",
			code:  1,
			err:   `{"error":"no repair was queued","code":"failed"}` + "\n",
		},
		{name: "repair reports a failing request", args: []string{"health", "repair", id2}, calls: []call{{req: "POST dashboard-health/repairs", body: `{"dashboard_ids":["` + id2 + `"]}`, status: 403, reply: `{"error":"` + forbiddenRoleText + `","code":"forbidden_role"}`}}, code: 1, err: forbiddenRoleText + " (forbidden_role)\n" + forbiddenRoleHint + "\n"},
		{name: "repair needs an id", args: []string{"health", "repair"}, code: 2, err: "observebase health repair takes 1 to 50 dashboard ids\n"},
		{name: "repair takes at most 50 ids", args: append([]string{"health", "repair"}, ids...), code: 2, err: "observebase health repair takes 1 to 50 dashboard ids\n"},
		{name: "repair refuses a bad id", args: []string{"health", "repair", id1, "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "run starts a check", args: []string{"health", "run"}, calls: []call{{req: "POST dashboard-health/run", body: `{}`, status: 202, reply: `{"started":true}`}}, out: "Started a health check; results appear as each dashboard is checked.\n"},
		{name: "run --json prints nothing", args: []string{"health", "run", "--json"}, calls: []call{{req: "POST dashboard-health/run", body: `{}`, status: 202, reply: `{"started":true}`}}},
		{name: "run reports a refusal", args: []string{"health", "run"}, calls: []call{{req: "POST dashboard-health/run", body: `{}`, status: 403, reply: `{"error":"admins only","code":"forbidden_role"}`}}, code: 1, err: "admins only (forbidden_role)\n"},
	})
}
