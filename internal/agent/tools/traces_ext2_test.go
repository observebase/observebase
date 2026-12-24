package tools_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/jaeger"
	"github.com/observebase/observebase/internal/datasource/tempo"
	"github.com/observebase/observebase/internal/tctest"
)

const (
	tempoImage  = "grafana/tempo:3.1.1@sha256:64e2fbd56d9c2b3412a4b430a58ea59e91a670b1e75f920a0c702213ad145044"
	jaegerImage = "quay.io/jaegertracing/jaeger:2.21.0@sha256:3d0ac795ff98aa04d1be04311d2dac6c25b4bfc8322dc02e53bc5b170c5018c3"

	failedTrace = "5b8efff798038103d269b633813fc60c"
	slowTrace   = "6c9f0008a9149214e37ac744924ad71d"
	fastTrace   = "7d0a1119ba25a325f48bd855a35be82e"
	homeTrace   = "8e1b222acb36b436a59cea66b46cf93f"
)

type spanSeed struct {
	trace, id, parent, service, name string
	at, length                       time.Duration
	kind, status, http               int
	message                          string
}

func seededSpans() []spanSeed {
	return []spanSeed{
		{failedTrace, "1111111111111111", "", "checkout", "POST /checkout", 0, 80 * time.Millisecond, 2, 0, 500, ""},
		{failedTrace, "2222222222222222", "1111111111111111", "payments", "charge", 10 * time.Millisecond, 30 * time.Millisecond, 2, 2, 0, "card declined"},
		{slowTrace, "3333333333333333", "", "checkout", "POST /checkout", time.Second, 400 * time.Millisecond, 2, 0, 200, ""},
		{slowTrace, "4444444444444444", "3333333333333333", "payments", "charge", time.Second + 10*time.Millisecond, 350 * time.Millisecond, 2, 0, 0, ""},
		{fastTrace, "5555555555555555", "", "checkout", "POST /checkout", 2 * time.Second, 90 * time.Millisecond, 2, 0, 200, ""},
		{homeTrace, "6666666666666666", "", "frontend", "GET /", 3 * time.Second, 5 * time.Millisecond, 2, 0, 200, ""},
	}
}

func otlpBody(start time.Time) string {
	byService := map[string][]string{}
	var order []string
	for _, s := range seededSpans() {
		begin := start.Add(s.at)
		attrs := `[{"key":"http.route","value":{"stringValue":"` + s.name + `"}}`
		if s.http != 0 {
			attrs += `,{"key":"http.response.status_code","value":{"intValue":"` + strconv.Itoa(s.http) + `"}}`
		}
		attrs += `]`
		links := ""
		if s.id == "4444444444444444" {
			links = `,"links":[{"traceId":"` + failedTrace + `","spanId":"1111111111111111"}]`
		}
		span := `{"traceId":"` + s.trace + `","spanId":"` + s.id + `","parentSpanId":"` + s.parent + `","name":"` + s.name + `","kind":` + strconv.Itoa(s.kind) +
			`,"startTimeUnixNano":"` + strconv.FormatInt(begin.UnixNano(), 10) + `","endTimeUnixNano":"` + strconv.FormatInt(begin.Add(s.length).UnixNano(), 10) +
			`","attributes":` + attrs + links + `,"status":{"code":` + strconv.Itoa(s.status) + `,"message":"` + s.message + `"}}`
		if _, ok := byService[s.service]; !ok {
			order = append(order, s.service)
		}
		byService[s.service] = append(byService[s.service], span)
	}
	resources := make([]string, len(order))
	for i, service := range order {
		resources[i] = `{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"` + service + `"}}]},"scopeSpans":[{"scope":{"name":"seed"},"spans":[` + strings.Join(byService[service], ",") + `]}]}`
	}
	return `{"resourceSpans":[` + strings.Join(resources, ",") + `]}`
}

func pushOTLP(ctx context.Context, otlp string, start time.Time) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, otlp+"/v1/traces", strings.NewReader(otlpBody(start)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("seeding answered %d", resp.StatusCode)
	}
	return nil
}

type traceStore struct {
	once  sync.Once
	query string
	err   error
}

func (s *traceStore) start(t *testing.T, req testcontainers.ContainerRequest, queryPort string, ready func(ctx context.Context, query string) bool) string {
	t.Helper()
	if testing.Short() {
		t.Skip("needs Docker")
	}
	s.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		c, err := tctest.Retry(ctx, func() (testcontainers.Container, error) {
			return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: req, Started: true})
		})
		if err != nil {
			s.err = err
			return
		}
		otlp, err := c.PortEndpoint(ctx, "4318/tcp", "http")
		if err != nil {
			s.err = err
			return
		}
		if s.query, s.err = c.PortEndpoint(ctx, nat(queryPort), "http"); s.err != nil {
			return
		}
		start := time.Now().Add(-5 * time.Minute).Truncate(time.Millisecond)
		pushed := errors.New("not pushed yet")
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			if pushed != nil {
				pushed = pushOTLP(ctx, otlp, start)
			}
			if pushed == nil && ready(ctx, s.query) {
				return
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				s.err = fmt.Errorf("the seeded traces never appeared: %w", errors.Join(pushed, ctx.Err()))
				return
			}
		}
	})
	if s.err != nil {
		t.Fatal("start trace store:", s.err)
	}
	return s.query
}

func nat(port string) string { return port + "/tcp" }

var jaegerStore traceStore

func recentWindow() datasource.TimeRange {
	return datasource.TimeRange{From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Minute)}
}

func tempoSource(t *testing.T) datasource.Instance {
	t.Helper()
	var store traceStore
	query := store.start(t, testcontainers.ContainerRequest{
		Image:        tempoImage,
		Cmd:          []string{"-config.file=/etc/tempo/tempo.yaml"},
		ExposedPorts: []string{"3200/tcp", "4318/tcp"},
		Files:        []testcontainers.ContainerFile{{HostFilePath: "../../datasource/tempo/testdata/tempo.yaml", ContainerFilePath: "/etc/tempo/tempo.yaml", FileMode: 0o644}},
		WaitingFor:   wait.ForHTTP("/ready").WithPort("3200/tcp").WithStartupTimeout(3 * time.Minute),
	}, "3200", func(ctx context.Context, query string) bool {
		d, err := tempo.New(tempo.Options{URL: query})
		if err != nil {
			return false
		}
		defer func() { _ = d.Close() }()
		list, err := d.ListTraces(ctx, datasource.TraceListRequest{Range: recentWindow()})
		if err != nil || len(list.Traces) != 4 {
			return false
		}
		failing, err := d.ListTraces(ctx, datasource.TraceListRequest{Range: recentWindow(), Errors: true})
		if err != nil || len(failing.Traces) != 1 {
			return false
		}
		services, err := d.Services(ctx, datasource.ServiceRequest{Range: recentWindow(), Limit: 10})
		return err == nil && len(services.Values) == 3
	})
	d, err := tempo.New(tempo.Options{URL: query})
	if err != nil {
		t.Fatal(err)
	}
	return datasource.Instance{UID: "tempo", Name: "Tempo", Datasource: d}
}

func jaegerSource(t *testing.T) datasource.Instance {
	t.Helper()
	query := jaegerStore.start(t, testcontainers.ContainerRequest{
		Image:        jaegerImage,
		ExposedPorts: []string{"16686/tcp", "4318/tcp"},
		WaitingFor:   wait.ForHTTP("/api/v3/services").WithPort("16686/tcp").WithStartupTimeout(2 * time.Minute),
	}, "16686", func(ctx context.Context, query string) bool {
		d, err := jaeger.New(jaeger.Options{URL: query})
		if err != nil {
			return false
		}
		defer func() { _ = d.Close() }()
		services, err := d.Services(ctx, datasource.ServiceRequest{Limit: 10})
		return err == nil && len(services.Values) == 3
	})
	d, err := jaeger.New(jaeger.Options{URL: query})
	if err != nil {
		t.Fatal(err)
	}
	return datasource.Instance{UID: "jaeger", Name: "Jaeger", Datasource: d}
}

func (w *world) seedTempoLast(t *testing.T) {
	t.Helper()
	if err := w.sources.AddWorkspaceFile(t.Context(), tempoSource(t)); err != nil {
		t.Fatal(err)
	}
}

func TestTheTraceToolsReadSeededTracesFromTempo(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	w.seedTempoLast(t)

	failed := w.ok(w.viewer, "get_trace", map[string]any{"datasource": "tempo", "trace_id": failedTrace})
	if failed.Step != "Read trace 5b8efff7 on tempo: 2 spans, 2 services, 1 error" {
		t.Errorf("step = %q", failed.Step)
	}
	wantIn(t, failed,
		`"services":[{"name":"checkout","spans":1,"errors":0},{"name":"payments","spans":1,"errors":1}],"duration_ms":80`,
		`"errors":[{"span_id":"2222222222222222","parent_span_id":"1111111111111111","name":"charge","service":"payments","depth":1,"origin":true,"status_message":"card declined"}]`,
		`"relays":[{"service":"checkout","name":"POST /checkout","http_status":500}]`,
		`{"span_id":"1111111111111111","name":"POST /checkout","service":"checkout","duration_ms":80,"self_time_ms":50,"depth":0,"http_status":500}`)
	wantIn(t, w.ok(w.viewer, "get_trace", map[string]any{"datasource": "tempo", "trace_id": slowTrace, "from": "now-1h"}), `"links":1,"linked_traces":["`+failedTrace+`"]`)
	wantCode(t, w.call(w.viewer, "get_trace", map[string]any{"datasource": "tempo", "trace_id": "00000000000000000000000000000abc"}), "not_found")

	stats := w.ok(w.viewer, "trace_stats", map[string]any{"datasource": "tempo", "query": "{}", "group_by": "resource.service.name"})
	wantIn(t, stats, `"step_ms":60000`, `"window":{"p50_ms":90,"p95_ms":400,"p99_ms":400}`, `"group_by":"resource.service.name"`,
		`{"value":"payments","spans":2,"errors":1,"p50_ms":350,"p95_ms":350,"p99_ms":350`, "Per-bucket quantiles are interpolated from Tempo's log-scale duration buckets")
	if !strings.HasSuffix(stats.Step, "p95 400.0 ms") {
		t.Errorf("stats step = %q", stats.Step)
	}

	slow := w.ok(w.viewer, "trace_slow_path", map[string]any{"datasource": "tempo", "service": "checkout"})
	wantIn(t, slow, `"threshold":"twice the route p50","listed_traces":3,"complete":true,"sample":false`,
		`"route":"POST /checkout","threshold_ms":180,"p50_ms":90,"slow_traces":1,"examined":1`,
		`{"service":"payments","operation":"charge","self_time_ms":350,"share":0.875,"traces":1}`,
		`"example":{"trace_id":"`+slowTrace+`","duration_ms":400}`, "Tempo lists trace durations in whole milliseconds")
	given := w.ok(w.viewer, "trace_slow_path", map[string]any{"datasource": "tempo", "threshold_ms": 85})
	wantIn(t, given, `"listed_traces":2`, `"threshold_ms":85`)

	origins := w.ok(w.viewer, "trace_error_origins", map[string]any{"datasource": "tempo", "by_route": true})
	if origins.Step != "Find error origins on tempo: 1 trace examined of 1 failing, 1 origin" {
		t.Errorf("origins step = %q", origins.Step)
	}
	wantIn(t, origins, `"routes":[{"route":"POST /checkout","failing_traces":1,"examined":1}]`,
		`"groups":[{"route":"POST /checkout","service":"payments","operation":"charge","status_message":"card declined","traces":1,"share":1,"example_trace_id":"`+failedTrace+`"}]`,
		"The figures cover all 1 failing traces in the window.")

	compared := w.ok(w.viewer, "compare_traces", map[string]any{"datasource": "tempo", "selected": []string{failedTrace}, "baseline": []string{slowTrace, fastTrace}, "limit": 2})
	wantIn(t, compared, `"selected":{"requested":1,"read":1},"baseline":{"requested":2,"read":2}`, `"truncated":true`,
		`{"attribute":"span.http.response.status_code","value":"500","selected_share":1,"baseline_share":0,"selected_count":1,"baseline_count":0}`)

	search := w.ok(w.viewer, "query_instant", map[string]any{"datasource": "tempo", "query": `{ resource.service.name = "checkout" }`})
	wantIn(t, search, `"total_rows":3`, "Duration is rounded to whole milliseconds by Tempo search")
	wantIn(t, w.ok(w.viewer, "get_schema", map[string]any{"datasource": "tempo"}),
		`"columns":["service","span_name"],"rows":[["checkout","POST /checkout"],["frontend","GET /"],["payments","charge"]]`, `"span.http.route"`)
	wantIn(t, w.ok(w.viewer, "list_label_values", map[string]any{"datasource": "tempo", "label": "resource.service.name"}), `"values":["checkout","frontend","payments"]`)
	wantIn(t, w.ok(w.viewer, "list_services", map[string]any{"datasource": "tempo"}),
		`{"datasource":"tempo","type":"tempo","signal":"traces","field":"resource.service.name","services":["checkout","frontend","payments"]}`)

	for _, tc := range []struct {
		tool  string
		input map[string]any
		code  string
		text  string
	}{
		{"get_trace", map[string]any{"datasource": "tempo", "trace_id": "xyz"}, "invalid_request", "16 or 32 hex characters"},
		{"get_trace", map[string]any{"datasource": "prom", "trace_id": failedTrace}, "invalid_request", "get_trace reads Tempo, Jaeger and ClickHouse"},
		{"get_trace", map[string]any{"datasource": "tempo", "trace_id": failedTrace, "from": "yesterday"}, "invalid_request", "from"},
		{"get_trace", map[string]any{"trace_id": failedTrace}, "invalid_request", "datasource is required"},
		{"trace_stats", map[string]any{"datasource": "tempo"}, "invalid_request", "query is required"},
		{"trace_stats", map[string]any{"datasource": "tempo", "query": strings.Repeat("x", 70000)}, "invalid_request", "query must be at most"},
		{"trace_stats", map[string]any{"datasource": "prom", "query": "{}"}, "invalid_request", "trace_stats reads Tempo and ClickHouse"},
		{"trace_stats", map[string]any{"datasource": "tempo", "query": "{}", "buckets": 61}, "invalid_request", "buckets must be between 1 and 60"},
		{"trace_stats", map[string]any{"datasource": "tempo", "query": "{}", "from": "soon"}, "invalid_request", "from"},
		{"trace_stats", map[string]any{"datasource": "tempo", "query": "status = error"}, "query_invalid", ""},
		{"trace_slow_path", map[string]any{"datasource": "tempo", "threshold_ms": -1}, "invalid_request", "threshold_ms must be above 0"},
		{"trace_slow_path", map[string]any{"datasource": "prom"}, "invalid_request", "trace_slow_path reads Tempo"},
		{"trace_slow_path", map[string]any{"datasource": "tempo", "to": "later"}, "invalid_request", "to"},
		{"trace_error_origins", map[string]any{"datasource": "prom"}, "invalid_request", "trace_error_origins reads Tempo"},
		{"trace_error_origins", map[string]any{"datasource": "nope"}, "unknown_datasource", ""},
		{"trace_error_origins", map[string]any{"datasource": "tempo", "from": "whenever"}, "invalid_request", "from"},
		{"compare_traces", map[string]any{"datasource": "prom", "selected": []string{failedTrace}, "baseline": []string{slowTrace}}, "invalid_request", "compare_traces reads Tempo"},
		{"get_schema", map[string]any{"datasource": "tempo", "table": "spans"}, "invalid_request", "tempo has no tables"},
		{"sample_rows", map[string]any{"datasource": "tempo"}, "invalid_request", "table is required"},
		{"logs_for_trace", map[string]any{"datasource": "tempo", "trace_id": failedTrace}, "invalid_request", "logs_for_trace reads Loki"},
		{"logs_for_trace", map[string]any{"datasource": "tempo", "trace_id": "nothex"}, "invalid_request", "trace_id must be"},
		{"logs_for_trace", map[string]any{"datasource": "tempo", "trace_id": failedTrace, "span_id": "abc"}, "invalid_request", "span_id must be 16 hex characters"},
		{"logs_for_trace", map[string]any{"datasource": "tempo", "trace_id": failedTrace, "service": strings.Repeat("s", 300)}, "invalid_request", "service must be at most"},
		{"logs_for_trace", map[string]any{"datasource": "tempo", "trace_id": failedTrace, "limit": 0}, "invalid_request", "limit must be between"},
		{"logs_for_trace", map[string]any{"datasource": "nope", "trace_id": failedTrace}, "unknown_datasource", ""},
	} {
		t.Run(tc.tool+" "+tc.code+" "+tc.text, func(t *testing.T) {
			o := w.call(w.viewer, tc.tool, tc.input)
			wantCode(t, o, tc.code)
			wantIn(t, o, tc.text)
		})
	}
}

func TestTheTraceToolsReadSeededTracesFromJaeger(t *testing.T) {
	t.Parallel()
	w := newWorld(t, []datasource.Instance{jaegerSource(t)})

	wantIn(t, w.ok(w.viewer, "get_trace", map[string]any{"datasource": "jaeger", "trace_id": failedTrace}),
		`"origin":true,"status_message":"card declined"`, `"relays":[{"service":"checkout","name":"POST /checkout","http_status":500}]`)
	wantIn(t, w.ok(w.viewer, "trace_slow_path", map[string]any{"datasource": "jaeger", "service": "checkout"}),
		`"route":"POST /checkout","threshold_ms":180,"p50_ms":90,"slow_traces":1`, `"example":{"trace_id":"`+slowTrace+`","duration_ms":400}`)
	wantIn(t, w.ok(w.viewer, "trace_error_origins", map[string]any{"datasource": "jaeger", "service": "payments"}),
		`"service":"payments","operation":"charge","status_message":"card declined","traces":1,"share":1`)
	wantIn(t, w.ok(w.viewer, "get_schema", map[string]any{"datasource": "jaeger"}), `["payments","charge"]`, `"attributes":["operation","service"]`)
	wantIn(t, w.ok(w.viewer, "query_instant", map[string]any{"datasource": "jaeger", "query": "service=checkout"}), `"total_rows":3`)

	wantCode(t, w.call(w.viewer, "trace_error_origins", map[string]any{"datasource": "jaeger"}), "query_invalid")
	wantIn(t, w.call(w.viewer, "trace_stats", map[string]any{"datasource": "jaeger", "query": ""}), "trace_stats reads Tempo and ClickHouse")
	wantIn(t, w.call(w.viewer, "compare_traces", map[string]any{"datasource": "jaeger", "selected": []string{failedTrace}, "baseline": []string{slowTrace}}), "compare_traces reads Tempo")
}
