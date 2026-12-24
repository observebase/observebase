package tempo_test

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
	"github.com/observebase/observebase/internal/datasource/tempo"
	"github.com/observebase/observebase/internal/tctest"
)

const tempoImage = "grafana/tempo:3.1.1@sha256:64e2fbd56d9c2b3412a4b430a58ea59e91a670b1e75f920a0c702213ad145044"

const (
	seededTrace = "5b8efff798038103d269b633813fc60c"
	otherTrace  = "6c9f0008a9149214e37ac744924ad71d"
)

func startTempo(t *testing.T) (query, otlp string) {
	t.Helper()
	ctx := t.Context()
	c, err := tctest.Retry(ctx, func() (testcontainers.Container, error) {
		return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			Started: true,
			ContainerRequest: testcontainers.ContainerRequest{
				Image:        tempoImage,
				Cmd:          []string{"-config.file=/etc/tempo/tempo.yaml"},
				ExposedPorts: []string{"3200/tcp", "4318/tcp"},
				Files:        []testcontainers.ContainerFile{{HostFilePath: "testdata/tempo.yaml", ContainerFilePath: "/etc/tempo/tempo.yaml", FileMode: 0o644}},
				WaitingFor:   wait.ForHTTP("/ready").WithPort("3200/tcp").WithStartupTimeout(3 * time.Minute),
			},
		})
	})
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatal(err)
	}
	if query, err = c.PortEndpoint(ctx, "3200/tcp", "http"); err != nil {
		t.Fatal(err)
	}
	if otlp, err = c.PortEndpoint(ctx, "4318/tcp", "http"); err != nil {
		t.Fatal(err)
	}
	return query, otlp
}

func seededSpan(trace, id, parent, name string, start time.Time, length time.Duration, status int) string {
	return `{"traceId":"` + trace + `","spanId":"` + id + `","parentSpanId":"` + parent + `","name":"` + name + `","kind":2,` +
		`"startTimeUnixNano":"` + strconv.FormatInt(start.UnixNano(), 10) + `","endTimeUnixNano":"` + strconv.FormatInt(start.Add(length).UnixNano(), 10) + `",` +
		`"attributes":[{"key":"http.method","value":{"stringValue":"POST"}}],"status":{"code":` + strconv.Itoa(status) + `}}`
}

func seededResource(service string, spans ...string) string {
	return `{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"` + service + `"}}]},"scopeSpans":[{"scope":{"name":"seed"},"spans":[` + strings.Join(spans, ",") + `]}]}`
}

func seedTempo(t *testing.T, otlp string, start time.Time) {
	t.Helper()
	body := `{"resourceSpans":[` +
		seededResource("checkout", seededSpan(seededTrace, "1111111111111111", "", "POST /checkout", start, 80*time.Millisecond, 0)) + `,` +
		seededResource("payments", seededSpan(seededTrace, "2222222222222222", "1111111111111111", "charge", start.Add(10*time.Millisecond), 30*time.Millisecond, 2)) + `,` +
		seededResource("frontend", seededSpan(otherTrace, "3333333333333333", "", "GET /", start.Add(time.Second), 5*time.Millisecond, 0)) +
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
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(time.Minute)
	for !cond() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestTheAdapterReadsSeededTracesFromARealTempo(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a Tempo container")
	}
	query, otlp := startTempo(t)
	start := time.Now().UTC().Add(-30 * time.Second).Truncate(time.Millisecond)
	seedTempo(t, otlp, start)
	d, err := tempo.New(tempo.Options{URL: query})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := t.Context()
	window := datasource.TimeRange{From: start.Add(-time.Minute), To: time.Now().Add(time.Minute)}
	if err := d.CheckHealth(ctx); err != nil {
		t.Fatal(err)
	}

	eventually(t, "the seeded traces", func() bool {
		list, err := d.ListTraces(ctx, datasource.TraceListRequest{Range: window})
		return err == nil && len(list.Traces) == 2
	})
	frames, err := d.QueryInstant(ctx, datasource.Query{Text: `{ resource.service.name = "checkout" }`}, window)
	if err != nil || len(frames) != 1 {
		t.Fatalf("search = %+v, %v", frames, err)
	}
	if ids := column(t, frames[0], "TraceId"); !slices.Equal(ids, []any{seededTrace}) {
		t.Errorf("trace ids = %v", ids)
	}
	if names := column(t, frames[0], "SpanName"); !slices.Equal(names, []any{"POST /checkout"}) {
		t.Errorf("root = %v", names)
	}
	list, err := d.ListTraces(ctx, datasource.TraceListRequest{Filter: datasource.TraceFilter{Service: "payments"}, Errors: true, Range: window})
	if err != nil || len(list.Traces) != 1 || list.Traces[0].ID != seededTrace || list.Traces[0].RootService != "checkout" {
		t.Errorf("errors = %+v, %v", list, err)
	}

	frames, err = d.QueryInstant(ctx, datasource.Query{Text: seededTrace}, window)
	if err != nil || len(frames) != 1 {
		t.Fatalf("trace = %+v, %v", frames, err)
	}
	if names := column(t, frames[0], "SpanName"); !slices.Equal(names, []any{"POST /checkout", "charge"}) {
		t.Errorf("spans = %v", names)
	}
	if frames, err := d.QueryInstant(ctx, datasource.Query{Text: "00000000000000000000000000000abc"}, window); err != nil || len(frames) != 0 {
		t.Errorf("a missing trace = %+v, %v", frames, err)
	}
	if _, err := d.QueryInstant(ctx, datasource.Query{Text: "{ .a = }"}, window); !strings.HasPrefix(errText(err), "invalid query: Invalid TraceQL at line 1") {
		t.Errorf("a parse error = %v", err)
	}

	sets, err := d.TraceAttributes(ctx, datasource.TraceAttributesRequest{IDs: []string{seededTrace}, Range: window})
	if err != nil || len(sets) != 1 || !slices.Contains(sets[0].Attributes, datasource.TraceAttribute{Key: "span.http.method", Value: "POST"}) {
		t.Errorf("attributes = %+v, %v", sets, err)
	}
	durations, err := d.TraceDurations(ctx, datasource.TraceDurationRequest{Query: "{}", GroupBy: "resource.service.name", Range: window})
	if err != nil || durations.Window.Spans != 3 || durations.Window.Errors != 1 || len(durations.Groups) != 3 {
		t.Errorf("durations = %+v, %v", durations, err)
	}

	eventually(t, "the seeded tags", func() bool {
		services, err := d.Services(ctx, datasource.ServiceRequest{Range: window, Limit: 10})
		return err == nil && slices.Equal(services.Values, []string{"checkout", "frontend", "payments"})
	})
	cat, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabels, Range: window})
	if err != nil || !slices.Contains(cat.Labels, "span.http.method") || !slices.Contains(cat.Labels, "resource.service.name") {
		t.Errorf("labels = %+v, %v", cat, err)
	}
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverTables, Range: window})
	if err != nil || cat.Sample == nil || !slices.Contains(column(t, *cat.Sample, "span_name"), any("charge")) {
		t.Errorf("tables = %+v, %v", cat, err)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
