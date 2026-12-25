package app

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/app/apptest"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/server"
)

func TestTheHarnessRunsOnlyWhileTheServerListens(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.DiscardHandler)
	cfg := config.Config{HTTPAddr: apptest.FreeAddr(t)}
	var started, stopped int
	serveUntilTheHarnessStarts := func() error {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		harness := func(ctx context.Context) func() {
			started++
			conn, err := new(net.Dialer).DialContext(ctx, "tcp", cfg.HTTPAddr)
			if err != nil {
				t.Errorf("the harness started before the server listened: %v", err)
			} else {
				_ = conn.Close()
			}
			cancel()
			return func() { stopped++ }
		}
		return serveRecorded(ctx, logger, server.StartPhases(logger), cfg, "test", nil, http.NotFoundHandler(), harness, func() {})
	}
	if err := serveUntilTheHarnessStarts(); err != nil || started != 1 || stopped != 1 {
		t.Errorf("serving = %v with %d starts and %d stops of the harness", err, started, stopped)
	}

	taken, err := new(net.ListenConfig).Listen(t.Context(), "tcp", cfg.HTTPAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = taken.Close() })
	if record, _ := exitRecord(t, serveUntilTheHarnessStarts()); record["error_code"] != "http_listen_failed" || started != 1 {
		t.Errorf("a taken address = %v with %d starts of the harness", record, started)
	}
}

func TestTheServerSetsNoWriteDeadlineThatWouldCutAnEventStream(t *testing.T) {
	t.Parallel()
	if d := streamingServer(t.Context(), slog.New(slog.DiscardHandler), nil).WriteTimeout; d != 0 {
		t.Errorf("WriteTimeout = %v, which ends every event stream after that long", d)
	}
}

func TestOnlyASignalLeavesALoadBalancerTimeToMoveTraffic(t *testing.T) {
	signaled, stop := signal.NotifyContext(t.Context(), syscall.SIGUSR1)
	defer stop()
	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	<-signaled.Done()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, c := range []struct {
		name string
		ctx  context.Context
		want time.Duration
	}{{"a signal", signaled, drainPeriod}, {"the caller", canceled, 0}} {
		if got := drainAfter(context.Cause(c.ctx)); got != c.want {
			t.Errorf("stopped by %s, the server drains for %v, want %v", c.name, got, c.want)
		}
	}
}
