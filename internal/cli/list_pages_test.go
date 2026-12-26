package cli

import "testing"

func TestListReadersFollowEveryPage(t *testing.T) {
	t.Parallel()
	twoPages := func(path, key, first, second string) []call {
		return []call{
			{req: "GET " + path + "?limit=250", reply: `{"` + key + `":[` + first + `],"next_cursor":"c1","total_count":2}`},
			{req: "GET " + path + "?cursor=c1&limit=250", reply: `{"` + key + `":[` + second + `],"next_cursor":null,"total_count":2}`},
		}
	}
	datasource := func(uid string) string {
		return `{"uid":"` + uid + `","type":"loki","name":"` + uid + `","healthy":true,"source":"app","dashboard_count":0,"checked_at":"` + at1 + `"}`
	}
	team := func(id, name string) string { return `{"id":"` + id + `","name":"` + name + `","members":[]}` }
	hook := func(id string) string {
		return `{"id":"` + id + `","name":"Hook","url":"https://hooks.example.com/x","format":"generic","event_types":["run.failed"],"state":"sending","owner":{"label":"Ada"}}`
	}
	source := func(uid string) string {
		return `{"uid":"` + uid + `","name":"` + uid + `","url":"https://docs.example.com/mcp","state":"unchecked","audience":"admins","tools":{"approved":0}}`
	}
	workspace := func(id, slug string) string {
		return `{"id":"` + id + `","slug":"` + slug + `","name":"` + slug + `","state":"active","member_count":1,"created_at":"` + at1 + `"}`
	}
	runCases(t, []cliCase{
		{
			name:  "datasources list reads every page",
			args:  []string{"datasources", "list"},
			calls: twoPages("datasources", "datasources", datasource("a"), datasource("b")),
			out: tab("UID\tTYPE\tNAME\tHEALTH\tSOURCE\tDASHBOARDS\tCHECKED",
				"a\tloki\ta\thealthy\tapp\t0\t2026-01-02T03:04Z",
				"b\tloki\tb\thealthy\tapp\t0\t2026-01-02T03:04Z"),
		},
		{
			name:  "datasources services reads every page of datasources",
			args:  []string{"datasources", "services", "--json"},
			calls: twoPages("datasources", "datasources", `{"uid":"a","type":"other"}`, `{"uid":"b","type":"other"}`),
			out:   `{"sources":[]}` + "\n",
		},
		{
			name:  "teams still names user-groups, which reads every page",
			args:  []string{"teams", "list"},
			calls: twoPages("teams", "teams", team(id1, "SRE"), team(id2, "Ops")),
			out:   tab("ID\tNAME\tMEMBERS\tUSERS", id1+"\tSRE\t0\t", id2+"\tOps\t0\t"),
		},
		{
			name:  "webhooks list reads every page",
			args:  []string{"webhooks", "list"},
			calls: twoPages("webhooks", "webhooks", hook(id1), hook(id2)),
			out: tab("ID\tNAME\tURL\tEVENTS\tSTATUS",
				id1+"\tHook\thttps://hooks.example.com/x\t1\tsending",
				id2+"\tHook\thttps://hooks.example.com/x\t1\tsending"),
		},
		{
			name:  "mcp-sources list reads every page",
			args:  []string{"mcp-sources", "list"},
			calls: twoPages("mcp-sources", "mcp_sources", source("a"), source("b")),
			out: tab("UID\tNAME\tSTATE\tAUDIENCE\tTOOLS\tURL",
				"a\ta\tunchecked\tadmins\t0 approved\thttps://docs.example.com/mcp",
				"b\tb\tunchecked\tadmins\t0 approved\thttps://docs.example.com/mcp"),
		},
		{
			name:  "workspaces list reads every page",
			args:  []string{"workspaces", "list"},
			calls: twoPages("workspaces", "workspaces", workspace(id1, "one"), workspace(id2, "two")),
			out: tab("ID\tSLUG\tNAME\tSTATE\tMEMBERS\tCREATED",
				id1+"\tone\tone\tactive\t1\t2026-01-02T03:04Z",
				id2+"\ttwo\ttwo\tactive\t1\t2026-01-02T03:04Z"),
		},
	})
}
