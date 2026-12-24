package cli

import (
	"strconv"
	"testing"
)

func TestGrafanaImport(t *testing.T) {
	t.Parallel()
	imports := "grafana/" + id1 + "/imports"
	poll := "GET " + imports + "/" + id2
	sync := func(state string, fields string) string {
		return `{"id":"` + id2 + `","connection_id":"` + id1 + `","status":"` + state + `","state":"` + state + `","total":5,"done":3,"failed":0,"skipped":1,"error":null,"results":[]` + fields + `}`
	}
	result := func(uid, outcome string, unverified int, failure string) string {
		return `{"uid":"` + uid + `","title":"Board ` + uid + `","outcome":"` + outcome + `","unverified_panels":` + strconv.Itoa(unverified) + `,"error":` + failure + `}`
	}
	unavailable := call{req: poll, status: 500, reply: `{"error":"busy","code":"internal"}`}
	runCases(t, []cliCase{
		{
			name:  "import without folders lists them to choose from",
			args:  []string{"grafana", "import", id1},
			calls: []call{{req: "GET grafana/" + id1 + "/folders?limit=250", reply: `{"folders":[{"uid":"general","title":"General","dashboards":4}],"next_cursor":"c1","total_count":2}`}, {req: "GET grafana/" + id1 + "/folders?cursor=c1&limit=250", reply: `{"folders":[{"uid":"platform","title":"Platform","dashboards":12}],"next_cursor":null,"total_count":2}`}},
			code:  2,
			out:   tab("UID\tTITLE\tDASHBOARDS", "general\tGeneral\t4", "platform\tPlatform\t12"),
			err:   "choose folders with --folders <uid,...> or import everything with --all\n",
		},
		{
			name:  "import without folders prints them as JSON",
			args:  []string{"--json", "grafana", "import", id1},
			calls: []call{{req: "GET grafana/" + id1 + "/folders?limit=250", reply: `{"folders":[],"next_cursor":null,"total_count":0}`}},
			code:  2,
			out:   "{reply:0}\n",
			err:   `{"error":"choose folders with --folders \u003cuid,...\u003e or import everything with --all","code":"usage"}` + "\n",
		},
		{name: "import reports unreadable folders", args: []string{"grafana", "import", id1}, calls: []call{{req: "*", reply: `{}`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "import reports a failing folder list", args: []string{"grafana", "import", id1}, calls: []call{{req: "GET grafana/" + id1 + "/folders?limit=250", status: 502, reply: `{"error":"grafana is down","code":"grafana_unreachable"}`}}, code: 1, err: "grafana is down (grafana_unreachable)\n"},
		{
			name:  "import --all reports the failed dashboards",
			args:  []string{"grafana", "import", id1, "--all"},
			calls: []call{{req: "POST " + imports, body: `{"folders":"all"}`, status: 202, reply: sync("finished", `,"failed":1,"results":[`+result("a", "imported", 2, "null")+`,`+result("b", "failed", 0, `"the dashboard JSON is invalid"`)+`,`+result("c", "updated", 0, "null")+`]`)}},
			code:  1,
			out:   "3 done, 1 skipped, 1 failed of 5\n" + tab("UID\tTITLE\tERROR", "b\tBoard b\tthe dashboard JSON is invalid"),
			err:   "1 dashboard has panels that did not verify\n1 dashboard failed to import\n",
		},
		{
			name:  "import --folders waits for the import through a failed read",
			args:  []string{"grafana", "import", id1, "--folders", "platform, checkout,"},
			calls: []call{{req: "POST " + imports, body: `{"folders":["platform","checkout"]}`, status: 202, reply: sync("running", "")}, {req: poll, reply: sync("running", "")}, unavailable, {req: poll, reply: sync("finished", `,"failed":2,"results":[`+result("a", "imported", 1, "null")+`,`+result("b", "imported", 3, "null")+`]`)}},
			code:  1,
			out:   "3 done, 1 skipped, 2 failed of 5\n",
			err:   "2 dashboards have panels that did not verify\n2 dashboards failed to import\n",
		},
		{name: "import --json prints the finished import", args: []string{"--json", "grafana", "import", id1, "--all"}, calls: []call{{req: "POST " + imports, body: `{"folders":"all"}`, status: 202, reply: sync("running", "")}, {req: poll, reply: sync("finished", "")}}, out: "{reply:1}\n"},
		{name: "import prints a clean import", args: []string{"grafana", "import", id1, "--all"}, calls: []call{{req: "POST " + imports, body: `{"folders":"all"}`, status: 202, reply: sync("finished", "")}}, out: "3 done, 1 skipped, 0 failed of 5\n"},
		{name: "import reports a failed import with its reason", args: []string{"grafana", "import", id1, "--all"}, calls: []call{{req: "POST " + imports, body: `{"folders":"all"}`, status: 202, reply: sync("failed", `,"error":"Grafana refused the key"`)}}, code: 1, out: "3 done, 1 skipped, 0 failed of 5\n", err: "the import failed: Grafana refused the key\n"},
		{name: "import reports a canceled import", args: []string{"grafana", "import", id1, "--all"}, calls: []call{{req: "POST " + imports, body: `{"folders":"all"}`, status: 202, reply: sync("canceled", "")}}, code: 1, out: "3 done, 1 skipped, 0 failed of 5\n", err: "the import canceled\n"},
		{name: "import reports an import the server dropped", args: []string{"grafana", "import", id1, "--all"}, calls: []call{{req: "POST " + imports, body: `{"folders":"all"}`, status: 202, reply: sync("running", "")}, {req: poll, status: 404, reply: notFound}}, code: 1, err: "the server no longer has import " + id2 + "; a connection keeps only its last 20 imports\n"},
		{name: "import stops on a refused read", args: []string{"grafana", "import", id1, "--all"}, calls: []call{{req: "POST " + imports, body: `{"folders":"all"}`, status: 202, reply: sync("running", "")}, {req: poll, status: 403, reply: `{"error":"no","code":"forbidden"}`}}, code: 1, err: "no (forbidden)\n"},
		{name: "import gives up after three failed reads", args: []string{"grafana", "import", id1, "--all"}, calls: []call{{req: "POST " + imports, body: `{"folders":"all"}`, status: 202, reply: sync("running", "")}, unavailable, unavailable, unavailable}, code: 1, err: "busy (internal)\n"},
		{name: "import reports an unreadable import", args: []string{"grafana", "import", id1, "--all"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "import reports a refused start", args: []string{"grafana", "import", id1, "--all"}, calls: []call{{req: "POST " + imports, body: `{"folders":"all"}`, status: 409, reply: `{"error":"an import is running","code":"import_running"}`}}, code: 1, err: "an import is running (import_running)\n"},
		{name: "import refuses --folders with --all", args: []string{"grafana", "import", id1, "--all", "--folders", "a"}, code: 2, err: "choose --folders or --all, not both\n"},
		{name: "import refuses empty --folders", args: []string{"grafana", "import", id1, "--folders", " , "}, code: 2, err: "--folders needs at least one folder uid\n"},
		{name: "import refuses a bad connection id", args: []string{"grafana", "import", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "import needs a key", bare: true, args: []string{"--server", "{server}", "grafana", "import", id1, "--all"}, code: 1, err: msgSignIn + "\n"},
	})
}
