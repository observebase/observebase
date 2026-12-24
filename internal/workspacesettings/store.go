package workspacesettings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	SourceEnvironment = "environment"
	SourceWorkspace   = "workspace"
	SourceDefault     = "default"
)

type Store struct {
	db          *db.DB
	logger      *slog.Logger
	environment map[string]string
	installOff  bool
	whenOff     func(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint) error
}

type Option func(*Store)

func WithBuiltinAgentOffForInstall() Option {
	return func(s *Store) { s.installOff = true }
}

func (s *Store) WhenBuiltInAgentTurnedOff(fn func(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint) error) {
	s.whenOff = fn
}

func New(database *db.DB, logger *slog.Logger, environment map[string]string, opts ...Option) *Store {
	s := &Store{db: database, logger: logger, environment: environment}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *Store) For(ctx context.Context) (config.WorkspaceSettings, error) {
	rows, err := s.db.Queries().ListWorkspaceSettings(ctx)
	if err != nil {
		return config.WorkspaceSettings{}, fmt.Errorf("read the workspace settings: %w", err)
	}
	settings := config.DefaultWorkspaceSettings()
	for _, row := range rows {
		next, err := withRow(settings, row.Key, row.Value)
		switch {
		case errors.Is(err, config.ErrUnknownWorkspaceSetting):
			continue
		case err != nil:
			s.logger.WarnContext(ctx, "stored workspace setting ignored", logattrs.Failure("workspace_setting_invalid", err, slog.String("setting", row.Key))...)
			next = s.fallback(ctx, settings, row.Key)
		}
		settings = next
	}
	settings.BuiltinAgent = settings.BuiltinAgent && !s.installOff
	return settings.Capped(), nil
}

func withRow(settings config.WorkspaceSettings, key, raw string) (config.WorkspaceSettings, error) {
	if slices.Contains(config.WorkspaceLimitKeys(), key) {
		return settings.WithLimit(key, raw)
	}
	return settings.With(key, raw)
}

func (s *Store) fallback(ctx context.Context, settings config.WorkspaceSettings, key string) config.WorkspaceSettings {
	current, ok := workspace.From(ctx)
	if !ok || current.ID != workspace.Default().ID {
		return settings
	}
	raw, given := s.environment[key]
	if !given {
		return settings
	}
	if next, err := settings.With(key, raw); err == nil {
		return next
	}
	return settings
}

func (s *Store) SeedFromEnvironment(ctx context.Context) error {
	keys := slices.AppendSeq(make([]string, 0, len(s.environment)), maps.Keys(s.environment))
	slices.Sort(keys)
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.LockWorkspaceSettings(ctx); err != nil {
			return err
		}
		for _, key := range keys {
			if err := q.UpsertWorkspaceSetting(ctx, dbsqlc.UpsertWorkspaceSettingParams{Key: key, Value: s.environment[key], Source: SourceEnvironment}); err != nil {
				return err
			}
		}
		return q.DeleteWorkspaceSettingsFromEnvironmentExcept(ctx, keys)
	})
	if err != nil {
		return fmt.Errorf("store the environment's workspace settings: %w", err)
	}
	return nil
}
