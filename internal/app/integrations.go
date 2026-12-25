package app

import (
	"context"
	"os"
	"time"

	"github.com/observebase/observebase/internal/auditfolder"
	"github.com/observebase/observebase/internal/datasourceadmin"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/grafanaconn"
	"github.com/observebase/observebase/internal/health"
	"github.com/observebase/observebase/internal/notifications"
	dashprovision "github.com/observebase/observebase/internal/provision"
	"github.com/observebase/observebase/internal/webhooks"
)

type integrations struct {
	*scheduledJobs
	healthRoutes    *health.Handler
	provisioner     *dashprovision.Set
	assets          *egress.Client
	datasourceAdmin *datasourceadmin.Service
	grafana         *grafanaconn.Service
	webhooks        *webhooks.Service
	notifications   *notifications.Service
}

func startIntegrations(ctx context.Context, j *scheduledJobs, stopping *stops) (*integrations, error) {
	healthCtx, stopHealthRuns := context.WithCancel(ctx)
	healthHandler := health.NewHandler(healthCtx, j.health, health.NewRepairs(j.health, j.revisions), j.jobs)
	j.startHealthRun = healthHandler.StartRun
	stopping.add(func() {
		stopHealthRuns()
		healthHandler.Wait()
	})

	auditSeeder := auditfolder.New(j.database, j.dashboards, j.folders, j.sets.Served, dashprovision.Principal, j.logger)
	j.workspaces.SetUpWith(auditSeeder.Seed)
	stopAuditFolder := startInBackground(ctx, auditSeeder.Start)
	stopping.add(stopAuditFolder)

	provisioner := dashprovision.NewSet(j.logger, j.dashboards, j.knowledge, j.folders, j.database, j.files.targets, j.sets.OtherSlugs)
	provisionCtx, stopProvisioning := context.WithCancel(ctx)
	provisionDone := make(chan struct{})
	go func() {
		defer close(provisionDone)
		provisioner.Watch(provisionCtx, j.sets.Served)
	}()
	stopping.add(func() {
		stopProvisioning()
		<-provisionDone
	})

	assetsClient := egress.New(j.outbound, egress.Options{Proxy: j.cfg.OutboundProxy, Private: j.private, UserAgent: "Observebase/" + Version, Logger: j.logger, CacheTTL: time.Hour, CacheBytes: 64 << 20})

	datasourceAdmin := datasourceadmin.New(datasourceadmin.Deps{
		DB: j.database, Registry: j.registry, Slots: j.slots, Key: j.keyring,
		Domains: j.outbound, OutboundLocked: j.cfg.OutboundDomainsLocked, Access: j.folders, Served: j.sets.Served, Settings: j.settings, Proxy: j.cfg.OutboundProxy, Private: j.private, Logger: j.logger,
	})
	if err := datasourceAdmin.Load(ctx); err != nil {
		return nil, withheld("datasources_load_failed", err)
	}
	stopDatasourceSync := startBackground(ctx, "datasource sync", datasourceAdmin.Run, j.logger)
	stopping.add(stopDatasourceSync)

	grafanaCtx, stopGrafana := context.WithCancel(ctx)
	grafanaService := grafanaconn.New(grafanaCtx, grafanaconn.Deps{
		DB: j.database, Egress: j.egress, Private: j.private, Domains: j.outbound, Imports: j.imports, Access: j.folders,
		Principals: j.auth, Served: j.sets.Served, InstanceID: j.serverID, SecretKey: j.keyring, Logger: j.logger,
	})
	grafanaService.Start()
	stopping.add(grafanaService.Wait)
	stopping.add(stopGrafana)

	stopApprovals := startBackground(ctx, "MCP source approvals", func(ctx context.Context) {
		j.files.approveListed(ctx, j.features.mcpSources.on, j.mcpSources, j.logger)
	}, j.logger)
	stopping.add(stopApprovals)

	j.workspaces.AdmitWith(admission{
		db: j.database, cfg: j.cfg, lookup: os.LookupEnv, auth: j.auth, keyring: j.keyring, registry: j.registry, dial: j.dial,
		slots: j.slots, provisioner: provisioner, mcpSources: j.mcpSources, providers: j.providers, settings: j.settings, logger: j.logger,
	}.admit)
	stopping.add(startLoops(ctx, j.set.Name, j.parts.Loops, j.logger))

	webhooksService := webhooks.NewService(webhooks.Deps{
		DB: j.database, Activity: j.activity, Principals: j.auth, Domains: j.outbound, Private: j.private, Sender: j.egress, Key: j.keyring, Logger: j.logger,
	})
	stopWebhooks := startBackground(ctx, "webhook worker", webhooks.NewWorker(webhooks.WorkerDeps{
		DB: j.database, Activity: j.activity, Principals: j.auth, Sender: j.egress, Key: j.keyring,
		Followers: j.broker, Served: j.sets.Served, On: j.features.webhooks.on, InstanceID: j.serverID, Logger: j.logger,
	}).Run, j.logger)
	stopping.add(stopWebhooks)
	notificationsService := notifications.NewService(notifications.Deps{DB: j.database, Domains: j.outbound, Private: j.private, Key: j.keyring, Logger: j.logger})
	stopNotifications := startBackground(ctx, "notification worker", notifications.NewWorker(notifications.WorkerDeps{
		DB: j.database, Sender: j.egress, Key: j.keyring, Served: j.sets.Served, Base: j.links.For, Logger: j.logger,
	}).Run, j.logger)
	stopping.add(stopNotifications)
	return &integrations{
		scheduledJobs:   j,
		healthRoutes:    healthHandler,
		provisioner:     provisioner,
		assets:          assetsClient,
		datasourceAdmin: datasourceAdmin,
		grafana:         grafanaService,
		webhooks:        webhooksService,
		notifications:   notificationsService,
	}, nil
}
