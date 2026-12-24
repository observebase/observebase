package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	auditexport "github.com/observebase/observebase/internal/audit/export"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/draftbudget"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/fleet"
	"github.com/observebase/observebase/internal/harness"
	"github.com/observebase/observebase/internal/metrics"
	"github.com/observebase/observebase/internal/modelproviders"
	"github.com/observebase/observebase/internal/scheduler"
)

func pruneExpiredRows(database *db.DB) func(context.Context) error {
	return func(ctx context.Context) error {
		sessions, sessionsErr := auth.PruneExpiredSessions(ctx, database)
		windows, windowsErr := draftbudget.PruneStaleWindows(ctx, database, time.Now())
		slog.InfoContext(ctx, "expired row prune finished", slog.Int64("sessions", sessions), slog.Int64("draft_query_windows", windows))
		return errors.Join(sessionsErr, windowsErr)
	}
}

func registerAuditExport(ctx context.Context, jobs *scheduler.Scheduler, cfg config.Config, reader *trail.Reader, database *db.DB, m metrics.Audit, dial egress.DialFunc, logger *slog.Logger) func() {
	if cfg.AuditExport.Endpoint == nil {
		return func() {}
	}
	cursor := auditexport.NewCursor(database)
	sender := auditexport.NewSender(cfg.AuditExport.Endpoint, cfg.AuditExport.Headers, dial)
	exporter := auditexport.New(reader, cursor, sender.Send, cfg.AuditRetention, m, logger)
	jobs.Register(auditexport.JobName, auditexport.JobEvery, exporter.Run)
	return startBackground(ctx, "audit export lag", auditexport.NewLagWatcher(cursor, m, logger).Run, logger)
}

func startScheduler(ctx context.Context, jobs *scheduler.Scheduler, logger *slog.Logger) func() {
	schedulerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		jobs.Run(schedulerCtx)
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(shutdownTimeout):
			logger.Warn("scheduled jobs did not stop in time")
		}
	}
}

func startBackground(ctx context.Context, name string, run func(context.Context), logger *slog.Logger) func() {
	loopCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(loopCtx)
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(shutdownTimeout):
			logger.Warn("background loop did not stop in time", slog.String("loop", name))
		}
	}
}

func startInBackground(ctx context.Context, work func(context.Context)) func() {
	workCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		work(workCtx)
	}()
	return func() {
		stop()
		<-done
	}
}

func startFleet(ctx context.Context, membership *fleet.Membership, logger *slog.Logger) func() {
	fleetCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		membership.Run(fleetCtx)
	}()
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(shutdownTimeout):
			logger.Warn("server heartbeat did not stop in time")
		}
	}
}

type stops []func()

func (s *stops) add(stop func()) { *s = append(*s, stop) }

func (s *stops) run() {
	for _, stop := range *s {
		defer stop()
	}
}

type agentLoops struct {
	*agentServices
	broker     *events.Broker
	supervisor *harness.Supervisor
}

func startAgentLoops(ctx context.Context, a *agentServices, stopping *stops) *agentLoops {
	broker := events.NewBroker(a.database.Listen, a.logger, a.sets.Served)
	go broker.Run(ctx)
	stopClaims := startBackground(ctx, "claim listener", a.claims.Run, a.logger)
	stopping.add(stopClaims)
	stopQueuedTurns := startBackground(ctx, "queued chat turns", func(ctx context.Context) { a.revisions.RunQueuedTurns(ctx, a.sets.Served) }, a.logger)
	stopping.add(stopQueuedTurns)

	stopDrafts := startBackground(ctx, "drafts", func(ctx context.Context) { a.drafts.Run(ctx, a.sets.Served) }, a.logger)
	stopping.add(stopDrafts)
	stopModelLists := startBackground(ctx, "model lists", func(ctx context.Context) { a.providers.RunLists(ctx, a.sets.Served, modelproviders.ListRefreshEvery) }, a.logger)
	stopping.add(stopModelLists)
	return &agentLoops{agentServices: a, broker: broker, supervisor: a.sidecar.supervisor(a.cfg, a.claims, a.logger)}
}

func (l *agentLoops) startHarness(ctx context.Context) (stop func()) {
	if l.supervisor == nil {
		return func() {}
	}
	return startBackground(ctx, "harness supervisor", l.supervisor.Run, l.logger)
}
