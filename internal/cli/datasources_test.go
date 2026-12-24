package cli

import (
	"strings"
	"testing"
)

func TestDatasources(t *testing.T) {
	t.Parallel()
	listed := `{"datasources":[` +
		`{"uid":"prom","type":"prometheus","name":"Prom","healthy":true,"slow":true,"source":"file","audience":"everyone","dashboard_count":3,"checked_at":"` + at1 + `"},` +
		`{"uid":"loki","type":"loki","name":"Loki","healthy":false,"message":"down","detail":"dial","source":"app","audience":"admins","dashboard_count":0,"checked_at":"` + at1 + `"},` +
		`{"uid":"ch","type":"clickhouse","name":"CH","healthy":false,"source":"app","audience":"everyone","dashboard_count":1,"checked_at":"` + at1 + `"}]}`
	recheck := func(healthy string) string {
		return `{"uid":"loki","type":"loki","name":"Loki","healthy":` + healthy + `,"checked_at":"` + at1 + `"}`
	}
	runCases(t, []cliCase{
		{
			name:  "list prints each datasource with its health and audience",
			args:  []string{"datasources", "list"},
			calls: []call{{req: "GET datasources?limit=250", reply: listed}},
			out: tab("UID\tTYPE\tNAME\tHEALTH\tSOURCE\tAUDIENCE\tDASHBOARDS\tCHECKED",
				"prom\tprometheus\tProm\thealthy, slow\tfile\teveryone\t3\t2026-01-02T03:04Z",
				"loki\tloki\tLoki\tunhealthy: down (dial)\tapp\tadmins\t0\t2026-01-02T03:04Z",
				"ch\tclickhouse\tCH\tunhealthy\tapp\teveryone\t1\t2026-01-02T03:04Z"),
		},
		{name: "list leaves out the audience for a non-Admin", args: []string{"datasources", "list"}, calls: []call{{req: "GET datasources?limit=250", reply: `{"datasources":[{"uid":"prom","type":"prometheus","name":"Prom","healthy":true,"source":"file","dashboard_count":3,"checked_at":"` + at1 + `"}]}`}}, out: tab("UID\tTYPE\tNAME\tHEALTH\tSOURCE\tDASHBOARDS\tCHECKED", "prom\tprometheus\tProm\thealthy\tfile\t3\t2026-01-02T03:04Z")},
		{name: "list says when there are none", args: []string{"datasources", "list"}, calls: []call{{req: "GET datasources?limit=250", reply: `{"datasources":[]}`}}, err: "No datasources yet\n"},
		{name: "list reports a failing read", args: []string{"datasources", "list"}, calls: []call{{req: "GET datasources?limit=250", status: 500, reply: `{"error":"down","code":"internal"}`}}, code: 1, err: "down (internal)\n"},
		{name: "recheck prints the new health", args: []string{"datasources", "recheck", "loki"}, calls: []call{{req: "POST datasources/loki/recheck", body: `{}`, reply: recheck("true")}}, out: tab("UID\tloki", "Type\tloki", "Health\thealthy", "Checked\t2026-01-02T03:04Z")},
		{name: "recheck exits 1 when it is still unhealthy", args: []string{"datasources", "recheck", "loki"}, calls: []call{{req: "POST datasources/loki/recheck", body: `{}`, reply: recheck("false")}}, code: 1, out: tab("UID\tloki", "Type\tloki", "Health\tunhealthy", "Checked\t2026-01-02T03:04Z"), err: "the datasource is still unhealthy\n"},
		{name: "recheck --json prints the body", args: []string{"--json", "datasources", "recheck", "loki"}, calls: []call{{req: "POST datasources/loki/recheck", body: `{}`, reply: recheck("true")}}, out: "{reply:0}\n"},
		{name: "recheck reports an unreadable reply", args: []string{"datasources", "recheck", "loki"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "recheck reports a missing datasource", args: []string{"datasources", "recheck", "loki"}, calls: []call{{req: "POST datasources/loki/recheck", body: `{}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "recheck needs a key", bare: true, args: []string{"--server", "{server}", "datasources", "recheck", "loki"}, code: 1, err: msgSignIn + "\n"},
		{
			name:  "metrics lists the metric names",
			args:  []string{"datasources", "metrics", "prom", "--search", "http", "--limit", "2"},
			calls: []call{{req: "GET datasources/prom/metrics?limit=2&search=http", reply: `{"metrics":[{"name":"http_requests_total","type":"counter","unit":"","table":"","help":"Requests"},{"name":"http_latency","type":"","unit":"s","table":"otel_metrics_sum","help":""}],"truncated":true}`}},
			out:   tab("NAME\tTYPE\tUNIT\tTABLE\tHELP", "http_requests_total\tcounter\t-\t-\tRequests", "http_latency\t-\ts\totel_metrics_sum\t"),
			err:   "More exist beyond the first 2. Raise --limit (at most 500) or narrow with --search.\n",
		},
		{name: "metrics refuses a bad limit", args: []string{"datasources", "metrics", "prom", "--limit", "501"}, code: 2, err: "--limit must be 1 to 500\n"},
		{name: "metrics needs a key", bare: true, args: []string{"--server", "{server}", "datasources", "metrics", "prom"}, code: 1, err: msgSignIn + "\n"},
		{name: "metrics reports a failing read", args: []string{"datasources", "metrics", "prom"}, calls: []call{{req: "GET datasources/prom/metrics?limit=100", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "labels lists the label names seen in a window",
			args:  []string{"datasources", "labels", "ch", "--metric", "m", "--table", "otel_logs", "--from", "now-6h", "--to", "now"},
			calls: []call{{req: "GET datasources/ch/labels?from=now-6h&limit=100&metric=m&table=otel_logs&to=now", reply: `{"labels":["service.name","host"],"truncated":false}`}},
			out:   "service.name\nhost\n",
		},
		{name: "labels refuses half a window", args: []string{"datasources", "labels", "ch", "--from", "now-6h"}, code: 2, err: "--from and --to are given together or not at all\n"},
		{name: "label-values lists the values of a label", args: []string{"datasources", "label-values", "loki", "service/name", "--limit", "1"}, calls: []call{{req: "GET datasources/loki/labels/service%2Fname/values?limit=1", reply: `{"values":["checkout"],"truncated":true}`}}, out: "checkout\n", err: "More exist beyond the first 1. Raise --limit (at most 500) or narrow with --search.\n"},
		{name: "label-values --json prints the body", args: []string{"--json", "datasources", "label-values", "loki", "app"}, calls: []call{{req: "GET datasources/loki/labels/app/values?limit=100", reply: `{"values":[],"truncated":false}`}}, out: "{reply:0}\n"},
		{name: "lint prints the diagnostics and fails on an error", args: []string{"datasources", "lint", "prom", "rate(x[5m]", "+", "1"}, calls: []call{{req: "POST datasources/prom/lint", body: `{"query":"rate(x[5m] + 1"}`, reply: `{"diagnostics":[{"severity":"error","message":"unclosed","start":4,"end":10},{"severity":"warning","message":"unknown metric x","start":5,"end":6}]}`}}, code: 1, out: "error 4-10  unclosed\nwarning 5-6  unknown metric x\n", err: "the query has 1 errors\n"},
		{name: "lint says when a query is clean", args: []string{"datasources", "lint", "prom", "up"}, calls: []call{{req: "POST datasources/prom/lint", body: `{"query":"up"}`, reply: `{"diagnostics":[]}`}}, out: "No diagnostics\n"},
		{name: "lint --json prints the body and still fails on an error", args: []string{"--json", "datasources", "lint", "prom", "x("}, calls: []call{{req: "POST datasources/prom/lint", body: `{"query":"x("}`, reply: `{"diagnostics":[{"severity":"error","message":"m","start":0,"end":2}]}`}}, code: 1, out: "{reply:0}\n", err: `{"error":"the query has 1 errors","code":"failed"}` + "\n"},
		{name: "lint reports an unreadable reply", args: []string{"datasources", "lint", "prom", "up"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "lint reports a failing call", args: []string{"datasources", "lint", "prom", "up"}, calls: []call{{req: "POST datasources/prom/lint", body: `{"query":"up"}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "lint needs a key", bare: true, args: []string{"--server", "{server}", "datasources", "lint", "prom", "up"}, code: 1, err: msgSignIn + "\n"},
		{name: "lint needs a query", args: []string{"datasources", "lint", "prom"}, code: 2, err: "observebase datasources lint takes a datasource uid and a query\n"},
		{
			name:  "log-volume counts lines per level",
			args:  []string{"datasources", "log-volume", "loki", `{app="shop"}`, "--buckets", "2", "--from", "now-2h"},
			calls: []call{{req: "POST datasources/loki/log-volume", body: `{"query":"{app=\"shop\"}","from":"now-2h","to":"now","buckets":2}`, reply: `{"total":9,"partial":true,"counted_from":"` + at1 + `","buckets":[{"start":"` + at1 + `","error":1,"warning":2,"info":3,"other":3}]}`}},
			out:   tab("START\tERROR\tWARNING\tINFO\tOTHER", at1+"\t1\t2\t3\t3") + "Total 9\n",
			err:   "The datasource ran out of time, so only the lines from " + at1 + " on were counted; the earlier buckets read 0.\n",
		},
		{name: "log-volume refuses a bad bucket count", args: []string{"datasources", "log-volume", "loki", "x", "--buckets", "0"}, code: 2, err: "--buckets must be 1 to 200\n"},
		{name: "log-volume needs a key", bare: true, args: []string{"--server", "{server}", "datasources", "log-volume", "loki", "x"}, code: 1, err: msgSignIn + "\n"},
		{name: "log-volume reports a failing call", args: []string{"datasources", "log-volume", "loki", "x"}, calls: []call{{req: "POST datasources/loki/log-volume", body: `{"query":"x","from":"now-1h","to":"now","buckets":60}`, status: 422, reply: `{"error":"bad","code":"invalid_query"}`}}, code: 1, err: "bad (invalid_query)\n"},
		{
			name:  "trace-stats counts spans with a filter",
			args:  []string{"datasources", "trace-stats", "tempo", "{", "}"},
			calls: []call{{req: "POST datasources/tempo/trace-stats", body: `{"query":"{ }","from":"now-1h","to":"now","buckets":60}`, reply: `{"spans":10,"errors":1,"partial":true,"buckets":[{"start":"` + at1 + `","spans":10,"errors":1,"p50_ms":1.5,"p95_ms":20,"p99_ms":null}]}`}},
			out:   tab("START\tSPANS\tERRORS\tP50\tP95\tP99", at1+"\t10\t1\t1.5ms\t20ms\t-") + "Spans 10, errors 1\n",
			err:   "Tempo did not search every block, so the counts are a lower bound.\n",
		},
		{name: "trace-stats matches every Tempo span without a filter", args: []string{"datasources", "trace-stats", "tempo"}, calls: []call{listDatasourcesCall, {req: "POST datasources/tempo/trace-stats", body: `{"query":"{}","from":"now-1h","to":"now","buckets":60}`, reply: `{"spans":0,"errors":0,"buckets":[]}`}}, out: "START  SPANS  ERRORS  P50  P95  P99\nSpans 0, errors 0\n"},
		{name: "trace-stats matches every ClickHouse span without a filter", args: []string{"datasources", "trace-stats", "ch", "--json"}, calls: []call{listDatasourcesCall, {req: "POST datasources/ch/trace-stats", body: `{"query":"","from":"now-1h","to":"now","buckets":60}`, reply: `{"spans":0,"errors":0,"buckets":[]}`}}, out: "{reply:1}\n"},
		{name: "trace-stats refuses an unknown datasource", args: []string{"datasources", "trace-stats", "x"}, calls: []call{listDatasourcesCall}, code: 2, err: "no datasource has uid \"x\"; observebase doctor lists them\n"},
		{name: "trace-stats refuses a bad bucket count", args: []string{"datasources", "trace-stats", "tempo", "--buckets", "201"}, code: 2, err: "--buckets must be 1 to 200\n"},
		{name: "trace-stats needs a key", bare: true, args: []string{"--server", "{server}", "datasources", "trace-stats", "tempo"}, code: 1, err: msgSignIn + "\n"},
		{name: "trace-stats reports a failing call", args: []string{"datasources", "trace-stats", "tempo", "{}"}, calls: []call{{req: "POST datasources/tempo/trace-stats", body: `{"query":"{}","from":"now-1h","to":"now","buckets":60}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "trace-logs prints the lines of a span",
			args:  []string{"datasources", "trace-logs", "loki", "4bf92f3577b34da6", "--span", "00f067aa0ba902b7", "--service", "checkout", "--limit", "1", "--from", "now-5m"},
			calls: []call{{req: "POST datasources/loki/trace-logs", body: `{"trace_id":"4bf92f3577b34da6","span_id":"00f067aa0ba902b7","service":"checkout","from":"now-5m","to":"now","limit":1}`, reply: framesJSON(frameJSON("", `{}`, fld("Time", "time", `[1000,2000]`), fld("body", "string", `["a","b"]`)))}},
			out:   "1970-01-01T00:00:02.000Z  b\n",
		},
		{name: "trace-logs says when no line carries the trace", args: []string{"datasources", "trace-logs", "loki", "4bf92f3577b34da6"}, calls: []call{{req: "POST datasources/loki/trace-logs", body: `{"trace_id":"4bf92f3577b34da6","from":"now-1h","to":"now","limit":100}`, reply: framesJSON()}}, err: "No log lines between now-1h and now\n"},
		{name: "trace-logs refuses a bad limit", args: []string{"datasources", "trace-logs", "loki", "4bf92f3577b34da6", "--limit", "0"}, code: 2, err: "--limit must be 1 to 1000\n"},
		{name: "trace-logs needs a key", bare: true, args: []string{"--server", "{server}", "datasources", "trace-logs", "loki", "4bf92f3577b34da6"}, code: 1, err: msgSignIn + "\n"},
		{name: "trace-logs reports a failing call", args: []string{"datasources", "trace-logs", "loki", "4bf92f3577b34da6"}, calls: []call{{req: "POST datasources/loki/trace-logs", body: `{"trace_id":"4bf92f3577b34da6","from":"now-1h","to":"now","limit":100}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
	})
}

func TestDatasourceDiscovery(t *testing.T) {
	t.Parallel()
	runCases(t, []cliCase{
		{name: "schema lists the tables", args: []string{"datasources", "schema", "ch"}, calls: []call{{req: "GET datasources/ch/schema", reply: `{"tables":[{"name":"otel_logs","kind":"logs"},{"name":"t","kind":""}],"truncated":true,"next_offset":2}`, loose: true}}, out: tab("TABLE\tKIND", "otel_logs\tlogs", "t\t-"), err: "More exist. Read the next page with --offset 2.\n"},
		{name: "schema lists the columns of a table", args: []string{"datasources", "schema", "ch", "--table", "otel_logs", "--offset", "5"}, calls: []call{{req: "GET datasources/ch/schema?offset=5&table=otel_logs", reply: `{"table":"otel_logs","columns":[{"name":"Body","type":"String"},{"name":"X","type":""}],"truncated":true,"next_offset":null}`, loose: true}}, out: tab("COLUMN\tTYPE", "Body\tString", "X\t-"), err: "The list was cut to fit.\n"},
		{
			name:  "schema lists the services and attributes of a trace datasource",
			args:  []string{"datasources", "schema", "tempo"},
			calls: []call{{req: "GET datasources/tempo/schema", reply: `{"datasource":"tempo","columns":["service","span"],"rows":[["checkout","GET /"],["cart",null]],"attributes":["http.method"],"truncated":false}`, loose: true}},
			out:   tab("service\tspan", "checkout\tGET /", "cart\t-") + "\n" + tab("ATTRIBUTE", "http.method"),
		},
		{name: "schema reports unreadable columns of a table", args: []string{"datasources", "schema", "ch", "--table", "t"}, calls: []call{{req: "GET datasources/ch/schema?table=t", reply: `{"table":"t","columns":["x"]}`, loose: true}}, code: 1, err: "decode the columns: json: cannot unmarshal string into .0 of type cli.schemaColumn\n"},
		{name: "schema reports unreadable headers", args: []string{"datasources", "schema", "tempo"}, calls: []call{{req: "GET datasources/tempo/schema", reply: `{"datasource":"tempo","columns":[1]}`, loose: true}}, code: 1, err: "decode the columns: json: cannot unmarshal number into .0 of type string\n"},
		{name: "schema refuses a negative offset", args: []string{"datasources", "schema", "ch", "--offset", "-1"}, code: 2, err: "--offset must be 0 or more\n"},
		{name: "schema needs a key", bare: true, args: []string{"--server", "{server}", "datasources", "schema", "ch"}, code: 1, err: msgSignIn + "\n"},
		{name: "sample prints a few rows", args: []string{"datasources", "sample", "ch", "--table", "otel_logs", "--limit", "2"}, calls: []call{{req: "GET datasources/ch/sample?limit=2&table=otel_logs", reply: `{"columns":["Body","Count"],"rows":[["hi",2],["",3.5]],"truncated":true}`}}, out: tab("Body\tCount", "hi\t2", "\t3.5"), err: "Columns, cells or rows were cut to fit; ask for fewer rows with --limit.\n"},
		{name: "sample refuses a bad limit", args: []string{"datasources", "sample", "ch", "--limit", "21"}, code: 2, err: "--limit must be 1 to 20\n"},
		{name: "sample reports a failing read", args: []string{"datasources", "sample", "ch"}, calls: []call{{req: "GET datasources/ch/sample", status: 422, reply: `{"error":"needs a table","code":"invalid_query"}`}}, code: 1, err: "needs a table (invalid_query)\n"},
		{
			name:  "services lists the services of one datasource",
			args:  []string{"datasources", "services", "loki", "--signal", "logs", "--window", "15m", "--service", "CHECK"},
			calls: []call{{req: "GET datasources/loki/services?signal=logs&window=15m", reply: `{"datasource":"loki","signal":"logs","field":"service_name","window_seconds":900,"services":["checkout","cart","checkout-v2"],"truncated":true}`}},
			out:   "checkout\ncheckout-v2\n",
			err:   "The list is cut at 3 services; narrow it with --service.\nServices are in service_name over the last 15m.\n",
		},
		{name: "services names a window in hours or seconds", args: []string{"datasources", "services", "loki"}, calls: []call{{req: "GET datasources/loki/services", reply: `{"datasource":"loki","signal":"logs","field":"app","window_seconds":3600,"services":[]}`}}, err: "Services are in app over the last 1h.\n"},
		{name: "services names a window in seconds", args: []string{"datasources", "services", "loki"}, calls: []call{{req: "GET datasources/loki/services", reply: `{"datasource":"loki","signal":"logs","field":"app","window_seconds":90,"services":[]}`}}, err: "Services are in app over the last 90s.\n"},
		{name: "services of a datasource without a field prints only names", args: []string{"datasources", "services", "jaeger"}, calls: []call{{req: "GET datasources/jaeger/services", reply: `{"datasource":"jaeger","signal":"traces","field":"","window_seconds":0,"services":["a"]}`}}, out: "a\n"},
		{name: "services reports a failing read", args: []string{"datasources", "services", "loki"}, calls: []call{{req: "GET datasources/loki/services", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name: "services asks every datasource and prints a row per source",
			args: []string{"datasources", "services", "--window", "1h"},
			calls: []call{
				{req: "GET datasources?limit=250", reply: `{"datasources":[{"uid":"loki","type":"loki"},{"uid":"ch","type":"clickhouse"},{"uid":"es","type":"elasticsearch","spans":"jaeger"},{"uid":"x","type":"other"}]}`},
				{req: "GET datasources/loki/services?signal=logs&window=1h", unordered: true, reply: `{"datasource":"loki","signal":"logs","field":"service_name","window_seconds":3600,"services":["a","b","c","d","e","f","g","h","i","j"]}`},
				{req: "GET datasources/ch/services?signal=logs&window=1h", unordered: true, reply: `{"datasource":"ch","signal":"logs","field":"ServiceName","window_seconds":3600,"services":[]}`},
				{req: "GET datasources/ch/services?signal=traces&window=1h", unordered: true, status: 504, reply: `{"error":"timed out","code":"timeout"}`},
				{req: "GET datasources/es/services?signal=traces&window=1h", unordered: true, reply: `[]`, loose: true},
			},
			out: tab("DATASOURCE\tTYPE\tSIGNAL\tFIELD\tSERVICES",
				"loki\tloki\tlogs\tservice_name\ta, b, c, d, e, f, g, h +2 more",
				"ch\tclickhouse\tlogs\tServiceName\tnone seen",
				"ch\tclickhouse\ttraces\t\tunavailable: timed out (timeout)",
				"es\telasticsearch\ttraces\t\tunavailable: "+strings.TrimSuffix(unreadableJSON, "\n")),
		},
		{
			name: "services --service keeps the sources that hold it",
			args: []string{"datasources", "services", "--service", "pay", "--signal", "traces", "--json"},
			calls: []call{
				{req: "GET datasources?limit=250", reply: `{"datasources":[{"uid":"tempo","type":"tempo"},{"uid":"jaeger","type":"jaeger"},{"uid":"loki","type":"loki"}]}`},
				{req: "GET datasources/tempo/services?signal=traces", unordered: true, reply: `{"datasource":"tempo","signal":"traces","field":"resource.service.name","window_seconds":3600,"services":["payments","cart"],"truncated":true}`},
				{req: "GET datasources/jaeger/services?signal=traces", unordered: true, reply: `{"datasource":"jaeger","signal":"traces","field":"","window_seconds":0,"services":["cart"]}`},
			},
			out: `{"sources":[{"datasource":"tempo","type":"tempo","signal":"traces","field":"resource.service.name","services":["payments"],"truncated":true}]}` + "\n",
		},
		{
			name:  "services says when no source holds the service",
			args:  []string{"datasources", "services", "--service", "pay"},
			calls: []call{{req: "GET datasources?limit=250", reply: `{"datasources":[{"uid":"tempo","type":"tempo"}]}`}, {req: "GET datasources/tempo/services?signal=traces", reply: `{"datasource":"tempo","signal":"traces","field":"f","window_seconds":3600,"services":["cart"]}`}},
			err:   "No datasource holds a matching service\n",
		},
		{name: "services --json with no source prints an empty list", args: []string{"--json", "datasources", "services"}, calls: []call{{req: "GET datasources?limit=250", reply: `{"datasources":[]}`}}, out: `{"sources":[]}` + "\n"},
		{name: "services reports a failing datasource list", args: []string{"datasources", "services"}, calls: []call{{req: "GET datasources?limit=250", status: 500, reply: `{"error":"down","code":"internal"}`}}, code: 1, err: "down (internal)\n"},
		{name: "services needs a key", bare: true, args: []string{"--server", "{server}", "datasources", "services"}, code: 1, err: msgSignIn + "\n"},
		{name: "services takes at most one datasource", args: []string{"datasources", "services", "a", "b"}, code: 2, err: "observebase datasources services takes at most one datasource uid\n"},
	})
}

func TestDatasourceManagement(t *testing.T) {
	t.Parallel()
	config := `{"uid":"logs","type":"loki","name":"Logs","audience":"everyone","address":"https://loki.example.com","username":"u","tenant_id":"t1","secrets_set":["bearer_token","header:X-Org"],"updated_at":"` + at1 + `"}`
	added := "Added datasource logs\nCheck it now: observebase datasources recheck logs\n"
	runCases(t, []cliCase{
		{
			name:  "get prints the definition without credentials",
			args:  []string{"datasources", "get", "logs"},
			calls: []call{{req: "GET datasources/logs/config", reply: config}},
			out:   tab("UID\tlogs", "Type\tloki", "Name\tLogs", "Audience\teveryone", "Address\thttps://loki.example.com", "Username\tu", "Tenant\tt1", "Credentials set\tbearer_token, header:X-Org", "Updated\t2026-01-02T03:04Z"),
		},
		{
			name:  "get prints every optional setting it has",
			args:  []string{"datasources", "get", "es"},
			calls: []call{{req: "GET datasources/es/config", reply: `{"uid":"es","type":"elasticsearch","name":"ES","audience":"admins","address":"https://es","database":"db","scrape_interval":"15s","index":"logs-*","time_field":"@timestamp","query_language":"kql","spans":"jaeger","secrets_set":[],"updated_at":"` + at1 + `"}`, loose: true}},
			out:   tab("UID\tes", "Type\telasticsearch", "Name\tES", "Audience\tadmins", "Address\thttps://es", "Database\tdb", "Scrape interval\t15s", "Index\tlogs-*", "Time field\t@timestamp", "Query language\tkql", "Spans\tjaeger", "Credentials set\tnone", "Updated\t2026-01-02T03:04Z"),
		},
		{name: "get reports a file datasource", args: []string{"datasources", "get", "prom"}, calls: []call{{req: "GET datasources/prom/config", status: 409, reply: `{"error":"from the file","code":"datasource_from_file"}`}}, code: 1, err: "from the file (datasource_from_file)\n"},
		{
			name:  "add saves a datasource with credentials from files and standard input",
			args:  []string{"datasources", "add", "logs", "--type", "loki", "--address", "https://loki.example.com", "--name", "Logs", "--audience", "admins", "--username", "u", "--tenant-id", "t1", "--password-file", "{dir}/pw", "--bearer-token-file", "-", "--header", "X-Org={dir}/org", "--field-message", "msg", "--field-trace-id", "tid", "--timeout", "30s", "--max-series", "500", "--max-rows", "10", "--grafana-uid", "g1,g2"},
			stdin: "token\n",
			files: map[string]string{"pw": "secret\r\n", "org": "acme"},
			calls: []call{{req: "POST datasources", body: `{"uid":"logs","type":"loki","name":"Logs","audience":"admins","address":"https://loki.example.com","username":"u","tenant_id":"t1","grafana_uids":["g1","g2"],"fields":{"message":"msg","trace_id":"tid"},"limits":{"timeout":"30s","max_series":500,"max_rows":10},"secrets":{"password":"secret","bearer_token":"token","headers":{"X-Org":"acme"}}}`, status: 201, reply: config}},
			out:   added,
		},
		{
			name:  "add sets every other setting",
			args:  []string{"datasources", "add", "logs", "--type", "elasticsearch", "--address", "https://es", "--database", "d", "--tls", "--scrape-interval", "15s", "--index", "logs-*", "--time-field", "@t", "--query-language", "kql", "--spans", "jaeger", "--field-level", "lvl", "--field-service", "svc", "--field-span-id", "sid", "--max-points", "9", "--max-concurrent-queries", "2", "--api-key-file", "{dir}/k"},
			files: map[string]string{"k": "key"},
			calls: []call{{req: "POST datasources", body: `{"uid":"logs","type":"elasticsearch","address":"https://es","database":"d","tls":true,"scrape_interval":"15s","index":"logs-*","time_field":"@t","query_language":"kql","spans":"jaeger","fields":{"level":"lvl","service":"svc","span_id":"sid"},"limits":{"max_points":9,"max_concurrent_queries":2},"secrets":{"api_key":"key"}}`, status: 201, reply: config}},
			out:   added,
		},
		{name: "add --json prints the body", args: []string{"--json", "datasources", "add", "logs", "--type", "loki", "--address", "https://l"}, calls: []call{{req: "POST datasources", body: `{"uid":"logs","type":"loki","address":"https://l"}`, status: 201, reply: config}}, out: "{reply:0}\n"},
		{name: "add needs a type and an address", args: []string{"datasources", "add", "logs", "--type", "loki"}, code: 2, err: "pass --type and --address\n"},
		{name: "add refuses two credentials from standard input", args: []string{"datasources", "add", "l", "--type", "loki", "--address", "a", "--password-file", "-", "--api-key-file", "-"}, stdin: "x", code: 2, err: "only one credential can be read from standard input\n"},
		{name: "add refuses an empty credential", args: []string{"datasources", "add", "l", "--type", "loki", "--address", "a", "--password-file", "-"}, stdin: "\n", code: 2, err: "the credential in standard input is empty\n"},
		{name: "add refuses a long credential", args: []string{"datasources", "add", "l", "--type", "loki", "--address", "a", "--password-file", "{dir}/pw"}, files: map[string]string{"pw": strings.Repeat("x", 4097)}, code: 2, err: "the credential in {dir}/pw is longer than 4096 bytes\n"},
		{name: "add refuses a missing credential file", args: []string{"datasources", "add", "l", "--type", "loki", "--address", "a", "--password-file", "{dir}/none"}, code: 1, err: "read the credential: open {dir}/none: no such file or directory\n"},
		{name: "add refuses a header without a file", args: []string{"datasources", "add", "l", "--type", "loki", "--address", "a", "--header", "X-Org"}, code: 2, err: "--header takes NAME=FILE, got \"X-Org\"\n"},
		{name: "add refuses an empty header file", args: []string{"datasources", "add", "l", "--type", "loki", "--address", "a", "--header", "X={dir}/h"}, files: map[string]string{"h": ""}, code: 2, err: "the credential in {dir}/h is empty\n"},
		{name: "add needs a key", bare: true, args: []string{"--server", "{server}", "datasources", "add", "l", "--type", "loki", "--address", "a"}, code: 1, err: msgSignIn + "\n"},
		{name: "add reports a refused address", args: []string{"datasources", "add", "l", "--type", "loki", "--address", "a"}, calls: []call{{req: "POST datasources", body: `{"uid":"l","type":"loki","address":"a"}`, status: 422, reply: `{"error":"bad address","code":"invalid_datasource"}`}}, code: 1, err: "bad address (invalid_datasource)\n"},
		{name: "edit changes what it is given and clears a credential", args: []string{"datasources", "edit", "logs", "--address", "https://l2", "--clear", "bearer_token", "--clear", "header:X-Org"}, calls: []call{{req: "PATCH datasources/logs", body: `{"address":"https://l2","clear_secrets":["bearer_token","header:X-Org"]}`, reply: config}}, out: "Changed datasource logs\nCheck it now: observebase datasources recheck logs\n"},
		{name: "edit needs a change", args: []string{"datasources", "edit", "logs"}, code: 2, err: "pass at least one setting to change\n"},
		{name: "edit reports a bad credential file", args: []string{"datasources", "edit", "logs", "--password-file", "{dir}/none"}, code: 1, err: "read the credential: open {dir}/none: no such file or directory\n"},
		{name: "test checks a draft against the saved datasource", args: []string{"datasources", "test", "logs", "--saved", "--address", "https://l2"}, calls: []call{{req: "POST datasources/test?base=logs", body: `{"uid":"logs","address":"https://l2"}`, reply: `{"healthy":true}`}}, out: "The datasource answered the health check\n"},
		{name: "test exits 1 when the check fails", args: []string{"datasources", "test", "logs", "--type", "loki", "--address", "https://l"}, calls: []call{{req: "POST datasources/test", body: `{"uid":"logs","type":"loki","address":"https://l"}`, reply: `{"healthy":false,"message":"refused","detail":"dial tcp"}`}}, code: 1, out: "The check failed: refused (dial tcp)\n", err: "the datasource did not pass the check\n"},
		{name: "test --json prints the body and exits 1 on failure", args: []string{"--json", "datasources", "test", "logs"}, calls: []call{{req: "POST datasources/test", body: `{"uid":"logs"}`, reply: `{"healthy":false,"message":"refused"}`}}, code: 1, out: "{reply:0}\n", err: `{"error":"the datasource did not pass the check","code":"failed"}` + "\n"},
		{name: "test reports an unreadable reply", args: []string{"datasources", "test", "logs"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "test reports a failing call", args: []string{"datasources", "test", "logs"}, calls: []call{{req: "POST datasources/test", body: `{"uid":"logs"}`, status: 403, reply: `{"error":"admins only","code":"forbidden"}`}}, code: 1, err: "admins only (forbidden)\n"},
		{name: "test needs a key", bare: true, args: []string{"--server", "{server}", "datasources", "test", "logs"}, code: 1, err: msgSignIn + "\n"},
		{name: "test reports a bad credential file", args: []string{"datasources", "test", "logs", "--api-key-file", "{dir}/none"}, code: 1, err: "read the credential: open {dir}/none: no such file or directory\n"},
		{name: "remove deletes a datasource", args: []string{"datasources", "remove", "logs"}, calls: []call{{req: "DELETE datasources/logs", status: 204}}, out: "Removed datasource logs\n"},
		{name: "remove --json prints nothing", args: []string{"--json", "datasources", "remove", "logs"}, calls: []call{{req: "DELETE datasources/logs", status: 204}}},
		{
			name:  "remove names what still uses the datasource",
			args:  []string{"datasources", "remove", "logs"},
			calls: []call{{req: "DELETE datasources/logs", status: 409, reply: `{"error":"in use","code":"datasource_in_use","used_by":[{"kind":"dashboard","id":"` + id1 + `","title":"Shop"}],"hidden":2}`}},
			code:  1,
			err:   "in use (datasource_in_use)\nUsed by:\n  dashboard " + id1 + " Shop\n  and 2 more in folders you cannot see\n",
		},
		{name: "remove passes on an unreadable in-use answer", args: []string{"datasources", "remove", "logs"}, calls: []call{{req: "DELETE datasources/logs", status: 409, reply: `{"error":"in use","code":"datasource_in_use","used_by":5}`, loose: true}}, code: 1, err: "in use (datasource_in_use)\n"},
		{name: "remove passes on other errors", args: []string{"datasources", "remove", "logs"}, calls: []call{{req: "DELETE datasources/logs", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "remove needs a key", bare: true, args: []string{"--server", "{server}", "datasources", "remove", "logs"}, code: 1, err: msgSignIn + "\n"},
	})
}
