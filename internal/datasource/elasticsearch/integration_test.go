package elasticsearch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/elasticsearch"
	"github.com/observebase/observebase/internal/tctest"
)

const (
	elasticsearchImage = "docker.elastic.co/elasticsearch/elasticsearch:8.19.4@sha256:13bb550524faa2aef6950b13fb6414c73b957e97e6169e5808743c8378614599"
	opensearchImage    = "opensearchproject/opensearch:2.19.1@sha256:72fe2fc84be8295906b8efca020b46c58ed45c8da60cd9b8b49e1991e38e89a4"
)

type searchStore struct {
	flavor elasticsearch.Flavor
	image  string
	config string
	target string
	env    map[string]string
}

var searchStores = []searchStore{
	{elasticsearch.Elasticsearch, elasticsearchImage, "testdata/elasticsearch.yml", "/usr/share/elasticsearch/config/elasticsearch.yml", map[string]string{"ES_JAVA_OPTS": "-Xms512m -Xmx512m"}},
	{elasticsearch.OpenSearch, opensearchImage, "testdata/opensearch.yml", "/usr/share/opensearch/config/opensearch.yml", map[string]string{"OPENSEARCH_JAVA_OPTS": "-Xms512m -Xmx512m", "DISABLE_SECURITY_PLUGIN": "true", "DISABLE_INSTALL_DEMO_CONFIG": "true"}},
}

func startSearch(t *testing.T, store searchStore) string {
	t.Helper()
	ctx := t.Context()
	c, err := tctest.Retry(ctx, func() (testcontainers.Container, error) {
		return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			Started: true,
			ContainerRequest: testcontainers.ContainerRequest{
				Image:        store.image,
				ExposedPorts: []string{"9200/tcp"},
				Env:          store.env,
				Files:        []testcontainers.ContainerFile{{HostFilePath: store.config, ContainerFilePath: store.target, FileMode: 0o644}},
				WaitingFor:   wait.ForHTTP("/_cluster/health?wait_for_status=yellow&timeout=5s").WithPort("9200/tcp").WithStartupTimeout(5 * time.Minute),
			},
		})
	})
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := c.PortEndpoint(ctx, "9200/tcp", "http")
	if err != nil {
		t.Fatal(err)
	}
	return endpoint
}

func storeCall(t *testing.T, method, url, contentType, body string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 || bytes.Contains(raw, []byte(`"errors":true`)) {
		t.Fatalf("%s %s = %d %s", method, url, resp.StatusCode, raw)
	}
}

const logsMapping = `{"mappings":{"properties":{
"@timestamp":{"type":"date_nanos"},
"message":{"type":"text","fields":{"keyword":{"type":"keyword"}}},
"log":{"properties":{"level":{"type":"keyword"}}},
"service":{"properties":{"name":{"type":"keyword"}}},
"trace":{"properties":{"id":{"type":"keyword"}}},
"span":{"properties":{"id":{"type":"keyword"}}},
"http":{"properties":{"response":{"properties":{"status_code":{"type":"long"}}}}}}}}`

type seededLog struct {
	at      time.Time
	level   string
	service string
	message string
	status  int
}

func seedLogs(t *testing.T, base string, logs []seededLog) {
	t.Helper()
	storeCall(t, http.MethodPut, base+"/logs-shop", "application/json", logsMapping)
	var bulk strings.Builder
	for i, l := range logs {
		doc := map[string]any{
			"@timestamp": l.at.Format(time.RFC3339Nano),
			"message":    l.message,
			"log":        map[string]any{"level": l.level},
			"service":    map[string]any{"name": l.service},
			"trace":      map[string]any{"id": traceA},
			"span":       map[string]any{"id": fmt.Sprintf("%016x", i+1)},
			"http":       map[string]any{"response": map[string]any{"status_code": l.status}},
		}
		line, _ := json.Marshal(doc)
		bulk.WriteString(`{"index":{}}` + "\n" + string(line) + "\n")
	}
	storeCall(t, http.MethodPost, base+"/logs-shop/_bulk?refresh=true", "application/x-ndjson", bulk.String())
}

func seedSpans(t *testing.T, base string) {
	t.Helper()
	index := base + "/jaeger-span-2026-11-27"
	storeCall(t, http.MethodPut, index, "application/json", `{"mappings":`+fixture(t, "jaeger_span_mapping.json")+`}`)
	var bulk strings.Builder
	for _, span := range jaegerSpans(t) {
		var compact bytes.Buffer
		if err := json.Compact(&compact, span); err != nil {
			t.Fatal(err)
		}
		bulk.WriteString(`{"index":{}}` + "\n" + compact.String() + "\n")
	}
	storeCall(t, http.MethodPost, index+"/_bulk?refresh=true", "application/x-ndjson", bulk.String())
}

func TestTheAdapterReadsSeededLogsAndSpansFromARealStore(t *testing.T) {
	if testing.Short() {
		t.Skip("starts Elasticsearch and OpenSearch containers")
	}
	for _, store := range searchStores {
		t.Run(string(store.flavor), func(t *testing.T) {
			base := startSearch(t, store)
			now := time.Now().UTC().Truncate(10 * time.Minute)
			start := now.Add(-30 * time.Minute)
			var logs []seededLog
			for i := range 12 {
				l := seededLog{at: start.Add(time.Duration(i) * time.Minute), level: "info", service: "checkout", message: fmt.Sprintf("request handled in %d ms", 10+i), status: 200}
				if i%3 == 0 {
					l.level, l.service, l.message, l.status = "error", "payments", "connection to db refused after retry", 503
				}
				logs = append(logs, l)
			}
			seedLogs(t, base, logs)
			seedSpans(t, base)
			readLogs(t, store.flavor, base, start, now)
			readSpans(t, store.flavor, base)
		})
	}
}

func readLogs(t *testing.T, flavor elasticsearch.Flavor, base string, start, now time.Time) {
	t.Helper()
	ctx := context.Background()
	d, err := elasticsearch.New(elasticsearch.Options{Flavor: flavor, URL: base, Index: "logs-*"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	other := elasticsearch.Elasticsearch
	if flavor == elasticsearch.Elasticsearch {
		other = elasticsearch.OpenSearch
	}
	if err := d.CheckHealth(ctx); err != nil {
		t.Fatalf("health = %v", err)
	}
	wrong, err := elasticsearch.New(elasticsearch.Options{Flavor: other, URL: base, Index: "logs-*"})
	if err != nil {
		t.Fatal(err)
	}
	if err := wrong.CheckHealth(ctx); !errors.Is(err, datasource.ErrWrongFlavor) {
		t.Errorf("wrong flavor = %v", err)
	}
	r := datasource.TimeRange{From: start, To: now}

	frames, err := d.QueryRange(ctx, datasource.Query{Text: "log.level: error"}, r, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	total := 0.0
	for _, v := range frames[0].Fields[1].Values {
		total += v.(float64)
	}
	if len(frames) != 1 || total != 4 {
		t.Errorf("range = %s", jsonOf(t, frames))
	}
	frames, err = d.QueryInstant(ctx, datasource.Query{Text: `{"aggs":{"by":{"terms":{"field":"service.name"},"aggs":{"slowest":{"max":{"field":"http.response.status_code"}}}}}}`}, r)
	if err != nil || jsonOf(t, frames[0].Fields) != `[{"name":"service.name","type":"string","values":["checkout","payments"]},{"name":"count","type":"number","values":[8,4]},{"name":"slowest","type":"number","values":[200,503]}]` {
		t.Errorf("table = %s %v", jsonOf(t, frames), err)
	}
	frames, err = d.QueryInstant(ctx, datasource.Query{Text: "lucene:service.name:payments"}, r)
	if err != nil || len(frames[0].Fields[0].Values) != 4 || frames[0].Meta.RowsTotal != 4 {
		t.Errorf("lucene = %s %v", jsonOf(t, frames), err)
	}
	frames, err = d.QueryInstant(ctx, datasource.Query{Text: "service.name: Payments"}, r)
	if err != nil || frames[0].Meta == nil || !strings.Contains(frames[0].Meta.Hint, "but it has payments") {
		t.Errorf("hint = %s %v", jsonOf(t, frames), err)
	}

	lines, err := d.Lines(ctx, datasource.LinesRequest{Query: datasource.Query{Text: "*"}, Range: r, Direction: datasource.Forward, Limit: 5})
	if err != nil || len(lines[0].Fields[0].Values) != 5 || !lines[0].Meta.Truncated || lines[0].Fields[0].Values[0] != start || lines[0].Fields[2].Values[0] != "connection to db refused after retry" {
		t.Errorf("lines = %s %v", jsonOf(t, lines), err)
	}
	page, info, err := d.QueryPage(ctx, datasource.PageRequest{Query: datasource.Query{Text: "log.level: info"}, Range: r, Page: 2, PageSize: 5})
	if err != nil || len(page[0].Fields[0].Values) != 3 || info.Total != 8 || info.TotalRelation != datasource.TotalExact || info.HasNext || info.Window != 10000 {
		t.Errorf("page = %+v %v", info, err)
	}
	logsOfTrace, err := d.TraceLogs(ctx, datasource.TraceLogsRequest{TraceID: traceA, Service: "payments", Range: r, Limit: 100})
	if err != nil || len(logsOfTrace[0].Fields[0].Values) != 4 {
		t.Errorf("trace logs = %s %v", jsonOf(t, logsOfTrace), err)
	}

	facets, err := d.LogFacets(ctx, datasource.FacetRequest{Query: datasource.Query{Text: "*"}, Range: r, Fields: []string{"log.level", "message"}})
	if err != nil || jsonOf(t, facets.Fields[0].Values) != `[{"value":"info","count":8},{"value":"error","count":4}]` || facets.Fields[1].Cardinality < 8 {
		t.Errorf("facets = %s %v", jsonOf(t, facets), err)
	}
	hist, err := d.LogVolume(ctx, datasource.VolumeRequest{Query: datasource.Query{Text: "*"}, Range: r, Step: 10 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	volume := hist.Volume()
	var errs, infos int64
	for _, b := range volume.Buckets {
		errs += b.Error
		infos += b.Info
	}
	if volume.Total != 12 || errs != 4 || infos != 8 {
		t.Errorf("volume = %+v", volume)
	}
	patterns, err := d.LogPatterns(ctx, datasource.PatternRequest{Query: datasource.Query{Text: "*"}, Range: r, Step: 10 * time.Minute})
	switch {
	case flavor == elasticsearch.OpenSearch || err != nil:
		if !errors.Is(err, datasource.ErrNotFound) {
			t.Errorf("patterns = %v", err)
		}
	case len(patterns) == 0:
		t.Error("no patterns")
	}

	cat, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverTables})
	if err != nil || !slices.Contains(cat.Tables, datasource.Table{Name: "logs-shop", Kind: "index"}) {
		t.Errorf("tables = %+v %v", cat, err)
	}
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "service.name", Range: r})
	if err != nil || jsonOf(t, cat.Values) != `["checkout","payments"]` {
		t.Errorf("label values = %+v %v", cat, err)
	}
	cat, err = d.Discover(datasource.WithNow(ctx, start.Add(15*time.Minute)), datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows, Limit: 2})
	if err != nil || cat.Sample == nil || len(cat.Sample.Fields[0].Values) != 2 {
		t.Errorf("sample = %+v %v", cat, err)
	}
	values, err := d.VariableValues(ctx, datasource.Query{Text: "label_values(log.level: error, message)"}, r)
	if err != nil || jsonOf(t, values) != `["connection to db refused after retry"]` {
		t.Errorf("variable values = %v %v", values, err)
	}
	services, err := d.Services(ctx, datasource.ServiceRequest{Range: r, Limit: 10})
	if err != nil || jsonOf(t, services.Values) != `["checkout","payments"]` {
		t.Errorf("services = %+v %v", services, err)
	}

	diags, err := d.Lint(ctx, "lucene: message:(")
	if err != nil || len(diags) != 1 || diags[0].Severity != datasource.SeverityError {
		t.Errorf("lint lucene = %+v %v", diags, err)
	}
	diags, err = d.Lint(ctx, `{"query":{"match":{"message":"refused"}}}`)
	if err != nil || len(diags) != 0 {
		t.Errorf("lint dsl = %+v %v", diags, err)
	}
	if _, err := d.QueryInstant(ctx, datasource.Query{Text: `{"query":{"range":{"@timestamp":{"gte":"not a date"}}}}`}, r); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("rejected = %v", err)
	}
}

func readSpans(t *testing.T, flavor elasticsearch.Flavor, base string) {
	t.Helper()
	ctx := context.Background()
	ds, err := elasticsearch.Open(elasticsearch.Options{Flavor: flavor, URL: base, Index: "jaeger-span-*", Spans: elasticsearch.SpansJaeger})
	if err != nil {
		t.Fatal(err)
	}
	s := ds.(*elasticsearch.SpanIndex)
	t.Cleanup(func() { _ = s.Close() })
	if err := s.CheckHealth(ctx); err != nil {
		t.Fatalf("span health = %v", err)
	}

	list, err := s.ListTraces(ctx, datasource.TraceListRequest{Range: traceRange, Errors: true, Filter: datasource.TraceFilter{Service: "cart"}})
	want := []datasource.TraceSummary{{ID: traceA, RootService: "frontend", Route: "GET /api/cart", Start: time.UnixMicro(1795752613000000).UTC(), Duration: 250 * time.Millisecond}}
	if err != nil || !list.Complete || jsonOf(t, list.Traces) != jsonOf(t, want) {
		t.Errorf("list = %+v %v", list, err)
	}
	if list, err := s.ListTraces(ctx, datasource.TraceListRequest{Range: traceRange, Filter: datasource.TraceFilter{Service: "nobody"}}); err != nil || len(list.Traces) != 0 {
		t.Errorf("no traces = %+v %v", list, err)
	}

	frame, err := s.Trace(ctx, traceA, traceRange, 10)
	if err != nil || jsonOf(t, frame.Fields[1].Values) != `["b7ad6b7169203331","c7ad6b7169203332","e7ad6b7169203333","f7ad6b7169203334"]` {
		t.Errorf("trace = %s %v", jsonOf(t, frame), err)
	}
	stats, err := s.TraceStats(ctx, datasource.TraceStatsRequest{Range: traceRange, Step: time.Minute})
	if err != nil || stats.Spans != 4 || stats.Errors != 3 || len(stats.Histogram) == 0 {
		t.Errorf("stats = %+v %v", stats, err)
	}
	durations, err := s.TraceDurations(ctx, datasource.TraceDurationRequest{Query: "process.serviceName: cart", GroupBy: "name", Range: traceRange})
	if err != nil || durations.Window.Spans != 2 || !durations.Exact || len(durations.Groups) != 2 {
		t.Errorf("durations = %+v %v", durations, err)
	}
	sets, err := s.TraceAttributes(ctx, datasource.TraceAttributesRequest{IDs: []string{traceA, "4bf92f3577b34da6a3ce929d0e0e4736"}, Range: traceRange})
	if err != nil || len(sets) != 1 || !slices.Contains(sets[0].Attributes, datasource.TraceAttribute{Key: "span.rpc.system", Value: "grpc"}) {
		t.Errorf("attributes = %+v %v", sets, err)
	}
	services, err := s.Services(ctx, datasource.ServiceRequest{Range: traceRange, Limit: 10})
	if err != nil || jsonOf(t, services.Values) != `["cart","frontend"]` {
		t.Errorf("span services = %+v %v", services, err)
	}
}
