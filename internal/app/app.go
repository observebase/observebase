package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/observebase/observebase/internal/accessrequests"
	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource/provision"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/fleet"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/metrics"
	"github.com/observebase/observebase/internal/runevents"
	"github.com/observebase/observebase/internal/server"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacesettings"
	"github.com/observebase/observebase/pkg/extension"
)

var (
	Version = "dev"
	Commit  = "unknown"
)

const connectTimeout = 30 * time.Second

func Run(ctx context.Context, set extension.Set) error {
	cfg, err := loadSettings(set)
	if err != nil {
		return err
	}
	logger := newLogger(cfg)
	slog.SetDefault(logger)
	phases := server.StartPhases(logger, slog.String("version", Version), slog.String("commit", Commit))
	defer phases.Enter(server.PhaseStopped)

	dial := egress.NewDialer(cfg.OutboundProxy, egress.PrivateTargets{}, logger)
	registry, err := provision.Build(logger, cfg.Datasources, dial)
	if err != nil {
		return datasourcesExit(err)
	}
	defer func() { _ = registry.Close() }()
	logDatasources(cfg, logger)

	serverMetrics := metrics.New()
	serverMetrics.ServerPhase(server.PhaseNames(), func() string { return string(phases.Current()) })

	module := newAgentModule(cfg)
	runtimeWanted, err := module.checkModel(cfg, logger)
	if err != nil {
		return err
	}
	sidecar, err := prepareAgentRuntime(cfg, runtimeWanted, serverMetrics.ModelCalls(), logger)
	if err != nil {
		return err
	}
	warnOptInLogging(logger, cfg)

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop)

	connectCtx, cancelConnect := context.WithTimeout(ctx, connectTimeout)
	database, err := db.Open(connectCtx, db.Config{URL: cfg.DatabaseURL, DirectURL: cfg.DatabaseDirectURL, MaxConnsFloor: poolFloor(cfg.Agent.Workers), MigrationSets: set.Migrations}, logger)
	cancelConnect()
	if err != nil {
		return databaseExit(cfg, err)
	}
	defer database.Close()
	serverMetrics.Pool(database.Stat)

	ctx = workspace.With(ctx, workspace.Default())
	workspaceSettings := workspacesettings.New(database, logger, cfg.WorkspaceFromEnv, module.settingsOptions()...)
	module = module.inWorkspaces(workspaceSettings)
	features := newFeatureSwitches(workspaceSettings)
	appliedMigrations, boot, prepareErr := prepareDatabase(ctx, database, workspaceSettings, cfg, set, logger, phases)

	serverID := instanceID()
	auditMetrics := serverMetrics.Audit()
	recorder := audit.New(audit.Config{
		DB: database, Server: serverID, Version: Version, Metrics: auditMetrics, Retention: cfg.AuditRetention, Logger: logger, Multi: boot.multi,
	})
	audit.Install(recorder)
	if prepareErr != nil {
		return recordAppliedBeforeExit(ctx, logger, recorder, appliedMigrations, prepareErr)
	}
	ws, sets := boot.first, boot.sets
	private := egress.PrivateTargets{Limited: boot.multi, Networks: cfg.PrivateNetworks}
	ctx = workspace.With(ctx, ws)
	readyDetails := map[string]string{"row_security": rowSecurity(ctx, database, logger)}
	prepareAuditPartitions(ctx, recorder, logger)
	runEvents := runevents.New(database, cfg.RunEventsRetention)
	prepareRunEventPartitions(ctx, runEvents, logger)
	untilServed := context.WithoutCancel(ctx)
	stopAudit := startBackground(untilServed, "audit writer", recorder.Run, logger)
	defer stopAudit()
	recordMigrations(ctx, logger, appliedMigrations)
	membership := fleet.New(database, serverID, Version, logger)
	serverMetrics.Fleet(membership.Live)
	stopFleet := startFleet(ctx, membership, logger)
	defer stopFleet()

	authService, err := newAuthService(ctx, cfg, database.Queries(), sets.Served, boot.multi, membership.Share, module.enabled, features.offered, dial, logger)
	if err != nil {
		return err
	}
	folderAccess := folders.NewAccess(database)
	folderAccess.RecordChanges(activity.FolderChanges{})
	accessRequests := accessrequests.New(database, folderAccess)
	authService.RecordChanges(database, accessrequests.ChangeLog{ChangeLog: activity.AuthChanges{}, Requests: accessRequests})
	keyring, files, err := reconcileStartup(ctx, database, authService, sets.Served, cfg, logger)
	if err != nil {
		return err
	}

	content, err := newContent(ctx, &core{
		cfg:            cfg,
		logger:         logger,
		phases:         phases,
		dial:           dial,
		registry:       registry,
		metrics:        serverMetrics,
		module:         module,
		sidecar:        sidecar,
		features:       features,
		database:       database,
		settings:       workspaceSettings,
		serverID:       serverID,
		auditMetrics:   auditMetrics,
		recorder:       recorder,
		workspace:      ws,
		sets:           sets,
		multi:          boot.multi,
		private:        private,
		runEvents:      runEvents,
		readyDetails:   readyDetails,
		membership:     membership,
		auth:           authService,
		folders:        folderAccess,
		accessRequests: accessRequests,
		keyring:        keyring,
		files:          files,
		set:            set,
	})
	if err != nil {
		return err
	}
	agents := newAgents(content)

	var stopping stops
	defer stopping.run()
	loops := startAgentLoops(ctx, agents, &stopping)
	edition, err := startEdition(ctx, loops)
	if err != nil {
		return err
	}
	jobs, err := startJobs(ctx, edition, &stopping)
	if err != nil {
		return err
	}
	connected, err := startIntegrations(ctx, jobs, &stopping)
	if err != nil {
		return err
	}
	handler, err := newHandler(connected.serverOptions(ctx), edition.parts)
	if err != nil {
		return err
	}
	logSetupLink(ctx, authService, logger)
	return serveRecorded(ctx, logger, phases, cfg, serverID, serverMetrics.Handler(), handler, loops.startHarness, loops.broker.Close)
}

func instanceID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "server"
	}
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	return host + "-" + hex.EncodeToString(suffix)
}

func newLogger(cfg config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	if cfg.LogFormat == config.LogFormatText {
		return slog.New(workspace.LogHandler(slog.NewTextHandler(os.Stderr, opts)))
	}
	return slog.New(workspace.LogHandler(slog.NewJSONHandler(os.Stderr, opts)))
}
