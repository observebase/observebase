package conversations

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
)

const (
	resolvedByVersionConstraint = "messages_resolved_by_version_fkey"
	foreignKeyViolationCode     = "23503"
)

var errVersionNeedsDashboard = &InvalidInputError{Code: CodeInvalidVersion, Message: "resolved_by_version applies only to a dashboard thread"}

func (s *Service) resolveParams(ctx context.Context, by auth.Principal, row threadRoot, sc scope) (dbsqlc.SetThreadRootStatusParams, error) {
	params := dbsqlc.SetThreadRootStatusParams{ID: row.ID, Status: StatusResolved}
	if isTopLevel(row) {
		return params, ErrTopLevel
	}
	started, err := s.startedBy(ctx, s.db.Queries(), by, row.ID)
	if err != nil {
		return params, err
	}
	if !slices.Contains(allowedActions(StatusOpen, sc.rights(started), false), string(ActionResolve)) {
		return params, ErrNotStarter
	}
	return resolvedBy(ctx, by, row.ID)
}

func resolvedBy(ctx context.Context, by auth.Principal, thread pgtype.UUID) (dbsqlc.SetThreadRootStatusParams, error) {
	params := dbsqlc.SetThreadRootStatusParams{ID: thread, Status: StatusResolved}
	resolver, err := actorOf(ctx, by).Columns()
	if err != nil {
		return params, err
	}
	params.ResolvedByKind = pgtype.Text{String: resolver.Kind, Valid: true}
	params.ResolvedByID = resolver.ID
	params.ResolvedByName = pgtype.Text{String: resolver.Name, Valid: true}
	params.ResolvedOrigin, params.ResolvedOriginClient = resolver.Origin, resolver.Client
	return params, nil
}

func (s *Service) SetStatus(ctx context.Context, by auth.Principal, id pgtype.UUID, status string, resolvedByVersion *int) (Thread, bool, error) {
	if err := checkStatusChange(status, resolvedByVersion); err != nil {
		return Thread{}, false, err
	}
	row, sc, err := s.writableThread(ctx, by, id)
	if err != nil {
		return Thread{}, false, err
	}
	params := dbsqlc.SetThreadRootStatusParams{ID: row.ID, Status: status}
	if status == StatusResolved {
		if params, err = s.resolveParams(ctx, by, row, sc); err != nil {
			return Thread{}, false, err
		}
	}
	if resolvedByVersion != nil {
		if err := s.checkResolvedByVersion(ctx, row, *resolvedByVersion); err != nil {
			return Thread{}, false, err
		}
		params.ResolvedByVersion = pgtype.Int4{Int32: httpapi.Int32(*resolvedByVersion), Valid: true}
	}
	var updated threadRoot
	changed := false
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if _, err := lockTargetAndThread(ctx, q, sc, row.ID, false); err != nil {
			return err
		}
		_, err := q.SetThreadRootStatus(ctx, params)
		switch {
		case err == nil:
			changed = true
		case errors.Is(err, pgx.ErrNoRows):
		case isConstraintViolation(err, resolvedByVersionConstraint):
			return ErrUnknownVersion
		default:
			return fmt.Errorf("set thread status: %w", err)
		}
		if updated, err = getThread(ctx, q, row.ID); err != nil {
			return threadLookup(err)
		}
		if !changed {
			return nil
		}
		return emitter{scope: sc, thread: updated, actor: actorOf(ctx, by)}.statusChanged(ctx, q)
	})
	if err != nil {
		return Thread{}, false, threadGone(err)
	}
	thread, err := s.present(ctx, updated, by, sc)
	return thread, changed, err
}

func (s *Service) checkResolvedByVersion(ctx context.Context, row threadRoot, version int) error {
	if !row.DashboardID.Valid {
		return errVersionNeedsDashboard
	}
	latest, err := s.dashboards.LatestVersion(ctx, row.DashboardID)
	if err != nil {
		return err
	}
	if version > latest {
		return ErrUnknownVersion
	}
	if version < int(row.DashboardVersion.Int32) {
		return &InvalidInputError{Code: CodeInvalidVersion, Message: fmt.Sprintf("resolved_by_version must be at least the version the thread is on (%d)", row.DashboardVersion.Int32)}
	}
	return nil
}

func checkStatusChange(status string, resolvedByVersion *int) error {
	if status != StatusOpen && status != StatusResolved {
		return &InvalidInputError{Code: CodeInvalidStatus, Message: "status must be open or resolved"}
	}
	if resolvedByVersion == nil {
		return nil
	}
	if status != StatusResolved {
		return &InvalidInputError{Code: CodeInvalidVersion, Message: "resolved_by_version is only allowed with status resolved"}
	}
	if !validVersion(*resolvedByVersion) {
		return &InvalidInputError{Code: CodeInvalidVersion, Message: "resolved_by_version must be a positive 32-bit integer"}
	}
	return nil
}

func isConstraintViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolationCode && pgErr.ConstraintName == constraint
}
