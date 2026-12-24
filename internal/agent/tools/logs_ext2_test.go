package tools_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/loki"
)

func TestTheLogToolsRefuseBadInputBeforeReadingAnything(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	long := strings.Repeat("x", 70000)
	for _, tc := range []struct {
		tool  string
		input map[string]any
		code  string
		text  string
	}{
		{"log_patterns", map[string]any{"query": "x"}, "invalid_request", "datasource is required"},
		{"log_patterns", map[string]any{"datasource": "prom", "query": ""}, "invalid_request", "query is required"},
		{"log_patterns", map[string]any{"datasource": "prom", "query": long}, "invalid_request", "query must be at most"},
		{"log_patterns", map[string]any{"datasource": "prom", "query": "up", "from": "noon"}, "invalid_request", "from"},
		{"log_patterns", map[string]any{"datasource": "prom", "query": "up", "limit": 31}, "invalid_request", "limit must be between 1 and 30"},
		{"log_patterns", map[string]any{"datasource": "prom", "query": "up"}, "invalid_request", "log_patterns works on Loki, ClickHouse, Elasticsearch and OpenSearch datasources; prom is a prometheus datasource"},
		{"log_patterns", map[string]any{"datasource": "prom", "query": "up", "extra": true}, "invalid_request", "extra"},
		{"log_facets", map[string]any{"datasource": "nope", "query": "x"}, "unknown_datasource", "nope"},
		{"log_facets", map[string]any{"datasource": "prom", "query": ""}, "invalid_request", "query is required"},
		{"log_facets", map[string]any{"datasource": "prom", "query": "up", "to": "later"}, "invalid_request", "to"},
		{"log_facets", map[string]any{"datasource": "prom", "query": "up", "limit": 51}, "invalid_request", "limit must be between 1 and 50"},
		{"log_facets", map[string]any{"datasource": "prom", "query": "up", "fields": []string{}}, "invalid_request", "fields must name from 1 to 50 fields"},
		{"log_facets", map[string]any{"datasource": "prom", "query": "up", "fields": []string{""}}, "invalid_request", "each field must be from 1 to 200 bytes"},
		{"log_facets", map[string]any{"datasource": "prom", "query": "up"}, "invalid_request", "log_facets works on Loki, ClickHouse, Elasticsearch and OpenSearch datasources; prom is a prometheus datasource"},
		{"log_facets", map[string]any{"datasource": "prom", "query": "up", "fields": 3}, "invalid_request", "fields"},
		{"log_context", map[string]any{"datasource": "", "query": "x", "anchor": "1"}, "invalid_request", "datasource is required"},
		{"log_context", map[string]any{"datasource": "prom", "query": "", "anchor": "1"}, "invalid_request", "query is required"},
		{"log_context", map[string]any{"datasource": "prom", "query": "up", "anchor": "noon"}, "invalid_request", "anchor must be a nanosecond epoch time"},
		{"log_context", map[string]any{"datasource": "prom", "query": "up", "anchor": "1", "before": 101}, "invalid_request", "before must be between 0 and 100"},
		{"log_context", map[string]any{"datasource": "prom", "query": "up", "anchor": "1", "after": -1}, "invalid_request", "after must be between 0 and 100"},
		{"log_context", map[string]any{"datasource": "prom", "query": "up", "anchor": "1"}, "invalid_request", "log_context reads Loki, ClickHouse, Elasticsearch and OpenSearch datasources"},
		{"log_context", map[string]any{"datasource": "prom", "query": "up", "anchor": 1}, "invalid_request", "anchor"},
		{"logs_for_trace", map[string]any{"datasource": "prom", "trace_id": failedTrace, "from": "noon"}, "invalid_request", "logs_for_trace reads Loki"},
		{"logs_for_trace", map[string]any{"datasource": "prom", "trace_id": 7}, "invalid_request", "trace_id"},
	} {
		t.Run(tc.tool+" "+tc.text, func(t *testing.T) {
			o := w.call(w.viewer, tc.tool, tc.input)
			wantCode(t, o, tc.code)
			wantIn(t, o, tc.text)
		})
	}
}

func TestListServicesSweepsEverySourceAndNamesTheOnesThatCannotAnswer(t *testing.T) {
	t.Parallel()
	down, err := loki.New(loki.Options{URL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t, []datasource.Instance{jaegerSource(t), {UID: "gone", Name: "Gone logs", Datasource: down}})
	w.seedTempoLast(t)

	all := w.ok(w.viewer, "list_services", map[string]any{"window": "2h"})
	wantIn(t, all, `"window_seconds":7200`,
		`{"datasource":"tempo","type":"tempo","signal":"traces","field":"resource.service.name","services":["checkout","frontend","payments"]}`,
		`{"datasource":"gone","type":"loki","signal":"logs","services":[],"unavailable":"datasource_unavailable"}`,
		`{"datasource":"prom","type":"prometheus","signal":"metrics"`)
	if strings.Contains(all.raw, `"datasource":"secret"`) {
		t.Errorf("the sweep read an Admins-only source: %s", all.raw)
	}
	paying := w.ok(w.viewer, "list_services", map[string]any{"service": "PAY", "signal": "traces"})
	wantIn(t, paying, `"datasource":"tempo","type":"tempo","signal":"traces","field":"resource.service.name","services":["payments"]`, `"datasource":"jaeger"`)
	if strings.Contains(paying.raw, `"gone"`) || strings.Contains(paying.raw, `"checkout"`) {
		t.Errorf("a service filter kept another source or service: %s", paying.raw)
	}
	wantCode(t, w.call(w.viewer, "list_services", map[string]any{"datasource": "gone"}), "datasource_unavailable")

	for _, tc := range []struct {
		input map[string]any
		code  string
		text  string
	}{
		{map[string]any{"window": "a while"}, "invalid_request", "window must be a duration such as 15m or 1h"},
		{map[string]any{"signal": "events"}, "invalid_request", "signal must be logs, traces or metrics"},
		{map[string]any{"service": strings.Repeat("s", 300)}, "invalid_request", "service must be at most"},
		{map[string]any{"datasource": "nope"}, "unknown_datasource", ""},
		{map[string]any{"datasource": "tempo", "signal": "metrics"}, "query_invalid", "tempo datasources hold traces, not metrics"},
		{map[string]any{"datasource": "secret"}, "unknown_datasource", `unknown datasource \"secret\"; call list_datasources`},
	} {
		t.Run(tc.text+tc.code, func(t *testing.T) {
			o := w.call(w.viewer, "list_services", tc.input)
			wantCode(t, o, tc.code)
			wantIn(t, o, tc.text)
		})
	}
}
