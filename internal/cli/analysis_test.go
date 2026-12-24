package cli

import "testing"

func TestMetricsMeasures(t *testing.T) {
	t.Parallel()
	window := `"from":"now-1h","to":"now"`
	runCases(t, []cliCase{
		{
			name:  "measure prints the figure of each series and when it held",
			args:  []string{"metrics", "measure", "queue", "--datasource", "prom", "--stat", "first_time", "--where", "== 0", "--step", "30s", "--from", "now-6h"},
			calls: []call{{req: "POST datasources/prom/measure-window", body: `{"query":"queue","stat":"first_time","where":"== 0","step":"30s","from":"now-6h","to":"now"}`, reply: `{"stat":"first_time","from":"` + at1 + `","to":"` + at1 + `","sampled":"every 30s","query":"queue == 0","empty":false,"truncated":true,"values":[{"labels":{"b":"2","a":"1"},"value":0,"at":"` + at1 + `"},{"non_finite":"NaN"}],"note":"the store kept 15 days"}`}},
			out:   tab("SERIES\tVALUE\tAT", "{a=\"1\", b=\"2\"}\t0\t2026-01-02T03:04Z", "-\tNaN\t-"),
			err:   "Query: queue == 0\nMore series matched than are shown; narrow the query or group by fewer labels\nNote: the store kept 15 days\n",
		},
		{
			name:  "measure says when there is no value",
			args:  []string{"metrics", "measure", "queue", "--datasource", "prom"},
			calls: []call{{req: "POST datasources/prom/measure-window", body: `{"query":"queue","stat":"max",` + window + `}`, reply: `{"stat":"max","from":"` + at1 + `","to":"` + at1 + `","sampled":"every sample","query":"max_over_time(queue[3600s])","empty":true}`}},
			err:   "Query: max_over_time(queue[3600s])\nNo value\n",
		},
		{
			name:  "aggregate prints a ratio with its totals",
			args:  []string{"metrics", "aggregate", "errors_total", "--datasource", "prom", "--op", "ratio", "--denominator", "requests_total", "--by", "service,route"},
			calls: []call{{req: "POST datasources/prom/measure-aggregate", body: `{"query":"errors_total","op":"ratio","denominator":"requests_total","by":["service","route"],` + window + `}`, reply: `{"op":"ratio","store":"prometheus","from":"` + at1 + `","to":"` + at1 + `","query":"q","empty":false,"values":[{"labels":{"service":"web"},"value":0.25,"numerator":5,"denominator":20},{"labels":{"service":"idle"},"undefined":true,"numerator":0,"denominator":0},{"value":1}]}`}},
			out:   tab("SERIES\tVALUE\tNUMERATOR\tDENOMINATOR", "{service=\"web\"}\t0.25\t5\t20", "{service=\"idle\"}\tundefined\t0\t0", "-\t1\t-\t-"),
			err:   "Query: q\n",
		},
		{
			name:  "aggregate --json prints the body",
			args:  []string{"metrics", "aggregate", "latency", "--datasource", "loki", "--op", "quantile", "--quantile", "0.99", "--unwrap", "duration_ms", "--json"},
			calls: []call{{req: "POST datasources/loki/measure-aggregate", body: `{"query":"latency","op":"quantile","quantile":0.99,"unwrap":"duration_ms",` + window + `}`, reply: `{"op":"quantile","store":"loki","from":"` + at1 + `","to":"` + at1 + `","query":"q","empty":true}`}},
			out:   "{reply:0}\n",
		},
		{name: "measure needs a datasource", args: []string{"metrics", "measure", "up"}, code: 2, err: "observebase metrics measure needs --datasource <uid>; observebase doctor lists them\n"},
		{name: "measure needs a key", bare: true, args: []string{"--server", "{server}", "metrics", "measure", "up", "--datasource", "prom"}, code: 1, err: msgSignIn + "\n"},
		{name: "measure reports a refusal", args: []string{"metrics", "measure", "up", "--datasource", "prom"}, calls: []call{{req: "POST datasources/prom/measure-window", body: `{"query":"up","stat":"max",` + window + `}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "aggregate reports an unreadable reply", args: []string{"metrics", "aggregate", "up", "--datasource", "prom"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
	})
}

func TestTraceAnalyses(t *testing.T) {
	t.Parallel()
	window := `"from":"now-1h","to":"now"`
	trace := "4bf92f3577b34da6a3ce929d0e0e4736"
	head := `"from":"` + at1 + `","to":"` + at1 + `",`
	runCases(t, []cliCase{
		{
			name:  "slow-path prints the spans with the most self time",
			args:  []string{"traces", "slow-path", "--datasource", "tempo", "--service", "web", "--route", "GET /cart", "--operation", "SELECT", "--threshold", "1500ms"},
			calls: []call{{req: "POST datasources/tempo/trace-slow-path", body: `{"service":"web","route":"GET /cart","operation":"SELECT","threshold_ms":1500,` + window + `}`, reply: `{` + head + `"threshold":"given","listed_traces":9,"complete":true,"sample":false,"routes":[{"route":"GET /cart","threshold_ms":1500,"slow_traces":4,"examined":4,"top_self_time":[{"service":"db","operation":"SELECT","self_time_ms":2000,"share":0.8,"traces":4}],"services":[{"service":"db","traces":4}],"example":{"trace_id":"` + trace + `","duration_ms":2500}}],"routes_truncated":true,"note":"read all"}`}},
			out:   tab("ROUTE\tSLOW TRACES\tSLOW OVER\tSERVICE\tSPAN\tSELF TIME\tSHARE\tEXAMPLE", "GET /cart\t4\t1.50s\tdb\tSELECT\t2.00s\t80.0%\t"+trace),
			err:   "More routes have slow traces than are shown; name one with --route\nNote: read all\n",
		},
		{
			name:  "slow-path says when nothing was slow",
			args:  []string{"traces", "slow-path", "--datasource", "tempo"},
			calls: []call{{req: "POST datasources/tempo/trace-slow-path", body: `{` + window + `}`, reply: `{` + head + `"threshold":"twice the route p50","listed_traces":0,"complete":true,"sample":false,"routes":[],"note":""}`}},
			err:   "No slow traces in the window\n",
		},
		{name: "slow-path refuses a threshold of zero", args: []string{"traces", "slow-path", "--datasource", "tempo", "--threshold", "0s"}, code: 2, err: "--threshold must be more than 0, such as 500ms\n"},
		{
			name:  "error-origins prints where the failures start",
			args:  []string{"traces", "error-origins", "--datasource", "tempo", "--by-route"},
			calls: []call{{req: "POST datasources/tempo/trace-error-origins", body: `{"by_route":true,` + window + `}`, reply: `{` + head + `"failing_traces":3,"complete":true,"examined":3,"sample":false,"groups":[{"route":"GET /cart","service":"db","operation":"SELECT","status_message":"lock timeout","traces":2,"share":0.667,"example_trace_id":"` + trace + `"},{"service":"web","operation":"render","traces":1,"share":0.333,"example_trace_id":"` + trace + `"}],"groups_truncated":true,"note":"n"}`}},
			out:   tab("ROUTE\tSERVICE\tSPAN\tMESSAGE\tTRACES\tSHARE\tEXAMPLE", "GET /cart\tdb\tSELECT\tlock timeout\t2\t66.7%\t"+trace, "-\tweb\trender\t-\t1\t33.3%\t"+trace),
			err:   "More origins exist than are shown; narrow them with --service, --route or --operation\nNote: n\n",
		},
		{
			name:  "error-origins says when nothing failed",
			args:  []string{"traces", "error-origins", "--datasource", "jaeger", "--service", "web"},
			calls: []call{{req: "POST datasources/jaeger/trace-error-origins", body: `{"service":"web",` + window + `}`, reply: `{` + head + `"failing_traces":0,"complete":true,"examined":0,"sample":false,"groups":[],"note":""}`}},
			err:   "No failing traces in the window\n",
		},
	})
}
