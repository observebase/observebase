package app

import (
	"context"
	"log/slog"

	"github.com/observebase/observebase/internal/accessrequests"
	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/alertrules"
	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/fleet"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/health"
	"github.com/observebase/observebase/internal/imports"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/livetext"
	"github.com/observebase/observebase/internal/metrics"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/internal/public"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/queryproxy/proxyhttp"
	"github.com/observebase/observebase/internal/runevents"
	"github.com/observebase/observebase/internal/savedsearches"
	"github.com/observebase/observebase/internal/search"
	"github.com/observebase/observebase/internal/secretkeys"
	"github.com/observebase/observebase/internal/server"
	"github.com/observebase/observebase/internal/services"
	"github.com/observebase/observebase/internal/signals"
	"github.com/observebase/observebase/internal/trash"
	"github.com/observebase/observebase/internal/viewers"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspaces"
	"github.com/observebase/observebase/internal/workspacesettings"
	"github.com/observebase/observebase/pkg/extension"
)

type core struct {
	set            extension.Set
	cfg            config.Config
	logger         *slog.Logger
	phases         *server.Phases
	dial           egress.DialFunc
	registry       *datasource.Registry
	metrics        *metrics.Registry
	module         agentModule
	sidecar        *sidecarSetup
	features       featureSwitches
	database       *db.DB
	settings       *workspacesettings.Store
	serverID       string
	auditMetrics   metrics.Audit
	recorder       *audit.Recorder
	workspace      workspace.Workspace
	sets           workspaces.Sets
	multi          bool
	private        egress.PrivateTargets
	runEvents      *runevents.Partitions
	readyDetails   map[string]string
	membership     *fleet.Membership
	auth           *auth.Service
	folders        *folders.Access
	accessRequests *accessrequests.Service
	keyring        *secretkeys.Keyring
	files          workspaceFiles
}

type contentServices struct {
	*core
	auditReader   *trail.Reader
	slots         *queryproxy.Slots
	runner        *queryproxy.Runner
	proxyRunner   *queryproxy.Runner
	proxy         *proxyhttp.Handler
	dashboards    *dashboards.Service
	proposals     *proposals.Service
	signals       *signals.Service
	imports       *imports.Service
	annotations   *annotations.Service
	alerts        *alerts.Service
	knowledge     *knowledge.Service
	alertRules    *alertrules.Service
	activity      *activity.Store
	links         links.Base
	search        *search.Service
	savedSearches *savedsearches.Service
	services      *services.Directory
	observations  *observations.Service
	trash         *trash.Service
	findings      *answers.Service
	publicLinks   *public.Service
	viewers       *viewers.Service
	health        *health.Service
	threads       *conversations.Service
	findingURL    func(context.Context, answers.Answer) string
	liveText      *livetext.Store
}

func newContent(ctx context.Context, c *core) (*contentServices, error) {
	auditReader := trail.NewReader(c.database, c.logger)
	slots, err := c.files.newSlots(ctx, c.cfg, c.registry, c.dial, c.membership.Share, auditReader, c.logger)
	if err != nil {
		return nil, err
	}
	c.metrics.DatasourceSlots(func() []metrics.SlotUsage { return slotUsage(slots) })

	runner := queryproxy.NewRunner(c.registry, c.logger, queryproxy.WithSlots(slots), queryproxy.WithMetrics(c.metrics.Proxy()))
	dashboardsService := dashboards.New(c.database, runner, c.folders, c.logger)
	dashboardsService.SetRelease(Version + " " + Commit)
	knowledgeService := knowledge.New(c.database, c.folders)
	proposalsService := proposals.New(c.database, c.folders, dashboardsService, knowledgeService, c.logger)
	dashboardsService.SetProposer(proposalsService.Propose)
	proposalsService.LoadPrincipalsWith(c.auth.Principal)
	proxyRunner := queryproxy.NewRunner(c.registry, c.logger, queryproxy.WithSlots(slots), queryproxy.WithValueCache(), queryproxy.WithMetrics(c.metrics.Proxy()))
	proxyHandler := proxyhttp.NewHandler(proxyRunner, dashboardsService, dashboardsService, c.folders, c.registry, c.logger)
	directory := services.New(c.database, c.registry, proxyRunner, c.logger)
	signalsService := signals.New(signals.Deps{Datasources: c.registry, Directory: directory, Runner: proxyRunner, Dashboards: signals.ListedDashboards{Lister: dashboardsService}, DB: c.database, Logger: c.logger})

	importsService := imports.New(c.database, dashboardsService, c.folders, c.registry, c.logger)
	annotationsService := annotations.New(c.database, c.folders, annotations.WithPanels(dashboardsService))
	alertsService := alerts.New(c.database, c.folders)
	activityStore := activity.NewStore(c.database, c.folders)
	linkBase := links.NewBase(c.cfg.PublicURL, c.sets.Served, c.multi)
	searchService := search.New(c.database, c.folders, linkBase)
	savedSearchesService := savedsearches.New(c.database, c.folders, c.registry, linkBase, c.logger)
	observationsService := observations.New(c.database, c.folders, proxyHandler, linkBase, c.logger, observations.WithOutputs(dashboardsService, annotationsService), observations.WithPlacement(dashboardsService.Placement()))
	trashService := trash.New(c.database, c.folders, dashboardsService, observationsService, c.settings)
	findingsService, err := answers.New(c.database, c.folders, dashboardsService, observationsService, c.logger)
	if err != nil {
		return nil, described("findings_setup_failed", err)
	}
	observationsService.ReadAnswersWith(findingsService.OfRun)
	publicLinks := public.New(c.database, c.folders, dashboardsService, c.registry, linkBase, c.logger, public.WithRCAs(observationsService), public.WithVariableOptions(proxyHandler))
	viewersService := viewers.New(c.database)
	healthService := health.New(health.Deps{DB: c.database, Runner: runner, Access: c.folders, Links: linkBase, Logger: c.logger, Job: healthJob})
	threadsService := conversations.NewService(c.database, c.folders, dashboardsService, annotationsService, observationsService, proposalsService)
	proposalsService.OnClosed(threadsService)
	findingsService.ReadThreadsWith(threadsService.ReadableMessages)
	findingsService.NameDatasourcesWith(readableDatasourceNames(c.registry))
	findingsService.ResolveExistingWith(searchService)
	findingURL := savedFindingURL(linkBase)
	liveText := livetext.New(c.database)
	return &contentServices{
		core:          c,
		auditReader:   auditReader,
		slots:         slots,
		runner:        runner,
		proxyRunner:   proxyRunner,
		proxy:         proxyHandler,
		dashboards:    dashboardsService,
		proposals:     proposalsService,
		signals:       signalsService,
		imports:       importsService,
		annotations:   annotationsService,
		alerts:        alertsService,
		knowledge:     knowledgeService,
		alertRules:    alertrules.New(alertrules.Deps{DB: c.database, Alerts: alertsService, Signals: signalsService, Panels: alertrules.Panels{Dashboards: dashboardsService, Folders: c.folders, Runner: runner}, Logger: c.logger}),
		activity:      activityStore,
		links:         linkBase,
		search:        searchService,
		savedSearches: savedSearchesService,
		services:      directory,
		observations:  observationsService,
		trash:         trashService,
		findings:      findingsService,
		publicLinks:   publicLinks,
		viewers:       viewersService,
		health:        healthService,
		threads:       threadsService,
		findingURL:    findingURL,
		liveText:      liveText,
	}, nil
}
