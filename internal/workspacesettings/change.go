package workspacesettings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	MaxNameRunes                         = 80
	ActionAgentModuleToggle audit.Action = "agent_module.toggle"
)

var (
	ErrNameInvalid       = errors.New("the workspace name must be 1 to 80 characters with no line breaks")
	ErrNothingToChange   = errors.New("nothing to change")
	ErrDailySpendOverCap = errors.New("agent_daily_max_cost_usd is above the daily spend limit set for this workspace")
)

type SetByEnvironmentError struct {
	Key         string
	Environment string
}

func (e *SetByEnvironmentError) Error() string {
	return fmt.Sprintf("%s is set by the server (%s); change it there and restart", e.Key, e.Environment)
}

type UnknownSettingError struct{ Key string }

func (e *UnknownSettingError) Error() string { return fmt.Sprintf("unknown setting %q", e.Key) }

type InvalidValueError struct{ Err error }

func (e *InvalidValueError) Error() string { return e.Err.Error() }
func (e *InvalidValueError) Unwrap() error { return e.Err }

type Entry struct {
	Key         string
	Value       string
	Default     string
	Source      string
	Environment string
}

type Change struct {
	Key   string
	Value *string
}

type Changed struct {
	Set   []string
	Reset []string
}

func (s *Store) Entries(ctx context.Context) ([]Entry, error) {
	rows, err := s.db.Queries().ListWorkspaceSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the workspace settings: %w", err)
	}
	stored := make(map[string]dbsqlc.ListWorkspaceSettingsRow, len(rows))
	for _, row := range rows {
		stored[row.Key] = row
	}
	infos := config.WorkspaceSettingInfos()
	out := make([]Entry, 0, len(infos))
	for _, info := range infos {
		entry := Entry{Key: info.Key, Value: info.Default, Default: info.Default, Source: SourceDefault, Environment: info.Environment}
		if row, ok := stored[info.Key]; ok {
			entry.Value, entry.Source = row.Value, row.Source
		}
		if info.Key == config.KeyBuiltinAgent && s.installOff {
			entry.Value, entry.Source = "off", SourceEnvironment
		}
		out = append(out, entry)
	}
	return out, nil
}

type Applied struct {
	Settings Changed
	Limits   Changed
}

func (s *Store) Apply(ctx context.Context, settings, limits []Change) (Applied, error) {
	if len(settings)+len(limits) == 0 {
		return Applied{}, ErrNothingToChange
	}
	var done Applied
	err := s.db.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		done = Applied{}
		if err := q.LockWorkspaceSettings(ctx); err != nil {
			return err
		}
		rows, err := q.ListWorkspaceSettings(ctx)
		if err != nil {
			return err
		}
		stored := make(map[string]dbsqlc.ListWorkspaceSettingsRow, len(rows))
		for _, row := range rows {
			stored[row.Key] = row
		}
		for _, change := range settings {
			if err := s.apply(ctx, q, stored, change, false, &done.Settings); err != nil {
				return err
			}
		}
		for _, change := range limits {
			if err := s.apply(ctx, q, stored, change, true, &done.Limits); err != nil {
				return err
			}
		}
		if err := s.checkCeiling(ctx, q, settings); err != nil {
			return err
		}
		return s.moduleToggled(ctx, q, savepoint, stored, settings)
	})
	return done, err
}

func (s *Store) apply(ctx context.Context, q *dbsqlc.Queries, stored map[string]dbsqlc.ListWorkspaceSettingsRow, change Change, limits bool, done *Changed) error {
	env, known := environmentOf(change.Key, limits)
	if !known || IsReservedKey(change.Key) {
		return &UnknownSettingError{Key: change.Key}
	}
	if row, ok := stored[change.Key]; (ok && row.Source == SourceEnvironment) || (change.Key == config.KeyBuiltinAgent && s.installOff) {
		return &SetByEnvironmentError{Key: change.Key, Environment: env}
	}
	if change.Value == nil {
		done.Reset = append(done.Reset, change.Key)
		return q.DeleteWorkspaceSetting(ctx, change.Key)
	}
	value := strings.TrimSpace(*change.Value)
	if _, err := withRow(config.DefaultWorkspaceSettings(), change.Key, value); err != nil {
		return &InvalidValueError{Err: err}
	}
	done.Set = append(done.Set, change.Key)
	return q.UpsertWorkspaceSetting(ctx, dbsqlc.UpsertWorkspaceSettingParams{Key: change.Key, Value: value, Source: SourceWorkspace})
}

func (s *Store) moduleToggled(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint, stored map[string]dbsqlc.ListWorkspaceSettingsRow, settings []Change) error {
	for _, c := range settings {
		if c.Key != config.KeyBuiltinAgent {
			continue
		}
		was := stored[c.Key].Value != "off"
		enabled := c.Value == nil || strings.TrimSpace(*c.Value) == "on"
		if was == enabled {
			return nil
		}
		target := audit.Target{Kind: "workspace"}
		if w, ok := workspace.From(ctx); ok {
			target.ID = w.ID.String()
		}
		if err := audit.Record(ctx, q, audit.Event{Action: ActionAgentModuleToggle, Target: target, Data: map[string]any{"enabled": enabled}}); err != nil {
			return err
		}
		if enabled || s.whenOff == nil {
			return nil
		}
		return s.whenOff(ctx, q, savepoint)
	}
	return nil
}

func environmentOf(key string, limits bool) (string, bool) {
	if limits {
		return "", slices.Contains(config.WorkspaceLimitKeys(), key)
	}
	for _, info := range config.WorkspaceSettingInfos() {
		if info.Key == key {
			return info.Environment, true
		}
	}
	return "", false
}

func (s *Store) checkCeiling(ctx context.Context, q *dbsqlc.Queries, settings []Change) error {
	if !slices.ContainsFunc(settings, func(c Change) bool { return c.Key == config.KeyAgentDailyMaxCostUSD && c.Value != nil }) {
		return nil
	}
	rows, err := q.ListWorkspaceSettings(ctx)
	if err != nil {
		return err
	}
	effective := config.DefaultWorkspaceSettings()
	for _, row := range rows {
		if next, err := withRow(effective, row.Key, row.Value); err == nil {
			effective = next
		}
	}
	if ceiling := effective.Limits.DailySpendUSD; ceiling > 0 && effective.AgentDailyMaxCostUSD > ceiling {
		return fmt.Errorf("%w: at most $%g", ErrDailySpendOverCap, ceiling)
	}
	return nil
}

func (s *Store) Name(ctx context.Context) (slug, name string, err error) {
	row, err := s.db.Queries().GetOwnWorkspace(ctx)
	if err != nil {
		return "", "", fmt.Errorf("read the workspace name: %w", err)
	}
	return row.Slug, row.Name, nil
}

func (s *Store) Rename(ctx context.Context, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxNameRunes || strings.ContainsAny(name, "\r\n\x00") {
		return "", ErrNameInvalid
	}
	if _, err := s.db.Queries().RenameOwnWorkspace(ctx, name); err != nil {
		return "", fmt.Errorf("rename the workspace: %w", err)
	}
	return name, nil
}
