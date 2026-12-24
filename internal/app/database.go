package app

import (
	"context"
	"errors"
	"log/slog"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/placement"
	"github.com/observebase/observebase/internal/runevents"
	"github.com/observebase/observebase/internal/server"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspaces"
	"github.com/observebase/observebase/internal/workspacesettings"
	"github.com/observebase/observebase/pkg/extension"
)

func fileAdminsOnly(sources []config.Datasource) []string {
	var uids []string
	for _, ds := range sources {
		if ds.Audience == datasource.AudienceAdmins {
			uids = append(uids, ds.UID)
		}
	}
	return uids
}

func warnExposedAppDatasources(ctx context.Context, q *dbsqlc.Queries, sources []config.Datasource, logger *slog.Logger) {
	exposed, err := placement.ExposedAppDatasources(ctx, q, fileAdminsOnly(sources))
	if err != nil {
		logger.Warn("admins only datasources not checked", logattrs.Failure("datasource_audience_check_failed", err)...)
		return
	}
	for _, e := range exposed {
		logger.Warn("admins only datasource read outside admins only folders",
			slog.String("datasource_uid", e.Datasource), slog.Int("shared_items", e.Shared), slog.Int("personal_items", e.Personal))
	}
}

func checkDatabase(ctx context.Context, q *dbsqlc.Queries, sources []config.Datasource, logger *slog.Logger) (workspace.Workspace, error) {
	if err := checkFileAudiences(ctx, q, sources); err != nil {
		return workspace.Workspace{}, err
	}
	warnExposedAppDatasources(ctx, q, sources, logger)
	instance, err := q.GetInstance(ctx)
	if err != nil {
		return workspace.Workspace{}, withheld("instance_lookup_failed", err)
	}
	ws, err := workspace.LoadDefault(ctx, q)
	if err != nil {
		return workspace.Workspace{}, withheld("workspace_lookup_failed", err)
	}
	logger.Info("database ready", slog.String("instance_id", instance.ID.String()), slog.String("workspace_id", ws.ID.String()))
	return ws, nil
}

func servedAtBoot(ctx context.Context, q *dbsqlc.Queries) (workspaces.Sets, error) {
	rows, err := q.ListWorkspaces(ctx)
	if err != nil {
		return workspaces.Sets{}, withheld("workspace_lookup_failed", err)
	}
	sets := workspaces.NewSets()
	for _, row := range sets.Track(rows) {
		sets.Served.Serve(workspace.Workspace{ID: row.ID.Bytes}, row.Slug)
	}
	return sets, nil
}

func usesWorkspaceBases(edition extension.Edition, served *workspace.Served) bool {
	return edition.MultiWorkspace || len(served.All()) > 1
}

func rowSecurity(ctx context.Context, database *db.DB, logger *slog.Logger) string {
	enforced, err := database.RowSecurityEnforced(ctx)
	if err != nil {
		logger.WarnContext(ctx, "row security not measured", logattrs.Failure("row_security_unmeasured", err)...)
		return "unknown"
	}
	logger.InfoContext(ctx, "row security", slog.Bool("enforced", enforced))
	if enforced {
		return "enforced"
	}
	return "not_enforced"
}

func checkFileAudiences(ctx context.Context, q *dbsqlc.Queries, sources []config.Datasource) error {
	err := placement.CheckFileAudiences(ctx, q, fileAdminsOnly(sources))
	var misplaced *placement.MisplacedError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &misplaced):
		return &exitError{code: "datasource_audience_refused", detail: misplaced.Error(), cause: err,
			attrs: []any{slog.String("datasource_uid", misplaced.Datasource), slog.Int("count", misplaced.Shared+misplaced.Personal)}}
	}
	return withheld("datasource_audience_check_failed", err)
}

func seedSettings(ctx context.Context, settings *workspacesettings.Store, kept *workspace.Served) error {
	for _, w := range kept.All() {
		if err := settings.SeedFromEnvironment(workspace.With(ctx, w)); err != nil {
			return err
		}
	}
	return nil
}

type bootWorkspaces struct {
	first workspace.Workspace
	sets  workspaces.Sets
	multi bool
}

func prepareDatabase(ctx context.Context, database *db.DB, settings *workspacesettings.Store, cfg config.Config, set extension.Set, logger *slog.Logger, phases *server.Phases) ([]db.AppliedMigration, bootWorkspaces, error) {
	phases.Enter(server.PhaseMigrating)
	var boot bootWorkspaces
	applied, err := database.Migrate(ctx)
	if err != nil {
		return applied, boot, migrationExit(err)
	}
	edition, err := configureEdition(ctx, set, cfg, database, logger)
	if err != nil {
		return applied, boot, err
	}
	boot.multi = edition.MultiWorkspace
	ws, err := checkDatabase(ctx, database.Queries(), cfg.Datasources, logger)
	if err != nil {
		return applied, boot, err
	}
	sets, err := servedAtBoot(workspace.With(ctx, ws), database.Queries())
	if err != nil {
		return applied, boot, err
	}
	if err := seedSettings(ctx, settings, sets.Kept); err != nil {
		return applied, boot, withheld("workspace_settings_failed", err)
	}
	phases.Enter(server.PhaseProvisioning)
	return applied, bootWorkspaces{first: ws, sets: sets, multi: usesWorkspaceBases(edition, sets.Served)}, nil
}

func recordAppliedBeforeExit(ctx context.Context, logger *slog.Logger, recorder *audit.Recorder, applied []db.AppliedMigration, exit error) error {
	if len(applied) > 0 {
		prepareAuditPartitions(ctx, recorder, logger)
		recordMigrations(ctx, logger, applied)
	}
	return exit
}

func prepareAuditPartitions(ctx context.Context, recorder *audit.Recorder, logger *slog.Logger) {
	if err := recorder.PartitionJob()(ctx); err != nil {
		logger.Warn("audit partitions not prepared", logattrs.Failure("audit_partitions_failed", err)...)
	}
}

func prepareRunEventPartitions(ctx context.Context, partitions *runevents.Partitions, logger *slog.Logger) {
	if err := partitions.Job()(ctx); err != nil {
		logger.Warn("run event partitions not prepared", logattrs.Failure("run_event_partitions_failed", err)...)
	}
}

func poolFloor(workers int) int { return 2*workers + 8 }
