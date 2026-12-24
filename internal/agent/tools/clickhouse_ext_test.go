package tools_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/datasource"
)

const failingTrace = "5b8efff798038103d269b633813fc60c"

func TestClickHouseToolsReadLogsAndTracesWithinTheRange(t *testing.T) {
	t.Parallel()
	w := newWorld(t, []datasource.Instance{clickhouseSource(t)}, withDrafts)
	logs := "SELECT * FROM otel_logs WHERE $__timeFilter(Timestamp)"
	for _, tc := range []struct {
		tool  string
		input map[string]any
		want  []string
	}{
		{"get_schema", map[string]any{"datasource": "ch"}, []string{`"name":"otel_logs","kind":"logs"`, `"name":"otel_traces","kind":"traces"`}},
		{"get_schema", map[string]any{"datasource": "ch", "table": "otel_logs"}, []string{`"name":"SeverityText"`}},
		{"sample_rows", map[string]any{"datasource": "ch", "table": "otel_logs", "limit": 2}, []string{`"TimeNs"`}},
		{"list_labels", map[string]any{"datasource": "ch", "table": "otel_logs"}, []string{`"ServiceName"`, `"LogAttributes['region']"`}},
		{"list_label_values", map[string]any{"datasource": "ch", "table": "otel_logs", "label": "ServiceName"}, []string{`["cart","checkout","frontend"]`}},
		{"query_instant", map[string]any{"datasource": "ch", "query": "SELECT ServiceName, count() AS c FROM otel_logs WHERE $__timeFilter(Timestamp) GROUP BY ServiceName ORDER BY ServiceName"}, []string{`[["cart",2],["checkout",2],["frontend",1]]`}},
		{"query_instant", map[string]any{"datasource": "ch", "query": logs, "page_size": 50}, []string{`"page":1,"page_size":50`, "payment declined for order 2"}},
		{"query_range", map[string]any{"datasource": "ch", "query": "SELECT $__timeInterval(Timestamp) AS time, count() AS c FROM otel_logs WHERE $__timeFilter(Timestamp) GROUP BY time ORDER BY time"}, []string{`"points":5`}},
		{"log_patterns", map[string]any{"datasource": "ch", "query": "SELECT Timestamp, Body FROM otel_logs WHERE $__timeFilter(Timestamp)"}, []string{`"sample":"payment declined for order 2"`, `"pattern":"item added","count":2`}},
		{"log_facets", map[string]any{"datasource": "ch", "query": logs}, []string{`"name":"ServiceName"`, `{"value":"us","count":3}`}},
		{"log_context", map[string]any{"datasource": "ch", "query": logs, "anchor": "1"}, []string{`"anchor":"1"`}},
		{"logs_for_trace", map[string]any{"datasource": "ch", "trace_id": failingTrace}, []string{"payment declined for order 1", "payment declined for order 2"}},
		{"list_services", map[string]any{"datasource": "ch", "signal": "traces"}, []string{`"services":["checkout","payments"]`}},
		{"trace_stats", map[string]any{"datasource": "ch", "query": "ServiceName = 'checkout'"}, []string{`"spans":3,"errors":1`}},
		{"trace_error_origins", map[string]any{"datasource": "ch", "service": "checkout"}, []string{`"failing_traces":2`, `"status_message":"declined"`, `"status_message":"timeout"`}},
		{"trace_slow_path", map[string]any{"datasource": "ch", "service": "checkout"}, []string{`"route":"POST /checkout"`, `"duration_ms":900`}},
		{"get_trace", map[string]any{"datasource": "ch", "trace_id": failingTrace}, []string{`"spans":2`, `"origin":true,"status_message":"declined"`}},
		{"compare_traces", map[string]any{"datasource": "ch", "selected": []string{"7d0a1119b0250325f48bd855a35be82e"}, "baseline": []string{"6c9f0008a9149214e37ac744924ad71d"}}, []string{`"attribute":"status","value":"Error","selected_share":1`}},
		{"lint_query", map[string]any{"datasource": "ch", "query": "SELEC 1"}, []string{`"ok":false`, "must start with SELECT"}},
	} {
		t.Run(tc.tool, func(t *testing.T) { wantIn(t, w.ok(w.viewer, tc.tool, tc.input), tc.want...) })
	}

	for _, tc := range []struct {
		name, tool string
		input      map[string]any
		code       string
	}{
		{"a query without a time filter", "query_instant", map[string]any{"datasource": "ch", "query": "SELECT count() FROM otel_logs"}, "query_invalid"},
		{"a write", "query_instant", map[string]any{"datasource": "ch", "query": "INSERT INTO otel_logs VALUES (1)"}, "query_forbidden"},
		{"page zero", "query_instant", map[string]any{"datasource": "ch", "query": logs, "page_size": 50, "page": 0}, "invalid_request"},
		{"a cursor too long", "query_instant", map[string]any{"datasource": "ch", "query": logs, "page_size": 50, "cursor": strings.Repeat("c", 4097)}, "invalid_request"},
		{"a page too small", "query_instant", map[string]any{"datasource": "ch", "query": logs, "page_size": 2}, "invalid_request"},
		{"a trace query that is not a condition", "trace_stats", map[string]any{"datasource": "ch", "query": "{}"}, "query_invalid"},
		{"an anchor that is not a time", "log_context", map[string]any{"datasource": "ch", "query": logs, "anchor": "x"}, "invalid_request"},
		{"a Prometheus-only measure", "measure_window", map[string]any{"datasource": "ch", "stat": "max", "query": logs}, "invalid_request"},
		{"an aggregate the store should run", "measure_aggregate", map[string]any{"datasource": "ch", "op": "total", "query": logs}, "invalid_request"},
		{"an unbounded panel", "show_panel", map[string]any{"datasource": "ch", "query": "SELECT Timestamp, Body FROM otel_logs", "type": "logs"}, "query_invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) { wantCode(t, w.call(w.viewer, tc.tool, tc.input), tc.code) })
	}

	ctx := as(t.Context(), w.viewer)
	if schema, err := w.reg.DatasourceSchema(ctx, "ch", "otel_traces", nil); err != nil || !strings.Contains(fmt.Sprint(schema), "SpanName") {
		t.Errorf("DatasourceSchema = %v, %v", schema, err)
	}
	var refused *tools.ReadError
	if _, err := w.reg.DatasourceSample(ctx, "ch", "nope", nil); !errors.As(err, &refused) || refused.Code == "" {
		t.Errorf("DatasourceSample of an unknown table = %v", err)
	}
	for _, tc := range []struct {
		name, signal string
		answer       map[string]any
		want         []string
	}{
		{"an unbounded log query", "logs", map[string]any{"query": "SELECT Body FROM otel_logs"}, []string{`"language":"clickhouse_sql"`, "no $__timeFilter", "no LIMIT"}},
		{"a log query that matches nothing", "logs", map[string]any{"query": "SELECT Timestamp, Body FROM otel_logs WHERE $__timeFilter(Timestamp) AND ServiceName = 'nope' LIMIT 10"}, []string{"No matches in the last 15 minutes."}},
		{"trace filters on an unseen service", "traces", map[string]any{"trace_filters": map[string]any{"service": "nope", "errors": true}}, []string{`"language":"filters"`, "No service named nope"}},
		{"trace filters with min over max", "traces", map[string]any{"trace_filters": map[string]any{"service": "checkout", "min": "2s", "max": "1s"}}, []string{"cannot_translate", "min must not be greater than max"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.answer["explanation"] = "What the question asks."
			done := w.harness(ctx, draftTurn{"submit_query", tc.answer})
			o := w.call(w.viewer, "draft_query", map[string]any{"datasource": "ch", "question": "checkout problems", "signal": tc.signal})
			<-done
			wantIn(t, o, tc.want...)
		})
	}
}
