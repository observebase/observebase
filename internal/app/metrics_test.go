package app

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/app/apptest"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/metrics"
)

func TestMetricsAreServedOnTheirOwnAddressUntilStopped(t *testing.T) {
	t.Parallel()
	addr := apptest.FreeAddr(t)
	stop, err := serveMetrics(t.Context(), slog.New(slog.DiscardHandler), config.Config{Metrics: true, MetricsAddr: addr}, metrics.New().Handler())
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) (int, string) {
		t.Helper()
		resp, err := http.Get("http://" + addr + path) //nolint:noctx // a request to the test's own listener
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body)
	}
	if status, body := get("/metrics"); status != http.StatusOK || !strings.Contains(body, "go_goroutines ") {
		t.Errorf("GET /metrics = %d %.80s", status, body)
	}
	if status, _ := get("/readyz"); status != http.StatusNotFound {
		t.Errorf("GET /readyz on the metrics address = %d, want 404", status)
	}
	stop()
	if conn, err := net.Dial("tcp", addr); err == nil { //nolint:noctx // a probe of the test's own listener
		_ = conn.Close()
		t.Error("the metrics address still accepts connections after stop")
	}
}

func TestAnUnusableMetricsAddressStopsStartupUnlessMetricsAreOff(t *testing.T) {
	t.Parallel()
	taken, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // the test's own listener
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = taken.Close() })
	cfg := config.Config{Metrics: true, MetricsAddr: taken.Addr().String()}
	_, err = serveMetrics(t.Context(), slog.New(slog.DiscardHandler), cfg, http.NotFoundHandler())
	if record, _ := exitRecord(t, err); record["error_code"] != "metrics_listen_failed" {
		t.Errorf("exit = %v", record)
	}
	cfg.Metrics = false
	stop, err := serveMetrics(t.Context(), slog.New(slog.DiscardHandler), cfg, http.NotFoundHandler())
	if err != nil {
		t.Fatalf("metrics off = %v", err)
	}
	stop()
}
