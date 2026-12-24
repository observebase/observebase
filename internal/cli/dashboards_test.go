package cli

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/forbidden"
)

const (
	dashTitled = `{"dashboard":{"id":"` + id1 + `","title":"Checkout","folder":{"title":"Shop"}},"version":{"version":3,"summary":"Tune","actor":{"label":"Ada"},"spec":{"panels":[{"id":"p1","type":"timeseries","title":"Latency","queries":[{"datasource":"prom"}]},{"id":"r1","type":"row","title":"Row","datasource":"loki","panels":[{"id":"p2","type":"logs","title":"Logs","datasource":"loki"}]}]}}}`
	dashV3     = `{"dashboard":{"id":"` + id1 + `","title":"Checkout"},"version":{"version":3}}`
	notFound   = `{"error":"not found","code":"not_found"}`
)

func TestDashboardsCommands(t *testing.T) {
	t.Parallel()
	listRow := `{"id":"` + id1 + `","title":"Checkout","latest_version":3,"view_count":7,"updated_at":"` + at1 + `","updated_by":{"name":"Ada"},"folder":{"title":"Shop"}}`
	listHeader := "ID\tTITLE\tVERSION\tVIEWS\tUPDATED\tUPDATED BY\tFOLDER"
	listLine := id1 + "\tCheckout\t3\t7\t2026-01-02T03:04Z\tAda\tShop"
	runCases(t, []cliCase{
		{
			name:  "list prints a table and a footer with the total",
			args:  []string{"dashboards", "list", "--order", "views", "--exclude-audit", "--limit", "2"},
			calls: []call{{req: "GET dashboards?exclude_audit=true&limit=2&order=views", reply: `{"dashboards":[` + listRow + `],"next_cursor":"c2","total_count":5}`}},
			out:   tab(listHeader, listLine),
			err:   "Page 1 of 3 (5 total). Next: --page 2.\n",
		},
		{
			name: "list --all follows every cursor and prints one table",
			args: []string{"dashboards", "list", "--all", "-q"},
			calls: []call{
				{req: "GET dashboards?limit=50", reply: `{"dashboards":[` + listRow + `],"next_cursor":"c2","total_count":2}`},
				{req: "GET dashboards?cursor=c2&limit=50", reply: `{"dashboards":[` + listRow + `],"next_cursor":null,"total_count":2}`},
			},
			out: tab(listHeader, listLine, listLine),
		},
		{
			name: "list --all --json merges the pages",
			args: []string{"dashboards", "list", "--all", "--json"},
			calls: []call{
				{req: "GET dashboards?limit=50", reply: `{"dashboards":[],"next_cursor":"c2","total_count":0,"warnings":["w"]}`, loose: true},
				{req: "GET dashboards?cursor=c2&limit=50", reply: `{"dashboards":[{"id":"x"}],"next_cursor":null,"warnings":["v"]}`, loose: true},
			},
			out: `{"dashboards":[{"id":"x"}],"next_cursor":null,"total_count":0,"warnings":["w"]}` + "\n",
		},
		{
			name: "list --all refuses a cursor the server repeats",
			args: []string{"dashboards", "list", "--all"},
			calls: []call{
				{req: "GET dashboards?limit=50", reply: `{"dashboards":[],"next_cursor":"c2"}`, loose: true},
				{req: "GET dashboards?cursor=c2&limit=50", reply: `{"dashboards":[],"next_cursor":"c2"}`, loose: true},
			},
			code: 1,
			err:  "the server kept answering with more pages; use --cursor to read them one at a time\n",
		},
		{
			name:  "list --all refuses an unreadable next_cursor",
			args:  []string{"dashboards", "list", "--all"},
			calls: []call{{req: "GET dashboards?limit=50", reply: `{"dashboards":[],"next_cursor":5}`, loose: true}},
			code:  1,
			err:   "the server sent a next_cursor the CLI cannot read; check that the CLI and the server versions match\n",
		},
		{
			name:  "list --all reports a second page that is not JSON",
			args:  []string{"dashboards", "list", "--all"},
			calls: []call{{req: "GET dashboards?limit=50", reply: `{"dashboards":[],"next_cursor":"c"}`, loose: true}, {req: "GET dashboards?cursor=c&limit=50", reply: `<html>`, loose: true}},
			code:  1,
			err:   "the address answered with something that is not JSON, so it is probably not an Observebase server: check --server or OBSERVEBASE_SERVER, which is the address you open in the browser, with no extra path\n",
		},
		{
			name:  "list --all reports a failing second page",
			args:  []string{"dashboards", "list", "--all"},
			calls: []call{{req: "GET dashboards?limit=50", reply: `{"dashboards":[],"next_cursor":"c"}`, loose: true}, {req: "GET dashboards?cursor=c&limit=50", status: 400, reply: `{"error":"bad cursor","code":"invalid_request"}`}},
			code:  1,
			err:   "bad cursor (invalid_request)\n" + badCursorHint + "\n",
		},
		{
			name:  "list without a total says more exist",
			args:  []string{"dashboards", "list", "--cursor", "c1"},
			calls: []call{{req: "GET dashboards?cursor=c1&limit=50", reply: `{"dashboards":[],"next_cursor":"c2"}`, loose: true}},
			out:   tab(listHeader),
			err:   "Showing 0, and more exist. More: --cursor c2, or --all for every page.\n",
		},
		{name: "list refuses a limit above the maximum", args: []string{"dashboards", "list", "--limit", "201"}, code: 2, err: "--limit must be 1 to 200\n"},
		{name: "list refuses --all with --cursor", args: []string{"dashboards", "list", "--all", "--cursor", "c"}, code: 2, err: "--all reads every page from the start, so it cannot be combined with --cursor\n"},
		{name: "list refuses an unknown order", args: []string{"dashboards", "list", "--order", "size"}, code: 2, err: "--order must be one of updated, views, name, not \"size\"\n"},
		{name: "list refuses an argument", args: []string{"dashboards", "list", "x"}, code: 2, err: "unexpected argument \"x\" for observebase dashboards list\n"},
		{name: "a group refuses an unknown subcommand", args: []string{"dashboards", "lsit"}, code: 2, err: "unknown command \"lsit\" for observebase dashboards\n"},
		{
			name: "show prints the dashboard, its views and its panels",
			args: []string{"dashboards", "show", id1},
			calls: []call{
				{req: "GET dashboards/" + id1, reply: dashTitled},
				{req: "GET dashboards/" + id1 + "/views", reply: `{"view_count":4,"window_days":30}`},
			},
			out: tab("Title\tCheckout", "ID\t"+id1, "Folder\tShop", "Managed by\tstarter", "URL\t{server}/d/"+id1+"/checkout", "Version\t3", "Views\t4 in the last 30 days", "Author\tAda", "Summary\tTune") +
				"\n" + tab("PANEL\tTYPE\tDATASOURCE\tTITLE", "p1\ttimeseries\tprom\tLatency", "r1\trow\tloki\tRow", "p2\tlogs\tloki\tLogs"),
		},
		{
			name: "show --json adds the view count to the body",
			args: []string{"dashboards", "show", id1, "--version", "2", "--json"},
			calls: []call{
				{req: "GET dashboards/" + id1 + "/versions/2", reply: `{"a":1}`, loose: true},
				{req: "GET dashboards/" + id1 + "/views", reply: `{"view_count":4,"window_days":30}`},
			},
			out: `{"a":1,"view_count":4,"window_days":30}` + "\n",
		},
		{
			name: "show --version names the latest version when the asked one is missing",
			args: []string{"dashboards", "show", id1, "--version", "9"},
			calls: []call{
				{req: "GET dashboards/" + id1 + "/versions/9", status: 404, reply: notFound},
				{req: "GET dashboards/" + id1, reply: dashV3},
			},
			code: 1,
			err:  "dashboard " + id1 + " has no version 9; its latest version is 3, and observebase dashboards versions " + id1 + " lists them (version_not_found)\n",
		},
		{
			name: "show --version keeps the first error when the dashboard is unreadable too",
			args: []string{"dashboards", "show", id1, "--version", "9"},
			calls: []call{
				{req: "GET dashboards/" + id1 + "/versions/9", status: 404, reply: notFound},
				{req: "GET dashboards/" + id1, status: 404, reply: notFound},
			},
			code: 1,
			err:  "not found (not_found)\n",
		},
		{
			name:  "show --version passes on an error that is not a 404",
			args:  []string{"dashboards", "show", id1, "--version", "9"},
			calls: []call{{req: "GET dashboards/" + id1 + "/versions/9", status: 403, reply: `{"error":"` + forbiddenRoleText + `","code":"forbidden_role"}`}},
			code:  1,
			err:   forbiddenRoleText + " (forbidden_role)\n" + forbiddenRoleHint + "\n",
		},
		{
			name: "show fails when the views do not load",
			args: []string{"dashboards", "show", id1},
			calls: []call{
				{req: "GET dashboards/" + id1, reply: dashV3},
				{req: "GET dashboards/" + id1 + "/views", status: 404, reply: notFound},
			},
			code: 1,
			err:  "not found (not_found)\n",
		},
		{name: "show refuses version 0", args: []string{"dashboards", "show", id1, "--version", "0"}, code: 2, err: "--version must be 1 or higher\n"},
		{name: "show refuses a malformed id", args: []string{"dashboards", "show", "nope"}, code: 2, err: "\"nope\" is not a valid id\n"},
		{name: "show needs one id", args: []string{"dashboards", "show"}, code: 2, err: "observebase dashboards show takes one dashboard id\n"},
		{
			name:  "versions lists parents and a footer",
			args:  []string{"dashboards", "versions", id1, "--limit", "1"},
			calls: []call{{req: "GET dashboards/" + id1 + "/versions?limit=1", reply: `{"versions":[{"version":2,"parent_version":1,"summary":"Tune","actor":{"label":"Ada"},"created_at":"` + at1 + `"},{"version":1,"summary":"Create"}],"next_cursor":"n","total_count":2}`}},
			out:   tab("VERSION\tPARENT\tAUTHOR\tCREATED\tSUMMARY", "2\t1\tAda\t2026-01-02T03:04Z\tTune", "1\t-\tx\t2026-01-02T03:04Z\tCreate"),
			err:   "Page 1 of 2 (2 total). Next: --page 2.\n",
		},
		{name: "versions refuses a bad limit", args: []string{"dashboards", "versions", id1, "--limit", "0"}, code: 2, err: "--limit must be 1 to 200\n"},
		{name: "delete needs --yes", args: []string{"dashboards", "delete", id1}, code: 2, err: "deleting " + id1 + " moves it with every version, comment and agent run to the trash for everyone; rerun with --yes\n"},
		{name: "delete confirms", args: []string{"dashboards", "delete", id1, "--yes"}, calls: []call{{req: "DELETE dashboards/" + id1, status: 204}}, out: "Deleted dashboard " + id1 + "\n"},
		{name: "delete --json prints nothing", args: []string{"dashboards", "delete", id1, "--yes", "--json"}, calls: []call{{req: "DELETE dashboards/" + id1, status: 204}}},
		{name: "delete reports an error as JSON with --json", args: []string{"dashboards", "delete", id1, "--yes", "--json"}, calls: []call{{req: "DELETE dashboards/" + id1, status: 404, reply: notFound}}, code: 1, err: `{"error":"not found (not_found)","code":"not_found"}` + "\n"},
		{name: "move needs --folder", args: []string{"dashboards", "move", id1}, code: 2, err: "--folder <folder-id> is required\n"},
		{name: "move refuses a bad folder id", args: []string{"dashboards", "move", id1, "--folder", "f"}, code: 2, err: "\"f\" is not a valid id\n"},
		{
			name:  "move sends the folder",
			args:  []string{"dashboards", "move", id1, "--folder", id2},
			calls: []call{{req: "PATCH dashboards/" + id1, body: `{"folder_id":"` + id2 + `"}`, reply: dashV3}},
			out:   "Moved Checkout to folder " + id2 + "\n",
		},
		{
			name:  "move --json prints the body",
			args:  []string{"dashboards", "move", id1, "--folder", id2, "--json"},
			calls: []call{{req: "PATCH dashboards/" + id1, body: `{"folder_id":"` + id2 + `"}`, reply: dashV3}},
			out:   "{reply:0}\n",
		},
		{name: "duplicate needs --title", args: []string{"dashboards", "duplicate", id1}, code: 2, err: "--title <title> is required\n"},
		{name: "duplicate refuses a bad folder", args: []string{"dashboards", "duplicate", id1, "--title", "T", "--folder", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{
			name:  "duplicate sends the title and folder",
			args:  []string{"dashboards", "duplicate", id1, "--title", "Copy", "--folder", id3},
			calls: []call{{req: "POST dashboards/" + id1 + "/duplicate", body: `{"title":"Copy","folder_id":"` + id3 + `"}`, status: 201, reply: `{"dashboard":{"id":"` + id2 + `"},"version":{"version":1}}`}},
			out:   "Duplicated as " + id2 + "\n",
		},
		{name: "restore needs --version", args: []string{"dashboards", "restore", id1}, code: 2, err: "--version <n> is required, a version from observebase dashboards versions\n"},
		{name: "restore refuses parent 0", args: []string{"dashboards", "restore", id1, "--version", "1", "--parent", "0"}, code: 2, err: "--parent must be 1 or higher\n"},
		{
			name:  "restore reads the latest version as the parent",
			args:  []string{"dashboards", "restore", id1, "--version", "1", "--summary", "Back"},
			calls: []call{{req: "GET dashboards/" + id1, reply: dashV3}, {req: "POST dashboards/" + id1 + "/versions/1/restore", body: `{"parent_version":3,"summary":"Back"}`, status: 201, reply: `{"dashboard":{"id":"` + id1 + `"},"version":{"version":4},"warning":"heads up"}`}},
			out:   "Restored version 1 as version 4\n",
			err:   "heads up\n",
		},
		{
			name:  "restore refuses a version newer than the latest",
			args:  []string{"dashboards", "restore", id1, "--version", "7"},
			calls: []call{{req: "GET dashboards/" + id1, reply: dashV3}},
			code:  1,
			err:   "dashboard " + id1 + " has no version 7; its latest version is 3, and observebase dashboards versions " + id1 + " lists them (version_not_found)\n",
		},
		{name: "restore fails when the latest version does not load", args: []string{"dashboards", "restore", id1, "--version", "1"}, calls: []call{{req: "GET dashboards/" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "restore with --parent skips the lookup",
			args:  []string{"dashboards", "restore", id1, "--version", "1", "--parent", "2"},
			calls: []call{{req: "POST dashboards/" + id1 + "/versions/1/restore", body: `{"parent_version":2}`, status: 201, reply: `{"dashboard":{"id":"` + id1 + `"},"version":{"version":4}}`}},
			out:   "Restored version 1 as version 4\n",
		},
		{
			name:  "diff prints the changes",
			args:  []string{"dashboards", "diff", id1, "--from", "0", "--to", "2"},
			calls: []call{{req: "GET dashboards/" + id1 + "/diff?from=0&to=2", reply: `{"from":0,"to":2,"changes":[{"op":"add","path":"/title","to":"T"},{"op":"replace","path":"/panels/0","from":{"a": 1},"to":"` + strings.Repeat("y", 70) + `"}]}`}},
			out:   tab("OP\tPATH\tFROM\tTO", "add\t/title\t-\t\"T\"", "replace\t/panels/0\t{\"a\":1}\t\""+strings.Repeat("y", 58)+"…"),
		},
		{
			name:  "diff says when nothing changed",
			args:  []string{"dashboards", "diff", id1},
			calls: []call{{req: "GET dashboards/" + id1 + "/diff", reply: `{"from":1,"to":2,"changes":[]}`}},
			out:   "No changes between version 1 and 2\n",
		},
		{
			name:  "diff names a version past the latest",
			args:  []string{"dashboards", "diff", id1, "--to", "5"},
			calls: []call{{req: "GET dashboards/" + id1 + "/diff?to=5", status: 404, reply: notFound}, {req: "GET dashboards/" + id1, reply: dashV3}},
			code:  1,
			err:   "dashboard " + id1 + " has no version 5; its latest version is 3, and observebase dashboards versions " + id1 + " lists them (version_not_found)\n",
		},
		{
			name:  "diff keeps the error when both versions exist",
			args:  []string{"dashboards", "diff", id1, "--from", "1", "--to", "2"},
			calls: []call{{req: "GET dashboards/" + id1 + "/diff?from=1&to=2", status: 404, reply: notFound}, {req: "GET dashboards/" + id1, reply: dashV3}},
			code:  1,
			err:   "not found (not_found)\n",
		},
		{name: "diff refuses a negative from", args: []string{"dashboards", "diff", id1, "--from", "-1"}, code: 2, err: "--from must be 0 or higher\n"},
		{name: "diff refuses to 0", args: []string{"dashboards", "diff", id1, "--to", "0"}, code: 2, err: "--to must be 1 or higher\n"},
		{
			name:  "revisions lists the runs",
			args:  []string{"dashboards", "revisions", id1},
			calls: []call{{req: "GET dashboards/" + id1 + "/revisions?limit=50", reply: `{"revisions":[{"id":"` + id2 + `","state":"succeeded","intent":"apply","base_version":1,"result_version":2,"prompt":"add\nerrors"}],"next_cursor":null}`}},
			out:   tab("ID\tSTATE\tINTENT\tBASE\tSAVED\tPROMPT", id2+"\tsucceeded\tapply\t1\t2\tadd"),
		},
		{name: "revisions refuses a bad limit", args: []string{"dashboards", "revisions", id1, "--limit", "0"}, code: 2, err: "--limit must be 1 to 200\n"},
		{name: "revisions refuses a bad revision id", args: []string{"dashboards", "revisions", id1, "r"}, code: 2, err: "\"r\" is not a valid id\n"},
		{
			name:  "revisions shows one request",
			args:  []string{"dashboards", "revisions", id1, id2},
			calls: []call{{req: "GET dashboards/" + id1 + "/revisions/" + id2, reply: `{"revision":{"id":"` + id2 + `","state":"failed","intent":"apply","created_at":"` + at1 + `","error":"boom","prompt":"p"}}`}},
			out:   tab("ID\t"+id2, "State\tfailed", "Intent\tapply", "Base version\t-", "Saved version\t-", "Proposal\t-", "Created\t2026-01-02T03:04Z", "Error\tboom", "Prompt\tp"),
		},
		{
			name:  "revisions shows one request as JSON",
			args:  []string{"dashboards", "revisions", id1, id2, "--json"},
			calls: []call{{req: "GET dashboards/" + id1 + "/revisions/" + id2, reply: `{"revision":{"id":"` + id2 + `"}}`}},
			out:   "{reply:0}\n",
		},
		{
			name:  "revisions fails on a missing request",
			args:  []string{"dashboards", "revisions", id1, id2},
			calls: []call{{req: "GET dashboards/" + id1 + "/revisions/" + id2, status: 404, reply: notFound}},
			code:  1,
			err:   "not found (not_found)\n",
		},
		{
			name:  "viewers lists names",
			args:  []string{"dashboards", "viewers", id1},
			calls: []call{{req: "GET dashboards/" + id1 + "/viewers", reply: `{"viewers":[{"id":"` + id2 + `","name":"Ada"}]}`}},
			out:   tab("NAME", "Ada"),
		},
		{
			name:  "tags lists counts",
			args:  []string{"dashboards", "tags", "--exclude-audit"},
			calls: []call{{req: "GET dashboards/tags?exclude_audit=true", reply: `{"tags":[{"tag":"shop","dashboards":2}]}`}},
			out:   tab("TAG\tDASHBOARDS", "shop\t2"),
		},
		{name: "panels needs a summary", args: []string{"dashboards", "panels", id1}, code: 2, err: "--summary <text> is required\n"},
		{name: "panels needs a change", args: []string{"dashboards", "panels", id1, "--summary", "s"}, code: 2, err: "nothing to change: pass --file with a patch or --remove <panel-id>\n"},
		{name: "panels refuses parent 0", args: []string{"dashboards", "panels", id1, "--summary", "s", "--remove", "p1", "--parent", "0"}, code: 2, err: "--parent must be 1 or higher\n"},
		{name: "panels refuses a missing file", args: []string{"dashboards", "panels", id1, "--summary", "s", "--file", "{dir}/none.json"}, code: 2, err: "cannot read {dir}/none.json: stat {dir}/none.json: no such file or directory\n"},
		{name: "panels refuses an unknown field", args: []string{"dashboards", "panels", id1, "--summary", "s", "--file", "{dir}/p.json"}, files: map[string]string{"p.json": `{"panels":[]}`}, code: 2, err: "{dir}/p.json is not a JSON patch object: json: unknown field \"panels\"\n"},
		{name: "panels refuses a file that is not a regular file", args: []string{"dashboards", "panels", id1, "--summary", "s", "--file", "{dir}"}, code: 2, err: "cannot read {dir}: read {dir}: is a directory\n"},
		{
			name:  "panels sends the file and removals on the latest version",
			args:  []string{"dashboards", "panels", id1, "--summary", "s", "--file", "{dir}/p.json", "--remove", "p9"},
			files: map[string]string{"p.json": `{"upsert":[{"id":"p1"}],"delete":["p8"],"layout":[{"id":"p1"}],"variables":[{"name":"a"}],"dashboard":{"title":"T"}}`},
			calls: []call{
				{req: "GET dashboards/" + id1, reply: dashV3},
				{req: "POST dashboards/" + id1 + "/panels", body: `{"upsert":[{"id":"p1"}],"delete":["p8","p9"],"layout":[{"id":"p1"}],"variables":[{"name":"a"}],"dashboard":{"title":"T"},"summary":"s","parent_version":3}`, reply: `{"dashboard":{"id":"` + id1 + `","title":"Checkout"},"version":{"version":4},"warning":"w"}`},
			},
			out: "Saved version 4 of Checkout\n",
			err: "w\n",
		},
		{
			name:  "panels with --parent removes a panel",
			args:  []string{"dashboards", "panels", id1, "--summary", "s", "--remove", "p1", "--parent", "2"},
			calls: []call{{req: "POST dashboards/" + id1 + "/panels", body: `{"delete":["p1"],"summary":"s","parent_version":2}`, status: 409, reply: `{"error":"conflict","code":"version_conflict"}`, loose: true}},
			code:  1,
			err:   "conflict (version_conflict)\n",
		},
	})
}

const forbiddenRoleText = forbidden.RoleMessage
