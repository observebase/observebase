package app

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actionrequests"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/agentsview"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/drafts"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/homedash"
	"github.com/observebase/observebase/internal/inboundmcp"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/modelproviders"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/runresults"
	"github.com/observebase/observebase/internal/runsession"
	"github.com/observebase/observebase/internal/stars"
	"github.com/observebase/observebase/internal/studio"
	"github.com/observebase/observebase/internal/transcript"
)

type agentServices struct {
	*contentServices
	outbound       *allowlist.Store
	egress         *egress.Client
	providers      *modelproviders.Service
	revisions      *revisions.Service
	customAgents   *studio.Service
	objects        *objects.Registry
	asks           *conversations.Asks
	claims         *claims.Service
	runInputs      *transcript.Builder
	runSessions    *runsession.Service
	mcpSources     *inboundmcp.Service
	actionRequests *actionrequests.Service
	agentList      *agentsview.Handler
	drafts         *drafts.Jobs
	runOptions     revisions.ObservebaseOptions
	tools          *tools.Registry
	startHealthRun func(context.Context)
}

func newAgents(s *contentServices) *agentServices {
	outbound := outboundDomains(s.database, s.cfg, s.logger)
	egressClient := egress.New(outbound, egress.Options{Proxy: s.cfg.OutboundProxy, Private: s.private, UserAgent: "Observebase/" + Version, Logger: s.logger})
	providers := modelproviders.New(modelproviders.Deps{
		DB: s.database, Key: s.keyring, Domains: outbound, Private: s.private, OutboundLocked: s.cfg.OutboundDomainsLocked,
		Env: catalogueOf(s.cfg.LLM), EnvList: environmentList(s.cfg.LLM), EnvHost: hostOf(s.cfg.LLM.BaseURL), Lister: s.sidecar.modelLister(),
		Prices: s.cfg.LLM.Prices, Limits: s.settings, Logger: s.logger,
	})
	s.sidecar.resolveDraftModelWith(providers.DefaultSettings)
	revisionOpts := s.module.withBuiltInAgent(s.sidecar != nil, providers, revisionOptions(s), s.logger)
	revisionsService := revisions.NewService(s.database, s.logger, revisionOpts...)
	customAgentTools := &customAgentTools{}
	customAgentsService := studio.New(studio.Config{
		DB: s.database, Access: s.folders, Observations: s.observations, Tools: customAgentTools, Principals: s.auth, Runs: revisionsService, AgentRuns: revisionsService,
		DatasourceReadable: func(ctx context.Context, by auth.Principal, uid string) bool {
			_, err := s.registry.Describe(datasource.WithAccess(ctx, datasource.Access{By: by}), uid)
			return err == nil
		},
		Choice:              chosenModel(revisionsService.ResolveChoice),
		Priced:              pricedBy(providers),
		Activity:            s.activity,
		Rules:               s.signals,
		TriggersStartPaused: s.cfg.LLM.Provider != config.LLMProviderReplay,
		BuiltIn:             s.module.enabled,
		Logger:              s.logger,
		Key:                 s.keyring,
		Egress:              egressClient,
	})
	revisionsService.CustomAgentsWith(customAgentsService)
	revisionsService.A2ARunnersWith(customAgentsService)
	s.threads.A2AAgentsWith(customAgentsService)
	s.threads.CustomAgentsWith(customAgentsService)
	s.settings.WhenBuiltInAgentTurnedOff(revisionsService.RefuseUnheldBuiltIn)
	objectKinds := objects.New(slices.Concat(
		s.dashboards.Objects(), s.observations.Objects(), s.proposals.Objects(), s.knowledge.Objects(), s.findings.Objects(),
		s.savedSearches.Objects(), s.registry.Objects(), s.signals.Objects(), customAgentsService.Objects(), s.threads.Objects(), s.alerts.Objects(), revisionsService.Objects(),
	)...)
	s.threads.ReadAgentChatsWith(agentChatPlace(customAgentsService, s.observations))
	revisionsService.ObjectsWith(objectKinds)
	s.findings.RecordAnswerReadsWith(revisionsService.RecordAnswerRead)
	s.threads.ReadChatsWith(revisionsService)
	s.threads.ReadAnswersWith(revisionsService, threadAnswers{findings: s.findings, url: s.findingURL})
	revisionsService.ReadThreadsWith(s.threads.ReadableMessages)
	revisionsService.ReadSharedChatsWith(s.threads.SharedChatAgent)
	asks := conversations.NewAsks(s.threads, revisionsService)
	claimsConfig := claims.Config{
		DB: s.database, Runs: revisionsService, Listen: s.database.Listen, Served: s.sets.Served, Links: s.links, InternalURL: s.sidecar.internalURL(),
		InstanceID: s.serverID, Model: s.sidecar.modelSettings(s.cfg), Providers: providers, Agent: s.sidecar.agentSettings(s.cfg), Settings: s.settings, BuiltIn: s.module.enabled, Logger: s.logger,
	}
	claimsService := claims.New(claimsConfig)
	runInputs := &transcript.Builder{Cards: objectKinds, Log: s.activity, Access: s.folders, Now: time.Now}
	runSessions := runsession.New(runsession.Config{
		DB: s.database, Runs: revisionsService, Claims: claimsService, Builds: s.dashboards, Dashboards: s.dashboards,
		Imports: s.imports, Statuses: s.registry, Datasources: s.registry, Steps: claimsService,
		Prices: s.cfg.LLM.Prices, Settings: s.settings, Logger: s.logger,
		Input: runInputs, Knowledge: s.knowledge,
	})
	mcpSourcesService := inboundmcp.New(inboundmcp.Deps{
		DB: s.database, Key: s.keyring, Domains: outbound,
		Connector: inboundmcp.MCPConnector{Trip: egressClient.CallTripper(egress.ReachPublic), PrivateTrip: egressClient.CallTripper(egress.ReachPrivate), Version: Version}, Logger: s.logger,
	})
	agentsHandler := agentsview.NewHandler(s.database, agentsview.Observebase{Enabled: revisionsService.BuiltIn, ModuleOn: s.module.enabled, MCPServerOn: s.features.mcpServer.on, Default: defaultModelOf(providers)}, s.settings, s.logger)
	s.threads.AgentChoicesWith(agentsHandler)
	customAgentsService.MayAsk = func(ctx context.Context, by auth.Principal, agent pgtype.UUID) (bool, error) {
		return agentsHandler.MayChoose(ctx, by, nil, agentsview.PurposePrivateResponder, agent)
	}
	revisionsService.RespondersWith(s.threads)
	draftJobs := drafts.NewJobs(drafts.JobsConfig{
		DB: s.database, Model: s.sidecar.draftModel(), On: s.module.enabled, Principals: s.auth, Pace: drafts.DefaultPace(), Logger: s.logger,
	})
	built := &agentServices{
		contentServices: s,
		outbound:        outbound,
		egress:          egressClient,
		providers:       providers,
		revisions:       revisionsService,
		customAgents:    customAgentsService,
		objects:         objectKinds,
		asks:            asks,
		claims:          claimsService,
		runInputs:       runInputs,
		runSessions:     runSessions,
		mcpSources:      mcpSourcesService,
		actionRequests:  actionrequests.New(s.database, mcpSourcesService, revisionsService, s.logger),
		agentList:       agentsHandler,
		drafts:          draftJobs,
		runOptions:      runOptions(s),
	}
	built.tools = tools.New(toolDeps(built))
	customAgentTools.registry = built.tools
	draftJobs.WriteWith(built.tools)
	return built
}

func runOptions(s *contentServices) revisions.ObservebaseOptions {
	return revisions.ObservebaseOptions{
		DashboardURL: func(ctx context.Context, id, title string) string {
			return links.Dashboard(s.links.For(ctx), id, title)
		},
		ObservationURL:     func(ctx context.Context, id string) string { return links.Observation(s.links.For(ctx), id) },
		Findings:           findingsOfRuns(s.findings, s.findingURL),
		SaveAnswer:         saveAnswerOf(s.findings),
		ProposeAnswer:      proposeAnswerOf(s.findings, s.observations),
		LiveText:           textOf(s.liveText),
		ShareTitle:         s.observations.RenameFromChat,
		ObservationVisible: s.observations.Visible,
	}
}

func revisionOptions(s *contentServices) []revisions.Option {
	return []revisions.Option{
		revisions.WithPanels(s.dashboards),
		revisions.WithSpecs(s.dashboards),
		revisions.WithBuilds(buildStore{s.dashboards}),
		revisions.WithObservations(runObservations{s.observations}),
		revisions.WithMentionables(contextMentionables{s.threads}),
		revisions.WithPrincipals(s.auth),
		revisions.WithAccess(s.folders),
		revisions.WithConversations(conversations.NewRuns()),
		revisions.WithMetrics(s.metrics.AgentRequests()),
		revisions.WithSettings(s.settings),
		revisions.WithWorkers(s.cfg.Agent.Workers),
		revisions.WithDatasourceCheck(func(ctx context.Context, by auth.Principal, uid string) bool {
			_, err := s.registry.Describe(datasource.WithAccess(ctx, datasource.Access{By: by}), uid)
			return err == nil
		}),
		revisions.WithDatasourceTypes(datasourceTypes(s.registry)),
		revisions.WithSourceTypes(readableSourceTypes(s.registry)),
	}
}

func toolDeps(a *agentServices) tools.Deps {
	return tools.Deps{
		Results:        runresults.NewStore(a.database),
		RecentSearches: a.signals,
		StartHealthRun: func(ctx context.Context) { a.startHealthRun(ctx) },
		Datasources:    a.registry,
		Runner:         a.runner,
		Dashboards:     a.dashboards,
		Threads:        a.threads,
		Asks:           a.asks,
		Proposals:      a.proposals,
		Imports:        a.imports,
		Folders:        a.folders,
		Findings:       a.findings,
		Observations:   a.observations,
		SavedSearches:  a.savedSearches,
		Services:       a.services,
		CustomAgents:   a.customAgents,
		AgentList:      a.agentList,
		Objects:        a.objects,
		Health:         a.health,
		Annotations:    a.annotations,
		Alerts:         a.alerts,
		AlertRules:     a.alertRules,
		Knowledge:      a.knowledge,
		Activity:       a.activity,
		Changes:        a.runInputs,
		Audit:          a.auditReader,
		Runs:           revisions.NewRunDesk(a.revisions, a.runOptions),
		RunControls:    a.revisions,
		Claims:         a.claims,
		RunSessions:    a.runSessions,
		RunKinds:       a.revisions,
		RunThreads:     a.revisions,
		RunQuestions:   a.revisions,
		LiveText:       a.liveText,
		Search:         a.search,
		Stars:          stars.New(a.database, a.folders),
		AccessRequests: a.accessRequests,
		Viewers:        a.viewers,
		Home:           homedash.New(a.database, a.folders),
		Drafts:         a.sidecar.draftModel(),
		DraftQueue:     a.sidecar.draftQueue(),
		ModelListQueue: a.sidecar.modelListQueue(),
		DraftAsker:     a.drafts,
		Links:          a.links,
		MCPSources:     a.mcpSources,
		Actions:        a.actionRequests,
		Models:         a.providers,
		PublicLinks:    a.publicLinks,
		Logger:         a.logger,
		LedgerTool:     a.cfg.Agent.InvestigationLoop,

		BuiltinAgentOff: !a.module.on,
		BuiltinAgent:    a.module.enabled,
		PublicLinksOn:   a.features.publicLinks.on,
		MCPSourcesOn:    a.features.mcpSources.on,
	}
}
