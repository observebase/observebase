package app

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource/provision"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/inboundmcp"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/modelproviders"
)

type exitError struct {
	code   string
	detail string
	attrs  []any
	cause  error
}

func (e *exitError) Error() string { return e.code }

func (e *exitError) Unwrap() error { return e.cause }

func withheld(code string, cause error) error {
	return &exitError{code: code, cause: cause}
}

func described(code string, cause error) error {
	return &exitError{code: code, detail: cause.Error(), cause: cause}
}

func databaseExit(cfg config.Config, err error) error {
	direct := errors.Is(err, db.ErrDirectURL)
	var parseErr *pgconn.ParseConfigError
	switch {
	case errors.Is(err, db.ErrDirectURLMismatch):
		return &exitError{code: "database_direct_url_mismatch", detail: "OBSERVEBASE_DATABASE_DIRECT_URL reaches a different database than OBSERVEBASE_DATABASE_URL", cause: err}
	case direct && errors.As(err, &parseErr):
		return &exitError{code: "invalid_database_direct_url", detail: "OBSERVEBASE_DATABASE_DIRECT_URL is not a valid PostgreSQL connection string", cause: err}
	case errors.As(err, &parseErr):
		return &exitError{code: "invalid_database_url", detail: "OBSERVEBASE_DATABASE_URL is not a valid PostgreSQL connection string", cause: err}
	}
	databaseURL := cfg.DatabaseURL
	if direct {
		databaseURL = cfg.DatabaseDirectURL
	}
	exit := &exitError{code: "database_unavailable", cause: err}
	if connCfg, parseErr := pgconn.ParseConfig(databaseURL); parseErr == nil {
		exit.attrs = []any{slog.String("db_host", connCfg.Host), slog.Int("db_port", int(connCfg.Port))}
	}
	if direct {
		exit.attrs = append(exit.attrs, slog.String("connection", "direct"))
	}
	return exit
}

func datasourcesExit(err error) error {
	exit := &exitError{code: "datasources_failed", cause: err}
	var buildErr *provision.BuildError
	if errors.As(err, &buildErr) {
		exit.attrs = []any{slog.String("datasource_uid", buildErr.UID)}
		exit.detail = buildErr.Message
	}
	return exit
}

func serviceAccountsExit(err error) error {
	exit := &exitError{code: "service_accounts_failed", cause: err}
	var refused *auth.ProvisionRefusedError
	if errors.As(err, &refused) {
		exit.detail = refused.Error()
	}
	return exit
}

func mcpSourcesExit(err error) error {
	var invalid *inboundmcp.InvalidError
	switch {
	case errors.As(err, &invalid), errors.Is(err, inboundmcp.ErrUIDTaken), errors.Is(err, inboundmcp.ErrNoSecretKey), errors.Is(err, inboundmcp.ErrTooMany):
		return described("mcp_sources_failed", err)
	}
	return withheld("mcp_sources_failed", err)
}

func modelProvidersExit(path string, err error) error {
	var invalid *modelproviders.InvalidError
	if path != "" {
		err = fmt.Errorf("%s: %w", path, err)
	}
	switch {
	case errors.As(err, &invalid), errors.Is(err, modelproviders.ErrNoSecretKey), errors.Is(err, modelproviders.ErrTooMany):
		return described("model_providers_failed", err)
	}
	return withheld("model_providers_failed", err)
}

func migrationExit(err error) error {
	if errors.Is(err, db.ErrPrefixInUse) || errors.Is(err, db.ErrPrivateDatabase) {
		return described("migration_failed", err)
	}
	exit := &exitError{code: "migration_failed", cause: err}
	if version, ok := db.FailedMigrationVersion(err); ok {
		exit.attrs = append(exit.attrs, slog.Int64("migration_version", version))
	}
	if set, ok := db.FailedMigrationSet(err); ok {
		exit.attrs = append(exit.attrs, slog.String("migration_set", set))
	}
	return exit
}

func ExitAttrs(err error) []any {
	var exit *exitError
	if !errors.As(err, &exit) {
		return logattrs.Failure("internal", err)
	}
	if exit.detail != "" {
		return append([]any{slog.String("error_code", exit.code), slog.String("detail", exit.detail)}, exit.attrs...)
	}
	return logattrs.Failure(exit.code, exit.cause, exit.attrs...)
}
