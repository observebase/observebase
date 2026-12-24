package cli

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
)

const datasourcesReply = `{"datasources":[{"uid":"loki","type":"loki","trace_search":false},{"uid":"ch","type":"clickhouse","trace_search":true},{"uid":"es","type":"elasticsearch","trace_search":false},{"uid":"tempo","type":"tempo","trace_search":true},{"uid":"jaeger","type":"jaeger","trace_search":true}]}`

var listDatasourcesCall = call{req: "GET datasources?limit=250", reply: datasourcesReply}

func fld(name, typ, values string) string {
	return `{"name":"` + name + `","type":"` + typ + `","values":` + values + `}`
}

func frameJSON(name, labels string, fields ...string) string {
	return `{"ref":"A","name":"` + name + `","labels":` + labels + `,"fields":[` + strings.Join(fields, ",") + `]}`
}

func framesJSON(frames ...string) string {
	return `{"frames":[` + strings.Join(frames, ",") + `]}`
}

func TestLogsTailReadsABatchOfLongLines(t *testing.T) {
	times, bodies := make([]string, 500), make([]string, 500)
	for i := range times {
		times[i], bodies[i] = strconv.Itoa(2000+i), `"`+strings.Repeat("x", 4<<10)+`"`
	}
	batch := framesJSON(frameJSON("", `{}`, fld("Time", "time", "["+strings.Join(times, ",")+"]"), fld("body", "string", "["+strings.Join(bodies, ",")+"]")))
	f := newFake(t, t.TempDir(), []call{
		listDatasourcesCall,
		{req: "POST datasources/loki/query", body: `{"query":"x","kind":"range","from":"now-1h","to":"now","limit":100}`, reply: framesJSON()},
		{req: "GET datasources/loki/tail?query=x", reply: "retry: 1\n\nevent: lines\ndata: " + batch + "\n\n"},
		{req: "GET datasources/loki/tail?from=1970-01-01T00%3A00%3A02.499Z&query=x", reply: "event: error\ndata: {\"error\":\"bad\",\"code\":\"invalid_query\"}\n\n"},
	})
	var out, errOut bytes.Buffer
	code := Main([]string{"--server", f.srv.URL, "--token", testKey, "logs", "x", "--datasource", "loki", "--tail"}, IO{In: strings.NewReader(""), Out: &out, Err: &errOut}, "test")
	if lines := strings.Count(out.String(), "\n"); code != 1 || lines != len(times) || errOut.String() != "bad (invalid_query)\n" {
		t.Errorf("logs --tail = %d, %d lines\n%s", code, lines, errOut.String())
	}
}

func TestLogs(t *testing.T) {
	t.Parallel()
	q := `{app=\"shop\"}`
	lokiFrames := framesJSON(
		frameJSON("", `{"app":"shop","pod":"a"}`, fld("Time", "time", `[1000,3000,null]`), fld("Line", "string", `["one","three","x"]`), fld("level", "string", `["info","error","x"]`)),
		frameJSON("", `{"app":"shop","pod":"b"}`, fld("ts", "time", `[2000]`), fld("text", "string", `["two"]`)),
		frameJSON("", `{}`, fld("n", "number", `[1]`)),
	)
	draft := `{"query":"{app=\"shop\"} |= \"error\"","language":"logql","explanation":"errors of the shop","warnings":["slow"]}`
	draftOut := "Query: {app=\"shop\"} |= \"error\"\nerrors of the shop\nWarning: slow\n"
	ndjsonLine := func(at, level, labels, line string) string {
		return `{"time":"` + at + `","level":"` + level + `","labels":` + labels + `,"line":"` + line + `"}` + "\n"
	}
	runCases(t, []cliCase{
		{
			name:  "logs prints the newest lines oldest first with the labels that vary",
			args:  []string{"logs", `{app="shop"}`, "--datasource", "loki", "--from", "now-15m", "--limit", "2"},
			calls: []call{listDatasourcesCall, {req: "POST datasources/loki/query", body: `{"query":"` + q + `","kind":"range","from":"now-15m","to":"now","limit":2}`, reply: lokiFrames}},
			out:   "1970-01-01T00:00:02.000Z  -      {pod=\"b\"}  two\n1970-01-01T00:00:03.000Z  error  {pod=\"a\"}  three\n",
		},
		{name: "logs --json prints the result", args: []string{"logs", "x", "--datasource", "loki", "--json"}, calls: []call{listDatasourcesCall, {req: "POST datasources/loki/query", body: `{"query":"x","kind":"range","from":"now-1h","to":"now","limit":100}`, reply: framesJSON()}}, out: "{reply:1}\n"},
		{name: "logs says when no line matched", args: []string{"logs", "x", "--datasource", "loki"}, calls: []call{listDatasourcesCall, {req: "POST datasources/loki/query", body: `{"query":"x","kind":"range","from":"now-1h","to":"now","limit":100}`, reply: framesJSON()}}, err: "No log lines between now-1h and now\n"},
		{
			name:  "logs prints a ClickHouse result without log lines as a table",
			args:  []string{"logs", "SELECT", "count()", "--datasource", "ch"},
			calls: []call{listDatasourcesCall, {req: "POST datasources/ch/query", body: `{"query":"SELECT count()","kind":"instant","from":"now-1h","to":"now","limit":100}`, reply: framesJSON(frameJSON("", `{}`), frameJSON("", `{}`, fld("at", "time", `[1500]`), fld("n", "number", `[5]`)))}},
			out:   tab("at\tn", "1970-01-01T00:00:01.5Z\t5"),
		},
		{
			name:  "logs keeps the newest rows of an Elasticsearch page, oldest first",
			args:  []string{"logs", "level:error", "--datasource", "es", "--limit", "3"},
			calls: []call{listDatasourcesCall, {req: "POST datasources/es/query", body: `{"query":"level:error","kind":"instant","from":"now-1h","to":"now","page_size":50,"page":1}`, reply: framesJSON(frameJSON("", `{}`, fld("@timestamp", "time", `[3000,1000,2000,4000]`), fld("message", "string", `["c","a","b","d"]`), fld("host", "string", `["h"]`)), frameJSON("", `{}`))}},
			out:   "1970-01-01T00:00:02.000Z  b\n1970-01-01T00:00:03.000Z  c\n1970-01-01T00:00:04.000Z  d\n",
		},
		{name: "logs keeps an Elasticsearch page without frames", args: []string{"logs", "x", "--datasource", "es"}, calls: []call{listDatasourcesCall, {req: "POST datasources/es/query", body: `{"query":"x","kind":"instant","from":"now-1h","to":"now","page_size":100,"page":1}`, reply: `{"meta":{}}`, loose: true}}, err: "No log lines between now-1h and now\n"},
		{name: "logs reports an unreadable Elasticsearch page", args: []string{"logs", "x", "--datasource", "es"}, calls: []call{listDatasourcesCall, {req: "POST datasources/es/query", body: `{"query":"x","kind":"instant","from":"now-1h","to":"now","page_size":100,"page":1}`, reply: `{"frames":[{"fields":[{"values":5}]}]}`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "logs refuses a large limit on Elasticsearch", args: []string{"logs", "x", "--datasource", "es", "--limit", "501"}, calls: []call{listDatasourcesCall}, code: 2, err: "--limit is at most 500 on an Elasticsearch or OpenSearch datasource\n"},
		{name: "logs refuses an unknown datasource", args: []string{"logs", "x", "--datasource", "nope"}, calls: []call{listDatasourcesCall}, code: 2, err: "no datasource has uid \"nope\"; observebase doctor lists them\n"},
		{name: "logs reports a failing datasource list", args: []string{"logs", "x", "--datasource", "loki"}, calls: []call{{req: "GET datasources?limit=250", status: 500, reply: `{"error":"down","code":"internal"}`}}, code: 1, err: "down (internal)\n"},
		{name: "logs reports a failing query", args: []string{"logs", "x", "--datasource", "loki"}, calls: []call{listDatasourcesCall, {req: "POST datasources/loki/query", body: `{"query":"x","kind":"range","from":"now-1h","to":"now","limit":100}`, status: 422, reply: `{"error":"parse error","code":"invalid_query"}`}}, code: 1, err: "parse error (invalid_query)\n"},
		{name: "logs reports an unreadable result", args: []string{"logs", "x", "--datasource", "loki"}, calls: []call{listDatasourcesCall, {req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "logs --ask --dry-run prints the drafted query", args: []string{"logs", "--ask", "shop errors", "--datasource", "loki", "--dry-run"}, calls: []call{{req: "POST datasources/loki/draft-query", body: `{"question":"shop errors","from":"now-1h","to":"now","signal":"logs"}`, draft: draft}}, err: draftOut},
		{
			name:  "logs --ask runs the drafted query",
			args:  []string{"logs", "--ask", "shop errors", "--datasource", "loki"},
			calls: []call{{req: "POST datasources/loki/draft-query", body: `{"question":"shop errors","from":"now-1h","to":"now","signal":"logs"}`, draft: draft}, listDatasourcesCall, {req: "POST datasources/loki/query", body: `{"query":"{app=\"shop\"} |= \"error\"","kind":"range","from":"now-1h","to":"now","limit":100}`, reply: framesJSON()}},
			err:   draftOut + "No log lines between now-1h and now\n",
		},
		{name: "logs --ask reports a failed draft", args: []string{"logs", "--ask", "q", "--datasource", "loki"}, calls: []call{{req: "POST datasources/loki/draft-query", body: `{"question":"q","from":"now-1h","to":"now","signal":"logs"}`, status: 503, reply: `{"error":"no model","code":"agent_unavailable"}`}}, code: 1, err: "no model (agent_unavailable)\n"},
		{
			name:  "logs --facets counts the values of fields",
			args:  []string{"logs", "x", "--datasource", "loki", "--facets", "--field", "app", "--field", "latency"},
			calls: []call{{req: "POST datasources/loki/log-facets", body: `{"query":"x","from":"now-1h","to":"now","fields":["app","latency"]}`, reply: `{"sampled":true,"lines_sampled":500,"truncated":true,"fields":[{"name":"app","kind":"label","exact":true,"values":[{"value":"shop","count":120},{"value":"cart","count":7}]},{"name":"latency","kind":"field","exact":false,"unit":"ms","values":[]}]}`}},
			out:   "app (label, exact)\n  120  shop\n    7  cart\n\nlatency (field, sampled, ms)\n",
			err:   "Fields marked sampled count the newest 500 lines\nMore fields exist than are shown; name some with --field\n",
		},
		{name: "logs --facets says when nothing can be counted", args: []string{"logs", "x", "--datasource", "loki", "--facets"}, calls: []call{{req: "POST datasources/loki/log-facets", body: `{"query":"x","from":"now-1h","to":"now"}`, reply: `{"fields":[]}`}}, err: "No fields to count\n"},
		{name: "logs --facets --json prints the body", args: []string{"logs", "x", "--datasource", "loki", "--facets", "--json"}, calls: []call{{req: "POST datasources/loki/log-facets", body: `{"query":"x","from":"now-1h","to":"now"}`, reply: `{"fields":[]}`}}, out: "{reply:0}\n"},
		{name: "logs --facets reports an unreadable reply", args: []string{"logs", "x", "--datasource", "loki", "--facets"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "logs --facets reports a failing call", args: []string{"logs", "x", "--datasource", "loki", "--facets"}, calls: []call{{req: "POST datasources/loki/log-facets", body: `{"query":"x","from":"now-1h","to":"now"}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "logs --patterns groups the lines",
			args:  []string{"logs", "x", "--datasource", "loki", "--patterns", "--limit", "500"},
			calls: []call{{req: "POST datasources/loki/log-patterns", body: `{"query":"x","from":"now-1h","to":"now","limit":100}`, reply: `{"source":"server","lines_sampled":900,"lines_matched":40,"truncated":true,"patterns":[{"pattern":"GET <_> 200","count":40}]}`}},
			out:   tab("COUNT\tPATTERN", "40\tGET <_> 200"),
			err:   "40 lines matched, 900 lines sampled\nMore patterns exist than are shown; raise --limit, up to 100\n",
		},
		{
			name:  "logs --patterns names who counted them",
			args:  []string{"logs", "x", "--datasource", "loki", "--patterns"},
			calls: []call{{req: "POST datasources/loki/log-patterns", body: `{"query":"x","from":"now-1h","to":"now","limit":100}`, reply: `{"source":"loki","lines_sampled":0,"lines_matched":3,"patterns":[{"pattern":"p","count":3}]}`}},
			out:   tab("COUNT\tPATTERN", "3\tp"),
			err:   "3 lines matched, counted by loki\n",
		},
		{name: "logs --patterns says when nothing matched", args: []string{"logs", "x", "--datasource", "loki", "--patterns"}, calls: []call{{req: "POST datasources/loki/log-patterns", body: `{"query":"x","from":"now-1h","to":"now","limit":100}`, reply: `{"patterns":[]}`}}, err: "No log lines matched\n"},
		{name: "logs --patterns reports an unreadable reply", args: []string{"logs", "x", "--datasource", "loki", "--patterns"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "logs --patterns reports a failing call", args: []string{"logs", "x", "--datasource", "loki", "--patterns"}, calls: []call{{req: "POST datasources/loki/log-patterns", body: `{"query":"x","from":"now-1h","to":"now","limit":100}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name: "logs --context prints the lines around one",
			args: []string{"logs", "x", "--datasource", "loki", "--context", "2026-01-02T03:04:05.123456789Z", "--before", "2", "--after", "1"},
			calls: []call{{req: "POST datasources/loki/log-context", body: `{"query":"x","anchor":"1767323045123456789","before":2,"after":1}`, reply: `{"anchor":"1767323045123456789","before":{"truncated":true,"frames":[` +
				frameJSON("", `{"pod":"a"}`, fld("Time", "time", `[2000,1000]`), fld("body", "string", `["b","a"]`), fld("level", "string", `["warn","info"]`)) + `]},"after":{"truncated":true,"frames":[` +
				frameJSON("", `{"pod":"b"}`, fld("Time", "time", `[3000]`), fld("body", "string", `["c"]`)) + `]}}`}},
			out: "1970-01-01T00:00:01.000Z  info  {pod=\"a\"}  a\n1970-01-01T00:00:02.000Z  warn  {pod=\"a\"}  b\n-- 2026-01-02T03:04:05.123456789Z --\n1970-01-01T00:00:03.000Z  -     {pod=\"b\"}  c\n",
			err: "More lines exist before it; raise --before, up to 500\nMore lines exist after it; raise --after, up to 500\n",
		},
		{
			name:  "logs --context takes a nanosecond time and prints an unreadable anchor as sent",
			args:  []string{"logs", "x", "--datasource", "loki", "--context", "1767323045123456789"},
			calls: []call{{req: "POST datasources/loki/log-context", body: `{"query":"x","anchor":"1767323045123456789","before":50,"after":50}`, reply: `{"anchor":"soon","before":{"frames":[]},"after":{"frames":[]}}`, loose: true}},
			out:   "-- soon --\n",
		},
		{name: "logs --context reports an unreadable reply", args: []string{"logs", "x", "--datasource", "loki", "--context", "1"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "logs --context reports a failing call", args: []string{"logs", "x", "--datasource", "loki", "--context", "1"}, calls: []call{{req: "POST datasources/loki/log-context", body: `{"query":"x","anchor":"1","before":50,"after":50}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name: "logs --tail prints the lines the tail stream sends until it fails",
			args: []string{"logs", "x", "--datasource", "loki", "--tail", "--limit", "2", "--json"},
			calls: []call{
				listDatasourcesCall,
				{req: "POST datasources/loki/query", body: `{"query":"x","kind":"range","from":"now-1h","to":"now","limit":2}`, reply: framesJSON(frameJSON("", `{"pod":"a"}`, fld("Time", "time", `[1000]`), fld("body", "string", `["one"]`), fld("level", "string", `["info"]`)))},
				{req: "GET datasources/loki/tail?from=1970-01-01T00%3A00%3A01Z&query=x", sent: map[string]string{"Accept": "text/event-stream"}, reply: "retry: 1\nevent: ready\ndata: {}\n\nevent: lines\ndata: " + framesJSON(frameJSON("", `{"pod":"a"}`, fld("Time", "time", `[500,1000,2000]`), fld("body", "string", `["old","one","two"]`), fld("level", "string", `["","info",""]`))) + "\n\nevent: other\ndata: {}\n\n"},
				{req: "GET datasources/loki/tail?from=1970-01-01T00%3A00%3A02Z&query=x", reply: "event: error\ndata: {\"error\":\"bad\",\"code\":\"invalid_query\"}\n\n"},
			},
			code: 1,
			out:  ndjsonLine("1970-01-01T00:00:01.000Z", "info", `{"pod":"a"}`, "one") + ndjsonLine("1970-01-01T00:00:02.000Z", "", `{"pod":"a"}`, "two"),
			err:  `{"error":"bad (invalid_query)","code":"invalid_query"}` + "\n",
		},
		{
			name: "logs --tail starts the tail stream at its default when nothing matched yet",
			args: []string{"logs", "x", "--datasource", "loki", "--tail"},
			calls: []call{
				listDatasourcesCall,
				{req: "POST datasources/loki/query", body: `{"query":"x","kind":"range","from":"now-1h","to":"now","limit":100}`, reply: framesJSON()},
				{req: "GET datasources/loki/tail?query=x", reply: "event: lines\ndata: []\n\n"},
			},
			code: 1,
			err:  unreadableJSON,
		},
		{name: "logs --tail reports an unreadable tail failure", args: []string{"logs", "x", "--datasource", "loki", "--tail"}, calls: []call{listDatasourcesCall, {req: "POST datasources/loki/query", body: `{"query":"x","kind":"range","from":"now-1h","to":"now","limit":100}`, reply: framesJSON()}, {req: "GET datasources/loki/tail?query=x", reply: "event: error\ndata: []\n\n"}}, code: 1, err: unreadableJSON},
		{
			name: "logs --tail reads the tail stream of an Elasticsearch datasource and warns once while a batch is partial",
			args: []string{"logs", "x", "--datasource", "es", "--tail"},
			calls: []call{
				listDatasourcesCall,
				{req: "POST datasources/es/query", body: `{"query":"x","kind":"instant","from":"now-1h","to":"now","page_size":100,"page":1}`, reply: framesJSON(frameJSON("", `{}`, fld("Time", "time", `[1000]`), fld("message", "string", `["one"]`)))},
				{req: "GET datasources/es/tail?from=1970-01-01T00%3A00%3A01Z&query=x", reply: "retry: 1\n\n" +
					"event: lines\ndata: {\"frames\":[],\"partial\":true}\n\n" +
					"event: lines\ndata: {\"frames\":[],\"partial\":true}\n\n" +
					"event: lines\ndata: " + framesJSON(frameJSON("", `{}`, fld("Time", "time", `[2000]`), fld("message", "string", `["two"]`))) + "\n\n" +
					"event: lines\ndata: {\"frames\":[],\"partial\":true,\"warning\":\"1 of 2 shards failed\"}\n\n" +
					"event: lines\ndata: {\"frames\":[],\"warning\":\"values were rounded\"}\n\n" +
					"event: error\ndata: {\"error\":\"bad\",\"code\":\"invalid_query\"}\n\n"},
			},
			code: 1,
			out:  "1970-01-01T00:00:01.000Z  one\n1970-01-01T00:00:02.000Z  two\n",
			err: "Warning: the datasource did not search everything, so lines may be missing\n" +
				"Warning: the datasource did not search everything, so lines may be missing; 1 of 2 shards failed\n" +
				"Warning: values were rounded\n" +
				"bad (invalid_query)\n",
		},
		{
			name: "logs --tail prints labels and levels inline",
			args: []string{"logs", "x", "--datasource", "loki", "--tail"},
			calls: []call{
				listDatasourcesCall,
				{req: "POST datasources/loki/query", body: `{"query":"x","kind":"range","from":"now-1h","to":"now","limit":100}`, reply: framesJSON(frameJSON("", `{"pod":"a","app":"s"}`, fld("Time", "time", `[1000,1000]`), fld("body", "string", `["one","one"]`), fld("level", "string", `["info","info"]`)), frameJSON("", `{}`, fld("Time", "time", `[1000]`), fld("body", "string", `["bare"]`)))},
				{req: "GET datasources/loki/tail?from=1970-01-01T00%3A00%3A01Z&query=x", status: 400, reply: `{"error":"bad","code":"invalid_request"}`},
			},
			code: 1,
			out:  "1970-01-01T00:00:01.000Z  info  {app=\"s\", pod=\"a\"}  one\n1970-01-01T00:00:01.000Z  bare\n",
			err:  "bad (invalid_request)\n",
		},
		{name: "logs needs a query", args: []string{"logs", "--datasource", "loki"}, code: 2, err: "logs needs a log query or --ask\n"},
		{name: "logs --dry-run needs --ask", args: []string{"logs", "x", "--dry-run"}, code: 2, err: "--dry-run needs --ask\n"},
		{name: "logs refuses a query with --ask", args: []string{"logs", "x", "--ask", "y"}, code: 2, err: "give a log query or --ask, not both\n"},
		{name: "logs needs a datasource", args: []string{"logs", "x"}, code: 2, err: "observebase logs needs --datasource <uid>; observebase doctor lists them\n"},
		{name: "logs refuses a bad limit", args: []string{"logs", "x", "--datasource", "loki", "--limit", "1001"}, code: 2, err: "--limit must be 1 to 1000\n"},
		{name: "logs refuses two modes", args: []string{"logs", "x", "--datasource", "loki", "--facets", "--tail"}, code: 2, err: "--facets and --tail cannot be used together\n"},
		{name: "logs --field needs --facets", args: []string{"logs", "x", "--datasource", "loki", "--field", "app"}, code: 2, err: "--field needs --facets\n"},
		{name: "logs --before needs --context", args: []string{"logs", "x", "--datasource", "loki", "--before", "1"}, code: 2, err: "--before needs --context\n"},
		{name: "logs refuses a large --after", args: []string{"logs", "x", "--datasource", "loki", "--context", "1", "--after", "501"}, code: 2, err: "--before and --after must be 0 to 500\n"},
		{name: "logs refuses a bad --context", args: []string{"logs", "x", "--datasource", "loki", "--context", "noon"}, code: 2, err: "--context \"noon\" is not a time; give a nanosecond epoch time or an RFC 3339 time such as 2026-11-01T10:00:00.123456789Z\n"},
		{name: "logs needs a key", bare: true, args: []string{"--server", "{server}", "logs", "x", "--datasource", "loki"}, code: 1, err: msgSignIn + "\n"},
	})
}

func TestMetrics(t *testing.T) {
	t.Parallel()
	series := framesJSON(
		frameJSON("up", `{"job":"api","instance":"a"}`, fld("Time", "time", `[1,2,3]`), `{"name":"Value","type":"number","values":[1,null,3],"entities":{"nan":[1]}}`),
		frameJSON("", `{}`, fld("t", "time", `[1]`), fld("v", "number", `[null]`)),
		frameJSON("down", `{}`, fld("t", "time", `[1]`), `{"name":"v","type":"number","values":[null],"entities":{"inf":[0],"neg_inf":[2]}}`),
	)
	runCases(t, []cliCase{
		{
			name:  "query summarizes each series over the range",
			args:  []string{"metrics", "query", "up", "--datasource", "prom", "--from", "now-6h"},
			calls: []call{{req: "POST datasources/prom/query", body: `{"query":"up","kind":"range","from":"now-6h","to":"now"}`, reply: series}},
			out:   tab("SERIES\tPOINTS\tLAST\tMIN\tMAX\tMEAN", "up{instance=\"a\", job=\"api\"}\t3\t3\t1\t3\t2", "down\t1\t+Inf\t-\t-\t-"),
		},
		{
			name:  "query --instant prints one value per series",
			args:  []string{"metrics", "query", "up", "--datasource", "prom", "--instant"},
			calls: []call{{req: "POST datasources/prom/query", body: `{"query":"up","kind":"instant","from":"now-1h","to":"now"}`, reply: series}},
			out:   tab("SERIES\tVALUE", "up{instance=\"a\", job=\"api\"}\t3", "down\t+Inf"),
		},
		{name: "query says when there is no series", args: []string{"metrics", "query", "up", "--datasource", "prom"}, calls: []call{{req: "POST datasources/prom/query", body: `{"query":"up","kind":"range","from":"now-1h","to":"now"}`, reply: framesJSON()}}, err: "No series between now-1h and now\n"},
		{name: "query --json prints the result", args: []string{"metrics", "query", "up", "--datasource", "prom", "--json"}, calls: []call{{req: "POST datasources/prom/query", body: `{"query":"up","kind":"range","from":"now-1h","to":"now"}`, reply: framesJSON()}}, out: "{reply:0}\n"},
		{
			name:  "query --ask runs the drafted PromQL",
			args:  []string{"metrics", "query", "--ask", "requests", "--datasource", "prom"},
			calls: []call{{req: "POST datasources/prom/draft-query", body: `{"question":"requests","from":"now-1h","to":"now","signal":"metrics"}`, draft: `{"query":"rate(x[5m])","language":"promql","explanation":"rate"}`}, {req: "POST datasources/prom/query", body: `{"query":"rate(x[5m])","kind":"range","from":"now-1h","to":"now"}`, reply: framesJSON()}},
			err:   "Query: rate(x[5m])\nrate\nNo series between now-1h and now\n",
		},
		{name: "query --ask --dry-run stops at the draft", args: []string{"metrics", "query", "--ask", "requests", "--datasource", "prom", "--dry-run"}, calls: []call{{req: "POST datasources/prom/draft-query", body: `{"question":"requests","from":"now-1h","to":"now","signal":"metrics"}`, draft: `{"query":"rate(x[5m])","language":"promql","explanation":"rate"}`}}, err: "Query: rate(x[5m])\nrate\n"},
		{name: "query --ask reports a refused draft", args: []string{"metrics", "query", "--ask", "q", "--datasource", "prom"}, calls: []call{{req: "POST datasources/prom/draft-query", body: `{"question":"q","from":"now-1h","to":"now","signal":"metrics"}`, status: 429, reply: `{"error":"wait","code":"too_many_requests"}`}}, code: 1, err: "wait (too_many_requests)\n"},
		{name: "query reports a failing query", args: []string{"metrics", "query", "up", "--datasource", "prom"}, calls: []call{{req: "POST datasources/prom/query", body: `{"query":"up","kind":"range","from":"now-1h","to":"now"}`, status: 422, reply: `{"error":"bad","code":"invalid_query"}`}}, code: 1, err: "bad (invalid_query)\n"},
		{name: "query needs a datasource", args: []string{"metrics", "query", "up"}, code: 2, err: "observebase metrics query needs --datasource <uid>; observebase doctor lists them\n"},
		{name: "query needs a query", args: []string{"metrics", "query"}, code: 2, err: "query needs a PromQL query or --ask\n"},
		{name: "query needs a key", bare: true, args: []string{"--server", "{server}", "metrics", "query", "up", "--datasource", "prom"}, code: 1, err: msgSignIn + "\n"},
	})
}

func TestTraces(t *testing.T) {
	t.Parallel()
	id := "4bf92f3577b34da6a3ce929d0e0e4736"
	spans := framesJSON(frameJSON("", `{}`,
		fld("TraceId", "string", `["`+id+`","`+id+`","`+id+`","`+id+`","`+id+`"]`),
		fld("SpanId", "string", `["a","b","c","d","e"]`),
		fld("ParentSpanId", "string", `["","a","b","zz","e"]`),
		fld("SpanName", "string", `["GET /","charge","sql","retry","self"]`),
		fld("ServiceName", "string", `["checkout","payments","db","checkout","loop"]`),
		fld("StartTime", "time", `[1000,1100,1200,1050,null]`),
		fld("Duration", "other", `[1500000000,250000000,500000,"2000000",1]`),
		fld("StatusCode", "string", `["STATUS_CODE_ERROR","Ok","Unset","Error",""]`),
		fld("StatusMessage", "string", `["boom","","","",""]`),
	), frameJSON("", `{}`))
	trace := "Trace " + id + "  4 spans  1.50s  checkout GET /\n" + tab("SERVICE\tSPAN\tSTART\tDURATION\tSTATUS",
		"checkout\tGET /\t+0µs\t1.50s\terror: boom",
		"payments\t  charge\t+100.0ms\t250.0ms\tok",
		"db\t    sql\t+200.0ms\t500µs\t-",
		"checkout\tretry\t+50.0ms\t2.0ms\terror")
	search := framesJSON(frameJSON("", `{}`,
		fld("StartTime", "time", `[1000,2000]`),
		fld("ServiceName", "string", `["checkout","cart"]`),
		fld("SpanName", "string", `["GET /","POST /"]`),
		fld("Duration", "number", `[1500000,3000000000]`),
		fld("Spans", "number", `[4,9]`),
		fld("Errors", "number", `[1,0]`),
	))
	searchRows := []string{"1970-01-01T00:00:02Z\tcart\tPOST /\t3.00s\t9\t0", "1970-01-01T00:00:01Z\tcheckout\tGET /\t1.5ms\t4\t1"}
	searchHeader := "STARTED\tSERVICE\tSPAN\tDURATION\tSPANS\tERRORS"
	filters := `{"query":"","language":"traceql","trace_filters":{"service":"checkout","span":"GET /","min":"500µs","max":"2s","errors":true},"explanation":"slow checkout"}`
	filtersOut := "Filters: service=checkout span=GET / min=500µs max=2s errors\nslow checkout\n"
	clickhouseSearch := "SELECT TraceId, min(otel_traces.Timestamp) AS StartTime, min(otel_traces.Timestamp) AS Timestamp, " +
		"if(countIf(otel_traces.ParentSpanId = '') > 0, argMinIf(otel_traces.ServiceName, otel_traces.Timestamp, otel_traces.ParentSpanId = ''), argMin(otel_traces.ServiceName, otel_traces.Timestamp)) AS ServiceName, " +
		"if(countIf(otel_traces.ParentSpanId = '') > 0, argMinIf(otel_traces.SpanName, otel_traces.Timestamp, otel_traces.ParentSpanId = ''), argMin(otel_traces.SpanName, otel_traces.Timestamp)) AS SpanName, " +
		"toUInt64(max(toUnixTimestamp64Nano(otel_traces.Timestamp) + toInt64(otel_traces.Duration)) - min(toUnixTimestamp64Nano(otel_traces.Timestamp))) AS Duration, count() AS Spans, " +
		"countIf(lower(StatusCode) IN ('error', 'status_code_error')) AS Errors, countIf(otel_traces.ServiceName = 'o\\'k' AND otel_traces.Duration >= 1500000 AND otel_traces.Duration <= 2000000000 AND lower(StatusCode) IN ('error', 'status_code_error')) AS Matching\n" +
		"FROM otel_traces\n" +
		"WHERE $__timeFilter(otel_traces.Timestamp) AND TraceId IN (SELECT TraceId FROM otel_traces WHERE $__timeFilter(otel_traces.Timestamp) AND otel_traces.ServiceName = 'o\\'k' AND otel_traces.Duration >= 1500000 AND otel_traces.Duration <= 2000000000 AND lower(StatusCode) IN ('error', 'status_code_error'))\n" +
		"GROUP BY TraceId"
	jsonQuoted := func(s string) string {
		return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
	}
	traceSQL := "SELECT TraceId, SpanId, ParentSpanId, SpanName, ServiceName, Timestamp AS StartTime, Duration, StatusCode, StatusMessage FROM otel_traces WHERE TraceId = '" + id + "' AND $__timeFilter(Timestamp) ORDER BY Timestamp LIMIT 1000"
	draftCall := func(uid, reply string) call {
		return call{req: "POST datasources/" + uid + "/draft-query", body: `{"question":"slow","from":"now-24h","to":"now","signal":"traces"}`, draft: reply}
	}
	compareBody := `{"selected":["` + id + `"],"baseline":["5c1d7a2e9f8b4a3d","8e6f0b1c2d3e4f50"],"from":"now-24h","to":"now","limit":5}`
	runCases(t, []cliCase{
		{
			name:  "traces prints a Tempo trace as a tree",
			args:  []string{"traces", strings.ToUpper(id), "--datasource", "tempo"},
			calls: []call{listDatasourcesCall, {req: "POST datasources/tempo/query", body: `{"query":"` + id + `","kind":"range","from":"now-24h","to":"now","limit":1000}`, reply: spans}},
			out:   trace,
		},
		{
			name:  "traces reads a ClickHouse trace with SQL",
			args:  []string{"traces", id, "--datasource", "ch", "--from", "now-7d"},
			calls: []call{listDatasourcesCall, {req: "POST datasources/ch/query", body: `{"query":"` + traceSQL + `","kind":"range","from":"now-7d","to":"now","limit":1000}`, reply: spans}},
			out:   trace,
		},
		{name: "traces reports a trace that was not found", args: []string{"traces", id, "--datasource", "jaeger"}, calls: []call{listDatasourcesCall, {req: "POST datasources/jaeger/query", body: `{"query":"` + id + `","kind":"range","from":"now-24h","to":"now","limit":1000}`, reply: framesJSON()}}, code: 1, err: "trace " + id + " was not found between now-24h and now\n"},
		{name: "traces --json prints the result and still reports a missing trace", args: []string{"traces", id, "--datasource", "jaeger", "--json"}, calls: []call{listDatasourcesCall, {req: "POST datasources/jaeger/query", body: `{"query":"` + id + `","kind":"range","from":"now-24h","to":"now","limit":1000}`, reply: framesJSON()}}, code: 1, out: "{reply:1}\n", err: `{"error":"trace ` + id + ` was not found between now-24h and now","code":"failed"}` + "\n"},
		{name: "traces --json prints a found trace", args: []string{"traces", id, "--datasource", "jaeger", "--json"}, calls: []call{listDatasourcesCall, {req: "POST datasources/jaeger/query", body: `{"query":"` + id + `","kind":"range","from":"now-24h","to":"now","limit":1000}`, reply: spans}}, out: "{reply:1}\n"},
		{name: "traces names a missing span column", args: []string{"traces", id, "--datasource", "tempo"}, calls: []call{listDatasourcesCall, {req: "POST datasources/tempo/query", body: `{"query":"` + id + `","kind":"range","from":"now-24h","to":"now","limit":1000}`, reply: framesJSON(frameJSON("", `{}`, fld("TraceId", "string", `["x"]`)))}}, code: 1, err: "the datasource answered without a SpanId column; traces needs TraceId, SpanId, ParentSpanId, SpanName, ServiceName, StartTime, Duration, StatusCode\n"},
		{name: "traces refuses a datasource without traces", args: []string{"traces", id, "--datasource", "loki"}, calls: []call{listDatasourcesCall}, code: 2, err: "traces reads Tempo, Jaeger or ClickHouse datasources; loki is loki\n"},
		{name: "traces refuses an unknown datasource", args: []string{"traces", id, "--datasource", "x"}, calls: []call{listDatasourcesCall}, code: 2, err: "no datasource has uid \"x\"; observebase doctor lists them\n"},
		{name: "traces refuses a bad trace id", args: []string{"traces", "xyz", "--datasource", "tempo"}, code: 2, err: "\"xyz\" is not a trace id; a trace id is 16 or 32 hexadecimal characters\n"},
		{name: "traces takes one trace id", args: []string{"traces", id, id, "--datasource", "tempo"}, code: 2, err: "observebase traces takes one trace id\n"},
		{name: "traces needs a datasource", args: []string{"traces", id}, code: 2, err: "observebase traces needs --datasource <uid>; observebase doctor lists them\n"},
		{name: "traces needs a trace id", args: []string{"traces", "--datasource", "tempo"}, code: 2, err: "traces needs a trace id or --ask\n"},
		{name: "traces --sort needs --ask", args: []string{"traces", id, "--sort", "start"}, code: 2, err: "--sort needs --ask or --query\n"},
		{name: "traces --baseline needs --compare", args: []string{"traces", id, "--baseline", id}, code: 2, err: "--baseline needs --compare\n"},
		{name: "traces refuses an unknown sort", args: []string{"traces", "--ask", "q", "--sort", "size"}, code: 2, err: "--sort takes start, service, span, duration, spans or errors, with a minus in front for descending, such as -duration; got \"size\"\n"},
		{name: "traces needs a key", bare: true, args: []string{"--server", "{server}", "traces", id, "--datasource", "tempo"}, code: 1, err: msgSignIn + "\n"},
		{name: "traces reports a failing query", args: []string{"traces", id, "--datasource", "tempo"}, calls: []call{listDatasourcesCall, {req: "POST datasources/tempo/query", body: `{"query":"` + id + `","kind":"range","from":"now-24h","to":"now","limit":1000}`, status: 502, reply: `{"error":"tempo down","code":"upstream_error"}`}}, code: 1, err: "tempo down (upstream_error)\n"},
		{
			name:  "traces --ask searches Tempo with TraceQL and sorts the traces",
			args:  []string{"traces", "--ask", "slow", "--datasource", "tempo", "--sort", "-duration"},
			calls: []call{listDatasourcesCall, draftCall("tempo", filters), {req: "POST datasources/tempo/query", body: `{"query":"{resource.service.name = \"checkout\" && name = \"GET /\" && duration >= 500us && duration <= 2s && status = error}","kind":"instant","from":"now-24h","to":"now","limit":100}`, reply: strings.TrimSuffix(search, "}") + `,"meta":{"note":"more traces matched; pass next as cursor for more"}}`, loose: true}},
			out:   tab(searchHeader, searchRows[0], searchRows[1]),
			err:   filtersOut + "Note: more traces matched; narrow --from and --to or the question to see the rest\n",
		},
		{
			name:  "traces --ask searches Jaeger and sorts by service",
			args:  []string{"traces", "--ask", "slow", "--datasource", "jaeger", "--sort", "service"},
			calls: []call{listDatasourcesCall, draftCall("jaeger", filters), {req: "POST datasources/jaeger/query", body: `{"query":"service=checkout operation=\"GET /\" minDuration=500us maxDuration=2s error=true","kind":"instant","from":"now-24h","to":"now","limit":100}`, reply: search}},
			out:   tab(searchHeader, searchRows[0], searchRows[1]),
			err:   filtersOut,
		},
		{
			name:  "traces --ask on Jaeger without filters searches everything",
			args:  []string{"traces", "--ask", "slow", "--datasource", "jaeger", "--sort", "start"},
			calls: []call{listDatasourcesCall, draftCall("jaeger", `{"query":"","language":"traceql","trace_filters":{},"explanation":"all"}`), {req: "POST datasources/jaeger/query", body: `{"query":"minDuration=0s","kind":"instant","from":"now-24h","to":"now","limit":100}`, reply: search}},
			out:   tab(searchHeader, searchRows[1], searchRows[0]),
			err:   "Filters: \nall\n",
		},
		{
			name:  "traces --ask on ClickHouse lets the server sort every match",
			args:  []string{"traces", "--ask", "slow", "--datasource", "ch", "--sort", "-spans"},
			calls: []call{listDatasourcesCall, draftCall("ch", `{"query":"","language":"clickhouse_sql","trace_filters":{"service":"o'k","min":"1.5ms","max":"2s","errors":true},"explanation":"e"}`), {req: "POST datasources/ch/query", body: `{"query":"` + jsonQuoted(clickhouseSearch) + `","kind":"instant","from":"now-24h","to":"now","page_size":100,"page":1,"sort":"-Spans"}`, reply: framesJSON()}},
			err:   "Filters: service=o'k min=1.5ms max=2s errors\ne\nNo traces between now-24h and now\n",
		},
		{
			name:  "traces --ask on ClickHouse without filters runs the drafted SQL",
			args:  []string{"traces", "--ask", "slow", "--datasource", "ch", "--json"},
			calls: []call{listDatasourcesCall, draftCall("ch", `{"query":"SELECT 1","language":"clickhouse_sql","trace_filters":null,"explanation":"e","warnings":["w"]}`), {req: "POST datasources/ch/query", body: `{"query":"SELECT 1","kind":"instant","from":"now-24h","to":"now","limit":100}`, reply: framesJSON()}},
			out:   "{reply:3}\n",
			err:   "Query: SELECT 1\ne\nWarning: w\n",
		},
		{name: "traces --ask --dry-run stops at the draft", args: []string{"traces", "--ask", "slow", "--datasource", "tempo", "--dry-run"}, calls: []call{listDatasourcesCall, draftCall("tempo", filters)}, err: filtersOut},
		{name: "traces --ask reports a failed draft", args: []string{"traces", "--ask", "slow", "--datasource", "tempo"}, calls: []call{listDatasourcesCall, {req: "POST datasources/tempo/draft-query", body: `{"question":"slow","from":"now-24h","to":"now","signal":"traces"}`, status: 503, reply: `{"error":"no model","code":"agent_unavailable"}`}}, code: 1, err: "no model (agent_unavailable)\n"},
		{name: "traces --ask reports a failing search", args: []string{"traces", "--ask", "slow", "--datasource", "tempo"}, calls: []call{listDatasourcesCall, draftCall("tempo", filters), {req: "*", status: 502, reply: `{"error":"down","code":"upstream_error"}`, loose: true}}, code: 1, err: filtersOut + "down (upstream_error)\n"},
		{
			name:  "traces --query runs TraceQL on Tempo",
			args:  []string{"traces", "--query", "{ status = error }", "--datasource", "tempo", "--sort", "errors"},
			calls: []call{listDatasourcesCall, {req: "POST datasources/tempo/query", body: `{"query":"{ status = error }","kind":"instant","from":"now-24h","to":"now","limit":100}`, reply: search}},
			out:   tab(searchHeader, searchRows[0], searchRows[1]),
		},
		{
			name:  "traces --query runs SQL on ClickHouse as written",
			args:  []string{"traces", "--query", "SELECT 1", "--datasource", "ch"},
			calls: []call{listDatasourcesCall, {req: "POST datasources/ch/query", body: `{"query":"SELECT 1","kind":"instant","from":"now-24h","to":"now","page_size":100,"page":1,"as_written":true}`, reply: `{"frames":[` + frameJSON("", `{}`, fld("TraceId", "string", `["t1"]`), fld("Timestamp", "time", `[1000]`), fld("Duration", "number", `[2500000]`)) + `],"meta":{"page":{"has_next":true}}}`, loose: true}},
			out:   tab("TraceId\tTimestamp\tDuration", "t1\t1970-01-01T00:00:01Z\t2.5ms"),
			err:   "Showing the first 100 rows; narrow --from and --to or the query to see the rest\n",
		},
		{name: "traces --query on ClickHouse says when no row matched", args: []string{"traces", "--query", "SELECT 1", "--datasource", "ch"}, calls: []call{listDatasourcesCall, {req: "POST datasources/ch/query", body: `{"query":"SELECT 1","kind":"instant","from":"now-24h","to":"now","page_size":100,"page":1,"as_written":true}`, reply: framesJSON()}}, err: "No rows between now-24h and now\n"},
		{name: "traces --query on ClickHouse --json prints the result", args: []string{"traces", "--query", "SELECT 1", "--datasource", "ch", "--json"}, calls: []call{listDatasourcesCall, {req: "POST datasources/ch/query", body: `{"query":"SELECT 1","kind":"instant","from":"now-24h","to":"now","page_size":100,"page":1,"as_written":true}`, reply: framesJSON()}}, out: "{reply:1}\n"},
		{name: "traces --query on ClickHouse reports a failing query", args: []string{"traces", "--query", "SELECT", "--datasource", "ch"}, calls: []call{listDatasourcesCall, {req: "POST datasources/ch/query", body: `{"query":"SELECT","kind":"instant","from":"now-24h","to":"now","page_size":100,"page":1,"as_written":true}`, status: 422, reply: `{"error":"syntax","code":"invalid_query"}`}}, code: 1, err: "syntax (invalid_query)\n"},
		{name: "traces --query on ClickHouse refuses --sort", args: []string{"traces", "--query", "SELECT 1", "--datasource", "ch", "--sort", "start"}, calls: []call{listDatasourcesCall}, code: 2, err: "--sort does not apply to SQL on a ClickHouse datasource; write an ORDER BY\n"},
		{name: "traces --query refuses a datasource without traces", args: []string{"traces", "--query", "x", "--datasource", "loki"}, calls: []call{listDatasourcesCall}, code: 2, err: "traces reads Tempo, Jaeger or ClickHouse datasources; loki is loki\n"},
		{name: "traces --query reports a failing datasource list", args: []string{"traces", "--query", "x", "--datasource", "loki"}, calls: []call{{req: "GET datasources?limit=250", status: 500, reply: `{"error":"down","code":"internal"}`}}, code: 1, err: "down (internal)\n"},
		{name: "traces --query needs a query", args: []string{"traces", "--query", " ", "--datasource", "ch"}, code: 2, err: "--query needs a query: SQL on ClickHouse, TraceQL on Tempo, key=value pairs on Jaeger\n"},
		{name: "traces --query refuses a trace id", args: []string{"traces", id, "--query", "x"}, code: 2, err: "give a trace id or --query, not both\n"},
		{name: "traces --query refuses --ask", args: []string{"traces", "--query", "x", "--ask", "y"}, code: 2, err: "give --ask or --query, not both\n"},
		{name: "traces --query refuses --dry-run", args: []string{"traces", "--query", "x", "--dry-run"}, code: 2, err: "--dry-run needs --ask\n"},
		{name: "traces --query needs a datasource", args: []string{"traces", "--query", "x"}, code: 2, err: "observebase traces needs --datasource <uid>; observebase doctor lists them\n"},
		{name: "traces --query refuses --compare", args: []string{"traces", "--query", "x", "--compare", id}, code: 2, err: "give --compare or --query, not both\n"},
		{name: "traces --query refuses --limit", args: []string{"traces", "--query", "x", "--limit", "2"}, code: 2, err: "--limit needs --compare\n"},
		{name: "traces --query needs a key", bare: true, args: []string{"--server", "{server}", "traces", "--query", "x", "--datasource", "ch"}, code: 1, err: msgSignIn + "\n"},
		{
			name:  "traces --compare prints the differing attributes",
			args:  []string{"traces", "--compare", strings.ToUpper(id), "--baseline", "5c1d7a2e9f8b4a3d, 8e6f0b1c2d3e4f50", "--datasource", "tempo", "--limit", "5"},
			calls: []call{{req: "POST datasources/tempo/trace-compare", body: compareBody, reply: `{"selected":{"requested":1,"read":1},"baseline":{"requested":2,"read":1},"partial":true,"truncated":true,"differences":[{"attribute":"region","value":"eu","selected_share":1,"baseline_share":0.125}]}`}},
			out:   tab("ATTRIBUTE\tVALUE\tSELECTED\tBASELINE", "region\teu\t100.0%\t12.5%"),
			err:   "Read 1 of 1 selected traces and 1 of 2 baseline traces; the rest were not found in the range\nMore differences exist than are shown; raise --limit, up to 100\n",
		},
		{name: "traces --compare says when nothing differs", args: []string{"traces", "--compare", id, "--baseline", "5c1d7a2e9f8b4a3d,8e6f0b1c2d3e4f50", "--datasource", "tempo", "--limit", "5"}, calls: []call{{req: "POST datasources/tempo/trace-compare", body: compareBody, reply: `{"differences":[]}`}}, err: "No attribute value differs by 10 percentage points or more between the two sets\n"},
		{name: "traces --compare --json prints the body", args: []string{"traces", "--compare", id, "--baseline", "5c1d7a2e9f8b4a3d,8e6f0b1c2d3e4f50", "--datasource", "tempo", "--limit", "5", "--json"}, calls: []call{{req: "POST datasources/tempo/trace-compare", body: compareBody, reply: `{"differences":[]}`}}, out: "{reply:0}\n"},
		{name: "traces --compare reports an unreadable reply", args: []string{"traces", "--compare", id, "--baseline", id, "--datasource", "tempo"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "traces --compare reports a failing call", args: []string{"traces", "--compare", id, "--baseline", id, "--datasource", "tempo"}, calls: []call{{req: "*", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "traces --compare refuses arguments", args: []string{"traces", id, "--compare", id}, code: 2, err: "observebase traces takes trace ids from --compare and --baseline, not as arguments\n"},
		{name: "traces --compare refuses --ask", args: []string{"traces", "--compare", id, "--ask", "q"}, code: 2, err: "--compare cannot be used with --ask or --dry-run\n"},
		{name: "traces --compare needs a baseline", args: []string{"traces", "--compare", id}, code: 2, err: "--compare needs --baseline <id,...>\n"},
		{name: "traces --compare refuses a bad limit", args: []string{"traces", "--compare", id, "--baseline", id, "--limit", "0"}, code: 2, err: "--limit must be 1 to 100\n"},
		{name: "traces --compare needs a datasource", args: []string{"traces", "--compare", id, "--baseline", id}, code: 2, err: "observebase traces needs --datasource <uid>; observebase doctor lists them\n"},
		{name: "traces --compare refuses a bad id", args: []string{"traces", "--compare", "x", "--baseline", id, "--datasource", "tempo"}, code: 2, err: "\"x\" in --compare is not a trace id; a trace id is 16 or 32 hexadecimal characters\n"},
		{name: "traces --compare refuses a bad baseline id", args: []string{"traces", "--compare", id, "--baseline", "y", "--datasource", "tempo"}, code: 2, err: "\"y\" in --baseline is not a trace id; a trace id is 16 or 32 hexadecimal characters\n"},
		{name: "traces --compare needs a selected id", args: []string{"traces", "--compare", "", "--baseline", id, "--datasource", "tempo"}, code: 2, err: "--compare needs at least one trace id\n"},
		{name: "traces --compare needs a key", bare: true, args: []string{"--server", "{server}", "traces", "--compare", id, "--baseline", id, "--datasource", "tempo"}, code: 1, err: msgSignIn + "\n"},
	})
}

func TestParseDuration(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]int64{"5ns": 5, "1.5us": 1500, "2µs": 2000, "3ms": 3e6, "2s": 2e9, "1m": 60e9, "1h": 3600e9, "": -1, "5": -1, "1d": -1} {
		got, ok := parseDuration(raw)
		if (want < 0) == ok || (ok && got != want) {
			t.Errorf("parseDuration(%q) = %d, %v; want %d", raw, got, ok, want)
		}
	}
}
