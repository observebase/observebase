package tools_test

import (
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/datasource"
)

func TestPrometheusQueryToolsReadBoundedData(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	eventually(t, "Prometheus scraping itself", func() bool {
		return w.ok(w.viewer, "query_instant", map[string]any{"datasource": "prom", "query": "up"}).body["empty"] == false
	})

	rng := w.ok(w.viewer, "query_range", map[string]any{"datasource": "prom", "query": "vector(1)", "from": "now-5m", "to": "now", "max_data_points": 20})
	if rng.str("kind") != "range" || rng.body["empty"] != false || rng.body["frames"] != 1.0 || rng.Step != "Ran a query on prom: 1 series" {
		t.Errorf("query_range = %q %s", rng.Step, rng.raw)
	}
	inst := w.ok(w.viewer, "query_instant", map[string]any{"datasource": "prom", "query": `up{job="prometheus"}`})
	wantIn(t, inst, `"kind":"instant"`, `"empty":false`)
	empty := w.ok(w.viewer, "query_instant", map[string]any{"datasource": "prom", "query": "no_such_metric_total"})
	wantIn(t, empty, `"empty":true`, "No metric named no_such_metric_total")
	vars := w.ok(w.viewer, "query_instant", map[string]any{"datasource": "prom", "query": `up{job="$job"}`, "variables": map[string]any{"job": []string{"prometheus"}}})
	wantIn(t, vars, `"empty":false`, `up{job=\"prometheus\"}`)

	metrics := w.ok(w.viewer, "list_metrics", map[string]any{"datasource": "prom", "limit": 2})
	if len(metrics.list("metrics")) != 2 || metrics.body["next_offset"] != 2.0 {
		t.Errorf("list_metrics = %s", metrics.raw)
	}
	labels := w.ok(w.viewer, "list_labels", map[string]any{"datasource": "prom", "metric": "up"})
	wantIn(t, labels, `"job"`, `"instance"`)
	values := w.ok(w.viewer, "list_label_values", map[string]any{"datasource": "prom", "label": "job", "metric": "up"})
	wantIn(t, values, `"prometheus"`)
	lint := w.ok(w.viewer, "lint_query", map[string]any{"datasource": "prom", "query": "sum(rate(x[5m])"})
	wantIn(t, lint, `"ok":false`, "unclosed left parenthesis")
	if o := w.ok(w.viewer, "lint_query", map[string]any{"datasource": "prom", "query": "sum(up)"}); o.body["ok"] != true {
		t.Errorf("a valid query lints as %s", o.raw)
	}
	wantIn(t, w.ok(w.viewer, "recheck_datasource", map[string]any{"datasource": "prom"}), `"healthy":true`)
	window := w.ok(w.viewer, "measure_window", map[string]any{"datasource": "prom", "query": "vector(3)", "stat": "max", "from": "now-10m"})
	wantIn(t, window, `"stat":"max"`, `"value":3`)
	services := w.ok(w.viewer, "list_services", map[string]any{"datasource": "prom"})
	wantIn(t, services, `"signal":"metrics"`)
}

func TestQueryToolsRefuseUnboundedOrMalformedReads(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	for _, tc := range []struct {
		name, tool string
		input      map[string]any
		code, want string
	}{
		{"no query", "query_instant", map[string]any{"datasource": "prom"}, "invalid_request", "query is required"},
		{"a long query", "query_instant", map[string]any{"datasource": "prom", "query": strings.Repeat("x", 70000)}, "invalid_request", "bytes"},
		{"from after to", "query_range", map[string]any{"datasource": "prom", "query": "vector(1)", "from": "now", "to": "now-1h"}, "invalid_request", "from must be before to"},
		{"a range over the cap", "query_range", map[string]any{"datasource": "prom", "query": "vector(1)", "from": "now-400d"}, "invalid_request", "the time range must be at most"},
		{"a bad time", "query_range", map[string]any{"datasource": "prom", "query": "vector(1)", "from": "yesterday"}, "invalid_request", "from:"},
		{"too many points", "query_range", map[string]any{"datasource": "prom", "query": "vector(1)", "max_data_points": 1000000}, "invalid_request", "max_data_points"},
		{"a bad format", "query_range", map[string]any{"datasource": "prom", "query": "vector(1)", "format": "csv"}, "invalid_request", "format must be one of"},
		{"a page without a size", "query_instant", map[string]any{"datasource": "prom", "query": "vector(1)", "page": 2}, "invalid_request", "page_size"},
		{"a sort without a size", "query_instant", map[string]any{"datasource": "prom", "query": "vector(1)", "sort": "x"}, "invalid_request", "page_size"},
		{"a bad variable", "query_instant", map[string]any{"datasource": "prom", "query": "vector(1)", "variables": map[string]any{"a b": []string{"x"}}}, "invalid_request", "variable names"},
		{"an unknown datasource", "query_instant", map[string]any{"datasource": "nope", "query": "vector(1)"}, "unknown_datasource", "list_datasources"},
		{"an Admins-only datasource", "list_metrics", map[string]any{"datasource": "secret"}, "unknown_datasource", "secret"},
		{"a label without a name", "list_label_values", map[string]any{"datasource": "prom"}, "invalid_request", "label"},
		{"window op on aggregate", "measure_aggregate", map[string]any{"datasource": "prom", "query": "vector(1)", "op": "max"}, "invalid_request", "measure_window"},
		{"schema on Prometheus", "get_schema", map[string]any{"datasource": "prom"}, "invalid_request", "list_labels"},
		{"rows on Prometheus", "sample_rows", map[string]any{"datasource": "prom"}, "invalid_request", "table is required"},
		{"traces on Prometheus", "trace_stats", map[string]any{"datasource": "prom", "query": "{}"}, "invalid_request", "reads Tempo and ClickHouse"},
		{"log patterns on Prometheus", "log_patterns", map[string]any{"datasource": "prom", "query": "{}"}, "invalid_request", "prom"},
		{"a bad error query", "query_instant", map[string]any{"datasource": "prom", "query": "sum("}, "query_invalid", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := w.call(w.viewer, tc.tool, tc.input)
			wantCode(t, o, tc.code)
			wantIn(t, o, tc.want)
		})
	}
}

func TestARunReadsAtItsReplayTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	asOf := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	run := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.viewer, "ask", nil), AsOf: asOf}
	o := w.okIn(w.viewer, run, "query_range", map[string]any{"datasource": "prom", "query": "vector(1)", "from": "now-1h", "to": "now"})
	if o.str("to") != asOf.Format(time.RFC3339) {
		t.Errorf("to = %s, want the replay time %s", o.str("to"), asOf.Format(time.RFC3339))
	}
}

func TestAggregatesPoolAWindowAndEmptyReadsSayWhy(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	total := map[string]any{"datasource": "prom", "op": "total", "query": "prometheus_http_requests_total", "from": "now-5m"}
	eventually(t, "two scrapes of a counter", func() bool { return w.ok(w.viewer, "measure_aggregate", total).body["empty"] == false })

	for _, tc := range []struct {
		name  string
		tool  string
		input map[string]any
		want  []string
	}{
		{"a counter's total", "measure_aggregate", total, []string{`"query":"sum by () (increase(prometheus_http_requests_total[300s]))"`, `"values":[{"value":`}},
		{"a ratio by a label", "measure_aggregate", map[string]any{"datasource": "prom", "op": "ratio", "query": `prometheus_http_requests_total{code="200"}`, "denominator": "prometheus_http_requests_total", "by": []string{"handler"}, "from": "now-5m"}, []string{`"numerator_query"`, `"labels":{"handler":`}},
		{"a histogram's quantile", "measure_aggregate", map[string]any{"datasource": "prom", "op": "quantile", "quantile": 0.9, "query": "prometheus_http_request_duration_seconds", "from": "now-5m"}, []string{"histogram_quantile(0.9, sum by (le) (increase(prometheus_http_request_duration_seconds_bucket[300s])))", `"empty":false`}},
		{"an unknown counter", "measure_aggregate", map[string]any{"datasource": "prom", "op": "total", "query": `nope_total{job="x"}`}, []string{`"empty":true`, "No metric named nope_total"}},
		{"a misspelt label value", "query_instant", map[string]any{"datasource": "prom", "query": `up{job="prometheuss"}`}, []string{`the closest values of job are \"prometheus\"`}},
		{"a misspelt label key", "query_instant", map[string]any{"datasource": "prom", "query": `up{jobb="prometheus"}`}, []string{"Label key jobb does not exist on metric up", `\"job\"`}},
		{"a value no series has", "query_instant", map[string]any{"datasource": "prom", "query": `up{instance="nope"}`}, []string{`instance has 1 value such as \"localhost:9090\"`}},
		{"a scope's inventory", "list_metrics", map[string]any{"datasource": "prom", "scope": `{job="prometheus"}`}, []string{`"name":"prometheus_http_requests_total","type":"counter"`, `"runtime_families":`}},
		{"an empty scope", "list_metrics", map[string]any{"datasource": "prom", "scope": `{job="nope"}`}, []string{`"families":[]`, "has these label keys", "instance"}},
		{"no metric with a name", "list_metrics", map[string]any{"datasource": "prom", "search": "zzzz_nothing"}, []string{`"metrics":[]`, "no metric name contains"}},
	} {
		t.Run(tc.name, func(t *testing.T) { wantIn(t, w.ok(w.viewer, tc.tool, tc.input), tc.want...) })
	}

	for _, tc := range []struct {
		name  string
		input map[string]any
		want  string
	}{
		{"an expression", map[string]any{"op": "total", "query": "rate(x[5m])"}, "not an expression"},
		{"a quantile grouped by le", map[string]any{"op": "quantile", "quantile": 0.9, "query": "x_seconds", "by": []string{"le"}}, "must not name le"},
		{"a ratio without a denominator", map[string]any{"op": "ratio", "query": "x_total"}, "denominator"},
		{"a scope with a search", map[string]any{"scope": `{job="x"}`, "search": "y"}, "leave out search"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tool := "measure_aggregate"
			if tc.input["scope"] != nil {
				tool = "list_metrics"
			}
			tc.input["datasource"] = "prom"
			o := w.call(w.viewer, tool, tc.input)
			wantCode(t, o, "invalid_request")
			wantIn(t, o, tc.want)
		})
	}
}

func TestAnInvestigationKeepsAHypothesisLedgerAndReadsRawSeries(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil, func(d *tools.Deps, _ *datasource.Registry) { d.LedgerTool = true })
	run := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.viewer, "ask", nil)}
	h := func(hs ...map[string]any) map[string]any { return map[string]any{"hypotheses": hs} }

	noted := w.okIn(w.viewer, run, "note_hypotheses", h(
		map[string]any{"id": "h1", "text": "The database pool is exhausted.", "status": "open", "next_check": "pool usage"},
		map[string]any{"id": "h2", "text": "CPU is saturated.", "status": "ruled_out", "closing": "unrelated", "evidence": []string{"CPU stayed flat"}},
	))
	if noted.Step != "2 hypotheses: 0 supported, 1 ruled out, 1 open" || len(noted.Ledger) != 2 {
		t.Errorf("note_hypotheses = %q %s", noted.Step, noted.raw)
	}
	for _, tc := range []struct {
		name  string
		input map[string]any
		want  string
	}{
		{"support without evidence", h(map[string]any{"id": "h1", "text": "x", "status": "supported"}), "no evidence line"},
		{"a knock-on of nothing", h(map[string]any{"id": "h1", "text": "x", "status": "ruled_out", "closing": "knock_on", "evidence": []string{"x"}}), "knock_on_of"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := w.callIn(w.viewer, run, "note_hypotheses", tc.input)
			wantCode(t, o, "invalid_request")
			wantIn(t, o, tc.want)
		})
	}
	wantCode(t, w.call(w.viewer, "note_hypotheses", h(map[string]any{"id": "h1", "text": "x", "status": "open"})), "not_in_this_run")
	wantCode(t, w.call(w.viewer, "read_series", map[string]any{"datasource": "prom", "query": "up"}), "not_in_this_run")

	var series out
	eventually(t, "a scraped series", func() bool {
		series = w.okIn(w.viewer, run, "read_series", map[string]any{"datasource": "prom", "query": "up", "from": "now-5m", "max_data_points": 10})
		return len(series.list("series")) == 1
	})
	wantIn(t, series, `"labels":{"instance":"localhost:9090","job":"prometheus"}`, `"points":[[`)
	wantCode(t, w.callIn(w.viewer, run, "read_series", map[string]any{"datasource": "prom", "query": "up", "max_data_points": 5}), "invalid_request")
}
