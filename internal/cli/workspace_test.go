package cli

import (
	"strings"
	"testing"
	"time"
)

func TestAnnotations(t *testing.T) {
	t.Parallel()
	future := "2999-01-01T00:00:00Z"
	long := strings.Repeat("n", 70)
	runCases(t, []cliCase{
		{
			name:  "annotate marks one dashboard at a time with tags",
			args:  []string{"annotate", "Deploy", "v1", "--dashboard", id1, "--tags", "deploy, checkout,,", "--at", at1},
			calls: []call{{req: "POST annotations", body: `{"text":"Deploy v1","tags":["deploy","checkout"],"dashboard_id":"` + id1 + `","time_from":"` + at1 + `"}`, status: 201, reply: `{"id":"` + id2 + `","dashboard_id":"` + id1 + `","time_from":"` + at1 + `"}`}},
			out:   "Added annotation " + id2 + " at 2026-01-02T03:04Z on dashboard " + id1 + "\n",
		},
		{
			name:  "annotate now marks every dashboard",
			args:  []string{"annotate", "Failover", "--at", "now"},
			calls: []call{{req: "POST annotations", body: `{"text":"Failover","tags":[]}`, status: 201, reply: `{"id":"` + id2 + `","dashboard_id":null,"time_from":"` + at1 + `"}`}},
			out:   "Added annotation " + id2 + " at 2026-01-02T03:04Z on every dashboard\n",
		},
		{
			name:  "annotate warns of a time far in the future",
			args:  []string{"annotate", "Later", "--at", future},
			calls: []call{{req: "POST annotations", body: `{"text":"Later","tags":[],"time_from":"` + future + `"}`, status: 201, reply: `{"id":"` + id2 + `","dashboard_id":null,"time_from":"` + future + `"}`}},
			out:   "Added annotation " + id2 + " at 2999-01-01T00:00Z on every dashboard\n",
			err:   "--at " + future + " is more than a day in the future, so charts will not show the marker until then; check the year and the time zone\n",
		},
		{name: "annotate --json prints the body", args: []string{"--json", "annotate", "x"}, calls: []call{{req: "POST annotations", body: `{"text":"x","tags":[]}`, status: 201, reply: `{"id":"` + id2 + `"}`}}, out: "{reply:0}\n"},
		{name: "annotate refuses a bad time", args: []string{"annotate", "x", "--at", "now-0m"}, code: 2, err: "--at \"now-0m\" is not a time; use now, now-<N> with s, m, h or d such as now-15m, or an RFC 3339 time such as 2026-11-01T10:00:00Z\n"},
		{name: "annotate refuses a bad dashboard", args: []string{"annotate", "x", "--dashboard", "d"}, code: 2, err: "\"d\" is not a valid id\n"},
		{name: "annotate needs text", args: []string{"annotate"}, code: 2, err: "observebase annotate takes the annotation text\n"},
		{name: "annotate needs a key", bare: true, args: []string{"--server", "{server}", "annotate", "x"}, code: 1, err: msgSignIn + "\n"},
		{name: "annotate reports a failing write", args: []string{"annotate", "x"}, calls: []call{{req: "POST annotations", body: `{"text":"x","tags":[]}`, status: 403, reply: `{"error":"no","code":"forbidden"}`}}, code: 1, err: "no (forbidden)\n"},
		{
			name:  "list prints a window of annotations",
			args:  []string{"annotations", "list", "--dashboard", id1, "--from", at1, "--to", at1, "--tag", "deploy", "--tag", "db"},
			calls: []call{{req: "GET annotations?dashboard_id=" + id1 + "&from=2026-01-02T03%3A04%3A05Z&limit=50&tags=deploy%2Cdb&to=2026-01-02T03%3A04%3A05Z", reply: `{"annotations":[{"id":"` + id2 + `","dashboard_id":"` + id1 + `","time_from":"` + at1 + `","text":"` + long + `","tags":["deploy","db"]},{"id":"` + id3 + `","dashboard_id":null,"time_from":"` + at1 + `","text":"x","tags":[]}],"next_cursor":"n"}`}},
			out:   tab("ID\tTIME\tDASHBOARD\tTAGS\tTEXT", id2+"\t2026-01-02T03:04Z\t"+id1+"\tdeploy,db\t"+strings.Repeat("n", 59)+"…", id3+"\t2026-01-02T03:04Z\t-\t-\tx"),
			err:   "Showing 2, and more exist. More: --cursor n, or --all for every page.\n",
		},
		{name: "list refuses a bad dashboard", args: []string{"annotations", "list", "--dashboard", "d"}, code: 2, err: "\"d\" is not a valid id\n"},
		{name: "list refuses a bad limit", args: []string{"annotations", "list", "--limit", "501"}, code: 2, err: "--limit must be 1 to 500\n"},
		{name: "list needs a key", bare: true, args: []string{"--server", "{server}", "annotations", "list"}, code: 1, err: msgSignIn + "\n"},
		{name: "list reports a failing read", args: []string{"annotations", "list"}, calls: []call{{req: "GET annotations?limit=50", status: 400, reply: `{"error":"bad","code":"invalid_request"}`}}, code: 1, err: "bad (invalid_request)\n"},
		{name: "update changes the text and clears the tags", args: []string{"annotations", "update", id2, "--text", "New", "--tags", ""}, calls: []call{{req: "PATCH annotations/" + id2, body: `{"text":"New","tags":[]}`, reply: `{"id":"` + id2 + `"}`}}, out: "Updated annotation " + id2 + "\n"},
		{name: "update needs a change", args: []string{"annotations", "update", id2}, code: 2, err: "give --text, --tags or both\n"},
		{name: "update refuses a bad id", args: []string{"annotations", "update", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "delete deletes it", args: []string{"annotations", "delete", id2}, calls: []call{{req: "DELETE annotations/" + id2, status: 204}}, out: "Deleted annotation " + id2 + "\n"},
		{name: "delete refuses a bad id", args: []string{"annotations", "delete", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
	})
}

func TestParseAt(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for raw, want := range map[string]string{"": "", "now": "", "now-15m": "2026-01-02T02:49:05Z", "now-2h": "2026-01-02T01:04:05Z", "now-1d": "2026-01-01T03:04:05Z", "now-30s": "2026-01-02T03:03:35Z", at1: at1} {
		got, err := parseAt(raw, now)
		if err != nil || (got == nil) != (want == "") || (got != nil && *got != want) {
			t.Errorf("parseAt(%q) = %v, %v; want %q", raw, got, err, want)
		}
	}
	for _, at := range []string{"2026-01-03T03:04:05Z", "later"} {
		if warning := futureWarning(&at, now); warning != "" {
			t.Errorf("futureWarning(%q) = %q; want none", at, warning)
		}
	}
}

func TestAccessRequests(t *testing.T) {
	t.Parallel()
	request := func(general bool) string {
		g := "false"
		if general {
			g = "true"
		}
		return `{"id":"` + id1 + `","object":{"kind":"dashboard","id":"` + id2 + `","title":"Shop"},"folder":{"title":"Ops","general":` + g + `},"requested_by":{"kind":"user","id":"` + id3 + `","name":"Ada"},"note":"on call","created_at":"` + at1 + `"}`
	}
	runCases(t, []cliCase{
		{
			name:  "request asks for comment access with a note",
			args:  []string{"access", "request", "dashboard:" + id2, "--note", "on call"},
			calls: []call{{req: "POST access-requests", body: `{"object":{"kind":"dashboard","id":"` + id2 + `"},"note":"on call"}`, status: 201, reply: request(false)}},
			out:   "Asked for comment access to dashboard Shop; the users who manage its folder will see it in their inbox\n",
		},
		{name: "request asks without a note", args: []string{"access", "request", "observation:" + id2, "--json"}, calls: []call{{req: "POST access-requests", body: `{"object":{"kind":"observation","id":"` + id2 + `"}}`, status: 201, reply: request(false)}}, out: "{reply:0}\n"},
		{name: "request refuses an unknown kind", args: []string{"access", "request", "folder:" + id2}, code: 2, err: "\"folder:" + id2 + "\" is not <kind>:<id> with kind dashboard or observation\n"},
		{name: "request reports an open request", args: []string{"access", "request", "dashboard:" + id2}, calls: []call{{req: "POST access-requests", body: `{"object":{"kind":"dashboard","id":"` + id2 + `"}}`, status: 409, reply: `{"error":"open","code":"request_open"}`}}, code: 1, err: "open (request_open)\n"},
		{name: "request reports an unreadable reply", args: []string{"access", "request", "dashboard:" + id2}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{
			name:  "requests lists the open requests and explains General",
			args:  []string{"access", "requests"},
			calls: []call{{req: "GET access-requests", reply: `{"items":[` + request(false) + `,` + request(true) + `]}`}},
			out:   tab("ASKED\tWHO\tWHO ID\tOBJECT\tTITLE\tFOLDER\tNOTE", "2026-01-02T03:04Z\tAda\tuser:"+id3+"\tdashboard:"+id2+"\tShop\tOps\ton call", "2026-01-02T03:04Z\tAda\tuser:"+id3+"\tdashboard:"+id2+"\tShop\tOps\ton call"),
			err:   "General takes no folder entry, so a request there cannot be granted with folders permissions: raise the user's role on the Users page, or move the object to a folder first (observebase dashboards move, observebase observations move)\n",
		},
		{name: "requests says when there are none", args: []string{"access", "requests"}, calls: []call{{req: "GET access-requests", reply: `{"items":[]}`}}, out: "No open access requests on folders you manage.\n"},
		{name: "requests reports an unreadable reply", args: []string{"access", "requests"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
	})
}

func TestSearch(t *testing.T) {
	t.Parallel()
	runCases(t, []cliCase{
		{
			name:  "search prints the results with their snippets",
			args:  []string{"search", "checkout", "latency", "--kind", "dashboard", "--kind", "comment", "--limit", "5"},
			calls: []call{{req: "GET search?kind=dashboard&kind=comment&limit=5&q=checkout+latency", reply: `{"results":[{"kind":"dashboard","title":"Shop","snippet":[{"text":" checkout "},{"text":"latency"}],"url":"{server}/d/x","folder":{"title":"Ops"}},{"kind":"comment","title":"C","snippet":[],"url":null,"folder":null}],"next_cursor":"n"}`}},
			out:   "dashboard  Shop  Ops  {server}/d/x\n    checkout latency\ncomment  C  no folder  no page\n",
			err:   "Showing 2, and more exist. More: --cursor n, or --all for every page.\n",
		},
		{name: "search continues from a cursor", args: []string{"search", "x", "--cursor", "c"}, calls: []call{{req: "GET search?cursor=c&limit=20&q=x", reply: `{"results":[],"next_cursor":null}`}}, out: "No results.\n"},
		{name: "search refuses an unknown kind", args: []string{"search", "x", "--kind", "folder"}, code: 2, err: "--kind must be one of dashboard, annotation, observation, comment, saved_search, knowledge, not \"folder\"\n"},
		{name: "search refuses a bad limit", args: []string{"search", "x", "--limit", "51"}, code: 2, err: "--limit must be 1 to 50\n"},
		{name: "search refuses --all with --cursor", args: []string{"search", "x", "--all", "--cursor", "c"}, code: 2, err: "--all reads every page from the start, so it cannot be combined with --cursor\n"},
		{name: "search needs words", args: []string{"search"}, code: 2, err: "observebase search takes at least one word to search for\n"},
		{name: "search needs a key", bare: true, args: []string{"--server", "{server}", "search", "x"}, code: 1, err: msgSignIn + "\n"},
		{name: "search reports a failing read", args: []string{"search", "x"}, calls: []call{{req: "GET search?limit=20&q=x", status: 400, reply: `{"error":"bad","code":"invalid_request"}`}}, code: 1, err: "bad (invalid_request)\n"},
	})
}

func TestTeamsAndUsers(t *testing.T) {
	t.Parallel()
	team := `{"id":"` + id1 + `","name":"SRE","members":[{"id":"` + id2 + `","name":"Ada","email":"ada@example.com"},{"id":"` + id3 + `","name":"","email":"bo@example.com"}]}`
	teamOut := tab("ID\t"+id1, "Members\tAda, bo@example.com")
	invite := `{"id":"` + id2 + `","email":"new@example.com","role":"viewer","invited_by":"Ada","created_at":"` + at1 + `","sign_in_url":"{server}/login"}`
	runCases(t, []cliCase{
		{name: "user-groups list prints the user groups", args: []string{"user-groups", "list"}, calls: []call{{req: "GET teams?limit=250", reply: `{"teams":[` + team + `]}`}}, out: tab("ID\tNAME\tMEMBERS\tUSERS", id1+"\tSRE\t2\tAda, bo@example.com")},
		{name: "user-groups list says when there are none", args: []string{"user-groups", "list"}, calls: []call{{req: "GET teams?limit=250", reply: `{"teams":[]}`}}, err: "No user groups yet\n"},
		{name: "user-groups list reports a failing read", args: []string{"user-groups", "list"}, calls: []call{{req: "GET teams?limit=250", status: 403, reply: `{"error":"admins only","code":"forbidden"}`}}, code: 1, err: "admins only (forbidden)\n"},
		{name: "user-groups create creates one", args: []string{"user-groups", "create", "SRE"}, calls: []call{{req: "POST teams", body: `{"name":"SRE"}`, status: 201, reply: team}}, out: "Created user group SRE\n" + teamOut},
		{name: "user-groups create --json prints the body", args: []string{"--json", "user-groups", "create", "SRE"}, calls: []call{{req: "POST teams", body: `{"name":"SRE"}`, status: 201, reply: team}}, out: "{reply:0}\n"},
		{name: "user-groups create reports a conflict", args: []string{"user-groups", "create", "SRE"}, calls: []call{{req: "POST teams", body: `{"name":"SRE"}`, status: 409, reply: `{"error":"taken","code":"conflict"}`}}, code: 1, err: "taken (conflict)\n"},
		{name: "user-groups create needs a key", bare: true, args: []string{"--server", "{server}", "teams", "create", "SRE"}, code: 1, err: msgSignIn + "\n"},
		{name: "user-groups get shows one", args: []string{"user-groups", "get", id1}, calls: []call{{req: "GET teams/" + id1, reply: team}}, out: tab("ID\t"+id1, "Name\tSRE", "Members\tAda, bo@example.com")},
		{name: "user-groups get refuses a bad id", args: []string{"user-groups", "get", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "user-groups get reports a missing user group", args: []string{"user-groups", "get", id1}, calls: []call{{req: "GET teams/" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "user-groups rename renames one", args: []string{"user-groups", "rename", id1, "Platform"}, calls: []call{{req: "PATCH teams/" + id1, body: `{"name":"Platform"}`, reply: team}}, out: "Renamed user group to SRE\n" + teamOut},
		{name: "user-groups rename reports a conflict", args: []string{"user-groups", "rename", id1, "Ops"}, calls: []call{{req: "PATCH teams/" + id1, body: `{"name":"Ops"}`, status: 409, reply: `{"error":"taken","code":"team_exists"}`}}, code: 1, err: "taken (team_exists)\n"},
		{name: "user-groups rename refuses a bad id", args: []string{"user-groups", "rename", "x", "Ops"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "user-groups delete deletes one", args: []string{"user-groups", "delete", id1}, calls: []call{{req: "DELETE teams/" + id1, status: 204}}, out: "Deleted user group " + id1 + "\n"},
		{name: "user-groups delete --json prints nothing", args: []string{"--json", "user-groups", "delete", id1}, calls: []call{{req: "DELETE teams/" + id1, status: 204}}},
		{name: "user-groups delete refuses a bad id", args: []string{"user-groups", "delete", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "user-groups delete needs a key", bare: true, args: []string{"--server", "{server}", "teams", "delete", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "user-groups delete reports a missing user group", args: []string{"user-groups", "delete", id1}, calls: []call{{req: "DELETE teams/" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "user-groups add adds a member", args: []string{"user-groups", "add", id1, id2}, calls: []call{{req: "PUT teams/" + id1 + "/members/" + id2, reply: team}}, out: "Added to user group SRE\n" + teamOut},
		{name: "user-groups remove removes a member", args: []string{"user-groups", "remove", id1, id2}, calls: []call{{req: "DELETE teams/" + id1 + "/members/" + id2, reply: team}}, out: "Removed from user group SRE\n" + teamOut},
		{name: "user-groups add refuses a bad user", args: []string{"user-groups", "add", id1, "p"}, code: 2, err: "\"p\" is not a valid id\n"},
		{name: "user-groups add refuses a bad user group", args: []string{"user-groups", "add", "t", id2}, code: 2, err: "\"t\" is not a valid id\n"},
		{name: "user-groups add needs a key", bare: true, args: []string{"--server", "{server}", "teams", "add", id1, id2}, code: 1, err: msgSignIn + "\n"},
		{name: "user-groups add reports a missing user group", args: []string{"user-groups", "add", id1, id2}, calls: []call{{req: "PUT teams/" + id1 + "/members/" + id2, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "users list prints everyone",
			args:  []string{"users", "list", "--limit", "2"},
			calls: []call{{req: "GET users?limit=2", reply: `{"users":[{"id":"` + id2 + `","name":"Ada","email":"ada@example.com","role":"admin","last_seen_at":"` + at1 + `","deactivated_at":null},{"id":"` + id3 + `","name":"Bo","email":"bo@example.com","role":"viewer","last_seen_at":"` + at1 + `","deactivated_at":"` + at1 + `"}],"next_cursor":"n","total_count":3}`}},
			out:   tab("ID\tNAME\tEMAIL\tROLE\tSTATUS\tLAST ACTIVE", id2+"\tAda\tada@example.com\tadmin\tactive\t2026-01-02T03:04Z", id3+"\tBo\tbo@example.com\tviewer\tdeactivated\t2026-01-02T03:04Z"),
			err:   "Page 1 of 2 (3 total). Next: --page 2.\n",
		},
		{name: "users list says when nobody has signed in", args: []string{"users", "list"}, calls: []call{{req: "GET users?limit=50", reply: `{"users":[],"next_cursor":null}`}}, err: "Nobody has signed in yet\n"},
		{name: "users list refuses a bad limit", args: []string{"users", "list", "--limit", "0"}, code: 2, err: "--limit must be 1 to 250\n"},
		{name: "users list needs a key", bare: true, args: []string{"--server", "{server}", "users", "list"}, code: 1, err: msgSignIn + "\n"},
		{name: "users list reports a failing read", args: []string{"users", "list"}, calls: []call{{req: "GET users?limit=50", status: 403, reply: `{"error":"admins only","code":"forbidden"}`}}, code: 1, err: "admins only (forbidden)\n"},
		{name: "users invite invites an email", args: []string{"users", "invite", "new@example.com", "--role", " Viewer "}, calls: []call{{req: "POST invites", body: `{"email":"new@example.com","role":"viewer"}`, status: 201, reply: invite}}, out: "Invited new@example.com as viewer\n" + tab("ID\t"+id2, "Sign-in link\t{server}/login")},
		{name: "users invite needs a role", args: []string{"users", "invite", "new@example.com"}, code: 2, err: "pass --role admin, editor, commenter, viewer\n"},
		{name: "users invite needs a key", bare: true, args: []string{"--server", "{server}", "users", "invite", "a@b.c", "--role", "admin"}, code: 1, err: msgSignIn + "\n"},
		{name: "users invite reports a failing write", args: []string{"users", "invite", "a@b.c", "--role", "admin"}, calls: []call{{req: "POST invites", body: `{"email":"a@b.c","role":"admin"}`, status: 409, reply: `{"error":"member","code":"already_member"}`}}, code: 1, err: "member (already_member)\n"},
		{name: "users invites lists pending invites", args: []string{"users", "invites"}, calls: []call{{req: "GET invites?limit=50", reply: `{"invites":[` + invite + `],"next_cursor":null,"total_count":1}`}}, out: tab("ID\tEMAIL\tROLE\tINVITED BY\tINVITED", id2+"\tnew@example.com\tviewer\tAda\t2026-01-02T03:04Z"), err: "Page 1 of 1 (1 total)\n"},
		{name: "users invites says when there are none", args: []string{"users", "invites"}, calls: []call{{req: "GET invites?limit=50", reply: `{"invites":[],"next_cursor":null}`}}, err: "No pending invites\n"},
		{name: "users invites refuses --all with --cursor", args: []string{"users", "invites", "--all", "--cursor", "c"}, code: 2, err: "--all reads every page from the start, so it cannot be combined with --cursor\n"},
		{name: "users invites needs a key", bare: true, args: []string{"--server", "{server}", "users", "invites"}, code: 1, err: msgSignIn + "\n"},
		{name: "users invites reports a failing read", args: []string{"users", "invites"}, calls: []call{{req: "GET invites?limit=50", status: 403, reply: `{"error":"admins only","code":"forbidden"}`}}, code: 1, err: "admins only (forbidden)\n"},
		{name: "users uninvite withdraws an invite", args: []string{"users", "uninvite", id2}, calls: []call{{req: "DELETE invites/" + id2, status: 204}}, out: "Withdrew invite " + id2 + "\n"},
		{name: "users uninvite --json prints nothing", args: []string{"--json", "users", "uninvite", id2}, calls: []call{{req: "DELETE invites/" + id2, status: 204}}},
		{name: "users uninvite refuses a bad id", args: []string{"users", "uninvite", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "users uninvite needs a key", bare: true, args: []string{"--server", "{server}", "users", "uninvite", id2}, code: 1, err: msgSignIn + "\n"},
		{name: "users uninvite reports a missing invite", args: []string{"users", "uninvite", id2}, calls: []call{{req: "DELETE invites/" + id2, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
	})
}
