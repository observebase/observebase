package tools_test

import (
	"testing"

	"github.com/observebase/observebase/internal/datasource"
)

func TestLokiToolsReadLinesAndPoolThemOverTheWindow(t *testing.T) {
	t.Parallel()
	w := newWorld(t, []datasource.Instance{lokiSource(t)}, withDrafts)
	all := `{service_name=~".+"}`
	var cart out
	eventually(t, "the seeded lines", func() bool {
		cart = w.ok(w.viewer, "query_instant", map[string]any{"datasource": "loki", "query": `{service_name="cart"}`})
		return cart.body["empty"] == false
	})
	table, _ := cart.body["table"].(map[string]any)
	rows, _ := table["rows"].([]any)
	if len(rows) != 3 {
		t.Fatalf("cart lines = %s", cart.raw)
	}
	anchor := rows[1].([]any)[2]

	for _, tc := range []struct {
		name, tool string
		input      map[string]any
		want       []string
	}{
		{"parsed lines", "query_instant", map[string]any{"datasource": "loki", "query": `{service_name="checkout"} | json`}, []string{`"total_rows":2`, "msg=payment declined for order 2"}},
		{"a metric query", "query_range", map[string]any{"datasource": "loki", "query": `sum by (service_name) (count_over_time(` + all + `[1m]))`}, []string{`"labels":{"service_name":"cart"}`, `"labels":{"service_name":"checkout"}`}},
		{"a misspelt stream value", "query_instant", map[string]any{"datasource": "loki", "query": `{service_name="checkut"}`}, []string{`the closest values of service_name are \"checkout\"`}},
		{"a page of lines", "query_instant", map[string]any{"datasource": "loki", "query": `{service_name="cart"}`, "page_size": 50}, []string{`"page":1,"page_size":50`, "item added"}},
		{"a line filter that drops every line", "query_instant", map[string]any{"datasource": "loki", "query": `{service_name="checkout"} |= "no such text"`, "page_size": 50}, []string{`2 lines of stream selector {service_name=\"checkout\"} fall in this window`, "dropped every one"}},
		{"a field used as a stream label", "query_instant", map[string]any{"datasource": "loki", "query": `{servicename="checkout"}`}, []string{"Label key servicename does not exist on any stream", "filtered after a pipe"}},
		{"stream labels", "list_labels", map[string]any{"datasource": "loki"}, []string{`"labels":["level","service_name"]`}},
		{"a scope's stream keys", "list_metrics", map[string]any{"datasource": "loki", "scope": `{service_name="checkout"}`}, []string{`{"name":"level","type":"label","series":1}`}},
		{"services", "list_services", map[string]any{"datasource": "loki"}, []string{`"field":"service_name","services":["cart","checkout"]`}},
		{"patterns", "log_patterns", map[string]any{"datasource": "loki", "query": all}, []string{`"lines_sampled":5`, `"level":"error"`}},
		{"facets", "log_facets", map[string]any{"datasource": "loki", "query": all + ` | json`}, []string{`"name":"trace_id","kind":"field"`, `"name":"msg","kind":"field"`}},
		{"lines around a line", "log_context", map[string]any{"datasource": "loki", "query": `{service_name="cart"}`, "anchor": anchor}, []string{"item removed", "item added"}},
		{"a trace's lines", "logs_for_trace", map[string]any{"datasource": "loki", "trace_id": failingTrace}, []string{`"total_rows":2`}},
		{"a line count", "measure_aggregate", map[string]any{"datasource": "loki", "op": "total", "query": `{service_name="checkout"}`}, []string{`"values":[{"value":2}]`}},
		{"an average by service", "measure_aggregate", map[string]any{"datasource": "loki", "op": "avg", "query": all + ` | json`, "unwrap": "duration_ms", "by": []string{"service_name"}}, []string{`{"labels":{"service_name":"cart"},"value":10}`, `{"labels":{"service_name":"checkout"},"value":230}`}},
		{"a quantile", "measure_aggregate", map[string]any{"datasource": "loki", "op": "quantile", "quantile": 0.5, "query": all + ` | json`, "unwrap": "duration_ms"}, []string{`"values":[{"value":12}]`}},
		{"a share of lines", "measure_aggregate", map[string]any{"datasource": "loki", "op": "ratio", "query": `{level="error"}`, "denominator": all}, []string{`{"value":0.4,"numerator":2,"denominator":5}`}},
	} {
		t.Run(tc.name, func(t *testing.T) { wantIn(t, w.ok(w.viewer, tc.tool, tc.input), tc.want...) })
	}
	for _, tc := range []struct {
		name  string
		input map[string]any
		want  string
	}{
		{"a metric query", map[string]any{"op": "total", "query": `count_over_time({service_name="checkout"}[1m])`}, "not a metric query"},
		{"an unwrap stage", map[string]any{"op": "max", "query": `{service_name="checkout"} | unwrap duration_ms`}, "name the field in unwrap"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.input["datasource"] = "loki"
			o := w.call(w.viewer, "measure_aggregate", tc.input)
			wantCode(t, o, "invalid_request")
			wantIn(t, o, tc.want)
		})
	}

	ctx := as(t.Context(), w.viewer)
	for _, tc := range []struct {
		name    string
		queries []string
		want    []string
	}{
		{"a selector", []string{`{service_name="checkout"} |= "declined"`}, []string{`"language":"logql"`, `"warnings":[]`}},
		{"a fix after a failed sample", []string{`{service_name=~".*"}`, all}, []string{`"query":"{service_name=~\".+\"}"`, "every stream"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			turns := make([]draftTurn, len(tc.queries))
			for i, q := range tc.queries {
				turns[i] = draftTurn{"submit_query", map[string]any{"query": q, "explanation": "Checkout's declined payments."}}
			}
			done := w.harness(ctx, turns...)
			o := w.call(w.viewer, "draft_query", map[string]any{"datasource": "loki", "question": "declined payments in checkout"})
			steps := <-done
			if len(steps) != len(tc.queries) {
				t.Errorf("the draft took %d turns: %v", len(steps), steps)
			}
			wantIn(t, o, tc.want...)
		})
	}
}
