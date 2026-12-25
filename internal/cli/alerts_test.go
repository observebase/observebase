package cli

import "testing"

func TestAlerts(t *testing.T) {
	t.Parallel()
	alert := func(id, title, state, severity string) string {
		return `{"id":"` + id + `","title":"` + title + `","state":"` + state + `","severity":` + severity + `,"service":"checkout","started_at":"` + at1 + `"}`
	}
	first, second := alert(id1, "DiskFull", "firing", `"critical"`), alert(id2, "SlowCarts", "resolved", "null")
	head := "ID\tFIRED\tSTATE\tSEVERITY\tSERVICE\tTITLE"
	diskRow := id1 + "\t2026-01-02T03:04Z\tfiring\tcritical\tcheckout\tDiskFull"
	runCases(t, []cliCase{
		{
			name:  "list prints the alerts and the next page",
			args:  []string{"alerts", "list", "--limit", "2"},
			calls: []call{{req: "GET alerts?limit=2", reply: `{"alerts":[` + first + `,` + second + `],"next_cursor":"n"}`}},
			out:   tab(head, diskRow, id2+"\t2026-01-02T03:04Z\tresolved\t-\tcheckout\tSlowCarts"),
			err:   "Showing 2, and more exist. More: --cursor n, or --all for every page.\n",
		},
		{
			name:  "list narrows by state, severity and service",
			args:  []string{"alerts", "list", "--state", "firing", "--severity", "critical", "--service", "checkout"},
			calls: []call{{req: "GET alerts?limit=50&service=checkout&severity=critical&state=firing", reply: `{"alerts":[` + first + `],"next_cursor":null}`}},
			out:   tab(head, diskRow),
		},
		{name: "list refuses a bad limit", args: []string{"alerts", "list", "--limit", "201"}, code: 2, err: "--limit must be 1 to 200\n"},
		{name: "list needs a key", bare: true, args: []string{"--server", "{server}", "alerts", "list"}, code: 1, err: msgSignIn + "\n"},
		{name: "list reports a failing read", args: []string{"alerts", "list"}, calls: []call{{req: "GET alerts?limit=50", status: 500, reply: `{"error":"internal error","code":"internal"}`}}, code: 1, err: "internal error (internal)\n"},
	})
}
