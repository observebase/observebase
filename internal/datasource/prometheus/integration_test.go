package prometheus_test

import (
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/prometheus"
	"github.com/observebase/observebase/internal/tctest"
)

const prometheusImage = "prom/prometheus:v3.15.0@sha256:efd719c99d83b060d9daefdcf00360461adf279f45ef5391f8d111892118753e"

func startPrometheus(t *testing.T) string {
	t.Helper()
	ctx := t.Context()
	c, err := tctest.Retry(ctx, func() (testcontainers.Container, error) {
		return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			Started: true,
			ContainerRequest: testcontainers.ContainerRequest{
				Image:        prometheusImage,
				ExposedPorts: []string{"9090/tcp"},
				Cmd:          []string{"--config.file=/etc/prometheus/prometheus.yml", "--storage.tsdb.path=/prometheus", "--web.enable-otlp-receiver"},
				WaitingFor:   wait.ForHTTP("/-/ready").WithPort("9090/tcp").WithStartupTimeout(2 * time.Minute),
			},
		})
	})
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := c.PortEndpoint(ctx, "9090/tcp", "http")
	if err != nil {
		t.Fatal(err)
	}
	return endpoint
}

func gaugePoint(queue string, at time.Time, value int) string {
	return `{"attributes":[{"key":"queue","value":{"stringValue":"` + queue + `"}}],"timeUnixNano":"` + strconv.FormatInt(at.UnixNano(), 10) + `","asDouble":` + strconv.Itoa(value) + `}`
}

func seedPrometheus(t *testing.T, endpoint string, now time.Time) {
	t.Helper()
	var points []string
	for i, at := range []time.Time{now.Add(-2 * time.Minute), now.Add(-time.Minute), now} {
		points = append(points, gaugePoint("emails", at, i+1), gaugePoint("orders", at, 10*(i+1)))
	}
	body := `{"resourceMetrics":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},"scopeMetrics":[{"scope":{"name":"seed"},"metrics":[{"name":"shop_queue_depth","description":"Items waiting.","gauge":{"dataPoints":[` + strings.Join(points, ",") + `]}}]}]}]}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint+"/api/v1/otlp/v1/metrics", strings.NewReader(body))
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

func TestTheAdapterReadsSeededSamplesFromARealPrometheus(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a Prometheus container")
	}
	endpoint := startPrometheus(t)
	now := time.Now().UTC().Truncate(time.Second)
	seedPrometheus(t, endpoint, now)
	d, err := prometheus.New(prometheus.Options{URL: endpoint})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := t.Context()
	if err := d.CheckHealth(ctx); err != nil {
		t.Fatal(err)
	}
	window := datasource.TimeRange{From: now.Add(-3 * time.Minute), To: now.Add(time.Second)}

	frames, err := d.QueryRange(ctx, datasource.Query{Text: `shop_queue_depth{job="checkout"}`}, window, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || frames[0].Name != "shop_queue_depth" || frames[0].Labels["queue"] != "emails" || frames[1].Labels["queue"] != "orders" {
		t.Fatalf("range frames = %+v", frames)
	}
	if last := values(frames[1], 1); len(last) == 0 || last[len(last)-1] != 30.0 {
		t.Errorf("orders = %v", last)
	}

	frames, err = d.QueryInstant(ctx, datasource.Query{Text: "sum(shop_queue_depth)", Filters: []datasource.AdhocFilter{{Key: "queue", Op: "=", Value: "orders"}}}, window)
	if err != nil || len(frames) != 1 || !reflect.DeepEqual(values(frames[0], 1), []any{30.0}) {
		t.Errorf("instant = %+v, %v", frames, err)
	}
	frames, err = d.QueryInstant(ctx, datasource.Query{Text: "max(shop_queue_depth)", GroupBy: []string{"queue"}}, window)
	if err != nil || len(frames) != 2 {
		t.Errorf("grouped = %+v, %v", frames, err)
	}
	if _, err := d.QueryExemplars(ctx, datasource.Query{Text: "shop_queue_depth"}, window, time.Minute); err != nil {
		t.Errorf("exemplars = %v", err)
	}

	cat, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverMetrics, Search: "shop_", Range: window})
	if err != nil || len(cat.Metrics) != 1 || cat.Metrics[0].Name != "shop_queue_depth" {
		t.Errorf("metrics = %+v, %v", cat, err)
	}
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabels, Metric: "shop_queue_depth", Range: window})
	if err != nil || !slices.Contains(cat.Labels, "queue") || slices.Contains(cat.Labels, "__name__") {
		t.Errorf("labels = %+v, %v", cat, err)
	}
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "queue", Range: window})
	if err != nil || !reflect.DeepEqual(cat.Values, []string{"emails", "orders"}) {
		t.Errorf("values = %+v, %v", cat, err)
	}
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverInventory, Scope: `{job="checkout"}`, Range: window})
	if err != nil || len(cat.Families) != 1 || cat.Families[0].Name != "shop_queue_depth" || cat.Families[0].Series != 2 {
		t.Errorf("inventory = %+v, %v", cat, err)
	}
	got, err := d.VariableValues(ctx, datasource.Query{Text: `label_values(shop_queue_depth{job="checkout"}, queue)`}, window)
	if err != nil || !reflect.DeepEqual(got, []string{"emails", "orders"}) {
		t.Errorf("variable = %v, %v", got, err)
	}
	services, err := d.Services(ctx, datasource.ServiceRequest{Range: window, Limit: 10})
	if err != nil || services.Field != "job" || !slices.Contains(services.Values, "checkout") {
		t.Errorf("services = %+v, %v", services, err)
	}
	diags, err := d.Lint(ctx, "shop_queue_depth + no_such_metric")
	if err != nil || len(diags) != 1 || !strings.Contains(diags[0].Message, `"no_such_metric"`) {
		t.Errorf("lint = %+v, %v", diags, err)
	}
}
