package app

import (
	"context"
	"errors"
	"time"

	"github.com/observebase/observebase/internal/a2a/inbound"
	"github.com/observebase/observebase/internal/a2adispatch"
	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/loginstates"
	"github.com/observebase/observebase/internal/mcpauth"
	"github.com/observebase/observebase/internal/notifications"
	"github.com/observebase/observebase/internal/scheduler"
	"github.com/observebase/observebase/internal/webhooks"
)

const healthJob = "dashboard_health"

type scheduledJobs struct {
	*startedEdition
	jobs       *scheduler.Scheduler
	dispatcher *a2adispatch.Dispatcher
	a2aTasks   a2aRuns
}

func startJobs(ctx context.Context, e *startedEdition, stopping *stops) (*scheduledJobs, error) {
	jobs := scheduler.New(e.logger, e.database, e.metrics.Scheduler(), e.serverID)
	jobs.Register(healthJob, time.Hour, scheduler.PerWorkspace(e.sets.Served, e.health.Run))
	jobs.Register("services_discover", time.Hour, scheduler.PerWorkspace(e.sets.Served, e.services.Discover))
	jobs.Register("activity_prune", time.Hour, scheduler.PerWorkspace(e.sets.Kept, activity.PruneJob(e.database, e.settings)))
	jobs.Register("alerts_prune", time.Hour, scheduler.PerWorkspace(e.sets.Kept, alerts.PruneJob(e.database)))
	jobs.Register("alert_rules", time.Minute, scheduler.PerWorkspace(e.sets.Served, e.alertRules.CheckDue))
	jobs.Register("alert_recovery", time.Minute, scheduler.PerWorkspace(e.sets.Served, func(ctx context.Context) error {
		return e.alerts.CheckRecoveries(ctx, e.alertRules.Recheck)
	}))
	jobs.Register("trash_purge", 24*time.Hour, scheduler.PerWorkspace(e.sets.Kept, e.trash.PurgeJob))
	jobs.Register("audit_partitions", 24*time.Hour, e.recorder.PartitionJob())
	jobs.Register("run_event_partitions", 24*time.Hour, e.runEvents.Job())
	stopAuditExport := registerAuditExport(ctx, jobs, e.cfg, e.auditReader, e.database, e.auditMetrics, e.dial, e.logger)
	stopping.add(stopAuditExport)
	jobs.Register("webhook_deliveries_prune", time.Hour, scheduler.PerWorkspace(e.sets.Kept, jobWhile(e.features.webhooks.on, webhooks.PruneJob(e.database))))
	jobs.Register("notifications_prune", time.Hour, scheduler.PerWorkspace(e.sets.Kept, notifications.PruneJob(e.database)))
	jobs.Register("oauth_prune", time.Hour, scheduler.PerWorkspace(e.sets.Kept, jobWhile(e.features.mcpServer.on, mcpauth.PruneJob(e.database))))
	jobs.Register("oauth_clients_prune", time.Hour, jobWhile(e.features.mcpServer.onAnywhere(e.sets.Kept), mcpauth.PruneClientsJob(e.database)))
	jobs.Register("login_states_prune", time.Hour, loginstates.PruneJob(e.database))
	jobs.Register("expired_rows_prune", 24*time.Hour, pruneExpiredRows(e.database))
	jobs.Register("run_tokens_prune", time.Hour, scheduler.PerWorkspace(e.sets.Kept, claims.PruneJob(e.database)))
	jobs.Register("agent_workers_prune", time.Hour, claims.PruneWorkersJob(e.database))
	jobs.Register("agent_requests_sweep", time.Minute, scheduler.PerWorkspace(e.sets.Served, e.revisions.Sweep))
	jobs.Register("action_requests_prune", time.Hour, scheduler.PerWorkspace(e.sets.Kept, e.actionRequests.Prune))
	jobs.Register("action_requests_sweep", time.Minute, scheduler.PerWorkspace(e.sets.Kept, e.actionRequests.Sweep))
	jobs.Register("drafts_sweep", time.Minute, scheduler.PerWorkspace(e.sets.Served, e.drafts.Sweep))
	jobs.Register("custom_agent_budgets", time.Minute, scheduler.PerWorkspace(e.sets.Served, e.customAgents.EnforceBudgets))
	dispatcher := a2adispatch.New(a2adispatch.Config{
		DB: e.database, Claims: e.claims, Runs: e.revisions, Agents: e.customAgents, Finisher: e.runSessions, Egress: e.egress, Logger: e.logger,
		PublicURL: e.cfg.PublicURL, Share: e.membership.Share,
	})
	stopping.add(dispatcher.Close)
	e.customAgents.A2ATasks = dispatcher
	e.revisions.HeldTasksWith(dispatcher)
	e.module.registerA2ADispatch(jobs, e.sets.Served, dispatcher)
	e.module.registerTriggerJobs(jobs, e.sets.Served, e.customAgents.EvaluateTriggers, e.customAgents.EvaluateSchedules)
	a2aTasks := a2aRuns{runs: e.revisions, findings: e.findings, base: e.links, broker: e.broker, key: e.keyring, logger: e.logger}
	e.module.registerA2APushJob(jobs, e.sets.Served, inbound.Deliver(a2aTasks, a2aPoster{client: e.egress}, time.Now, e.logger))
	jobs.Register("query_terms_backfill", time.Minute, scheduler.PerWorkspace(e.sets.Served, func(ctx context.Context) error {
		return errors.Join(e.dashboards.BackfillTerms(ctx), e.observations.BackfillTerms(ctx))
	}))
	if err := registerJobs(jobs, e.parts.Jobs); err != nil {
		return nil, err
	}
	stopScheduler := startScheduler(ctx, jobs, e.logger)
	stopping.add(stopScheduler)
	return &scheduledJobs{startedEdition: e, jobs: jobs, dispatcher: dispatcher, a2aTasks: a2aTasks}, nil
}
