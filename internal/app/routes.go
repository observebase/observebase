package app

import (
	"context"
	"slices"

	"github.com/observebase/observebase/internal/accessrequests"
	"github.com/observebase/observebase/internal/actionrequests"
	"github.com/observebase/observebase/internal/actions"
	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/alertrules"
	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/assets"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/datasourceadmin"
	"github.com/observebase/observebase/internal/discoveryhttp"
	"github.com/observebase/observebase/internal/drafthttp"
	"github.com/observebase/observebase/internal/events/stream"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/grafanaconn"
	"github.com/observebase/observebase/internal/homedash"
	"github.com/observebase/observebase/internal/imports"
	"github.com/observebase/observebase/internal/inboundmcp"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/mcpauth"
	"github.com/observebase/observebase/internal/modelproviders"
	"github.com/observebase/observebase/internal/news"
	"github.com/observebase/observebase/internal/notifications"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/pins"
	"github.com/observebase/observebase/internal/prompts"
	"github.com/observebase/observebase/internal/proposals"
	dashprovision "github.com/observebase/observebase/internal/provision"
	"github.com/observebase/observebase/internal/public"
	"github.com/observebase/observebase/internal/queryproxy/proxyhttp"
	"github.com/observebase/observebase/internal/repairs"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/savedsearches"
	"github.com/observebase/observebase/internal/scheduler"
	"github.com/observebase/observebase/internal/search"
	"github.com/observebase/observebase/internal/secretkeys"
	"github.com/observebase/observebase/internal/server"
	"github.com/observebase/observebase/internal/server/mcp"
	"github.com/observebase/observebase/internal/services"
	"github.com/observebase/observebase/internal/signals"
	"github.com/observebase/observebase/internal/stars"
	"github.com/observebase/observebase/internal/studio"
	"github.com/observebase/observebase/internal/tailhttp"
	"github.com/observebase/observebase/internal/trash"
	"github.com/observebase/observebase/internal/ttlcache"
	"github.com/observebase/observebase/internal/users"
	"github.com/observebase/observebase/internal/viewers"
	"github.com/observebase/observebase/internal/webhooks"
	"github.com/observebase/observebase/internal/workspacesettings"
)

func membershipAPI(multi bool, handler server.Registrar) []server.Registrar {
	if !multi {
		return nil
	}
	return []server.Registrar{handler}
}

type eventStreams struct {
	dashboard *stream.Handler
	chat      *stream.ChatHandler
	run       *stream.RunHandler
	activity  *stream.ActivityHandler
	tail      *tailhttp.Handler
}

func openStreams(s *integrations) eventStreams {
	dashboardStream := stream.NewHandler(s.broker, s.dashboards, s.auth, s.folders, s.folders.RequireDashboard(folders.NeedView), s.logger)
	chatStream := stream.NewChatHandler(s.broker, s.auth, s.revisions, s.logger)
	runStream := stream.NewRunHandler(s.broker, s.auth, s.revisions, s.liveText, s.logger)
	activityStream := stream.NewActivityHandler(s.broker, s.activity, s.auth, s.logger)
	logTail := tailhttp.NewHandler(s.registry, s.proxyRunner, s.auth, s.logger)
	s.metrics.OpenStreams(map[string]func() int{"dashboard": dashboardStream.Open, "chat": chatStream.Open, "run": runStream.Open, "activity": activityStream.Open, "tail": logTail.Open})
	s.metrics.Caches(ttlcache.Usages)
	return eventStreams{dashboard: dashboardStream, chat: chatStream, run: runStream, activity: activityStream, tail: logTail}
}

func (s *integrations) serverOptions(ctx context.Context) server.Options {
	mcpServerAnywhere := s.features.mcpServer.onAnywhere(s.sets.Served)
	oauthServer := mcpauth.New(mcpauth.Config{PublicURL: s.cfg.PublicURL, Logger: s.logger, Share: s.membership.Share, Served: s.sets.Served, On: s.features.mcpServer.on, Multi: s.multi}, s.database, s.auth)
	open := openStreams(s)
	publicLinksHandler := public.NewHandler(s.publicLinks, s.folders, s.sets.Served, s.logger)
	return server.Options{
		Logger:          s.logger,
		Workspace:       s.workspace,
		Served:          s.sets.Served,
		Web:             s.set.Web,
		Multi:           s.multi,
		KeyWorkspace:    s.auth.KeyWorkspace,
		Landing:         s.auth,
		TrustedProxies:  s.cfg.TrustedProxies,
		Phase:           s.phases.Current,
		PublicURL:       s.cfg.PublicURL,
		Auth:            s.auth,
		Datasources:     s.registry,
		DatasourceUsage: s.dashboards,
		API:             s.apiRoutes(open, oauthServer, publicLinksHandler),
		Public:          []server.PublicRegistrar{s.features.publicLinks.publicRoutes(publicLinksHandler), s.features.publicLinks.publicRoutes(proxyhttp.NewPublicData(s.proxy, s.publicLinks))},
		PublicWorkspace: publicLinksHandler.InLinkWorkspace,
		Mounts:          s.mounts(ctx, oauthServer, mcpServerAnywhere),
		Redirects:       server.Redirects{GrafanaDashboard: s.grafana.DashboardRedirect(s.auth.RequestPrincipal)},
		Metrics:         s.metrics.HTTP(),
		Audit:           s.recorder,
		ContractCheck:   s.cfg.APIContractCheck,
		Readiness: []server.Check{
			{Name: "database", Run: s.database.Ping},
			{Name: "migrations", Run: s.database.CheckMigrations},
		},
		ReadyDetails: s.readyDetails,
	}
}

func (s *integrations) apiRoutes(open eventStreams, oauthServer *mcpauth.Server, publicLinksHandler *public.Handler) []server.Registrar {
	return slices.Concat([]server.Registrar{
		s.dashboards,
		folders.NewHandler(s.database, s.folders, s.logger).SettleSharingWith(s.accessRequests.SettleFolder).GuardOpeningWith(s.dashboards.Placement().OpeningGuard()),
		accessrequests.NewHandler(s.accessRequests, s.logger),
		proposals.NewHandler(s.proposals, s.folders.RequireDashboard(folders.NeedView), s.logger),
		imports.NewHandler(s.imports, s.folders),
		grafanaconn.NewHandler(s.grafana, s.links),
		s.features.webhooks.routes(webhooks.NewHandler(s.webhooks, s.logger)),
		notifications.NewHandler(s.notifications, s.logger),
		secretkeys.NewHandler(s.keyring, s.logger),
		workspacesettings.NewHandler(s.settings, s.logger),
		repairs.NewHandler(repairs.New(repairs.Deps{DB: s.database, Access: s.folders, Revisions: s.revisions, Links: s.links, Logger: s.logger})),
		open.dashboard,
		open.chat,
		open.run,
		activity.NewHandler(s.activity, s.logger),
		trail.NewHandler(s.auditReader, s.auth, s.logger),
		s.agentList,
		search.NewHandler(s.search, s.logger),
		open.activity,
		stream.NewAuditHandler(s.broker, s.auditReader, s.auth, s.logger),
		conversations.NewThreads(s.threads, s.asks),
		s.revisions,
		s.module.modelListRoute(revisions.NewObservebaseHandler(s.revisions, s.runOptions)),
		s.proxy,
		answers.NewHandler(s.findings, s.findingURL, s.logger),
		observations.NewHandler(s.observations, s.logger, observations.WithPanelChecker(s.tools)),
		observations.NewRCAHandler(s.observations, s.logger),
		trash.NewHandler(s.trash, s.logger),
		savedsearches.NewHandler(s.savedSearches, s.logger, savedsearches.WithSaveGuard(s.tools)),
		services.NewHandler(s.services, s.logger),
		studio.NewHandler(s.customAgents, s.logger),
		proxyhttp.NewAnswerData(s.proxy, s.findings),
		proxyhttp.NewObservationData(s.proxy, s.observations),
		proxyhttp.NewProposalData(s.proxy, s.proposals),
		users.NewHandler(s.database, s.auth, s.folders, s.logger),
		scheduler.NewHandler(s.database, s.logger),
		s.outbound,
		prompts.NewHandler(s.database, s.logger),
		news.NewHandler(s.egress, s.logger),
		actions.NewHandler(s.dashboards, s.egress, s.folders.RequireDashboard(folders.NeedEdit), s.logger),
		assets.NewHandler(s.assets, s.logger),
		annotations.NewHandler(s.annotations, s.logger),
		alerts.NewHandler(s.alerts, s.logger),
		knowledge.NewHandler(s.knowledge, s.logger),
		alertrules.NewHandler(s.alertRules, s.logger),
		dashprovision.NewHandler(s.provisioner, s.logger),
		stars.NewHandler(stars.New(s.database, s.folders), s.folders.RequireDashboard(folders.NeedView), s.logger),
		viewers.NewHandler(s.viewers, s.folders, s.logger),
		homedash.NewHandler(homedash.New(s.database, s.folders), s.logger),
		objects.NewHandler(s.objects, s.logger),
		s.features.publicLinks.routes(publicLinksHandler),
		dashprovision.NewApplyHandler(dashprovision.NewApplier(s.database, s.dashboards, s.folders), s.logger),
		s.healthRoutes,
		s.module.routes(drafthttp.NewHandler(s.drafts, s.tools, s.logger)),
		drafthttp.NewApplyHandler(s.tools, s.logger),
		discoveryhttp.NewHandler(s.tools, s.proxy, s.logger),
		datasourceadmin.NewHandler(s.datasourceAdmin, s.logger),
		s.features.mcpSources.routes(inboundmcp.NewHandler(s.mcpSources, s.logger)),
		s.features.mcpSources.routes(actionrequests.NewHandler(s.actionRequests, s.logger)),
		s.module.routes(modelproviders.NewHandler(s.providers, s.logger)),
		open.tail,
		signals.NewHandler(s.signals, s.logger),
		pins.NewHandler(pins.New(s.database, s.folders), s.logger),
		s.features.mcpServer.routes(oauthServer),
		s.workspaces.SuperuserGrants(),
	}, membershipAPI(s.multi, s.workspaces.OwnMembership()))
}

func (s *integrations) mounts(ctx context.Context, oauthServer *mcpauth.Server, mcpServerAnywhere func(context.Context) bool) []server.Mount {
	return slices.Concat([]server.Mount{{
		Path:        "/mcp",
		InWorkspace: true,
		Handler: mcp.NewHandler(s.tools, mcpCredentials{keys: s.auth, runs: s.claims, oauth: oauthServer, supervisor: s.supervisor}, mcp.Options{
			PublicURL: s.cfg.PublicURL, ResourceMetadataURL: oauthServer.ResourceMetadataURL, Version: Version, Logger: s.logger, Runs: s.runSessions, PanelApp: mcp.BuiltPanel(),
			On: s.features.mcpServer.on, OnAnywhere: mcpServerAnywhere,
		}),
	}}, s.module.pushMounts(ctx, s.dispatcher, s.sets.Served), mountsWhile(mcpServerAnywhere, oauthMounts(oauthServer)), a2aMounts(s.cfg.PublicURL.String(), s.module,
		s.a2aTasks,
		a2aCallers{keys: s.auth, oauth: oauthServer}, s.logger))
}

func oauthMounts(oauthServer *mcpauth.Server) []server.Mount {
	paths := oauthServer.Paths()
	mounts := make([]server.Mount, len(paths))
	for i, path := range paths {
		mounts[i] = server.Mount{Path: path, Handler: oauthServer}
	}
	return mounts
}
