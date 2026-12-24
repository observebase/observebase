package app

import (
	"context"
	"log/slog"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/provision"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/inboundmcp"
	"github.com/observebase/observebase/internal/modelproviders"
	dashprovision "github.com/observebase/observebase/internal/provision"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/secretkeys"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacesettings"
)

type workspaceFiles struct {
	served       []workspace.Workspace
	files        map[uuid.UUID]config.WorkspaceFiles
	targets      []dashprovision.Target
	builtinAgent bool
}

func loadWorkspaceFiles(ctx context.Context, database *db.DB, served *workspace.Served, cfg config.Config, lookup func(string) (string, bool)) (workspaceFiles, error) {
	out := workspaceFiles{served: served.All(), files: map[uuid.UUID]config.WorkspaceFiles{}, builtinAgent: cfg.BuiltinAgent}
	for _, w := range out.served {
		if w.ID == workspace.Default().ID {
			out.files[w.ID] = config.WorkspaceFiles{Dir: cfg.ProvisionDir, Datasources: cfg.Datasources, ServiceAccounts: cfg.ServiceAccounts, MCPSources: cfg.MCPSources, ModelProviders: cfg.ModelProviders, ModelProvidersFile: cfg.ModelProvidersFile}
			out.targets = append(out.targets, dashprovision.Target{Workspace: w, Dir: cfg.ProvisionDir})
			continue
		}
		slug, err := database.Queries().GetWorkspaceSlug(ctx, pgtype.UUID{Bytes: w.ID, Valid: true})
		if err != nil {
			return workspaceFiles{}, withheld("workspace_lookup_failed", err)
		}
		files, err := config.LoadWorkspaceFiles(lookup, cfg.ProvisionDir, slug)
		if err != nil {
			return workspaceFiles{}, described("workspace_files_invalid", err)
		}
		out.files[w.ID] = files
		out.targets = append(out.targets, dashprovision.Target{Workspace: w, Dir: files.Dir})
	}
	return out, nil
}

func (f workspaceFiles) others() []workspace.Workspace {
	var out []workspace.Workspace
	for _, w := range f.served {
		if w.ID != workspace.Default().ID {
			out = append(out, w)
		}
	}
	return out
}

func (f workspaceFiles) newSlots(ctx context.Context, cfg config.Config, registry *datasource.Registry, dial egress.DialFunc, share func(total int) int, auditReader *trail.Reader, logger *slog.Logger) (*queryproxy.Slots, error) {
	slots := queryproxy.NewSlots(maxConcurrentQueries(cfg.Datasources), share)
	if err := f.addDatasources(ctx, registry, dial, slots, logger); err != nil {
		return nil, err
	}
	if err := addAuditDatasource(registry, slots, auditReader, logger); err != nil {
		return nil, described("audit_datasource_failed", err)
	}
	return slots, nil
}

func (f workspaceFiles) addDatasources(ctx context.Context, registry *datasource.Registry, dial egress.DialFunc, slots *queryproxy.Slots, logger *slog.Logger) error {
	for _, w := range f.others() {
		wctx := datasource.WithAccess(workspace.With(ctx, w), datasource.Access{System: true})
		sources := f.files[w.ID].Datasources
		if err := provision.AddWorkspaceFiles(wctx, registry, notYetAdded(wctx, registry, sources), dial); err != nil {
			return datasourcesExit(err)
		}
		for uid, total := range maxConcurrentQueries(sources) {
			slots.SetTotal(wctx, uid, total)
		}
		logger.InfoContext(wctx, "workspace datasources configured", slog.Int("count", len(sources)))
	}
	return nil
}

func notYetAdded(ctx context.Context, registry *datasource.Registry, sources []config.Datasource) []config.Datasource {
	return slices.DeleteFunc(slices.Clone(sources), func(src config.Datasource) bool {
		in, err := registry.Describe(ctx, src.UID)
		return err == nil && in.Source == datasource.SourceFile
	})
}

func (f workspaceFiles) reconcile(ctx context.Context, database *db.DB, authService *auth.Service, key sealed.Sealer, providers *modelproviders.Service, logger *slog.Logger) error {
	for _, w := range f.served {
		wctx := workspace.With(ctx, w)
		files := f.files[w.ID]
		if err := database.WithSessionLock(wctx, "service_accounts", func(ctx context.Context) error {
			return authService.EnsureProvisioned(ctx, fileAccounts(files.ServiceAccounts))
		}); err != nil {
			return serviceAccountsExit(err)
		}
		if err := database.WithSessionLock(wctx, "mcp_sources", func(ctx context.Context) error {
			return inboundmcp.New(inboundmcp.Deps{DB: database, Key: key}).Provision(ctx, files.MCPSources)
		}); err != nil {
			return mcpSourcesExit(err)
		}
		if !f.builtinAgent {
			if files.ModelProviders != nil {
				logger.WarnContext(wctx, "a model providers file is skipped because the built-in agent is off", slog.String("file", files.ModelProvidersFile))
			}
			continue
		}
		if err := database.WithSessionLock(wctx, "model_providers", func(ctx context.Context) error {
			return providers.Provision(ctx, files.ModelProviders)
		}); err != nil {
			return modelProvidersExit(files.ModelProvidersFile, err)
		}
	}
	return nil
}

func (f workspaceFiles) approveListed(ctx context.Context, on func(context.Context) bool, service *inboundmcp.Service, logger *slog.Logger) {
	for _, w := range f.served {
		wctx := workspace.With(ctx, w)
		if !on(wctx) {
			continue
		}
		if err := service.ApproveListed(wctx, f.files[w.ID].MCPSources); err != nil && ctx.Err() == nil {
			logger.ErrorContext(wctx, "MCP source approvals from the provisioning file failed", slog.String("failure", err.Error()))
		}
	}
}

type admission struct {
	db          *db.DB
	cfg         config.Config
	lookup      func(string) (string, bool)
	auth        *auth.Service
	keyring     *secretkeys.Keyring
	registry    *datasource.Registry
	dial        egress.DialFunc
	slots       *queryproxy.Slots
	provisioner *dashprovision.Set
	mcpSources  *inboundmcp.Service
	providers   *modelproviders.Service
	settings    *workspacesettings.Store
	logger      *slog.Logger
}

func (a admission) admit(ctx context.Context, w workspace.Workspace, slug string) error {
	wctx := workspace.With(ctx, w)
	if err := a.settings.SeedFromEnvironment(wctx); err != nil {
		return err
	}
	if err := a.keyring.Ensure(wctx); err != nil {
		return err
	}
	files, err := config.LoadWorkspaceFiles(a.lookup, a.cfg.ProvisionDir, slug)
	if err != nil {
		return err
	}
	one := workspaceFiles{served: []workspace.Workspace{w}, files: map[uuid.UUID]config.WorkspaceFiles{w.ID: files}, builtinAgent: a.cfg.BuiltinAgent}
	if err := one.reconcile(ctx, a.db, a.auth, a.keyring, a.providers, a.logger); err != nil {
		return err
	}
	if err := one.addDatasources(ctx, a.registry, a.dial, a.slots, a.logger); err != nil {
		return err
	}
	a.provisioner.Add(dashprovision.Target{Workspace: w, Dir: files.Dir})
	one.approveListed(ctx, newFeatureSwitches(a.settings).mcpSources.on, a.mcpSources, a.logger)
	return nil
}
