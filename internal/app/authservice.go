package app

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/workspace"
)

func rolePolicyOf(cfg config.Config) (auth.RolePolicy, error) {
	policy := auth.RolePolicy{AdminEmails: cfg.AdminEmails}
	for _, entry := range cfg.OIDCGroupRoles {
		role, ok := auth.ParseRole(entry.Role)
		if !ok {
			return auth.RolePolicy{}, fmt.Errorf("OBSERVEBASE_OIDC_GROUP_ROLES: unknown role %q", entry.Role)
		}
		policy.GroupRoles = append(policy.GroupRoles, auth.GroupRole{Group: entry.Group, Role: role, Workspace: entry.Workspace})
	}
	return policy, nil
}

func fileAccounts(accounts []config.ServiceAccount) []auth.FileAccount {
	out := make([]auth.FileAccount, len(accounts))
	for i, a := range accounts {
		out[i] = auth.FileAccount{Name: a.Name, Role: a.Role, Description: a.Description, TakesRuns: a.TakesRuns, TakesA2A: a.TakesA2A, Key: a.Key}
	}
	return out
}

func newAuthService(ctx context.Context, cfg config.Config, queries *dbsqlc.Queries, served *workspace.Served, multi bool, share func(total int) int, builtinAgent func(context.Context) bool, features func(context.Context) auth.Features, dial egress.DialFunc, logger *slog.Logger) (*auth.Service, error) {
	rolePolicy, err := rolePolicyOf(cfg)
	if err != nil {
		return nil, described("invalid_config", err)
	}
	service, err := auth.New(auth.Config{
		PublicURL:           cfg.PublicURL,
		IssuerURL:           cfg.OIDCIssuerURL,
		InternalURL:         cfg.OIDCInternalURL,
		ClientID:            cfg.OIDCClientID,
		ClientSecret:        cfg.OIDCClientSecret.Reveal(),
		SessionTTL:          cfg.SessionTTL,
		CLISessionTTL:       cfg.CLISessionTTL,
		AllowedEmailDomains: cfg.AllowedEmailDomains,
		AllowAnyEmailDomain: cfg.AllowAnyEmailDomain,
		ProviderName:        cfg.AuthProviderName,
		RolePolicy:          rolePolicy,
		Version:             Version,
		Multi:               multi,
		Served:              served,
		Share:               share,
		BuiltinAgent:        builtinAgent,
		Features:            features,
		Dial:                dial,
	}, queries, logger)
	if err != nil {
		return nil, withheld("auth_setup_failed", err)
	}
	if cfg.BrowserSignIn {
		logger.Info("oidc login configured", slog.String("oidc_issuer", cfg.OIDCIssuerURL))
	}
	if cfg.AllowAnyEmailDomain {
		logger.Warn("all identity-provider accounts may sign in")
	}
	return service, nil
}
