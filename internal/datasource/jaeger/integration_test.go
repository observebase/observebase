package jaeger_test

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/jaeger"
	"github.com/observebase/observebase/internal/tctest"
)

const jaegerImage = "quay.io/jaegertracing/jaeger:2.21.0@sha256:3d0ac795ff98aa04d1be04311d2dac6c25b4bfc8322dc02e53bc5b170c5018c3"

const (
	seededTrace = "5b8efff798038103d269b633813fc60c"
	otherTrace  = "6c9f0008a9149214e37ac744924ad71d"
)

func refusesGet(status int) bool { return status == http.StatusMethodNotAllowed }

func startJaeger(t *testing.T) (query, otlp string) {
	t.Helper()
	ctx := t.Context()
	c, err := tctest.Retry(ctx, func() (testcontainers.Container, error) {
		return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			Started: true,
			ContainerRequest: testcontainers.ContainerRequest{
				Image:        jaegerImage,
				ExposedPorts: []string{"16686/tcp", "4318/tcp"},
				WaitingFor: wait.ForAll(
					wait.ForHTTP("/api/v3/services").WithPort("16686/tcp").WithStartupTimeout(2*time.Minute),
					wait.ForHTTP("/v1/traces").WithPort("4318/tcp").WithStatusCodeMatcher(refusesGet).WithStartupTimeout(2*time.Minute),
				),
			},
		})
	})
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatal(err)
	}
	if query, err = c.PortEndpoint(ctx, "16686/tcp", "http"); err != nil {
		t.Fatal(err)
	}
	if otlp, err = c.PortEndpoint(ctx, "4318/tcp", "http"); err != nil {
		t.Fatal(err)
	}
	return query, otlp
}

func nanos(at time.Time) string { return strconv.FormatInt(at.UnixNano(), 10) }

func otlpSpan(trace, id, parent, name string, start time.Time, length time.Duration, status int) string {
	return `{"traceId":"` + trace + `","spanId":"` + id + `","parentSpanId":"` + parent + `","name":"` + name + `","kind":2,` +
		`"startTimeUnixNano":"` + nanos(start) + `","endTimeUnixNano":"` + nanos(start.Add(length)) + `",` +
		`"attributes":[{"key":"http.method","value":{"stringValue":"POST"}}],"status":{"code":` + strconv.Itoa(status) + `}}`
}

func otlpResource(service string, spans ...string) string {
	return `{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"` + service + `"}}]},"scopeSpans":[{"scope":{"name":"seed"},"spans":[` + strings.Join(spans, ",") + `]}]}`
}

func seedJaeger(t *testing.T, otlp string, start time.Time) {
	t.Helper()
	body := `{"resourceSpans":[` +
		otlpResource("checkout", otlpSpan(seededTrace, "1111111111111111", "", "POST /checkout", start, 80*time.Millisecond, 0)) + `,` +
		otlpResource("payments", otlpSpan(seededTrace, "2222222222222222", "1111111111111111", "charge", start.Add(10*time.Millisecond), 30*time.Millisecond, 2)) + `,` +
		otlpResource("frontend", otlpSpan(otherTrace, "3333333333333333", "", "GET /", start.Add(time.Second), 5*time.Millisecond, 0)) +
		`]}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, otlp+"/v1/traces", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seeding answered %d", resp.StatusCode)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(30 * time.Second)
	for !cond() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestTheAdapterReadsSeededTracesFromARealJaeger(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a Jaeger container")
	}
	query, otlp := startJaeger(t)
	start := time.Now().UTC().Add(-30 * time.Second).Truncate(time.Millisecond)
	seedJaeger(t, otlp, start)
	d, err := jaeger.New(jaeger.Options{URL: query})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := t.Context()
	window := datasource.TimeRange{From: start.Add(-time.Minute), To: time.Now().Add(time.Minute)}

	eventually(t, "the seeded services", func() bool {
		list, err := d.Services(ctx, datasource.ServiceRequest{Limit: 10})
		return err == nil && len(list.Values) == 3
	})
	if err := d.CheckHealth(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := d.Services(ctx, datasource.ServiceRequest{Limit: 10})
	if err != nil || !slices.Equal(list.Values, []string{"checkout", "frontend", "payments"}) {
		t.Errorf("services = %+v, %v", list, err)
	}
	cat, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "operation", Metric: "service=payments"})
	if err != nil || !slices.Equal(cat.Values, []string{"charge"}) {
		t.Errorf("operations = %+v, %v", cat, err)
	}
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverTables})
	if err != nil || cat.Sample == nil || len(column(t, *cat.Sample, "span_name")) != 3 {
		t.Errorf("tables = %+v, %v", cat, err)
	}

	frames, err := d.QueryInstant(ctx, datasource.Query{Text: `service=checkout operation="POST /checkout" minDuration=50ms`}, window)
	if err != nil || len(frames) != 1 {
		t.Fatalf("search = %+v, %v", frames, err)
	}
	if ids := column(t, frames[0], "TraceId"); !slices.Equal(ids, []any{seededTrace}) {
		t.Errorf("trace ids = %v", ids)
	}
	if spans := column(t, frames[0], "Spans"); !slices.Equal(spans, []any{2.0}) {
		t.Errorf("spans = %v", spans)
	}
	frames, err = d.QueryInstant(ctx, datasource.Query{Text: "service=checkout maxDuration=1ms"}, window)
	if err != nil || len(frames) != 0 {
		t.Errorf("too fast = %+v, %v", frames, err)
	}

	frames, err = d.QueryInstant(ctx, datasource.Query{Text: seededTrace}, window)
	if err != nil || len(frames) != 1 {
		t.Fatalf("trace = %+v, %v", frames, err)
	}
	names := column(t, frames[0], "SpanName")
	if len(names) != 2 || !slices.Contains(names, any("charge")) || !slices.Contains(column(t, frames[0], "StatusCode"), any("Error")) {
		t.Errorf("trace = %v %v", names, column(t, frames[0], "StatusCode"))
	}
	if frames, err := d.QueryInstant(ctx, datasource.Query{Text: "00000000000000000000000000000abc"}, window); err != nil || len(frames) != 0 {
		t.Errorf("a missing trace = %+v, %v", frames, err)
	}

	traces, err := d.ListTraces(ctx, datasource.TraceListRequest{Filter: datasource.TraceFilter{Service: "frontend"}, Range: window})
	if err != nil || len(traces.Traces) != 1 || traces.Traces[0].ID != otherTrace || traces.Traces[0].Route != "GET /" || !traces.Complete {
		t.Errorf("list = %+v, %v", traces, err)
	}
	page, info, err := d.QueryPage(ctx, datasource.PageRequest{Query: datasource.Query{Text: "service=payments"}, Range: window, PageSize: 10})
	if err != nil || len(page) != 1 || info.HasNext || info.Total != 1 {
		t.Errorf("page = %+v, %+v, %v", page, info, err)
	}
	if _, err := d.Dependencies(ctx, window); err != nil {
		t.Errorf("dependencies = %v", err)
	}
}
