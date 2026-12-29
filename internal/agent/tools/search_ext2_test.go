package tools_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/elasticsearch"
	"github.com/observebase/observebase/internal/tctest"
)

const (
	searchTestdata    = "../../datasource/elasticsearch/testdata/"
	spanTrace         = "0af7651916cd43dd8448eb211c80319c"
	spanTraceMicros   = 1795752613000000
	searchLogsMapping = `{"mappings":{"properties":{
"@timestamp":{"type":"date_nanos"},
"message":{"type":"text","fields":{"keyword":{"type":"keyword"}}},
"log":{"properties":{"level":{"type":"keyword"}}},
"service":{"properties":{"name":{"type":"keyword"}}},
"trace":{"properties":{"id":{"type":"keyword"}}},
"span":{"properties":{"id":{"type":"keyword"}}}}}}`
)

type searchStore struct {
	flavor elasticsearch.Flavor
	image  string
	config string
	target string
	env    map[string]string
	ready  []wait.Strategy

	once sync.Once
	base string
	logs time.Time
	err  error
}

var (
	elasticStore = &searchStore{
		flavor: elasticsearch.Elasticsearch,
		image:  "docker.elastic.co/elasticsearch/elasticsearch:8.19.4@sha256:13bb550524faa2aef6950b13fb6414c73b957e97e6169e5808743c8378614599",
		config: searchTestdata + "elasticsearch.yml", target: "/usr/share/elasticsearch/config/elasticsearch.yml",
		env:   map[string]string{"ES_JAVA_OPTS": "-Xms512m -Xmx512m"},
		ready: []wait.Strategy{wait.ForHTTP("/_license").WithPort("9200/tcp").WithStartupTimeout(5 * time.Minute)},
	}
	openStore = &searchStore{
		flavor: elasticsearch.OpenSearch,
		image:  "opensearchproject/opensearch:2.19.1@sha256:72fe2fc84be8295906b8efca020b46c58ed45c8da60cd9b8b49e1991e38e89a4",
		config: searchTestdata + "opensearch.yml", target: "/usr/share/opensearch/config/opensearch.yml",
		env: map[string]string{"OPENSEARCH_JAVA_OPTS": "-Xms512m -Xmx512m", "DISABLE_SECURITY_PLUGIN": "true", "DISABLE_INSTALL_DEMO_CONFIG": "true"},
	}
)

func (s *searchStore) sources(t *testing.T) []datasource.Instance {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Docker")
	}
	s.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
		defer cancel()
		c, err := tctest.Retry(ctx, func() (testcontainers.Container, error) {
			return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{Started: true, ContainerRequest: testcontainers.ContainerRequest{
				Image:        s.image,
				ExposedPorts: []string{"9200/tcp"},
				Env:          s.env,
				Files:        []testcontainers.ContainerFile{{HostFilePath: s.config, ContainerFilePath: s.target, FileMode: 0o644}},
				WaitingFor:   wait.ForAll(append([]wait.Strategy{wait.ForHTTP("/_cluster/health?wait_for_status=yellow&timeout=5s").WithPort("9200/tcp").WithStartupTimeout(5 * time.Minute)}, s.ready...)...),
			}})
		})
		if err != nil {
			s.err = err
			return
		}
		if s.base, s.err = c.PortEndpoint(ctx, "9200/tcp", "http"); s.err != nil {
			return
		}
		s.logs = time.Now().UTC().Add(-20 * time.Minute).Truncate(time.Minute)
		s.err = s.seed(ctx)
	})
	if s.err != nil {
		t.Fatal("start search store:", s.err)
	}
	logs, err := elasticsearch.Open(elasticsearch.Options{Flavor: s.flavor, URL: s.base, Index: "logs-*"})
	if err != nil {
		t.Fatal(err)
	}
	spans, err := elasticsearch.Open(elasticsearch.Options{Flavor: s.flavor, URL: s.base, Index: "jaeger-span-*", Spans: elasticsearch.SpansJaeger})
	if err != nil {
		t.Fatal(err)
	}
	return []datasource.Instance{{UID: "search", Name: "Search logs", Datasource: logs}, {UID: "spans", Name: "Search spans", Datasource: spans}}
}

func (s *searchStore) seed(ctx context.Context) error {
	var bulk strings.Builder
	for i := range 12 {
		doc := map[string]any{
			"@timestamp": s.logs.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano),
			"message":    fmt.Sprintf("request handled in %d ms", 10+i),
			"log":        map[string]any{"level": "info"},
			"service":    map[string]any{"name": "checkout"},
			"trace":      map[string]any{"id": failedTrace},
			"span":       map[string]any{"id": fmt.Sprintf("%016x", i+1)},
		}
		if i%3 == 0 {
			doc["message"], doc["log"], doc["service"] = "connection to db refused after retry", map[string]any{"level": "error"}, map[string]any{"name": "payments"}
		}
		line, _ := json.Marshal(doc)
		bulk.WriteString(`{"index":{}}` + "\n" + string(line) + "\n")
	}
	mapping, err := os.ReadFile(searchTestdata + "jaeger_span_mapping.json")
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(searchTestdata + "jaeger_spans.json")
	if err != nil {
		return err
	}
	var docs []json.RawMessage
	if err := json.Unmarshal(raw, &docs); err != nil {
		return err
	}
	var spans strings.Builder
	for _, doc := range docs {
		var compact bytes.Buffer
		if err := json.Compact(&compact, doc); err != nil {
			return err
		}
		spans.WriteString(`{"index":{}}` + "\n" + compact.String() + "\n")
	}
	for _, call := range []struct{ method, path, contentType, body string }{
		{http.MethodPut, "/logs-shop", "application/json", searchLogsMapping},
		{http.MethodPost, "/logs-shop/_bulk?refresh=true", "application/x-ndjson", bulk.String()},
		{http.MethodPut, "/jaeger-span-2026-11-27", "application/json", `{"mappings":` + string(mapping) + `}`},
		{http.MethodPost, "/jaeger-span-2026-11-27/_bulk?refresh=true", "application/x-ndjson", spans.String()},
	} {
		req, err := http.NewRequestWithContext(ctx, call.method, s.base+call.path, strings.NewReader(call.body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", call.contentType)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode >= 300 || bytes.Contains(body, []byte(`"errors":true`)) {
			return fmt.Errorf("%s %s = %d %s", call.method, call.path, resp.StatusCode, body)
		}
	}
	return nil
}

func spanWindow() (from, to string) {
	at := time.UnixMicro(spanTraceMicros).UTC()
	return at.Add(-time.Minute).Format(time.RFC3339), at.Add(time.Minute).Format(time.RFC3339)
}

func TestTheLogAndTraceToolsReadElasticsearchAndOpenSearch(t *testing.T) {
	tctest.LeaveToTheFullRun(t)
	t.Parallel()
	for _, store := range []*searchStore{elasticStore, openStore} {
		t.Run(string(store.flavor), func(t *testing.T) {
			model := &scriptedModel{}
			w := newWorld(t, store.sources(t), model.option)
			readsLogs(t, w, store.flavor)
			readsSpans(t, w)
			draftsKQL(t, w, model, store.flavor)
		})
	}
}

func readsLogs(t *testing.T, w *world, flavor elasticsearch.Flavor) {
	t.Helper()
	recent := map[string]any{"datasource": "search", "from": "now-1h"}
	with := func(extra map[string]any) map[string]any {
		in := map[string]any{}
		for k, v := range recent {
			in[k] = v
		}
		for k, v := range extra {
			in[k] = v
		}
		return in
	}
	wantIn(t, w.ok(w.viewer, "query_range", with(map[string]any{"query": "log.level: error"})), `"series":[{"name":"Value"`, `"max":1`)
	wantIn(t, w.ok(w.viewer, "query_instant", with(map[string]any{"query": "service.name: payments"})), `"total_rows":4`, `"connection to db refused after retry","error"`)
	wantIn(t, w.ok(w.viewer, "log_facets", with(map[string]any{"query": "*", "fields": []string{"log.level", "service.name"}})),
		`{"name":"log.level","kind":"keyword","exact":true,"cardinality":2,"values":[{"value":"info","count":8},{"value":"error","count":4}],"truncated":false}`)
	patterns := w.call(w.viewer, "log_patterns", with(map[string]any{"query": "*"}))
	if flavor == elasticsearch.Elasticsearch {
		wantIn(t, patterns, `"pattern":"request handled in \u003c*\u003e ms","count":8`, `"pattern":"connection to db refused after retry","count":4`)
	} else {
		wantIn(t, patterns, `"lines_sampled":12`)
	}
	traced := w.ok(w.viewer, "logs_for_trace", with(map[string]any{"trace_id": failedTrace, "service": "payments", "limit": 10}))
	if traced.Step != "Read 4 log lines of trace 5b8efff7 on search" {
		t.Errorf("logs_for_trace step = %q", traced.Step)
	}
	wantIn(t, w.ok(w.viewer, "logs_for_trace", with(map[string]any{"trace_id": failedTrace, "span_id": "0000000000000001"})), `"total_rows":1`)
	wantIn(t, w.ok(w.viewer, "get_schema", map[string]any{"datasource": "search"}), `"tables":[{"name":"logs-shop","kind":"index"}]`)
	wantIn(t, w.ok(w.viewer, "get_schema", map[string]any{"datasource": "search", "table": "logs-shop"}), `{"name":"message","type":"text"}`, `{"name":"service.name","type":"keyword"}`)
	sample := w.ok(w.viewer, "sample_rows", map[string]any{"datasource": "search", "limit": 2})
	if sample.Step != "Sampled 2 rows from the index pattern on search" {
		t.Errorf("sample step = %q", sample.Step)
	}
	wantIn(t, w.ok(w.viewer, "list_labels", map[string]any{"datasource": "search"}), `"labels":["@timestamp","log.level","message","message.keyword","service.name","span.id","trace.id"]`)
	wantIn(t, w.ok(w.viewer, "list_label_values", map[string]any{"datasource": "search", "label": "service.name"}), `"values":["checkout","payments"]`)
	wantIn(t, w.ok(w.viewer, "list_services", map[string]any{"datasource": "search"}),
		`"datasource":"search","type":"`+string(flavor)+`","signal":"logs","field":"service.name","services":["checkout","payments"]`)
	lint := w.ok(w.viewer, "lint_query", map[string]any{"datasource": "search", "query": "lucene: message:("})
	wantIn(t, lint, `"ok":false`, `"severity":"error"`)
	wantIn(t, w.ok(w.viewer, "list_metrics", map[string]any{"datasource": "search", "scope": "service.name"}), `"families":[]`, "no metric family matches service.name")
	wantIn(t, w.call(w.viewer, "list_metrics", map[string]any{"datasource": "search"}), "list_metrics works on Prometheus and ClickHouse datasources")
	wantIn(t, w.ok(w.viewer, "list_datasources", nil), `{"uid":"spans","type":"`+string(flavor)+`","name":"Search spans","healthy":true,"spans":"jaeger"}`)
}

func readsSpans(t *testing.T, w *world) {
	t.Helper()
	from, to := spanWindow()
	window := func(in map[string]any) map[string]any {
		in["datasource"], in["from"], in["to"] = "spans", from, to
		return in
	}
	trace := w.ok(w.viewer, "get_trace", window(map[string]any{"trace_id": spanTrace}))
	if trace.Step != "Read trace 0af76519 on spans: 4 spans, 2 services, 3 errors" {
		t.Errorf("get_trace step = %q", trace.Step)
	}
	wantIn(t, trace, `{"span_id":"e7ad6b7169203333","parent_span_id":"c7ad6b7169203332","name":"oteldemo.CartService/GetCart","service":"cart","depth":2,"origin":true,"status_message":"redis timeout"}`)
	stats := w.ok(w.viewer, "trace_stats", window(map[string]any{"query": "", "group_by": "name"}))
	wantIn(t, stats, `"spans":4,"errors":3`, `"window":{"p50_ms":230,"p95_ms":250,"p99_ms":250}`, `"quantiles":"exact","quantile_spans":4`,
		`{"value":"HGET","spans":1,"errors":0,"p50_ms":190,"p95_ms":190,"p99_ms":190}`, "Window and group quantiles are exact: they come from all 4 matching span durations")
	wantIn(t, w.ok(w.viewer, "trace_error_origins", window(map[string]any{})),
		`"groups":[{"service":"cart","operation":"oteldemo.CartService/GetCart","status_message":"redis timeout","traces":1,"share":1,"example_trace_id":"`+spanTrace+`","relayed_by":[{"service":"frontend","traces":1}]}]`)
	wantIn(t, w.ok(w.viewer, "trace_slow_path", window(map[string]any{})), `"listed_traces":1`, `"routes":[]`)
	wantIn(t, w.ok(w.viewer, "compare_traces", window(map[string]any{"selected": []string{spanTrace}, "baseline": []string{failedTrace}})),
		`"baseline":{"requested":1,"read":0}`, `"partial":true`)
}

func draftsKQL(t *testing.T, w *world, model *scriptedModel, flavor elasticsearch.Flavor) {
	t.Helper()
	ask := map[string]any{"datasource": "search", "question": "database errors in payments", "from": "now-1h"}
	o := w.draft(model, ask, submitted(map[string]any{"query": "*", "explanation": "Every line."}))
	wantIn(t, o, `"language":"kql"`, "This query matches every document.")
	wantContext(t, model, "datasource: search ("+string(flavor)+"), signal: logs", "answer: a KQL query in submit_query's query",
		"fields: @timestamp date_nanos, log.level keyword, message text (facet via .keyword)", `values of service.name: "checkout", "payments"`, `values of log.level: "error", "info"`)
	wantIn(t, w.draft(model, ask, submitted(map[string]any{"query": "lucene:service.name:payments", "explanation": "Payments lines."})),
		"This is a Lucene query; the explorer's Builder cannot edit it.")
	wantIn(t, w.draft(model, ask, submitted(map[string]any{"query": "service.name: nobody", "explanation": "No lines."})), "No matches in the last 15 minutes.")
	wantIn(t, w.call(w.viewer, "draft_query", map[string]any{"datasource": "search", "question": "x", "signal": "traces"}), "search is an "+searchLabel(flavor)+" datasource, which holds logs")
}

func searchLabel(flavor elasticsearch.Flavor) string {
	if flavor == elasticsearch.OpenSearch {
		return "OpenSearch"
	}
	return "Elasticsearch"
}
