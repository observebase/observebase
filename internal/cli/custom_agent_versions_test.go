package cli

import "testing"

func TestCustomAgentVersions(t *testing.T) {
	t.Parallel()
	version := func(number, who, changed string) string {
		return `{"version":` + number + `,"at":"` + at1 + `","actor":{"kind":"user","id":"` + id3 + `","name":` + who + `},"changed":[` + changed + `],"before":null,"after":{}}`
	}
	runCases(t, []cliCase{
		{
			name: "versions lists the changes newest first",
			args: []string{"agents", "versions", id1, "--limit", "2"},
			calls: []call{{req: "GET custom-agents/" + id1 + "/versions?limit=2", reply: `{"versions":[` +
				version("3", `"Ada"`, `"instructions","tools"`) + `,` + version("2", `"Grace"`, `"name"`) + `],"next_cursor":"n","total_count":5}`}},
			out: tab("VERSION\tWHEN\tWHO\tCHANGED",
				"3\t2026-01-02T03:04Z\tAda\tinstructions, tools",
				"2\t2026-01-02T03:04Z\tGrace\tname"),
			err: "Page 1 of 3 (5 total). Next: --page 2.\n",
		},
		{
			name:  "versions asks for a numbered page",
			args:  []string{"agents", "versions", id1, "--limit", "2", "--page", "2"},
			calls: []call{{req: "GET custom-agents/" + id1 + "/versions?limit=2&offset=2", reply: `{"versions":[],"next_cursor":null,"total_count":2}`}},
			out:   tab("VERSION\tWHEN\tWHO\tCHANGED"),
			err:   "Page 2 is past the last page, 1 (2 total).\n",
		},
		{name: "versions refuses a bad limit", args: []string{"agents", "versions", id1, "--limit", "101"}, code: 2, err: "--limit must be 1 to 100\n"},
		{name: "versions refuses a bad id", args: []string{"agents", "versions", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "versions needs a key", bare: true, args: []string{"--server", "{server}", "agents", "versions", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "versions reports a refusal", args: []string{"agents", "versions", id1}, calls: []call{{req: "GET custom-agents/" + id1 + "/versions?limit=50", status: 404, reply: `{"error":"no","code":"not_found"}`}}, code: 1, err: "no (not_found)\n"},
	})
}
