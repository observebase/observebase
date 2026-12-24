package cli

import "testing"

func TestWorkspacesMembersAndInstallSuperusers(t *testing.T) {
	t.Parallel()
	ws := `{"id":"` + id1 + `","slug":"payments","name":"Payments","state":"active","member_count":2,"created_at":"` + at1 + `"}`
	member := `{"id":"` + id2 + `","name":"Ada","email":"ada@example.com","role":"admin","role_source":"manual","role_locked":false,"state":"active","joined_at":"` + at1 + `"}`
	runCases(t, []cliCase{
		{
			name:  "workspaces list prints every workspace",
			args:  []string{"workspaces", "list"},
			calls: []call{{req: "GET workspaces?limit=250", reply: `{"workspaces":[` + ws + `]}`}},
			out:   tab("ID\tSLUG\tNAME\tSTATE\tMEMBERS\tCREATED", id1+"\tpayments\tPayments\tactive\t2\t2026-01-02T03:04Z"),
		},
		{
			name:  "workspaces create sends the slug and the name",
			args:  []string{"workspaces", "create", "payments", "--name", " Payments "},
			calls: []call{{req: "POST workspaces", body: `{"slug":"payments","name":"Payments"}`, status: 201, reply: ws}},
			out:   "Created workspace payments (" + id1 + "), now active\n",
		},
		{name: "workspaces create needs a name", args: []string{"workspaces", "create", "payments"}, code: 2, err: "pass --name\n"},
		{
			name:  "workspaces rename changes only the name",
			args:  []string{"workspaces", "rename", id1, "Pay"},
			calls: []call{{req: "PATCH workspaces/" + id1, body: `{"name":"Pay"}`, reply: ws}},
			out:   "Renamed workspace payments (" + id1 + "), now active\n",
		},
		{
			name:  "workspaces suspend asks for the suspended state",
			args:  []string{"workspaces", "suspend", id1},
			calls: []call{{req: "PATCH workspaces/" + id1, body: `{"state":"suspended"}`, reply: `{"id":"` + id1 + `","slug":"payments","state":"suspended"}`}},
			out:   "Suspended workspace payments (" + id1 + "), now suspended\n",
		},
		{
			name:  "workspaces resume asks for the active state",
			args:  []string{"workspaces", "resume", id1},
			calls: []call{{req: "PATCH workspaces/" + id1, body: `{"state":"active"}`, reply: ws}},
			out:   "Resumed workspace payments (" + id1 + "), now active\n",
		},
		{name: "workspaces suspend refuses a bad id", args: []string{"workspaces", "suspend", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "workspaces delete needs --yes", args: []string{"workspaces", "delete", id1}, code: 2, err: "deleting workspace " + id1 + " removes everything saved in it for everyone and cannot be undone; rerun with --yes\n"},
		{
			name:  "workspaces delete marks it deleting",
			args:  []string{"workspaces", "delete", id1, "--yes"},
			calls: []call{{req: "DELETE workspaces/" + id1, reply: `{"id":"` + id1 + `","slug":"payments","state":"deleting"}`}},
			out:   "Deleting workspace payments (" + id1 + "), now deleting\n",
		},
		{
			name:  "workspaces reports a refusal",
			args:  []string{"workspaces", "delete", id1, "--yes"},
			calls: []call{{req: "DELETE workspaces/" + id1, status: 409, reply: `{"error":"the first workspace cannot be deleted","code":"first_workspace"}`}},
			code:  1,
			err:   "the first workspace cannot be deleted (first_workspace)\n",
		},
		{
			name:  "members list pages through a workspace's members",
			args:  []string{"members", "list", id1, "--limit", "1"},
			calls: []call{{req: "GET workspaces/" + id1 + "/members?limit=1", reply: `{"members":[` + member + `],"next_cursor":"n","total_count":2}`}},
			out:   tab("ID\tNAME\tEMAIL\tROLE\tSTATE\tJOINED", id2+"\tAda\tada@example.com\tadmin (manual)\tactive\t2026-01-02T03:04Z"),
			err:   "Page 1 of 2 (2 total). Next: --page 2.\n",
		},
		{
			name:  "members list marks a locked role",
			args:  []string{"members", "list", id1},
			calls: []call{{req: "GET workspaces/" + id1 + "/members?limit=50", reply: `{"members":[{"id":"` + id2 + `","name":"Ada","email":"a@x","role":"viewer","role_source":"group","role_group":"ops","role_locked":true,"state":"active","joined_at":"` + at1 + `"}],"next_cursor":null,"total_count":1}`}},
			out:   tab("ID\tNAME\tEMAIL\tROLE\tSTATE\tJOINED", id2+"\tAda\ta@x\tviewer (group, locked)\tactive\t2026-01-02T03:04Z"),
			err:   "Page 1 of 1 (1 total)\n",
		},
		{
			name:  "members list says when there are none",
			args:  []string{"members", "list", id1},
			calls: []call{{req: "GET workspaces/" + id1 + "/members?limit=50", reply: `{"members":[],"next_cursor":null}`}},
			err:   "The workspace has no members\n",
		},
		{
			name:  "members set puts the role",
			args:  []string{"members", "set", id1, id2, "--role", "Admin"},
			calls: []call{{req: "PUT workspaces/" + id1 + "/members/" + id2, body: `{"role":"admin"}`, reply: member}},
			out:   "Ada is admin in workspace " + id1 + "\n",
		},
		{name: "members set needs a role", args: []string{"members", "set", id1, id2, "--role", "owner"}, code: 2, err: "pass --role admin, editor, commenter, viewer\n"},
		{name: "members set refuses a bad user id", args: []string{"members", "set", id1, "u", "--role", "viewer"}, code: 2, err: "\"u\" is not a valid id\n"},
		{
			name:  "members remove deletes the membership",
			args:  []string{"members", "remove", id1, id2},
			calls: []call{{req: "DELETE workspaces/" + id1 + "/members/" + id2, status: 204}},
			out:   "Removed " + id2 + " from workspace " + id1 + "\n",
		},
		{
			name:  "install-superusers list shows who is a Superuser",
			args:  []string{"install-superusers", "list"},
			calls: []call{{req: "GET install/users?limit=50", reply: `{"users":[{"id":"` + id1 + `","name":"Ada","email":"a@x","state":"active","install_superuser":true,"install_superuser_source":"admin_emails","workspace_count":2,"created_at":"` + at1 + `"},{"id":"` + id2 + `","name":"Bo","email":"b@x","state":"deactivated","install_superuser":false,"install_superuser_source":null,"workspace_count":0,"created_at":"` + at1 + `"}],"next_cursor":null,"total_count":2}`}},
			out:   tab("ID\tNAME\tEMAIL\tSTATE\tINSTALL ADMIN\tWORKSPACES\tFIRST SIGN-IN", id1+"\tAda\ta@x\tactive\tadmin_emails\t2\t2026-01-02T03:04Z", id2+"\tBo\tb@x\tdeactivated\t-\t0\t2026-01-02T03:04Z"),
			err:   "Page 1 of 1 (2 total)\n",
		},
		{
			name:  "install-superusers grant puts the grant",
			args:  []string{"install-superusers", "grant", id2},
			calls: []call{{req: "PUT install-superusers/" + id2, status: 204}},
			out:   id2 + " is a Superuser\n",
		},
		{
			name:  "install-superusers revoke deletes the grant",
			args:  []string{"install-superusers", "revoke", id2},
			calls: []call{{req: "DELETE install-superusers/" + id2, status: 204}},
			out:   id2 + " is not a Superuser\n",
		},
		{
			name:  "install-superusers revoke reports a locked grant",
			args:  []string{"install-superusers", "revoke", id2},
			calls: []call{{req: "DELETE install-superusers/" + id2, status: 409, reply: `{"error":"at least one Superuser must remain","code":"last_admin"}`}},
			code:  1,
			err:   "at least one Superuser must remain (last_admin)\n",
		},
		{
			name:  "install-superusers list marks a Superuser with no recorded source",
			args:  []string{"install-superusers", "list"},
			calls: []call{{req: "GET install/users?limit=50", reply: `{"users":[{"id":"` + id1 + `","name":"Ada","email":"a@x","state":"active","install_superuser":true,"install_superuser_source":null,"workspace_count":1,"created_at":"` + at1 + `"}],"next_cursor":null,"total_count":1}`}},
			out:   tab("ID\tNAME\tEMAIL\tSTATE\tINSTALL ADMIN\tWORKSPACES\tFIRST SIGN-IN", id1+"\tAda\ta@x\tactive\tyes\t1\t2026-01-02T03:04Z"),
			err:   "Page 1 of 1 (1 total)\n",
		},
		{
			name:  "workspaces create reports a taken slug",
			args:  []string{"workspaces", "create", "payments", "--name", "Payments"},
			calls: []call{{req: "POST workspaces", body: `{"slug":"payments","name":"Payments"}`, status: 409, reply: `{"error":"the slug is taken","code":"slug_taken"}`}},
			code:  1,
			err:   "the slug is taken (slug_taken)\n",
		},
		{name: "workspaces rename refuses a bad id", args: []string{"workspaces", "rename", "x", "Pay"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "workspaces delete refuses a bad id", args: []string{"workspaces", "delete", "x", "--yes"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "members list refuses a bad limit", args: []string{"members", "list", id1, "--limit", "251"}, code: 2, err: "--limit must be 1 to 250\n"},
		{name: "members list refuses a bad id", args: []string{"members", "list", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{
			name:  "members list reports an unknown workspace",
			args:  []string{"members", "list", id1},
			calls: []call{{req: "GET workspaces/" + id1 + "/members?limit=50", status: 404, reply: `{"error":"workspace not found","code":"not_found"}`}},
			code:  1,
			err:   "workspace not found (not_found)\n",
		},
		{name: "members set refuses a bad workspace id", args: []string{"members", "set", "w", id2, "--role", "viewer"}, code: 2, err: "\"w\" is not a valid id\n"},
		{name: "members remove refuses a bad id", args: []string{"members", "remove", id1, "u"}, code: 2, err: "\"u\" is not a valid id\n"},
		{
			name:  "members remove reports the last Admin",
			args:  []string{"members", "remove", id1, id2},
			calls: []call{{req: "DELETE workspaces/" + id1 + "/members/" + id2, status: 409, reply: `{"error":"this is the workspace's last active Admin; make someone else an Admin first","code":"last_admin"}`}},
			code:  1,
			err:   "this is the workspace's last active Admin; make someone else an Admin first (last_admin)\n",
		},
		{
			name:  "members set reports the last Admin",
			args:  []string{"members", "set", id1, id2, "--role", "viewer"},
			calls: []call{{req: "PUT workspaces/" + id1 + "/members/" + id2, body: `{"role":"viewer"}`, status: 409, reply: `{"error":"this is the workspace's last active Admin; make someone else an Admin first","code":"last_admin"}`}},
			code:  1,
			err:   "this is the workspace's last active Admin; make someone else an Admin first (last_admin)\n",
		},
		{name: "install-superusers list refuses a bad limit", args: []string{"install-superusers", "list", "--limit", "0"}, code: 2, err: "--limit must be 1 to 250\n"},
		{name: "install-superusers grant refuses a bad id", args: []string{"install-superusers", "grant", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{
			name:  "a single-workspace server has no workspaces routes",
			args:  []string{"workspaces", "list"},
			calls: []call{{req: "GET workspaces?limit=250", status: 404, reply: `{"error":"not found","code":"not_found"}`, loose: true}},
			code:  1,
			err:   msgNoManagement + "\n",
		},
		{
			name:  "an unknown workspace is not mistaken for single mode",
			args:  []string{"workspaces", "resume", id1},
			calls: []call{{req: "PATCH workspaces/" + id1, body: `{"state":"active"}`, status: 404, reply: `{"error":"workspace not found","code":"not_found"}`}},
			code:  1,
			err:   "workspace not found (not_found)\n",
		},
	})
}

func TestUserOnlyCommandsChooseTheirCredential(t *testing.T) {
	config := "cfg/observebase/cli.json"
	xdg := map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg"}
	user := func(server, token string) string {
		return `"user":{"server":"` + server + `","token":"` + token + `","id":"` + id1 + `","expires_at":"` + at1 + `","name":"Ada"}`
	}
	list := call{req: "GET workspaces?limit=250", reply: `{"workspaces":[]}`}
	runCases(t, []cliCase{
		{
			name: "the saved user token is used instead of the saved key", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"{server}","token":"obk_other",` + user("{server}", testKey) + `}`},
			args:  []string{"workspaces", "list"},
			calls: []call{list},
			out:   tab("ID\tSLUG\tNAME\tSTATE\tMEMBERS\tCREATED"),
		},
		{
			name: "--server picks the user token saved for it", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"https://other.example",` + user("{server}", testKey) + `}`},
			args:  []string{"--server", "{server}", "workspaces", "list"},
			calls: []call{list},
			out:   tab("ID\tSLUG\tNAME\tSTATE\tMEMBERS\tCREATED"),
		},
		{
			name: "OBSERVEBASE_TOKEN comes before the user token", bare: true,
			env:   map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg", "OBSERVEBASE_TOKEN": testKey},
			files: map[string]string{config: `{"server":"{server}",` + user("{server}", "obp_other") + `}`},
			args:  []string{"workspaces", "list"},
			calls: []call{list},
			out:   tab("ID\tSLUG\tNAME\tSTATE\tMEMBERS\tCREATED"),
		},
		{
			name: "--token comes before the user token", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"{server}",` + user("{server}", "obp_other") + `}`},
			args:  []string{"--token", testKey, "members", "list", id1},
			calls: []call{{req: "GET workspaces/" + id1 + "/members?limit=50", reply: `{"members":[],"next_cursor":null}`}},
			err:   "The workspace has no members\n",
		},
		{
			name: "a token with a workspace named still manages workspaces at the root", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"{server}"}`},
			args:  []string{"--token", testKey, "--workspace", "acme", "workspaces", "list"},
			calls: []call{list},
			out:   tab("ID\tSLUG\tNAME\tSTATE\tMEMBERS\tCREATED"),
		},
		{
			name: "the user token goes to the root whatever workspace is named", bare: true,
			env:   map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg", "OBSERVEBASE_WORKSPACE": "acme"},
			files: map[string]string{config: `{"server":"{server}",` + user("{server}", testKey) + `}`},
			args:  []string{"--server", "{server}/w/beta", "workspaces", "list"},
			calls: []call{list},
			out:   tab("ID\tSLUG\tNAME\tSTATE\tMEMBERS\tCREATED"),
		},
		{
			name: "audit --install uses the saved user token instead of the saved key", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"{server}","token":"obk_other",` + user("{server}", testKey) + `}`},
			args:  []string{"audit", "search", "--install", "--json"},
			calls: []call{{req: "GET install/audit/events?limit=50", reply: `{"events":[],"next_cursor":null}`}},
			out:   "{reply:0}\n",
		},
		{
			name: "audit without --install keeps the saved key", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"{server}","token":"` + testKey + `",` + user("{server}", "obp_other") + `}`},
			args:  []string{"audit", "show", id1, "--json"},
			calls: []call{{req: "GET audit/events/" + id1, reply: `{}`}},
			out:   "{reply:0}\n",
		},
		{
			name: "a saved key alone is never used", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"{server}","token":"` + testKey + `"}`},
			args:  []string{"install-superusers", "list"},
			code:  1,
			err:   msgUserSignIn + "\n",
		},
		{
			name: "a user token saved for another server is not sent", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"{server}",` + user("https://other.example", testKey) + `}`},
			args:  []string{"workspaces", "list"},
			code:  1,
			err:   msgUserSignIn + "\n",
		},
		{
			name: "an ended user sign-in says to sign in in the browser again", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"{server}",` + user("{server}", userTestToken) + `}`},
			args:  []string{"--json", "workspaces", "list"},
			calls: []call{{req: "GET workspaces?limit=250", asUser: true, status: 401, reply: `{"error":"unauthorized","code":"unauthorized"}`}},
			code:  1,
			err:   `{"error":"` + msgUserSignIn + `","code":"unauthenticated"}` + "\n",
		},
		{
			name: "an unreadable saved file is reported", bare: true, env: xdg,
			files: map[string]string{config: `{`},
			args:  []string{"workspaces", "list"},
			code:  1,
			err:   "{dir}/" + config + " is not a valid CLI config (fix or delete it): unexpected end of JSON input\n",
		},
		{
			name: "no server anywhere is reported", bare: true, env: xdg,
			args: []string{"workspaces", "list"},
			code: 1,
			err:  errNoServer.Error() + "\n",
		},
		{
			name: "a saved user token the CLI cannot send is refused", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"{server}",` + user("{server}", "obp_ bad") + `}`},
			args:  []string{"workspaces", "list"},
			code:  1,
			err:   "the key contains characters a key never has; check it, or run observebase login\n",
		},
		{
			name: "a rejected key keeps the key message", args: []string{"workspaces", "list"},
			calls: []call{{req: "GET workspaces?limit=250", status: 401, reply: `{"error":"unauthorized","code":"unauthorized"}`}},
			code:  1,
			err:   msgSignIn + "\n",
		},
	})
}
