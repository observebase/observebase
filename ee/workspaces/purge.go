package workspaces

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/httpapi"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

var keptAfterPurge = []string{"audit_events"}

type deleted struct {
	ID   uuid.UUID
	Slug string
}

func (s *Service) Purge(ctx context.Context) error {
	due, err := s.purgeable(ctx)
	if err != nil {
		return fmt.Errorf("list workspaces to purge: %w", err)
	}
	var errs []error
	for _, w := range due {
		if err := s.purge(ctx, w); err != nil {
			s.logger.ErrorContext(ctx, "workspace not purged", httpapi.Failure("workspace_purge_failed", err, slog.String("workspace_id", w.ID.String()), slog.String("workspace_slug", w.Slug))...)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) purgeable(ctx context.Context) (due []deleted, err error) {
	err = s.db.InOwnerSQL(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, slug FROM workspaces WHERE state = $1 AND state_changed_at < now() - $2::interval ORDER BY state_changed_at, id`, workspaces.Deleting, settle)
		if err != nil {
			return err
		}
		due, err = pgx.CollectRows(rows, pgx.RowToStructByPos[deleted])
		return err
	})
	return due, err
}

func (s *Service) purge(ctx context.Context, w deleted) error {
	tables, err := s.db.WorkspaceTables(ctx)
	if err != nil {
		return fmt.Errorf("list workspace tables: %w", err)
	}
	tables = slices.DeleteFunc(tables, func(t string) bool { return slices.Contains(keptAfterPurge, t) })
	var rows int64
	for {
		deleted, stuck, cause := s.purgePass(ctx, tables, w.ID)
		rows += deleted
		if stuck == "" && deleted == 0 {
			break
		}
		if stuck != "" && deleted == 0 {
			return fmt.Errorf("purge workspace %s: delete from %s: %w", w.Slug, stuck, cause)
		}
	}
	if err := s.core.DestroyKeys(ctx, w.ID); err != nil {
		return err
	}
	var gone int64
	if err := s.db.InOwnerSQL(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM workspaces WHERE id = $1 AND state = $2`, w.ID, workspaces.Deleting)
		gone = tag.RowsAffected()
		return err
	}); err != nil {
		return fmt.Errorf("purge workspace %s: delete the workspace: %w", w.Slug, err)
	}
	if gone == 0 {
		return nil
	}
	s.logger.InfoContext(ctx, "workspace purged", slog.String("workspace_id", w.ID.String()), slog.String("workspace_slug", w.Slug), slog.Int64("rows", rows))
	s.core.Record(ctx, extension.Principal{}, workspaces.EventPurged, w.ID, w.Slug, map[string]any{"slug": w.Slug, "rows": rows})
	return nil
}

func (s *Service) purgePass(ctx context.Context, tables []string, w uuid.UUID) (deleted int64, stuck string, cause error) {
	for _, table := range tables {
		for {
			n, err := s.db.DeleteWorkspaceRows(ctx, table, w, purgeBatch)
			deleted += n
			if err != nil {
				stuck, cause = table, err
				break
			}
			if n < purgeBatch {
				break
			}
		}
	}
	return deleted, stuck, cause
}
