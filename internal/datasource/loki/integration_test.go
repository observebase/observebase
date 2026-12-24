package loki_test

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
	"github.com/observebase/observebase/internal/datasource/loki"
	"github.com/observebase/observebase/internal/tctest"
)

const (
	lokiImage  = "grafana/loki:3.7.9@sha256:0db216b630ae1f348a1584c67f3cead8b4c1fc839169a39501db664744158e28"
	lokiTenant = "shop"
)

func startLoki(t *testing.T) string {
	t.Helper()
	ctx := t.Context()
	c, err := tctest.Retry(ctx, func() (testcontainers.Container, error) {
		return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			Started: true,
			ContainerRequest: testcontainers.ContainerRequest{
				Image:        lokiImage,
				Cmd:          []string{"-config.file=/etc/loki/loki.yaml"},
				ExposedPorts: []string{"3100/tcp"},
				Files:        []testcontainers.ContainerFile{{HostFilePath: "testdata/loki.yaml", ContainerFilePath: "/etc/loki/loki.yaml", FileMode: 0o644}},
				WaitingFor:   wait.ForHTTP("/ready").WithPort("3100/tcp").WithStartupTimeout(3 * time.Minute),
			},
		})
	})
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatal(err)
	}
	url, err := c.PortEndpoint(ctx, "3100/tcp", "http")
	if err != nil {
		t.Fatal(err)
	}
	return url
}

func pushedStream(labels string, start time.Time, lines ...string) string {
	values := make([]string, len(lines))
	for i, line := range lines {
		values[i] = `["` + strconv.FormatInt(start.Add(time.Duration(i)*time.Second).UnixNano(), 10) + `",` + strconv.Quote(line) + `]`
	}
	return `{"stream":` + labels + `,"values":[` + strings.Join(values, ",") + `]}`
}

func seedLoki(t *testing.T, base string, start time.Time) {
	t.Helper()
	body := `{"streams":[` +
		pushedStream(`{"service_name":"checkout","level":"error"}`, start, "payment declined", "payment declined") + `,` +
		pushedStream(`{"service_name":"cart","level":"info"}`, start, "item added", "item added", "item removed") +
		`]}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/loki/api/v1/push", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Scope-OrgID", lokiTenant)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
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

func TestTheAdapterReadsSeededLinesFromARealLoki(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a Loki container")
	}
	base := startLoki(t)
	start := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	seedLoki(t, base, start)
	d, err := loki.New(loki.Options{URL: base, TenantID: lokiTenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := t.Context()
	window := datasource.TimeRange{From: start.Add(-5 * time.Minute), To: time.Now().Add(time.Minute)}
	if err := d.CheckHealth(ctx); err != nil {
		t.Fatal(err)
	}

	var frames []datasource.Frame
	eventually(t, "the seeded lines", func() bool {
		frames, err = d.QueryRange(ctx, datasource.Query{Text: `{service_name=~".+"}`}, window, time.Minute)
		return err == nil && datasource.FrameRows(frames) == 5
	})
	frames, err = d.QueryRange(ctx, datasource.Query{Text: `{service_name="checkout"} |= "declined"`}, window, time.Minute)
	if err != nil || datasource.FrameRows(frames) != 2 {
		t.Errorf("filtered = %+v, %v", frames, err)
	}
	frames, err = d.QueryInstant(ctx, datasource.Query{Text: `sum by (service_name) (count_over_time({service_name=~".+"}[10m]))`}, window)
	if err != nil || len(frames) != 2 || frames[0].Labels["service_name"] != "cart" || column(t, frames[0], "Value")[0] != 3.0 {
		t.Errorf("counts = %+v, %v", frames, err)
	}
	if _, err := d.QueryInstant(ctx, datasource.Query{Text: `sum(count_over_time({service_name="cart"}[`}, window); !hasPrefix(err, "invalid query: ") {
		t.Errorf("a parse error = %v", err)
	}

	services, err := d.Services(ctx, datasource.ServiceRequest{Range: window, Limit: 10})
	if err != nil || services.Field != "service_name" || !slices.Equal(services.Values, []string{"cart", "checkout"}) {
		t.Errorf("services = %+v, %v", services, err)
	}
	cat, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabels, Range: window})
	if err != nil || !slices.Contains(cat.Labels, "level") || !slices.Contains(cat.Labels, "service_name") {
		t.Errorf("labels = %+v, %v", cat, err)
	}
	values, err := d.VariableValues(ctx, datasource.Query{Text: `label_values({service_name="cart"}, level)`}, window)
	if err != nil || !slices.Equal(values, []string{"info"}) {
		t.Errorf("variable values = %v, %v", values, err)
	}
	hist, err := d.LogVolume(ctx, datasource.VolumeRequest{Query: datasource.Query{Text: `{service_name=~".+"}`}, Range: window, Step: time.Minute})
	if err != nil || hist.Volume().Total != 5 {
		t.Errorf("volume = %+v, %v", hist, err)
	}
	facets, err := d.LogFacets(ctx, datasource.FacetRequest{Query: datasource.Query{Text: `{service_name=~".+"}`}, Range: window, Limit: 10, Sample: 10})
	if err != nil || len(facets.Fields) < 2 || facets.Fields[0].Name != "level" || len(facets.Fields[0].Values) != 2 || facets.LinesSampled != 5 {
		t.Errorf("facets = %+v, %v", facets, err)
	}

	other, err := loki.New(loki.Options{URL: base, TenantID: "elsewhere"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	frames, err = other.QueryRange(ctx, datasource.Query{Text: `{service_name=~".+"}`}, window, time.Minute)
	if err != nil || datasource.FrameRows(frames) != 0 {
		t.Errorf("another tenant = %+v, %v", frames, err)
	}
}
