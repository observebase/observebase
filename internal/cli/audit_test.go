package cli

import (
	"strings"
	"testing"
)

func TestAudit(t *testing.T) {
	t.Parallel()
	event := func(id, fields string) string {
		return `{"id":"` + id + `","occurred_at":"2026-01-02T03:04:05.123Z","action":"dashboard.viewed","outcome":"success","actor_kind":"user","origin":"web"` + fields + `}`
	}
	full := event(id1, `,"reason":"no_access","outcome":"denied","status":403,"actor_name":"Ada","agent_name":"Claude","initiator":"agent","origin":"mcp","tool":"get_dashboard","route":"/api/v1/dashboards/{id}","target_kind":"dashboard","target_name":"Shop","target_id":"`+id4+`","request_id":"`+id4+`","run_id":"`+id3+`","client_ip":"10.0.0.1"`)
	byID := event(id2, `,"target_kind":"folder","target_id":"`+id4+`","target_name":null`)
	bare := event(id3, `,"actor_name":"","target_kind":null`)
	fullRow := "2026-01-02T03:04:05Z\tClaude for Ada\tmcp:get_dashboard\tdashboard.viewed\tdenied (no_access)\tdashboard Shop\t" + id1
	byIDRow := "2026-01-02T03:04:05Z\tuser\tweb\tdashboard.viewed\tsuccess\tfolder " + id4 + "\t" + id2
	bareRow := "2026-01-02T03:04:05Z\tuser\tweb\tdashboard.viewed\tsuccess\t-\t" + id3
	headers := "WHEN\tWHO\tVIA\tACTION\tOUTCOME\tTARGET\tID"
	invalid := `{"error":"unknown field","code":"query_invalid","start":8,"end":14}`
	ndjson := map[string]string{"Content-Type": "application/x-ndjson", "X-Export-Row-Limit": "2", "Trailer:X-Export-Truncated": "true"}
	runCases(t, []cliCase{
		{
			name:  "search lists the matching events with warnings and a next page",
			args:  []string{"audit", "search", "--query", "outcome:denied", "--from", "now-7d", "--to", "now", "--limit", "2"},
			calls: []call{{req: "GET audit/events?limit=2&q=outcome%3Adenied&since=now-7d&until=now", reply: `{"events":[` + full + `,` + byID + `,` + bare + `],"next_cursor":"n","total_count":3,"warnings":["slow"]}`}},
			out:   tab(headers, fullRow, byIDRow, bareRow),
			err:   "warning: slow\nPage 1 of 2 (3 total). Next: --page 2.\n",
		},
		{name: "search says when nothing matches", args: []string{"audit", "search"}, calls: []call{{req: "GET audit/events?limit=50", reply: `{"events":[],"next_cursor":null}`}}, err: "No audit events match in the window.\n"},
		{name: "search --json prints the page", args: []string{"audit", "search", "--json"}, calls: []call{{req: "GET audit/events?limit=50", reply: `{"events":[],"next_cursor":null}`}}, out: "{reply:0}\n"},
		{name: "search prints an unreadable time as sent", args: []string{"audit", "search"}, calls: []call{{req: "GET audit/events?limit=50", reply: `{"events":[{"id":"e","occurred_at":"soon","action":"a","outcome":"success","actor_kind":"user","origin":"web"}]}`, loose: true}}, out: tab(headers, "soon\tuser\tweb\ta\tsuccess\t-\te")},
		{name: "search underlines the part of the query the server refused", args: []string{"audit", "search", "--query", "outcome:dneied"}, calls: []call{{req: "GET audit/events?limit=50&q=outcome%3Adneied", status: 422, reply: invalid}}, code: 1, err: "unknown field (query_invalid)\noutcome:dneied\n        ^^^^^^\n"},
		{name: "search reports a span outside the query plainly", args: []string{"audit", "search", "--query", "a"}, calls: []call{{req: "GET audit/events?limit=50&q=a", status: 422, reply: invalid}}, code: 1, err: "unknown field (query_invalid)\n"},
		{name: "search refuses a bad limit", args: []string{"audit", "search", "--limit", "1001"}, code: 2, err: "--limit must be 1 to 1000\n"},
		{name: "search needs a key", bare: true, args: []string{"--server", "{server}", "audit", "search"}, code: 1, err: msgSignIn + "\n"},
		{
			name: "search --follow prints new events and reconnects from the last one",
			args: []string{"audit", "search", "--follow", "--query", "outcome:denied"},
			calls: []call{
				{req: "GET audit/stream?q=outcome%3Adenied", sent: map[string]string{"Last-Event-ID": ""}, reply: "retry: 1\nevent: ready\nid: c1\ndata: {}\n\nevent: audit\nid: c2\ndata: " + byID + "\n\nevent: other\ndata: {}\n\n"},
				{req: "GET audit/stream?q=outcome%3Adenied", sent: map[string]string{"Last-Event-ID": "c2"}, reply: "event: error\ndata: {\"error\":\"too slow\",\"code\":\"stream_lagged\"}\n\n"},
			},
			code: 1,
			out:  strings.ReplaceAll(byIDRow, "\t", "  ") + "\n",
			err:  "the audit stream ended: too slow (stream_lagged)\n",
		},
		{
			name:  "search --follow --json prints each event until the key is no longer an Admin",
			args:  []string{"--json", "audit", "search", "--follow"},
			calls: []call{{req: "GET audit/stream", reply: "event: audit\nid: c2\ndata: " + byID + "\n\nevent: forbidden\ndata: {}\n\n"}},
			code:  1,
			out:   byID + "\n",
			err:   `{"error":"the audit stream ended because the key is no longer an Admin","code":"failed"}` + "\n",
		},
		{name: "search --follow reports an unreadable event", args: []string{"audit", "search", "--follow"}, calls: []call{{req: "GET audit/stream", reply: "event: audit\ndata: []\n\n"}}, code: 1, err: unreadableJSON},
		{name: "search --follow reports an unreadable error", args: []string{"audit", "search", "--follow"}, calls: []call{{req: "GET audit/stream", reply: "event: error\ndata: []\n\n"}}, code: 1, err: unreadableJSON},
		{name: "search --follow underlines a refused query", args: []string{"audit", "search", "--follow", "--query", "outcome:dneied"}, calls: []call{{req: "GET audit/stream?q=outcome%3Adneied", status: 422, reply: invalid}}, code: 1, err: "unknown field (query_invalid)\noutcome:dneied\n        ^^^^^^\n"},
		{name: "search --follow refuses a window", args: []string{"audit", "search", "--follow", "--from", "now-1h"}, code: 2, err: "--follow prints the events recorded from now on, so it cannot be combined with --all, --cursor, --page, --limit, --from or --to\n"},
		{name: "search --follow needs a key", bare: true, args: []string{"--server", "{server}", "audit", "search", "--follow"}, code: 1, err: msgSignIn + "\n"},
		{
			name:  "show prints an event with its request and run",
			args:  []string{"audit", "show", id1},
			calls: []call{{req: "GET audit/events/" + id1, reply: `{"event":` + full + `,"same_request":[` + full + `,` + byID + `],"same_run":[` + full + `]}`}},
			out: tab("id\t"+id1, "when\t2026-01-02T03:04:05Z", "action\tdashboard.viewed", "outcome\tdenied (no_access)", "status\t403", "who\tClaude for Ada", "initiator\tagent", "via\tmcp:get_dashboard",
				"route\t/api/v1/dashboards/{id}", "target\tdashboard Shop", "client ip\t10.0.0.1", "request\t"+id4, "run\t"+id3) + "\nSame request:\n" + tab(headers, fullRow, byIDRow),
		},
		{
			name:  "show prints dashes for what an event lacks",
			args:  []string{"audit", "show", id3},
			calls: []call{{req: "GET audit/events/" + id3, reply: `{"event":` + event(id3, `,"status":null,"initiator":"user","route":null,"client_ip":null,"request_id":null,"run_id":null,"target_kind":null`) + `,"same_request":[],"same_run":[]}`}},
			out: tab("id\t"+id3, "when\t2026-01-02T03:04:05Z", "action\tdashboard.viewed", "outcome\tsuccess", "status\t-", "who\tuser", "initiator\tuser", "via\tweb",
				"route\t-", "target\t-", "client ip\t-", "request\t-", "run\t-"),
		},
		{
			name:  "search --install reads the install's trail",
			args:  []string{"audit", "search", "--install", "--query", "outcome:denied"},
			calls: []call{{req: "GET install/audit/events?limit=50&q=outcome%3Adenied", reply: `{"events":[` + byID + `],"next_cursor":null,"total_count":1}`}},
			out:   tab(headers, byIDRow),
			err:   "Page 1 of 1 (1 total)\n",
		},
		{name: "search --install cannot follow", args: []string{"audit", "search", "--install", "--follow"}, code: 2, err: "--follow reads a workspace's trail, so it cannot be combined with --install\n"},
		{
			name:  "search --install on a single-workspace server says so",
			args:  []string{"audit", "search", "--install"},
			calls: []call{{req: "GET install/audit/events?limit=50", status: 404, reply: `{"error":"not found","code":"not_found"}`, loose: true}},
			code:  1,
			err:   msgNoManagement + "\n",
		},
		{
			name:  "show --install reads an event of the install's trail",
			args:  []string{"audit", "show", "--install", id3},
			calls: []call{{req: "GET install/audit/events/" + id3, reply: `{"event":` + event(id3, `,"status":null,"initiator":"user","route":null,"client_ip":null,"request_id":null,"run_id":null,"target_kind":null`) + `,"same_request":[],"same_run":[]}`}},
			out: tab("id\t"+id3, "when\t2026-01-02T03:04:05Z", "action\tdashboard.viewed", "outcome\tsuccess", "status\t-", "who\tuser", "initiator\tuser", "via\tweb",
				"route\t-", "target\t-", "client ip\t-", "request\t-", "run\t-"),
		},
		{name: "show --install reports a missing event", args: []string{"audit", "show", "--install", id1}, calls: []call{{req: "GET install/audit/events/" + id1, status: 404, reply: `{"error":"no audit event has this id","code":"not_found"}`}}, code: 1, err: "no audit event has this id (not_found)\n"},
		{name: "show refuses a bad id", args: []string{"audit", "show", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "show reports a missing event", args: []string{"audit", "show", id1}, calls: []call{{req: "GET audit/events/" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "facets counts the values of a field",
			args:  []string{"audit", "facets", "actor_name", "--query", "outcome:denied", "--limit", "3"},
			calls: []call{{req: "GET audit/facets?field=actor_name&limit=3&q=outcome%3Adenied", reply: `{"field":"actor_name","values":[{"value":"Ada","count":4}],"warnings":["sampled"]}`}},
			out:   tab("COUNT\tACTOR_NAME", "4\tAda"),
			err:   "warning: sampled\n",
		},
		{name: "facets says when nothing matches", args: []string{"audit", "facets", "origin"}, calls: []call{{req: "GET audit/facets?field=origin&limit=10", reply: `{"field":"origin","values":[]}`}}, err: "No audit events with origin match in the window.\n"},
		{name: "facets refuses a bad limit", args: []string{"audit", "facets", "origin", "--limit", "0"}, code: 2, err: "--limit must be 1 to 100\n"},
		{name: "facets needs a field", args: []string{"audit", "facets"}, code: 2, err: "observebase audit facets takes a field name, such as actor_name; observebase audit fields lists them\n"},
		{name: "facets underlines a refused query", args: []string{"audit", "facets", "origin", "--query", "outcome:dneied"}, calls: []call{{req: "GET audit/facets?field=origin&limit=10&q=outcome%3Adneied", status: 422, reply: invalid}}, code: 1, err: "unknown field (query_invalid)\noutcome:dneied\n        ^^^^^^\n"},
		{name: "facets needs a key", bare: true, args: []string{"--server", "{server}", "audit", "facets", "origin"}, code: 1, err: msgSignIn + "\n"},
		{
			name:  "histogram counts events per bucket",
			args:  []string{"audit", "histogram", "--from", "now-1h", "--buckets", "2"},
			calls: []call{{req: "GET audit/histogram?buckets=2&since=now-1h", reply: `{"step_ms":1800000,"total":3,"buckets":[{"time":"` + at1 + `","count":1},{"time":"2026-01-02T03:34:05Z","count":2}]}`}},
			out:   tab("FROM\tCOUNT", "2026-01-02T03:04:05Z\t1", "2026-01-02T03:34:05Z\t2"),
			err:   "3 events, one bucket per 30m0s.\n",
		},
		{name: "histogram refuses a bad bucket count", args: []string{"audit", "histogram", "--buckets", "201"}, code: 2, err: "--buckets must be 1 to 200\n"},
		{name: "histogram underlines a refused query", args: []string{"audit", "histogram", "--query", "outcome:dneied"}, calls: []call{{req: "GET audit/histogram?buckets=60&q=outcome%3Adneied", status: 422, reply: invalid}}, code: 1, err: "unknown field (query_invalid)\noutcome:dneied\n        ^^^^^^\n"},
		{name: "histogram needs a key", bare: true, args: []string{"--server", "{server}", "audit", "histogram"}, code: 1, err: msgSignIn + "\n"},
		{
			name:  "aggregate prints a row per bucket",
			args:  []string{"audit", "aggregate", "--query", `{"aggs":{}}`},
			calls: []call{{req: "GET audit/aggregate?q=%7B%22aggs%22%3A%7B%7D%7D", reply: `{"levels":[{"name":"by"}],"metrics":[{"name":"users","key":null},{"name":"p","key":"99"}],"rows":[{"keys":["web"],"doc_count":3,"values":[2,null]},{"keys":[null],"doc_count":1,"values":[1.5,7]}],"truncated":true,"warnings":["w"]}`}},
			out:   tab("BY\tDOC_COUNT\tUSERS\tP[99]", "web\t3\t2\t-", "-\t1\t1.5\t7"),
			err:   "warning: w\nThe rows stop at the server's limit and more exist; use a larger interval, a smaller size or a shorter window.\n",
		},
		{name: "aggregate needs a Query DSL body", args: []string{"audit", "aggregate", "--query", "origin:web"}, code: 2, err: "--query must be a Query DSL JSON body with aggs, such as '{\"aggs\":{\"by\":{\"terms\":{\"field\":\"origin\"}}}}'\n"},
		{name: "aggregate underlines a refused query", args: []string{"audit", "aggregate", "--query", `{"aggs":1}`}, calls: []call{{req: "GET audit/aggregate?q=%7B%22aggs%22%3A1%7D", status: 422, reply: `{"error":"bad","code":"query_invalid","start":8,"end":9}`}}, code: 1, err: "bad (query_invalid)\n{\"aggs\":1}\n        ^\n"},
		{name: "aggregate needs a key", bare: true, args: []string{"--server", "{server}", "audit", "aggregate", "--query", "{}"}, code: 1, err: msgSignIn + "\n"},
		{
			name:  "fields lists the fields",
			args:  []string{"audit", "fields"},
			calls: []call{{req: "GET audit/fields", reply: `{"fields":[{"name":"origin","aliases":["via"],"type":"enum","description":"How"},{"name":"seq","aliases":[],"type":"int","description":"Order"}]}`}},
			out:   tab("FIELD\tALIASES\tTYPE\tDESCRIPTION", "origin\tvia\tenum\tHow", "seq\t-\tint\tOrder"),
		},
		{name: "fields reports a failing read", args: []string{"audit", "fields"}, calls: []call{{req: "GET audit/fields", status: 403, reply: `{"error":"admins only","code":"forbidden"}`}}, code: 1, err: "admins only (forbidden)\n"},
		{
			name:  "export streams NDJSON and warns at the row limit",
			args:  []string{"audit", "export", "--query", "origin:web"},
			calls: []call{{req: "GET audit/export?format=ndjson&q=origin%3Aweb", sent: map[string]string{"Accept": "application/x-ndjson"}, header: ndjson, reply: "{\"a\":1}\n{\"b\":2}\n", loose: true}},
			out:   "{\"a\":1}\n{\"b\":2}\n",
			err:   "The export stopped at the server's limit of 2 rows; narrow --from and --to to export the rest.\n",
		},
		{
			name:  "export writes CSV to a file",
			args:  []string{"audit", "export", "--format", "csv", "--file", "{dir}/a.csv"},
			calls: []call{{req: "GET audit/export?format=csv", sent: map[string]string{"Accept": "text/csv"}, header: map[string]string{"Content-Type": "text/csv"}, reply: "id,action\n1,\"a,b\"\n2,c\n", loose: true}},
			out:   "Wrote 2 events to {dir}/a.csv.\n",
			want:  map[string]string{"a.csv": "id,action\n1,\"a,b\"\n2,c\n"},
		},
		{name: "export of nothing writes no rows", args: []string{"audit", "export", "--format", "csv", "--file", "{dir}/a.csv"}, calls: []call{{req: "GET audit/export?format=csv", header: map[string]string{"Content-Type": "text/csv"}, loose: true}}, out: "Wrote 0 events to {dir}/a.csv.\n", want: map[string]string{"a.csv": ""}},
		{
			name:  "export to a file stops at a broken stream and keeps the partial file",
			args:  []string{"audit", "export", "--file", "{dir}/a.json"},
			calls: []call{{req: "GET audit/export?format=ndjson", header: ndjson, reply: "{\"a\":1}\n{\"b\"", loose: true}},
			code:  1,
			err:   "the export is incomplete: {dir}/a.json.partial holds the first 1 events: unexpected EOF\n",
			want:  map[string]string{"a.json.partial": "{\"a\":1}\n{\"b\""},
		},
		{
			name:  "export to standard output stops at a broken CSV row",
			args:  []string{"audit", "export", "--format", "csv"},
			calls: []call{{req: "GET audit/export?format=csv", header: map[string]string{"Content-Type": "text/csv"}, reply: "id\n1\n\"x", loose: true}},
			code:  1,
			out:   "id\n1\n\"x",
			err:   "the export is incomplete after 1 events: parse error on line 3, column 3: extraneous or missing \" in quoted-field\n",
		},
		{name: "export refuses an unwritable file", args: []string{"audit", "export", "--file", "{dir}/none/a.json"}, calls: []call{{req: "GET audit/export?format=ndjson", header: ndjson, loose: true}}, code: 2, err: "cannot write {dir}/none/a.json.partial: open {dir}/none/a.json.partial: no such file or directory\n"},
		{name: "export refuses an unknown format", args: []string{"audit", "export", "--format", "xml"}, code: 2, err: "--format must be ndjson or csv, not \"xml\"\n"},
		{name: "export underlines a refused query", args: []string{"audit", "export", "--query", "outcome:dneied"}, calls: []call{{req: "GET audit/export?format=ndjson&q=outcome%3Adneied", status: 422, reply: invalid}}, code: 1, err: "unknown field (query_invalid)\noutcome:dneied\n        ^^^^^^\n"},
		{name: "export needs a key", bare: true, args: []string{"--server", "{server}", "audit", "export"}, code: 1, err: msgSignIn + "\n"},
	})
}

func TestUnderline(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 200) + "BAD" + strings.Repeat("z", 200)
	for _, c := range []struct {
		name, query string
		start, end  int
		line, marks string
	}{
		{"a span on the second line marks that line", "a\nbc def\ng", 5, 8, "bc def", "   ^^^"},
		{"an empty span gets one mark", "abc", 1, 0, "abc", " ^"},
		{"a span past the end stops at the end", "abc", 2, 9, "abc", "  ^"},
		{"a long line is cut around the span", long, 200, 203, "..." + strings.Repeat("a", 40) + "BAD" + strings.Repeat("z", 71) + "...", strings.Repeat(" ", 43) + "^^^"},
		{"a span near the end of a long line keeps the end", long, 400, 403, "..." + strings.Repeat("z", 114), strings.Repeat(" ", 3+111) + "^^^"},
		{"wide runes take two cells", "日本 x", 7, 8, "日本 x", "     ^"},
		{"a span in the middle of a long line of wide runes", strings.Repeat("日", 100), 150, 153, "..." + strings.Repeat("日", 57) + "...", strings.Repeat(" ", 3+40) + "^^"},
		{"combining marks take no cells", "éx", 3, 4, "éx", " ^"},
		{"a cut never starts on a combining mark", strings.Repeat("x", 100) + "e\u0301" + strings.Repeat("a", 40) + "BAD" + strings.Repeat("z", 200), 143, 146, "..." + strings.Repeat("a", 40) + "BAD" + strings.Repeat("z", 71) + "...", strings.Repeat(" ", 43) + "^^^"},
	} {
		line, marks, ok := underline(c.query, c.start, c.end)
		if !ok || line != c.line || marks != c.marks {
			t.Errorf("%s: underline = %q, %q, %v; want %q, %q", c.name, line, marks, ok, c.line, c.marks)
		}
	}
	for _, c := range []struct {
		query      string
		start, end int
	}{{"abc", -1, 1}, {"abc", 4, 5}, {"日", 1, 3}, {"日x", 0, 1}} {
		if _, _, ok := underline(c.query, c.start, c.end); ok {
			t.Errorf("underline(%q, %d, %d) marked a span that does not start on a rune", c.query, c.start, c.end)
		}
	}
}
