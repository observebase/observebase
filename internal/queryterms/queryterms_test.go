package queryterms_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/queryterms"
	"github.com/observebase/observebase/pkg/spec"
)

var registry = map[string]spec.DatasourceType{
	"prom":   spec.Prometheus,
	"ch":     spec.ClickHouse,
	"loki":   spec.Loki,
	"tempo":  spec.Tempo,
	"jaeger": spec.Jaeger,
	"es":     spec.Elasticsearch,
	"os":     spec.OpenSearch,
}

func typeOf(uid string) (spec.DatasourceType, bool) {
	t, ok := registry[uid]
	return t, ok
}

func load(t *testing.T, path ...string) *spec.Dashboard {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(path...)) //nolint:gosec // test fixtures are fixed paths
	if err != nil {
		t.Fatal(err)
	}
	d, err := spec.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func timeseries(datasource string, queries ...string) spec.Panel {
	p := spec.Panel{ID: "p", Type: spec.Timeseries, Datasource: datasource}
	for _, q := range queries {
		p.Queries = append(p.Queries, spec.Query{Query: q})
	}
	return p
}

func termsOf(datasource string, queries ...string) queryterms.Terms {
	return queryterms.OfPanel(timeseries(datasource, queries...), nil, typeOf)
}

func empty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func TestFixtureDashboards(t *testing.T) {
	cases := []struct {
		file string
		want queryterms.Terms
	}{
		{"testdata/clickhouse-red.json", queryterms.Terms{
			DatasourceUIDs:  []string{"ch"},
			DatasourceTypes: []string{"clickhouse"},
			Metrics:         []string{"http.server.duration"},
			Services:        []string{"checkout"},
			Tables:          []string{"otel.otel_metrics_histogram", "otel.otel_traces"},
			DataPanels:      4,
		}},
		{"testdata/loki-service.json", queryterms.Terms{
			DatasourceUIDs:  []string{"loki"},
			DatasourceTypes: []string{"loki"},
			Selectors:       []string{"app=checkout", "service_name=checkout"},
			Services:        []string{"checkout"},
			DataPanels:      3,
			Unparsed:        1,
		}},
		{"testdata/kql.json", queryterms.Terms{
			DatasourceUIDs:  []string{"es", "os"},
			DatasourceTypes: []string{"elasticsearch", "opensearch"},
			Selectors:       []string{"log.level=error"},
			Services:        []string{"cart", "checkout"},
			DataPanels:      3,
			Unparsed:        1,
		}},
		{"testdata/traces.json", queryterms.Terms{
			DatasourceUIDs:  []string{"jaeger", "tempo"},
			DatasourceTypes: []string{"jaeger", "tempo"},
			Selectors:       []string{"span=GET /health", "span=POST /cart"},
			Services:        []string{"checkout"},
			DataPanels:      5,
			Unparsed:        1,
		}},
		{"../../spec/examples/shop-overview.json", queryterms.Terms{
			DatasourceUIDs:  []string{"ch", "prom"},
			DatasourceTypes: []string{"clickhouse", "prometheus"},
			Metrics:         []string{"container_cpu_usage_seconds_total", "http_requests_total"},
			Tables:          []string{"otel_logs", "otel_traces"},
			DataPanels:      5,
		}},
		{"../../spec/examples/checkout-service-health.json", queryterms.Terms{
			DatasourceUIDs:  []string{"ch", "prom"},
			DatasourceTypes: []string{"clickhouse", "prometheus"},
			Metrics:         []string{"http_request_duration_seconds", "http_requests_total"},
			Selectors:       []string{"service=checkout"},
			Services:        []string{"checkout"},
			Tables:          []string{"otel_logs"},
			DataPanels:      3,
		}},
	}
	for _, c := range cases {
		t.Run(filepath.Base(c.file), func(t *testing.T) {
			got := queryterms.Of(load(t, c.file), typeOf)
			want := c.want
			for _, list := range []*[]string{&want.DatasourceUIDs, &want.DatasourceTypes, &want.Metrics, &want.MetricPrefixes, &want.Selectors, &want.Services, &want.Tables} {
				*list = empty(*list)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("terms of %s\n got %+v\nwant %+v", c.file, got, want)
			}
		})
	}
}

func TestANodeExporterFullImportIsAboutNodeMetrics(t *testing.T) {
	raw, err := os.ReadFile("../../pkg/grafana/testdata/golden/rfmoz/node-exporter-full.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Spec json.RawMessage `json:"spec"`
	}
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	d, err := spec.Parse(golden.Spec)
	if err != nil {
		t.Fatal(err)
	}
	got := queryterms.Of(d, typeOf)
	for _, metric := range []string{"node_cpu_seconds_total", "node_memory_MemTotal_bytes", "node_filesystem_avail_bytes", "node_network_receive_bytes_total"} {
		if !slices.Contains(got.Metrics, metric) {
			t.Errorf("metrics lack %s", metric)
		}
	}
	if !slices.Contains(got.MetricPrefixes, "node") {
		t.Errorf("prefixes = %v, want node among them", got.MetricPrefixes)
	}
	if got.DataPanels < 100 || got.Unparsed != 0 || got.Truncated {
		t.Errorf("data panels %d, unparsed %d, truncated %v", got.DataPanels, got.Unparsed, got.Truncated)
	}
	if !slices.Equal(got.DatasourceUIDs, []string{"prom"}) {
		t.Errorf("uids = %v, want the datasource variable's default", got.DatasourceUIDs)
	}
	if !slices.Equal(got.DatasourceTypes, []string{"prometheus"}) {
		t.Errorf("types = %v", got.DatasourceTypes)
	}
	for _, s := range got.Selectors {
		if strings.HasPrefix(s, "job=") || strings.HasPrefix(s, "instance=") {
			t.Errorf("selector %s comes from a variable", s)
		}
	}
	if len(got.Services) != 0 {
		t.Errorf("services = %v, want none: every job matcher is a variable", got.Services)
	}
}

func TestPrometheusTerms(t *testing.T) {
	cases := []struct {
		name      string
		query     string
		metrics   []string
		selectors []string
		services  []string
		unparsed  int
	}{
		{"plain", `up`, []string{"up"}, nil, nil, 0},
		{"buckets sums and counts meet their base", `histogram_quantile(0.9, sum by (le) (rate(http_request_duration_seconds_bucket[5m]))) / (rate(http_request_duration_seconds_sum[5m]) / rate(http_request_duration_seconds_count[5m]))`,
			[]string{"http_request_duration_seconds"}, nil, nil, 0},
		{"a name that is only a suffix stays", `_count`, []string{"_count"}, nil, nil, 0},
		{"equality matchers", `rate(http_requests_total{service="checkout", code="200"}[5m])`,
			[]string{"http_requests_total"}, []string{"code=200", "service=checkout"}, []string{"checkout"}, 0},
		{"negated and regex matchers are not terms", `up{job!="a", instance=~"b.*", env!~"c", pod="x"}`,
			[]string{"up"}, []string{"pod=x"}, nil, 0},
		{"a name matcher", `{__name__="node_load1", job="node"}`,
			[]string{"node_load1"}, []string{"job=node"}, []string{"node"}, 0},
		{"a quoted name", `{"http.requests", app="web"}`, nil, []string{"app=web"}, []string{"web"}, 0},
		{"a variable value is not a term", `up{job="$job", pod="fixed", cluster="${cluster}-a"}`,
			[]string{"up"}, []string{"pod=fixed"}, nil, 0},
		{"a variable metric is not a term", `$metric{job="node"}`, nil, []string{"job=node"}, []string{"node"}, 0},
		{"a variable inside a rate interval", `rate(up{job="a"}[$__rate_interval])`, []string{"up"}, []string{"job=a"}, []string{"a"}, 0},
		{"an offset and a subquery", `max_over_time(rate(a_total{x="1"}[1m] offset 5m)[1h:1m])`, []string{"a_total"}, []string{"x=1"}, nil, 0},
		{"two selectors", `a_total / on(job) b_total{job="j"}`, []string{"a_total", "b_total"}, []string{"job=j"}, []string{"j"}, 0},
		{"single quoted and raw values", "up{app='single', application=`raw`}", []string{"up"}, []string{"app=single", "application=raw"}, []string{"raw", "single"}, 0},
		{"an empty value matches nothing useful", `up{job=""}`, []string{"up"}, nil, nil, 0},
		{"a syntax error", `rate(up[5m]`, nil, nil, nil, 1},
		{"a macro stands in for a duration", `rate(up[$__interval])`, []string{"up"}, nil, nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := termsOf("prom", c.query)
			if !slices.Equal(got.Metrics, empty(c.metrics)) || !slices.Equal(got.Selectors, empty(c.selectors)) ||
				!slices.Equal(got.Services, empty(c.services)) || got.Unparsed != c.unparsed {
				t.Fatalf("%s\n got metrics %v selectors %v services %v unparsed %d\nwant metrics %v selectors %v services %v unparsed %d",
					c.query, got.Metrics, got.Selectors, got.Services, got.Unparsed, c.metrics, c.selectors, c.services, c.unparsed)
			}
		})
	}
}

func TestLokiTerms(t *testing.T) {
	cases := []struct {
		name      string
		query     string
		selectors []string
		services  []string
		unparsed  int
	}{
		{"a stream selector", `{app="api", level="error"} |= "boom"`, []string{"app=api", "level=error"}, []string{"api"}, 0},
		{"line filters and parsers are not indexed", `{job="a"} |~ "x=\"y\"" | json | line_format "{{.msg}}" | status="500"`, []string{"job=a"}, []string{"a"}, 0},
		{"a metric query", `sum(rate({service_name="checkout"}[5m])) by (level)`, []string{"service_name=checkout"}, []string{"checkout"}, 0},
		{"two streams", `sum(rate({app="a"}[5m])) / sum(rate({app="b"}[5m]))`, []string{"app=a", "app=b"}, []string{"a", "b"}, 0},
		{"a variable value is not a term", `{app="$app", env="prod"}`, []string{"env=prod"}, nil, 0},
		{"regex and negated matchers are not terms", `{app=~"a.*", env!="x", pod="p"}`, []string{"pod=p"}, nil, 0},
		{"no stream", `vector(1)`, nil, nil, 1},
		{"a regex only selector holds no terms", `{app=~".*"}`, nil, nil, 0},
		{"an unterminated selector", `{app="a"`, nil, nil, 1},
		{"a group that is not a selector", `{not a selector}`, nil, nil, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := termsOf("loki", c.query)
			if !slices.Equal(got.Selectors, empty(c.selectors)) || !slices.Equal(got.Services, empty(c.services)) || got.Unparsed != c.unparsed {
				t.Fatalf("%s\n got selectors %v services %v unparsed %d\nwant selectors %v services %v unparsed %d",
					c.query, got.Selectors, got.Services, got.Unparsed, c.selectors, c.services, c.unparsed)
			}
			if len(got.Metrics) != 0 || len(got.Tables) != 0 {
				t.Fatalf("a Loki query holds no metrics or tables: %+v", got)
			}
		})
	}
}

func TestClickHouseTerms(t *testing.T) {
	cases := []struct {
		name     string
		query    string
		metrics  []string
		services []string
		tables   []string
		unparsed int
	}{
		{"tables and a service", `SELECT count() FROM otel.otel_traces WHERE ServiceName = 'checkout'`, nil, []string{"checkout"}, []string{"otel.otel_traces"}, 0},
		{"a metric name keeps its case and loses its suffix", `SELECT 1 FROM m WHERE MetricName = 'Http.Duration_bucket'`, []string{"Http.Duration"}, nil, []string{"m"}, 0},
		{"both metric spellings", `SELECT 1 FROM m WHERE metric_name == 'a_b_c' OR MetricName IN ('d_e', 'f_g_count')`, []string{"a_b_c", "d_e", "f_g"}, nil, []string{"m"}, 0},
		{"a qualified column", `SELECT 1 FROM m t WHERE t.service_name = 'svc'`, nil, []string{"svc"}, []string{"m"}, 0},
		{"the service attribute", `SELECT 1 FROM t WHERE ResourceAttributes['service.name'] = 'attr'`, nil, []string{"attr"}, []string{"t"}, 0},
		{"another attribute is not a service", `SELECT 1 FROM t WHERE ResourceAttributes['host.name'] = 'h'`, nil, nil, []string{"t"}, 0},
		{"negation and other operators are not terms", `SELECT 1 FROM t WHERE ServiceName != 'a' AND ServiceName NOT IN ('b') AND ServiceName LIKE 'c%' AND MetricName = 'd'`, []string{"d"}, nil, []string{"t"}, 0},
		{"a variable value is not a term", `SELECT 1 FROM t WHERE ServiceName IN (${svc:sqlstring}) AND MetricName = '$m' AND ServiceName = 'kept'`, nil, []string{"kept"}, []string{"t"}, 0},
		{"a variable table is not a term", `SELECT 1 FROM $table WHERE ServiceName = 'a'`, nil, []string{"a"}, nil, 0},
		{"a variable database is not a term", `SELECT 1 FROM ${db}.events`, nil, nil, nil, 0},
		{"a raw variable table is not a term", `SELECT 1 FROM db.${t:raw} JOIN ${u:raw} ON 1 JOIN real ON 1`, nil, nil, []string{"real"}, 0},
		{"escaped quotes", `SELECT 1 FROM t WHERE ServiceName = 'it''s' AND MetricName = 'a\'b'`, []string{"a'b"}, []string{"it's"}, []string{"t"}, 0},
		{"a list that ends early", `SELECT 1 FROM t WHERE ServiceName IN ('a', 5)`, nil, []string{"a"}, []string{"t"}, 0},
		{"a cte is not a table", `WITH x AS (SELECT 1 FROM real) SELECT * FROM x`, nil, nil, []string{"real"}, 0},
		{"an unterminated string", `SELECT 'oops`, nil, nil, nil, 1},
		{"an empty literal", `SELECT 1 FROM t WHERE ServiceName = ''`, nil, nil, []string{"t"}, 0},
		{"a column that ends the query", `SELECT 1 FROM t WHERE ServiceName`, nil, nil, []string{"t"}, 0},
		{"a unicode quoted literal is not read", "SELECT 1 FROM t WHERE ServiceName = ‘x’", nil, nil, []string{"t"}, 0},
		{"backslash escapes", `SELECT 1 FROM t WHERE ServiceName = 'a\\b'`, nil, []string{`a\b`}, []string{"t"}, 0},
		{"a quoted table name", `SELECT 1 FROM "my table"`, nil, nil, []string{"my table"}, 0},
		{"a heredoc cannot hold a variable", `SELECT $$a $x$$ FROM t`, nil, nil, nil, 1},
		{"a stray backslash does not tokenize", `SELECT 1 \ 2`, nil, nil, nil, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := termsOf("ch", c.query)
			if !slices.Equal(got.Metrics, empty(c.metrics)) || !slices.Equal(got.Services, empty(c.services)) ||
				!slices.Equal(got.Tables, empty(c.tables)) || got.Unparsed != c.unparsed {
				t.Fatalf("%s\n got metrics %v services %v tables %v unparsed %d\nwant metrics %v services %v tables %v unparsed %d",
					c.query, got.Metrics, got.Services, got.Tables, got.Unparsed, c.metrics, c.services, c.tables, c.unparsed)
			}
		})
	}
}

func TestSearchTerms(t *testing.T) {
	cases := []struct {
		name      string
		ds        string
		query     string
		selectors []string
		services  []string
		unparsed  int
	}{
		{"a service field", "es", `service.name:checkout`, nil, []string{"checkout"}, 0},
		{"every service field", "os", `service:a and app:b and kubernetes.labels.app:c`, nil, []string{"a", "b", "c"}, 0},
		{"a quoted value", "es", `log.level:"error"`, []string{"log.level=error"}, nil, 0},
		{"a list of values", "es", `service.name:(a or b)`, nil, []string{"a", "b"}, 0},
		{"negation, wildcards, ranges and free text are not terms", "es", `not host:h and message:err* and status >= 500 and timeout`, nil, nil, 0},
		{"a variable value is not a term", "es", `service.name:$svc and env:prod`, []string{"env=prod"}, nil, 0},
		{"a syntax error", "os", `service.name:(a`, nil, nil, 1},
		{"an empty query is skipped", "es", ` `, nil, nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := termsOf(c.ds, c.query)
			if !slices.Equal(got.Selectors, empty(c.selectors)) || !slices.Equal(got.Services, empty(c.services)) || got.Unparsed != c.unparsed {
				t.Fatalf("%s\n got selectors %v services %v unparsed %d\nwant selectors %v services %v unparsed %d",
					c.query, got.Selectors, got.Services, got.Unparsed, c.selectors, c.services, c.unparsed)
			}
		})
	}
}

func TestSearchSelectorsAreCappedPerQuery(t *testing.T) {
	var parts []string
	for i := range 30 {
		parts = append(parts, fmt.Sprintf("field%d:v", i))
	}
	got := termsOf("es", strings.Join(parts, " and "))
	if len(got.Selectors) != 20 {
		t.Fatalf("selectors = %d, want 20", len(got.Selectors))
	}
}

func TestTraceTerms(t *testing.T) {
	cases := []struct {
		name      string
		ds        string
		query     string
		selectors []string
		services  []string
		unparsed  int
	}{
		{"a resource service and a span name", "tempo", `{ resource.service.name = "checkout" && name = "GET /" }`, []string{"span=GET /"}, []string{"checkout"}, 0},
		{"an unscoped service", "tempo", "{.service.name=`cart`}", nil, []string{"cart"}, 0},
		{"a span scoped intrinsic", "tempo", `{ span:name = "op" }`, []string{"span=op"}, nil, 0},
		{"negation and regex are not terms", "tempo", `{ .service.name != "a" && .service.name =~ "b.*" && name != "c" }`, nil, nil, 0},
		{"other attributes called name are not spans", "tempo", `{ resource.k8s.pod.name = "p" && span.name = "q" }`, nil, nil, 0},
		{"a variable is not a term", "tempo", `{ .service.name = "$svc" && name = "kept" }`, []string{"span=kept"}, nil, 0},
		{"a pipeline holds many spansets", "tempo", `{ .service.name = "a" } >> { .service.name = "b" } | count() > 2`, nil, []string{"a", "b"}, 0},
		{"an empty service value is not a term", "tempo", `{ .service.name = "" && name = "" }`, nil, nil, 0},
		{"a trace id is not a spanset", "tempo", `0123456789abcdef0123456789abcdef`, nil, nil, 1},
		{"a jaeger search", "jaeger", `service=checkout operation="POST /cart"`, []string{"span=POST /cart"}, []string{"checkout"}, 0},
		{"a jaeger service alone", "jaeger", `service=checkout`, nil, []string{"checkout"}, 0},
		{"a jaeger variable service", "jaeger", `service=$svc operation=op`, []string{"span=op"}, nil, 0},
		{"a jaeger variable duration is not read", "jaeger", `service=checkout minDuration=$d`, nil, nil, 1},
		{"a jaeger macro duration hides the whole search", "jaeger", `service=checkout minDuration=$__interval`, nil, nil, 0},
		{"a jaeger search without a service", "jaeger", `operation=op`, nil, nil, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := termsOf(c.ds, c.query)
			if !slices.Equal(got.Selectors, empty(c.selectors)) || !slices.Equal(got.Services, empty(c.services)) || got.Unparsed != c.unparsed {
				t.Fatalf("%s\n got selectors %v services %v unparsed %d\nwant selectors %v services %v unparsed %d",
					c.query, got.Selectors, got.Services, got.Unparsed, c.selectors, c.services, c.unparsed)
			}
		})
	}
}

func TestDatasourceResolution(t *testing.T) {
	vars := []spec.Variable{
		{Name: "ds", Type: spec.DatasourceVariable, DatasourceType: spec.Loki, Default: &spec.Selection{Values: []string{"loki"}}},
		{Name: "bare", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus},
		{Name: "typeless", Type: spec.DatasourceVariable},
		{Name: "custom", Type: spec.CustomVariable},
	}
	panel := func(datasource string, queries ...spec.Query) spec.Panel {
		return spec.Panel{ID: "p", Type: spec.Timeseries, Datasource: datasource, Queries: queries}
	}
	cases := []struct {
		name     string
		panel    spec.Panel
		uids     []string
		types    []string
		selector []string
		unparsed int
	}{
		{"a variable takes its type and default uid", panel("${ds}", spec.Query{Query: `{app="a"}`}), []string{"loki"}, []string{"loki"}, []string{"app=a"}, 0},
		{"a variable without a default records no uid", panel("${bare}", spec.Query{Query: `up{job="j"}`}), nil, []string{"prometheus"}, []string{"job=j"}, 0},
		{"an undeclared variable", panel("${nope}", spec.Query{Query: `up`}), nil, nil, nil, 1},
		{"a variable without a type", panel("${typeless}", spec.Query{Query: `up`}), nil, nil, nil, 1},
		{"a variable that is not a datasource variable", panel("${custom}", spec.Query{Query: `up`}), nil, nil, nil, 1},
		{"an unknown uid is recorded and counted", panel("gone", spec.Query{Query: `up`}), []string{"gone"}, nil, nil, 1},
		{"no datasource at all", panel("", spec.Query{Query: `up`}), nil, nil, nil, 1},
		{"the query datasource wins", panel("loki", spec.Query{Query: `up{job="j"}`, Datasource: "prom"}), []string{"prom"}, []string{"prometheus"}, []string{"job=j"}, 0},
		{"the panel datasource fills in", panel("prom", spec.Query{Query: `up{job="j"}`}), []string{"prom"}, []string{"prometheus"}, []string{"job=j"}, 0},
		{"expressions and dashboard sources carry no terms", panel("prom",
			spec.Query{Expression: &spec.Expression{}}, spec.Query{Source: &spec.DashboardSource{}}), nil, nil, nil, 0},
		{"a blank query is skipped", panel("prom", spec.Query{Query: "  "}), nil, nil, nil, 0},
		{"a hidden query still counts", panel("prom", spec.Query{Query: `up{job="hidden"}`, Hide: true}), []string{"prom"}, []string{"prometheus"}, []string{"job=hidden"}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := queryterms.OfPanel(c.panel, vars, typeOf)
			if !slices.Equal(got.DatasourceUIDs, empty(c.uids)) || !slices.Equal(got.DatasourceTypes, empty(c.types)) ||
				!slices.Equal(got.Selectors, empty(c.selector)) || got.Unparsed != c.unparsed {
				t.Fatalf("got uids %v types %v selectors %v unparsed %d\nwant uids %v types %v selectors %v unparsed %d",
					got.DatasourceUIDs, got.DatasourceTypes, got.Selectors, got.Unparsed, c.uids, c.types, c.selector, c.unparsed)
			}
		})
	}
}

func TestAQueryThatCannotBeExpandedIsUnparsed(t *testing.T) {
	for uid := range registry {
		if got := termsOf(uid, "up ${x"); got.Unparsed != 1 || got.DataPanels != 1 || len(got.Metrics)+len(got.Selectors)+len(got.Services)+len(got.Tables) != 0 {
			t.Errorf("%s: %+v", uid, got)
		}
	}
}

func TestADatasourceTypeWithoutAnExtractorIsUnparsed(t *testing.T) {
	mystery := func(string) (spec.DatasourceType, bool) { return "mystery", true }
	got := queryterms.OfPanel(timeseries("x", "up"), nil, mystery)
	if got.Unparsed != 1 || !slices.Equal(got.DatasourceTypes, []string{"mystery"}) {
		t.Fatalf("got %+v", got)
	}
}

func TestAnUnresolvableTypeCountsEveryQuery(t *testing.T) {
	got := queryterms.OfPanel(timeseries("prom", "up", "down"), nil, nil)
	if got.Unparsed != 2 || !slices.Equal(got.DatasourceUIDs, []string{"prom"}) || len(got.Metrics) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestOnlyDataPanelsWithQueriesCount(t *testing.T) {
	text := "note"
	d := &spec.Dashboard{Panels: []spec.Panel{
		{ID: "row", Type: spec.Row, Panels: []spec.Panel{
			timeseries("prom", `up{job="a"}`),
			{ID: "empty", Type: spec.Timeseries, Datasource: "prom"},
			{ID: "text", Type: spec.Text, Content: &text},
		}},
		{ID: "placeholder", Type: spec.Placeholder, Datasource: "prom", Queries: []spec.Query{{Query: `down`}}},
		timeseries("prom", `left`),
	}}
	got := queryterms.Of(d, typeOf)
	if got.DataPanels != 2 || !slices.Equal(got.Metrics, []string{"left", "up"}) {
		t.Fatalf("got %+v", got)
	}
}

func TestOfPanelsReadsAllItsPanelsTogether(t *testing.T) {
	var panels []spec.Panel
	for _, m := range []string{"app_a", "app_b", "app_c", "app_d", "app_e"} {
		panels = append(panels, timeseries("prom", m))
	}
	got := queryterms.OfPanels(panels, nil, typeOf)
	if !slices.Equal(got.MetricPrefixes, []string{"app"}) || got.DataPanels != 5 {
		t.Fatalf("got %+v", got)
	}
	if one := queryterms.OfPanel(panels[0], nil, typeOf); len(one.MetricPrefixes) != 0 || one.DataPanels != 1 {
		t.Fatalf("one panel: %+v", one)
	}
}

func TestMetricPrefixesNeedFiveMetrics(t *testing.T) {
	cases := []struct {
		metrics []string
		want    []string
	}{
		{[]string{"node_a", "node_b", "node_c", "node_d"}, nil},
		{[]string{"node_a", "node_b", "node_c", "node_d", "node_e"}, []string{"node"}},
		{[]string{"node_a_bucket", "node_a_sum", "node_a_count", "node_b", "node_c", "node_d"}, nil},
		{[]string{"a_1", "a_2", "a_3", "a_4", "a_5", "b_1", "b_2", "b_3", "b_4", "b_5", "plain", "c"}, []string{"a", "b"}},
		{[]string{"_a", "_b", "_c", "_d", "_e"}, nil},
	}
	for _, c := range cases {
		got := termsOf("prom", c.metrics...)
		if !slices.Equal(got.MetricPrefixes, empty(c.want)) {
			t.Errorf("%v: prefixes %v, want %v", c.metrics, got.MetricPrefixes, c.want)
		}
	}
}

func TestCapsCutAndMarkTruncated(t *testing.T) {
	cases := []struct {
		name  string
		query func(i int) string
		count int
		ds    string
		list  func(queryterms.Terms) []string
		limit int
	}{
		{"metrics", func(i int) string { return fmt.Sprintf("m%04d", i) }, 1100, "prom", func(t queryterms.Terms) []string { return t.Metrics }, 1000},
		{"selectors", func(i int) string { return fmt.Sprintf(`up{k="v%04d"}`, i) }, 600, "prom", func(t queryterms.Terms) []string { return t.Selectors }, 500},
		{"services", func(i int) string { return fmt.Sprintf(`up{job="s%04d"}`, i) }, 120, "prom", func(t queryterms.Terms) []string { return t.Services }, 100},
		{"tables", func(i int) string { return fmt.Sprintf("SELECT 1 FROM t%04d", i) }, 60, "ch", func(t queryterms.Terms) []string { return t.Tables }, 50},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var queries []string
			for i := range c.count {
				queries = append(queries, c.query(i))
			}
			got := termsOf(c.ds, queries...)
			list := c.list(got)
			if len(list) != c.limit || !got.Truncated {
				t.Fatalf("%d kept, truncated %v", len(list), got.Truncated)
			}
			if !slices.IsSorted(list) {
				t.Fatal("a cap must keep the first names in order")
			}
		})
	}
	if got := termsOf("prom", "m1", "m2"); got.Truncated {
		t.Fatal("nothing was cut")
	}
}

func TestTermsAreSortedAndNeverNil(t *testing.T) {
	got := queryterms.Of(&spec.Dashboard{}, typeOf)
	for name, list := range map[string][]string{"uids": got.DatasourceUIDs, "types": got.DatasourceTypes, "metrics": got.Metrics,
		"prefixes": got.MetricPrefixes, "selectors": got.Selectors, "services": got.Services, "tables": got.Tables} {
		if list == nil || len(list) != 0 {
			t.Errorf("%s = %#v, want an empty non-nil list", name, list)
		}
	}
	got = termsOf("prom", "zeta", "alpha{b=\"2\", a=\"1\"}", "mid")
	if !slices.IsSorted(got.Metrics) || !slices.IsSorted(got.Selectors) {
		t.Fatalf("not sorted: %+v", got)
	}
}

func TestExtractionIsDeterministic(t *testing.T) {
	d := load(t, "testdata/clickhouse-red.json")
	first := queryterms.Of(d, typeOf)
	for range 5 {
		if got := queryterms.Of(d, typeOf); !reflect.DeepEqual(first, got) {
			t.Fatalf("differs between runs:\n%+v\n%+v", first, got)
		}
	}
}
