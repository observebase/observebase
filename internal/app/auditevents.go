package app

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strconv"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/server"
)

func recordSystemEvent(ctx context.Context, logger *slog.Logger, e audit.Event) {
	if err := audit.RecordNow(context.WithoutCancel(ctx), e); err != nil {
		logger.Warn("audit event not recorded", logattrs.Failure("audit_record_failed", err, slog.String("action", string(e.Action)))...)
	}
}

func recordMigrations(ctx context.Context, logger *slog.Logger, applied []db.AppliedMigration) {
	for _, m := range applied {
		recordSystemEvent(ctx, logger, audit.Event{
			Action:   "migration.apply",
			Target:   audit.Target{Kind: "migration", ID: m.Set + strconv.FormatInt(m.Version, 10)},
			Duration: m.Duration,
		})
	}
}

func serverTarget(serverID string) audit.Target {
	return audit.Target{Kind: "server", ID: serverID}
}

func serveRecorded(ctx context.Context, logger *slog.Logger, phases *server.Phases, cfg config.Config, serverID string, scrape, handler http.Handler, onListening func(context.Context) (stop func()), onShutdown func()) error {
	stopMetrics, err := serveMetrics(ctx, logger, cfg, scrape)
	if err != nil {
		return err
	}
	defer stopMetrics()
	listener, err := listenAndRecordStart(ctx, logger, cfg.HTTPAddr, serverID)
	if err != nil {
		return described("http_listen_failed", err)
	}
	stop := onListening(ctx)
	defer stop()
	served := serve(ctx, logger, phases, listener, handler, onShutdown)
	recordServerStop(ctx, logger, serverID, served)
	if served != nil {
		return described("http_server_failed", served)
	}
	return nil
}

func listenAndRecordStart(ctx context.Context, logger *slog.Logger, addr, serverID string) (net.Listener, error) {
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	recordSystemEvent(ctx, logger, audit.Event{Action: "server.start", Target: serverTarget(serverID)})
	return listener, nil
}

func recordServerStop(ctx context.Context, logger *slog.Logger, serverID string, served error) {
	e := audit.Event{Action: "server.stop", Target: serverTarget(serverID)}
	if served != nil {
		e.Outcome, e.Reason = audit.OutcomeFailed, "http_server_failed"
	}
	recordSystemEvent(ctx, logger, e)
}
