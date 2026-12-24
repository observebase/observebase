package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/logattrs"
)

const metricsStopTimeout = time.Second

func serveMetrics(ctx context.Context, logger *slog.Logger, cfg config.Config, scrape http.Handler) (stop func(), err error) {
	if !cfg.Metrics {
		return func() {}, nil
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.MetricsAddr)
	if err != nil {
		return nil, described("metrics_listen_failed", err)
	}
	routes := http.NewServeMux()
	routes.Handle("GET /metrics", scrape)
	srv := &http.Server{
		Handler:           routes,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	logger.Info("metrics served", slog.String("addr", listener.Addr().String()))
	go func() {
		if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			logger.Error("metrics server stopped", logattrs.Failure("metrics_server_failed", err)...)
		}
	}()
	return func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), metricsStopTimeout)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}, nil
}
