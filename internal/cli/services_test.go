package cli

import "testing"

func TestServices(t *testing.T) {
	t.Parallel()
	service := func(name, fields string) string {
		return `{"id":"` + id1 + `","name":"` + name + `","owner":null,"links":[],"last_seen_at":null` + fields + `}`
	}
	owned := `{"id":"` + id2 + `","name":"payments","owner":{"kind":"user_group","id":"` + id1 + `","name":"Payments"},"links":[{"title":"Runbook","url":"https://e.com"}],"last_seen_at":"` + at1 + `"`
	runCases(t, []cliCase{
		{
			name:  "list prints the services",
			args:  []string{"services", "list", "--search", "a", "--owner", "user:" + id1, "--limit", "2"},
			calls: []call{{req: "GET services?limit=2&owner=user%3A" + id1 + "&search=a", reply: `{"services":[` + service("cart", "") + `,` + owned + `}],"next_cursor":"n","total_count":3}`}},
			out:   tab("ID\tNAME\tOWNER\tLINKS\tLAST SEEN", id1+"\tcart\t-\t0\t-", id2+"\tpayments\tPayments\t1\t2026-01-02T03:04Z"),
			err:   "Page 1 of 2 (3 total). Next: --page 2.\n",
		},
		{name: "list refuses a bad limit", args: []string{"services", "list", "--limit", "251"}, code: 2, err: "--limit must be 1 to 250\n"},
		{name: "list needs a key", bare: true, args: []string{"--server", "{server}", "services", "list"}, code: 1, err: msgSignIn + "\n"},
		{name: "list reports a failing read", args: []string{"services", "list"}, calls: []call{{req: "GET services?limit=50", status: 400, reply: `{"error":"no","code":"invalid_request"}`}}, code: 1, err: "no (invalid_request)\n"},
		{
			name:  "get prints one service",
			args:  []string{"services", "get", id2},
			calls: []call{{req: "GET services/" + id2, reply: owned + `,"calls":[{"name":"bank","last_seen_at":"` + at1 + `"}],"called_by":[{"name":"web","last_seen_at":"` + at1 + `"}]}`}},
			out:   tab("FIELD\tVALUE", "NAME\tpayments", "OWNER\tPayments", "LAST SEEN\t2026-01-02T03:04Z", "LINK\tRunbook https://e.com", "CALLS\tbank, last seen 2026-01-02T03:04Z", "CALLED BY\tweb, last seen 2026-01-02T03:04Z"),
		},
		{name: "get refuses a bad id", args: []string{"services", "get", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "get needs a key", bare: true, args: []string{"--server", "{server}", "services", "get", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "get reports a missing service", args: []string{"services", "get", id1}, calls: []call{{req: "GET services/" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "map prints the calls",
			args:  []string{"services", "map"},
			calls: []call{{req: "GET services/map", reply: `{"services":[` + service("web", "") + `,` + owned + `}],"dependencies":[{"caller_id":"` + id1 + `","callee_id":"` + id2 + `","last_seen_at":"` + at1 + `"}],"truncated":true}`}},
			out:   tab("CALLER\tCALLEE\tLAST SEEN", "web\tpayments\t2026-01-02T03:04Z"),
			err:   "Only the 1 most recently seen calls are listed.\n",
		},
		{
			name:  "owners prints who can own a service",
			args:  []string{"services", "owners", "ada"},
			calls: []call{{req: "GET services/owners?search=ada", reply: `{"owners":[{"kind":"user","id":"` + id1 + `","name":"Ada","email":"ada@example.com"}]}`}},
			out:   tab("OWNER\tNAME\tEMAIL", "user:"+id1+"\tAda\tada@example.com"),
		},
		{
			name:  "create adds a service",
			args:  []string{"services", "create", "cart", "--owner", "user_group:" + id2, "--link", "Runbook=https://e.com?a=b"},
			calls: []call{{req: "POST services", body: `{"name":"cart","owner":{"kind":"user_group","id":"` + id2 + `"},"links":[{"title":"Runbook","url":"https://e.com?a=b"}]}`, status: 201, reply: service("cart", "")}},
			out:   "Added service cart (" + id1 + ")\n",
		},
		{name: "create refuses a bad owner", args: []string{"services", "create", "cart", "--owner", "ada"}, code: 2, err: "--owner must be user:<id>, user_group:<id> or none\n"},
		{name: "create needs a key", bare: true, args: []string{"--server", "{server}", "services", "create", "cart"}, code: 1, err: msgSignIn + "\n"},
		{name: "create reports a service that exists", args: []string{"services", "create", "cart"}, calls: []call{{req: "POST services", body: `{"name":"cart"}`, status: 409, reply: `{"error":"a service with this name exists","code":"service_exists"}`}}, code: 1, err: "a service with this name exists (service_exists)\n"},
		{name: "update removes the owner and the links", args: []string{"services", "update", id1, "--owner", "none", "--link", ""}, calls: []call{{req: "PATCH services/" + id1, body: `{"owner":null,"links":[]}`, reply: service("cart", "")}}, out: "Updated service cart (" + id1 + ")\n"},
		{name: "update needs a change", args: []string{"services", "update", id1}, code: 2, err: "give --owner, --link or both\n"},
		{name: "update refuses a bad link", args: []string{"services", "update", id1, "--link", "Runbook"}, code: 2, err: "--link must be title=address\n"},
		{name: "update refuses a bad id", args: []string{"services", "update", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "update needs a key", bare: true, args: []string{"--server", "{server}", "services", "update", id1, "--owner", "none"}, code: 1, err: msgSignIn + "\n"},
		{name: "update reports a refused change", args: []string{"services", "update", id1, "--owner", "none"}, calls: []call{{req: "PATCH services/" + id1, body: `{"owner":null}`, status: 403, reply: `{"error":"no","code":"forbidden"}`}}, code: 1, err: "no (forbidden)\n"},
		{name: "delete deletes it", args: []string{"services", "delete", id1}, calls: []call{{req: "DELETE services/" + id1, status: 204}}, out: "Deleted service " + id1 + "\n"},
		{name: "delete refuses a bad id", args: []string{"services", "delete", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "delete needs a key", bare: true, args: []string{"--server", "{server}", "services", "delete", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "delete reports a missing service", args: []string{"services", "delete", id1}, calls: []call{{req: "DELETE services/" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
	})
}
