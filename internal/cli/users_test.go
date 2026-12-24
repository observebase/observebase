package cli

import "testing"

func TestUserLifecycle(t *testing.T) {
	t.Parallel()
	user := func(state, deactivatedAt string) string {
		return `{"id":"` + id2 + `","name":"Bo","email":"bo@example.com","role":"editor","last_seen_at":"` + at1 + `","deactivated_at":` + deactivatedAt + `,"state":"` + state + `","allowed_actions":[]}`
	}
	runCases(t, []cliCase{
		{
			name:  "deactivate prints the deactivated user",
			args:  []string{"users", "deactivate", id2},
			calls: []call{{req: "POST users/" + id2 + "/deactivate", reply: user("deactivated", `"`+at1+`"`)}},
			out:   "Deactivated Bo (" + id2 + ")\n",
		},
		{
			name:  "deactivate names the id when the user is in no workspace of the request",
			args:  []string{"users", "deactivate", id2},
			calls: []call{{req: "POST users/" + id2 + "/deactivate", status: 204}},
			out:   "Deactivated user " + id2 + "\n",
		},
		{
			name:  "deactivate --json prints the user",
			args:  []string{"--json", "users", "deactivate", id2},
			calls: []call{{req: "POST users/" + id2 + "/deactivate", reply: user("deactivated", `"`+at1+`"`)}},
			out:   "{reply:0}\n",
		},
		{
			name:  "deactivate --json prints nothing for no user",
			args:  []string{"--json", "users", "deactivate", id2},
			calls: []call{{req: "POST users/" + id2 + "/deactivate", status: 204}},
		},
		{
			name:  "deactivate reports deactivating yourself",
			args:  []string{"users", "deactivate", id2},
			calls: []call{{req: "POST users/" + id2 + "/deactivate", status: 409, reply: `{"error":"you cannot deactivate yourself","code":"cannot_deactivate_self","state":"active","allowed_actions":[]}`}},
			code:  1,
			err:   "you cannot deactivate yourself (cannot_deactivate_self)\n",
		},
		{
			name:  "deactivate reports a key, which the server refuses",
			args:  []string{"users", "deactivate", id2},
			calls: []call{{req: "POST users/" + id2 + "/deactivate", status: 403, reply: `{"error":"service accounts cannot use this endpoint","code":"forbidden"}`}},
			code:  1,
			err:   "service accounts cannot use this endpoint (forbidden)\n",
		},
		{
			name:  "reactivate prints the active user",
			args:  []string{"users", "reactivate", id2},
			calls: []call{{req: "POST users/" + id2 + "/reactivate", reply: user("active", "null")}},
			out:   "Reactivated Bo (" + id2 + ")\n",
		},
		{
			name:  "reactivate reports an unknown user",
			args:  []string{"users", "reactivate", id2},
			calls: []call{{req: "POST users/" + id2 + "/reactivate", status: 404, reply: `{"error":"user not found","code":"not_found"}`}},
			code:  1,
			err:   "user not found (not_found)\n",
		},
		{
			name:  "sign-out deletes every session of the user",
			args:  []string{"users", "sign-out", id2},
			calls: []call{{req: "DELETE users/" + id2 + "/sessions", status: 204}},
			out:   "Signed user " + id2 + " out everywhere\n",
		},
		{
			name:  "sign-out --json prints nothing",
			args:  []string{"--json", "users", "sign-out", id2},
			calls: []call{{req: "DELETE users/" + id2 + "/sessions", status: 204}},
		},
		{
			name: "remove needs --yes and says what is kept",
			args: []string{"users", "remove", id2},
			code: 2,
			err:  "removing user " + id2 + " deletes them and their My Dashboards for good. " + removeUserKeeps + " Rerun with --yes\n",
		},
		{
			name:  "remove deletes the user and says what is kept",
			args:  []string{"users", "remove", id2, "--yes"},
			calls: []call{{req: "DELETE users/" + id2, status: 204}},
			out:   "Removed user " + id2 + " and their My Dashboards. " + removeUserKeeps + "\n",
		},
		{
			name:  "remove --json prints nothing",
			args:  []string{"--json", "users", "remove", id2, "--yes"},
			calls: []call{{req: "DELETE users/" + id2, status: 204}},
		},
		{
			name:  "remove reports an active user",
			args:  []string{"users", "remove", id2, "--yes"},
			calls: []call{{req: "DELETE users/" + id2, status: 409, reply: `{"error":"deactivate this user first; only a deactivated user can be removed","code":"not_deactivated","state":"active","allowed_actions":["deactivate"]}`}},
			code:  1,
			err:   "deactivate this user first; only a deactivated user can be removed (not_deactivated)\n",
		},
		{name: "deactivate refuses a bad id", args: []string{"users", "deactivate", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "reactivate refuses a bad id", args: []string{"users", "reactivate", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "sign-out refuses a bad id", args: []string{"users", "sign-out", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "remove refuses a bad id", args: []string{"users", "remove", "x", "--yes"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "remove takes one id", args: []string{"users", "remove", "--yes"}, code: 2, err: "observebase users remove takes one user id\n"},
	})
}

func TestUserLifecycleUsesTheUserSignIn(t *testing.T) {
	config := "cfg/observebase/cli.json"
	xdg := map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg"}
	user := `"user":{"server":"{server}","token":"` + testKey + `","id":"` + id1 + `","expires_at":"` + at1 + `","name":"Ada"}`
	runCases(t, []cliCase{
		{
			name: "the saved user token is used instead of the saved key", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"{server}","token":"obk_other",` + user + `}`},
			args:  []string{"users", "sign-out", id2},
			calls: []call{{req: "DELETE users/" + id2 + "/sessions", status: 204}},
			out:   "Signed user " + id2 + " out everywhere\n",
		},
		{
			name: "the user token goes to the root whatever workspace is named", bare: true,
			env:   map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg", "OBSERVEBASE_WORKSPACE": "acme"},
			files: map[string]string{config: `{"server":"{server}",` + user + `}`},
			args:  []string{"--server", "{server}/w/beta", "users", "remove", id2, "--yes"},
			calls: []call{{req: "DELETE users/" + id2, status: 204}},
			out:   "Removed user " + id2 + " and their My Dashboards. " + removeUserKeeps + "\n",
		},
		{
			name: "a saved key alone is never used", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"{server}","token":"` + testKey + `"}`},
			args:  []string{"users", "deactivate", id2},
			code:  1,
			err:   msgUserSignIn + "\n",
		},
	})
}
