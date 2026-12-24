package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/observebase/observebase/internal/server"
)

const (
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 60 * time.Second
	idleTimeout       = 120 * time.Second
	shutdownTimeout   = 15 * time.Second
	requestsCutAfter  = shutdownTimeout - 5*time.Second
	drainPeriod       = 5 * time.Second
)

func streamingServer(requests context.Context, logger *slog.Logger, handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		BaseContext:       func(net.Listener) context.Context { return requests },
	}
}

func serve(ctx context.Context, logger *slog.Logger, phases *server.Phases, listener net.Listener, handler http.Handler, onShutdown ...func()) error {
	requests, cutRequests := context.WithCancel(context.Background())
	defer cutRequests()
	defer func() { _ = listener.Close() }()
	srv := streamingServer(requests, logger, handler)
	for _, f := range onShutdown {
		srv.RegisterOnShutdown(f)
	}
	phases.Enter(server.PhaseReady, slog.String("addr", listener.Addr().String()))
	serveErr := make(chan error, 1)
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	select {
	case err := <-serveErr:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	phases.Enter(server.PhaseStopping, slog.Duration("timeout", shutdownTimeout))
	return shutdown(srv, cutRequests, drainAfter(context.Cause(ctx)), requestsCutAfter, shutdownTimeout)
}

func drainAfter(stoppedBy error) time.Duration {
	if stoppedBy == context.Canceled { //nolint:errorlint // errors.Is also matches the cause that a signal sets
		return 0
	}
	return drainPeriod
}

func shutdown(srv *http.Server, cutRequests context.CancelFunc, drain, cutAfter, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cut := time.AfterFunc(cutAfter, cutRequests)
	defer cut.Stop()
	time.Sleep(drain)
	return srv.Shutdown(ctx)
}
