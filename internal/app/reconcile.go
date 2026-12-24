package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/modelproviders"
	"github.com/observebase/observebase/internal/secretkeys"
	"github.com/observebase/observebase/internal/workspace"
)

func reconcileStartup(ctx context.Context, database *db.DB, authService *auth.Service, served *workspace.Served, cfg config.Config, logger *slog.Logger) (*secretkeys.Keyring, workspaceFiles, error) {
	keyring, err := openKeyring(ctx, database, cfg, logger)
	if err != nil {
		return nil, workspaceFiles{}, err
	}
	if err := resealStoredSecrets(ctx, keyring, served, logger); err != nil {
		return nil, workspaceFiles{}, err
	}
	if err := verifyDatasourceSecrets(ctx, keyring, served); err != nil {
		return nil, workspaceFiles{}, err
	}
	if err := authService.ReconcileRoles(ctx); err != nil {
		return nil, workspaceFiles{}, withheld("role_reconcile_failed", err)
	}
	files, err := loadWorkspaceFiles(ctx, database, served, cfg, os.LookupEnv)
	if err != nil {
		return nil, workspaceFiles{}, err
	}
	providers := modelproviders.New(modelproviders.Deps{
		DB: database, Key: keyring, Domains: outboundDomains(database, cfg, slog.New(slog.DiscardHandler)), OutboundLocked: cfg.OutboundDomainsLocked,
		Env: catalogueOf(cfg.LLM), Logger: logger,
	})
	return keyring, files, files.reconcile(ctx, database, authService, keyring, providers, logger)
}

func outboundDomains(database *db.DB, cfg config.Config, logger *slog.Logger) *allowlist.Store {
	return allowlist.New(database, allowlist.Lock{Locked: cfg.OutboundDomainsLocked, Domains: cfg.OutboundDomains}, logger)
}

func openKeyring(ctx context.Context, database *db.DB, cfg config.Config, logger *slog.Logger) (*secretkeys.Keyring, error) {
	keyring, err := secretkeys.Open(ctx, database, []byte(cfg.SecretKey.Reveal()), cfg.DataDir, logger)
	var refused *secretkeys.InstallKeyError
	if errors.As(err, &refused) {
		return nil, described("secret_key_unavailable", refused)
	}
	if err != nil {
		return nil, withheld("secret_keys_failed", err)
	}
	return keyring, nil
}

func resealStoredSecrets(ctx context.Context, keyring *secretkeys.Keyring, served *workspace.Served, logger *slog.Logger) error {
	for _, w := range served.All() {
		wctx := workspace.With(ctx, w)
		if err := keyring.Ensure(wctx); err != nil {
			return withheld("secret_keys_failed", err)
		}
		done, err := keyring.Reseal(wctx)
		if err != nil {
			return withheld("secret_keys_failed", err)
		}
		if done.Unreadable > 0 {
			logger.WarnContext(wctx, "stored secrets cannot be read with OBSERVEBASE_SECRET_KEY and were left as they are", slog.Int("count", done.Unreadable))
		}
	}
	return nil
}

const unreadableListed = 5

func verifyDatasourceSecrets(ctx context.Context, keyring *secretkeys.Keyring, served *workspace.Served) error {
	for _, w := range served.All() {
		unreadable, err := keyring.UnreadableDatasourceSecrets(workspace.With(ctx, w))
		if err != nil {
			return withheld("secret_keys_failed", err)
		}
		if len(unreadable) == 0 {
			continue
		}
		listed := make([]string, 0, unreadableListed)
		for _, u := range unreadable[:min(len(unreadable), unreadableListed)] {
			listed = append(listed, u.String())
		}
		return described("sealed_secrets_unreadable", fmt.Errorf("workspace %s holds %d datasource secrets that OBSERVEBASE_SECRET_KEY cannot open, such as %s; start with the key the install was sealed with", w.ID, len(unreadable), strings.Join(listed, ", ")))
	}
	return nil
}
