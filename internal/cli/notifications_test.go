package cli

import "testing"

func TestMailServer(t *testing.T) {
	t.Parallel()
	const server = `{"host":"smtp.example.com","port":587,"security":"starttls","username":"ops","password_set":true,"from_address":"alerts@example.com","allow_private":false}`
	const relay = `{"host":"relay.corp.example","port":25,"security":"none","username":null,"password_set":false,"from_address":"alerts@example.com","allow_private":true}`
	shown := tab("Host\tsmtp.example.com", "Port\t587", "Security\tstarttls", "Username\tops", "Password\tset", "From\talerts@example.com", "Private address\trefused")
	set := []string{"mail-server", "set", "--host", "smtp.example.com", "--from", "alerts@example.com"}
	runCases(t, []cliCase{
		{name: "show prints the server", args: []string{"mail-server", "show"}, calls: []call{{req: "GET mail-server", reply: `{"mail_server":` + server + `,"secret_key_set":true}`}}, out: shown},
		{name: "show says when there is none", args: []string{"mail-server", "show"}, calls: []call{{req: "GET mail-server", reply: `{"mail_server":null,"secret_key_set":true}`}}, err: "No mail server is set\n"},
		{
			name: "set reads the password from standard input", args: append(set, "--username", "ops", "--password-stdin"), stdin: "hunter2\n",
			calls: []call{{req: "PUT mail-server", body: `{"host":"smtp.example.com","port":587,"security":"starttls","from_address":"alerts@example.com","username":"ops","password":"hunter2"}`, reply: server}},
			out:   "Set the mail server\n" + shown,
		},
		{
			name: "set takes a private relay without a sign-in", args: []string{"mail-server", "set", "--host", "relay.corp.example", "--from", "alerts@example.com", "--port", "25", "--security", "none", "--allow-private"},
			calls: []call{{req: "PUT mail-server", body: `{"host":"relay.corp.example","port":25,"security":"none","from_address":"alerts@example.com","allow_private":true}`, reply: relay}},
			out:   "Set the mail server\n" + tab("Host\trelay.corp.example", "Port\t25", "Security\tnone", "Username\t-", "Password\tnot set", "From\talerts@example.com", "Private address\tallowed"),
		},
		{name: "set needs a host and a sender", args: []string{"mail-server", "set", "--host", "smtp.example.com"}, code: 2, err: "pass --host and --from\n"},
		{name: "set needs a username with a password", args: append(set, "--password-stdin"), code: 2, err: "--password-stdin needs --username\n"},
		{name: "set refuses an empty password", args: append(set, "--username", "ops", "--password-stdin"), code: 2, err: "the credential in standard input is empty\n"},
		{name: "set reports a refused host", args: set, calls: []call{{req: "PUT mail-server", body: `{"host":"smtp.example.com","port":587,"security":"starttls","from_address":"alerts@example.com"}`, status: 403, reply: `{"error":"not allowed","code":"outbound_domain_not_allowed"}`}}, code: 1, err: "not allowed (outbound_domain_not_allowed)\nA key cannot change the allowlist: an Admin adds the domain in the web app under Settings, Outbound access, or in OBSERVEBASE_OUTBOUND_DOMAINS on a server that sets it. Then run the command again.\n"},
		{name: "delete removes it", args: []string{"mail-server", "delete"}, calls: []call{{req: "DELETE mail-server", status: 204}}, out: "Removed the mail server\n"},
		{name: "delete reports a missing server", args: []string{"mail-server", "delete"}, calls: []call{{req: "DELETE mail-server", status: 404, reply: `{"error":"no mail server is set","code":"mail_server_missing"}`}}, code: 1, err: "no mail server is set (mail_server_missing)\n"},
		{name: "show needs a key", bare: true, args: []string{"--server", "{server}", "mail-server", "show"}, code: 1, err: msgSignIn + "\n"},
		{name: "set needs a key", bare: true, args: append([]string{"--server", "{server}"}, set...), code: 1, err: msgSignIn + "\n"},
		{name: "delete needs a key", bare: true, args: []string{"--server", "{server}", "mail-server", "delete"}, code: 1, err: msgSignIn + "\n"},
	})
}

func TestNotifications(t *testing.T) {
	t.Parallel()
	list := []string{"notifications", "list"}
	runCases(t, []cliCase{
		{
			name: "list prints what became of each", args: list,
			calls: []call{{req: "GET notifications?limit=20", reply: `{"notifications":[{"user":{"email":"ada@example.com"},"kind":"test","state":"failed","attempts":1,"error_code":"recipient_refused","status_code":550,"created_at":"` + at1 + `"}],"next_cursor":null,"total_count":1}`}},
			out:   tab("WHEN\tUSER\tKIND\tSTATE\tATTEMPTS\tSTATUS\tERROR", when(at1)+"\tada@example.com\ttest\tfailed\t1\t550\trecipient_refused"),
			err:   "Page 1 of 1 (1 total)\n",
		},
		{name: "list says when there are none", args: list, calls: []call{{req: "GET notifications?limit=20", reply: `{"notifications":[],"next_cursor":null,"total_count":0}`}}, err: "No notifications yet\n"},
		{name: "list refuses a page with a cursor", args: append(list, "--page", "2", "--cursor", "x"), code: 2, err: "--page counts from the first row, so it cannot be combined with --cursor or --all\n"},
		{name: "list needs a key", bare: true, args: append([]string{"--server", "{server}"}, list...), code: 1, err: msgSignIn + "\n"},
		{name: "test notifies a user", args: []string{"notifications", "test", "--user", id1}, calls: []call{{req: "POST notifications/test", body: `{"user_id":"` + id1 + `"}`, status: 202, reply: `{"count":1}`}}, out: "Queued 1; see `observebase notifications list`\n"},
		{name: "test notifies a user group", args: []string{"notifications", "test", "--user-group", id1}, calls: []call{{req: "POST notifications/test", body: `{"team_id":"` + id1 + `"}`, status: 202, reply: `{"count":3}`}}, out: "Queued 3; see `observebase notifications list`\n"},
		{name: "test needs one recipient", args: []string{"notifications", "test"}, code: 2, err: "pass --user or --user-group\n"},
		{name: "test refuses a bad id", args: []string{"notifications", "test", "--user", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "test reports a missing mail server", args: []string{"notifications", "test", "--user", id1}, calls: []call{{req: "POST notifications/test", body: `{"user_id":"` + id1 + `"}`, status: 404, reply: `{"error":"no mail server is set","code":"mail_server_missing"}`}}, code: 1, err: "no mail server is set (mail_server_missing)\n"},
		{name: "test needs a key", bare: true, args: []string{"--server", "{server}", "notifications", "test", "--user", id1}, code: 1, err: msgSignIn + "\n"},
	})
}
