package cli

import "testing"

func TestSessionsList(t *testing.T) {
	xdg := map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg"}
	config := "cfg/observebase/cli.json"
	signedIn := map[string]string{config: `{"server":"{server}","token":"obk_other","user":{"server":"{server}","token":"` + userTestToken + `","id":"` + id1 + `","expires_at":"` + at1 + `","name":"Ada"}}`}
	reply := `{"sessions":[{"id":"` + id1 + `","label":"laptop","access":"write","created_at":"` + at1 + `","expires_at":"` + at1 + `","current":true},{"id":"` + id2 + `","label":null,"access":"read","created_at":"` + at1 + `","expires_at":"` + at1 + `","current":false}]}`
	runCases(t, []cliCase{
		{
			name: "sessions list reads with the user sign-in and marks this one", bare: true, env: xdg, files: signedIn,
			args:  []string{"sessions", "list"},
			calls: []call{{req: "GET me/cli-sessions", asUser: true, reply: reply}},
			out:   tab("ID\tMACHINE\tACCESS\tSIGNED IN\tEXPIRES\tCURRENT", id1+"\tlaptop\twrite\t2026-01-02T03:04Z\t2026-01-02T03:04Z\tthis one", id2+"\t-\tread\t2026-01-02T03:04Z\t2026-01-02T03:04Z\t-"),
		},
		{
			name: "sessions list --json prints the body", bare: true, env: xdg, files: signedIn,
			args:  []string{"sessions", "list", "--json"},
			calls: []call{{req: "GET me/cli-sessions", asUser: true, reply: reply}},
			out:   "{reply:0}\n",
		},
		{
			name:  "sessions list with a key says who may read it",
			args:  []string{"sessions", "list"},
			calls: []call{{req: "GET me/cli-sessions", status: 403, reply: `{"error":"only signed-in users may do this","code":"forbidden"}`}},
			code:  1,
			err:   "only signed-in users may do this (forbidden)\n",
		},
		{
			name: "sessions list needs a user sign-in", bare: true, env: xdg,
			files: map[string]string{config: `{"server":"{server}","token":"obk_other"}`},
			args:  []string{"sessions", "list"},
			code:  1,
			err:   errUserSignIn.Error() + "\n",
		},
	})
}
