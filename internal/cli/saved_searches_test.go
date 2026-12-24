package cli

import "testing"

func TestSavedSearches(t *testing.T) {
	t.Parallel()
	saved := func(fields string) string {
		return `{"id":"` + id1 + `","kind":"logs","title":"Errors","datasource_uid":"loki","folder":{"id":"` + id2 + `","title":"Ops"},"updated_at":"` + at1 + `","url":"{server}/logs?s=` + id1 + `"` + fields + `}`
	}
	patched := func(body string) call {
		return call{req: "PATCH saved-searches/" + id1, body: body, reply: saved("")}
	}
	runCases(t, []cliCase{
		{
			name:  "list prints the saved searches",
			args:  []string{"saved-searches", "list", "--kind", "logs", "--folder", id2, "--limit", "1"},
			calls: []call{{req: "GET saved-searches?folder_id=" + id2 + "&kind=logs&limit=1", reply: `{"saved_searches":[` + saved("") + `],"next_cursor":"n","total_count":2}`}},
			out:   tab("ID\tKIND\tTITLE\tFOLDER\tDATASOURCE\tUPDATED", id1+"\tlogs\tErrors\tOps\tloki\t2026-01-02T03:04Z"),
			err:   "Page 1 of 2 (2 total). Next: --page 2.\n",
		},
		{name: "list refuses an unknown kind", args: []string{"saved-searches", "list", "--kind", "x"}, code: 2, err: "--kind must be logs, traces or metrics, not \"x\"\n"},
		{name: "list refuses a bad folder", args: []string{"saved-searches", "list", "--folder", "f"}, code: 2, err: "\"f\" is not a valid id\n"},
		{name: "list refuses a bad limit", args: []string{"saved-searches", "list", "--limit", "101"}, code: 2, err: "--limit must be 1 to 100\n"},
		{name: "list needs a key", bare: true, args: []string{"--server", "{server}", "saved-searches", "list"}, code: 1, err: msgSignIn + "\n"},
		{name: "list reports a failing read", args: []string{"saved-searches", "list"}, calls: []call{{req: "GET saved-searches?limit=50", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "save files a logs search and prints its address",
			args:  []string{"saved-searches", "save", "--kind", "logs", "--title", "Errors", "--datasource", "loki", "--query", "{app=\"x\"}", "--columns", "timestamp,line", "--folder", id2, "--from", "now-6h"},
			calls: []call{{req: "POST saved-searches", body: `{"kind":"logs","title":"Errors","datasource_uid":"loki","from":"now-6h","to":"now","query":"{app=\"x\"}","filters":{"columns":["timestamp","line"]},"folder_id":"` + id2 + `"}`, status: 201, reply: saved("")}},
			out:   "{server}/logs?s=" + id1 + "\n",
			err:   "Saved search " + id1 + "\n",
		},
		{
			name:  "save files a trace search with its filters",
			args:  []string{"saved-searches", "save", "--kind", "traces", "--title", "Slow", "--datasource", "tempo", "--service", "checkout", "--span", "GET /", "--min", "2s", "--max", "9s", "--errors"},
			calls: []call{{req: "POST saved-searches", body: `{"kind":"traces","title":"Slow","datasource_uid":"tempo","from":"now-1h","to":"now","filters":{"service":"checkout","span":"GET /","min":"2s","max":"9s","errors":true}}`, reply: saved(`,"replayed":true`)}},
			out:   "{server}/logs?s=" + id1 + "\n",
			err:   "Search " + id1 + " was already saved\n",
		},
		{name: "save files a metrics search as a table", args: []string{"-q", "saved-searches", "save", "--kind", "metrics", "--title", "Rate", "--datasource", "prom", "--query", "up", "--mode", "table"}, calls: []call{{req: "POST saved-searches", body: `{"kind":"metrics","title":"Rate","datasource_uid":"prom","from":"now-1h","to":"now","query":"up","filters":{"mode":"table"}}`, status: 201, reply: saved("")}}, out: "{server}/logs?s=" + id1 + "\n"},
		{name: "save needs a kind", args: []string{"saved-searches", "save"}, code: 2, err: "--kind logs|traces|metrics is required\n"},
		{name: "save refuses flags of another kind", args: []string{"saved-searches", "save", "--kind", "logs", "--errors"}, code: 2, err: "--errors applies to traces searches, not logs\n"},
		{name: "save needs a title", args: []string{"saved-searches", "save", "--kind", "logs", "--title", " "}, code: 2, err: "--title <title> is required\n"},
		{name: "save needs a datasource", args: []string{"saved-searches", "save", "--kind", "logs", "--title", "t"}, code: 2, err: "--datasource <uid> is required; observebase doctor lists them\n"},
		{name: "save refuses a bad folder", args: []string{"saved-searches", "save", "--kind", "logs", "--title", "t", "--datasource", "d", "--folder", "f"}, code: 2, err: "\"f\" is not a valid id\n"},
		{name: "save needs a key", bare: true, args: []string{"--server", "{server}", "saved-searches", "save", "--kind", "logs", "--title", "t", "--datasource", "d"}, code: 1, err: msgSignIn + "\n"},
		{name: "save reports a refused search", args: []string{"saved-searches", "save", "--kind", "logs", "--title", "t", "--datasource", "d"}, calls: []call{{req: "POST saved-searches", body: `{"kind":"logs","title":"t","datasource_uid":"d","from":"now-1h","to":"now"}`, status: 422, reply: `{"error":"needs a query","code":"invalid_saved_search"}`}}, code: 1, err: "needs a query (invalid_saved_search)\n"},
		{name: "update replaces the query and range", args: []string{"saved-searches", "update", id1, "--query", "q", "--from", "now-6h", "--to", "now-1h"}, calls: []call{patched(`{"query":"q","from":"now-6h","to":"now-1h"}`)}, out: "Updated saved search " + id1 + "\n"},
		{name: "update replaces the filters", args: []string{"saved-searches", "update", id1, "--min", "500ms", "--errors"}, calls: []call{patched(`{"filters":{"min":"500ms","errors":true}}`)}, out: "Updated saved search " + id1 + "\n"},
		{name: "update clears the filters", args: []string{"--json", "saved-searches", "update", id1, "--clear-filters"}, calls: []call{patched(`{"filters":null}`)}, out: "{reply:0}\n"},
		{name: "update refuses --clear-filters with a filter", args: []string{"saved-searches", "update", id1, "--clear-filters", "--span", "s"}, code: 2, err: "--clear-filters cannot be combined with a filter flag\n"},
		{name: "update needs a change", args: []string{"saved-searches", "update", id1}, code: 2, err: "give at least one of --query, --from, --to, a filter flag or --clear-filters\n"},
		{name: "update refuses a bad id", args: []string{"saved-searches", "update", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "update needs a key", bare: true, args: []string{"--server", "{server}", "saved-searches", "update", id1, "--query", "q"}, code: 1, err: msgSignIn + "\n"},
		{name: "update reports a failing write", args: []string{"saved-searches", "update", id1, "--query", "q"}, calls: []call{{req: "PATCH saved-searches/" + id1, body: `{"query":"q"}`, status: 403, reply: `{"error":"no","code":"forbidden"}`}}, code: 1, err: "no (forbidden)\n"},
		{name: "rename renames it", args: []string{"saved-searches", "rename", id1, "Errors", "--now"}, calls: []call{patched(`{"title":"Errors --now"}`)}, out: "Renamed saved search " + id1 + " to Errors\n"},
		{name: "rename needs an id", args: []string{"saved-searches", "rename"}, code: 2, err: "observebase saved-searches rename takes a saved search id and the new title\n"},
		{name: "rename needs a title", args: []string{"saved-searches", "rename", id1}, code: 2, err: "rename needs a title\n"},
		{name: "rename refuses a bad id", args: []string{"saved-searches", "rename", "x", "t"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "rename reports an unreadable reply", args: []string{"saved-searches", "rename", id1, "t"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "move files it in a folder", args: []string{"saved-searches", "move", id1, "--folder", id2}, calls: []call{patched(`{"folder_id":"` + id2 + `"}`)}, out: "Moved saved search Errors to Ops\n"},
		{name: "move needs a folder", args: []string{"saved-searches", "move", id1}, code: 2, err: "--folder <folder-id> is required\n"},
		{name: "move refuses a bad folder", args: []string{"saved-searches", "move", id1, "--folder", "f"}, code: 2, err: "\"f\" is not a valid id\n"},
		{name: "move refuses a bad id", args: []string{"saved-searches", "move", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "delete deletes it", args: []string{"saved-searches", "delete", id1}, calls: []call{{req: "DELETE saved-searches/" + id1, status: 204}}, out: "Deleted saved search " + id1 + "\n"},
		{name: "delete --json prints nothing", args: []string{"--json", "saved-searches", "delete", id1}, calls: []call{{req: "DELETE saved-searches/" + id1, status: 204}}},
		{name: "delete refuses a bad id", args: []string{"saved-searches", "delete", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "delete needs a key", bare: true, args: []string{"--server", "{server}", "saved-searches", "delete", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "delete reports a missing search", args: []string{"saved-searches", "delete", id1}, calls: []call{{req: "DELETE saved-searches/" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
	})
}
