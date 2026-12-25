package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/scheduler"
	"github.com/observebase/observebase/internal/server"
	"github.com/observebase/observebase/internal/users"
	"github.com/observebase/observebase/internal/workspaces"
	"github.com/observebase/observebase/pkg/extension"
)

var reservedMountPaths = []string{"/", "/healthz", "/readyz"}

func loadSettings(set extension.Set) (config.Config, error) {
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return config.Config{}, described("invalid_config", err)
	}
	if err := set.Validate(); err != nil {
		return config.Config{}, described("extension_invalid", err)
	}
	if set.Start == nil {
		return cfg, refuseUnreadSignIn(cfg, extension.Parts{})
	}
	return cfg, nil
}

func refuseUnreadSignIn(cfg config.Config, parts extension.Parts) error {
	if parts.SignIn != nil {
		return nil
	}
	if err := cfg.UnreadSignInSettings(); err != nil {
		return described("invalid_config", err)
	}
	return nil
}

func configureEdition(ctx context.Context, set extension.Set, cfg config.Config, database *db.DB, logger *slog.Logger) (extension.Edition, error) {
	if set.Configure == nil {
		return extension.Edition{}, nil
	}
	edition, err := set.Configure(ctx, extension.ConfigureEnv{Lookup: config.EditionLookup(cfg.Lookup), DB: database, Logger: logger})
	if err != nil {
		return extension.Edition{}, withheld("extension_configure_failed", err)
	}
	return edition, nil
}

func editionEnv(logger *slog.Logger, database *db.DB, authService *auth.Service, cfg config.Config, serverID string, several *workspaces.Service) extension.Env {
	var own *url.URL
	if cfg.PublicURL != nil {
		copied := *cfg.PublicURL
		own = &copied
	}
	return extension.Env{
		Logger: logger, DB: database, ServerID: serverID, PublicURL: own, Workspaces: several,
		InstallAudit: trail.NewInstallHandler(trail.NewInstallReader(database, logger), logger),
		Usage:        users.NewUsage(database),
		Provisioning: users.NewAccounts(database, authService).Provisioning(),
		UserGroups:   users.NewProvisionedGroups(database),
		AuditTrail:   trail.NewCommitted(database, cfg.AuditRetention),
	}
}

func startExtension(ctx context.Context, cfg config.Config, set extension.Set, env extension.Env) (extension.Parts, error) {
	if set.Start == nil {
		return extension.Parts{}, nil
	}
	parts, err := set.Start(ctx, env)
	if err != nil {
		return extension.Parts{}, withheld("extension_start_failed", err)
	}
	if err := parts.Validate(); err != nil {
		return extension.Parts{}, described("extension_invalid", err)
	}
	if err := refuseUnreadSignIn(cfg, parts); err != nil {
		return extension.Parts{}, err
	}
	env.Logger.Info("extension started", slog.String("extension", set.Name))
	return parts, nil
}

func startLoops(ctx context.Context, extensionName string, loops []extension.Loop, logger *slog.Logger) func() {
	loopCtx, cancel := context.WithCancel(ctx)
	var running sync.WaitGroup
	for _, loop := range loops {
		running.Go(func() { loop.Run(loopCtx) })
	}
	return func() {
		cancel()
		stopped := make(chan struct{})
		go func() {
			running.Wait()
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-time.After(shutdownTimeout):
			logger.Warn("extension loops did not stop in time", slog.String("extension", extensionName))
		}
	}
}

func registerJobs(jobs *scheduler.Scheduler, extra []extension.Job) error {
	for _, job := range extra {
		if jobs.Registered(job.Name) {
			return described("extension_invalid", fmt.Errorf("job %q is already a job of the server", job.Name))
		}
		jobs.Register(job.Name, job.Every, job.Run)
	}
	return nil
}

func newHandler(opts server.Options, parts extension.Parts) (http.Handler, error) {
	if err := checkNamesAreFree(opts, parts); err != nil {
		return nil, described("extension_invalid", err)
	}
	var routeFailed bool
	registrars := make([]server.Registrar, len(parts.API))
	for i, r := range parts.API {
		registrars[i] = guardedRegistrar{inner: r, failed: &routeFailed}
	}
	opts.API = slices.Concat(opts.API, registrars)
	opts.Mounts = slices.Concat(opts.Mounts, parts.Mounts)
	opts.Readiness = slices.Concat(opts.Readiness, parts.Readiness)
	handler, err := server.New(opts)
	switch {
	case routeFailed:
		return nil, described("extension_invalid", errors.New("an extension route could not be registered, usually because the server already serves its path"))
	case err != nil:
		return nil, described("http_setup_failed", err)
	}
	return handler, nil
}

func checkNamesAreFree(opts server.Options, parts extension.Parts) error {
	paths := make(map[string]bool, len(reservedMountPaths)+len(opts.Mounts))
	for _, path := range reservedMountPaths {
		paths[path] = true
	}
	for _, m := range opts.Mounts {
		paths[m.Path] = true
	}
	checks := make(map[string]bool, len(opts.Readiness))
	for _, c := range opts.Readiness {
		checks[c.Name] = true
	}
	var errs []error
	for _, m := range parts.Mounts {
		if paths[m.Path] {
			errs = append(errs, fmt.Errorf("mount path %q is already served by the server", m.Path))
		}
	}
	for _, c := range parts.Readiness {
		if checks[c.Name] {
			errs = append(errs, fmt.Errorf("readiness check %q is already a check of the server", c.Name))
		}
	}
	return errors.Join(errs...)
}

type guardedRegistrar struct {
	inner  extension.Registrar
	failed *bool
}

func (g guardedRegistrar) Register(api auth.Routes) {
	defer func() {
		if recover() != nil {
			*g.failed = true
		}
	}()
	g.inner.Register(api)
}

type startedEdition struct {
	*agentLoops
	workspaces *workspaces.Service
	parts      extension.Parts
}

func startEdition(ctx context.Context, a *agentLoops) (*startedEdition, error) {
	workspacesService := workspaces.New(a.database, a.auth, a.keyring, a.sets, a.logger)
	parts, err := startExtension(ctx, a.cfg, a.set, editionEnv(a.logger, a.database, a.auth, a.cfg, a.serverID, workspacesService))
	if err != nil {
		return nil, err
	}
	a.auth.GuardRolesWith(parts.RoleGuard)
	a.auth.SignInWith(parts.SignIn)
	a.auth.OfferAuditor(parts.Auditor)
	a.registry.GrantWith(parts.DatasourceGrants)
	a.actionRequests.ApproveUnder(parts.ActionPolicy)
	a.auth.LogSignIn(ctx)
	return &startedEdition{agentLoops: a, workspaces: workspacesService, parts: parts}, nil
}
