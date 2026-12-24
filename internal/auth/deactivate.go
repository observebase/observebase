package auth

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

var ErrDeactivateSelf = errors.New("cannot deactivate self")

type Deactivation struct {
	Name     string
	Changed  bool
	Sessions int64
	Grants   int64
}

func (s *Service) Deactivate(ctx context.Context, q *dbsqlc.Queries, by Principal, userID pgtype.UUID) (Deactivation, error) {
	admins, err := q.LockAdminsBeside(ctx, userID)
	if err != nil {
		return Deactivation{}, err
	}
	installSuperusers, err := q.LockInstallSuperusers(ctx)
	if err != nil {
		return Deactivation{}, err
	}
	user, err := s.userForDeactivation(ctx, q, userID)
	if err != nil {
		return Deactivation{}, err
	}
	if user.DeactivatedAt.Valid {
		return Deactivation{}, nil
	}
	if by.ID == userID.String() {
		return Deactivation{}, ErrDeactivateSelf
	}
	if leavesAWorkspaceWithoutAnAdmin(admins, userID) || leavesNoAdmin(installSuperusers, userID, "") {
		return Deactivation{}, ErrLastAdmin
	}
	if err := q.DeactivateUser(ctx, dbsqlc.DeactivateUserParams{ID: userID, ByID: by.UserID(), ByName: pgtype.Text{String: by.Name, Valid: by.Name != ""}}); err != nil {
		return Deactivation{}, err
	}
	d := Deactivation{Name: user.Name, Changed: true}
	if d.Sessions, err = q.DeleteUserSessions(ctx, userID); err != nil {
		return Deactivation{}, err
	}
	return d, nil
}

func (s *Service) userForDeactivation(ctx context.Context, q *dbsqlc.Queries, userID pgtype.UUID) (dbsqlc.GetUserForDeactivationRow, error) {
	user, err := s.findForDeactivation(ctx, q, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return user, ErrNoUser
	}
	return user, err
}

func (s *Service) findForDeactivation(ctx context.Context, q *dbsqlc.Queries, userID pgtype.UUID) (dbsqlc.GetUserForDeactivationRow, error) {
	if s.cfg.Multi {
		return q.GetUserForDeactivation(ctx, userID)
	}
	w, ok := workspace.From(ctx)
	if !ok {
		w = workspace.Default()
	}
	user, err := q.GetMemberForDeactivation(ctx, dbsqlc.GetMemberForDeactivationParams{ID: userID, WorkspaceID: pgtype.UUID{Bytes: w.ID, Valid: true}})
	return dbsqlc.GetUserForDeactivationRow(user), err
}

func leavesAWorkspaceWithoutAnAdmin(admins []dbsqlc.LockAdminsBesideRow, target pgtype.UUID) bool {
	alone := map[pgtype.UUID]bool{}
	for _, a := range admins {
		if a.UserID == target {
			alone[a.WorkspaceID] = true
		}
	}
	for _, a := range admins {
		if a.UserID != target {
			delete(alone, a.WorkspaceID)
		}
	}
	return len(alone) > 0
}

func CountUserOAuthGrants(ctx context.Context, database *db.DB, userID pgtype.UUID) (int64, error) {
	var n int64
	err := database.InOwnerTx(ctx, func(q *dbsqlc.Queries) (err error) {
		n, err = q.CountLiveUserOAuthGrants(ctx, userID)
		return err
	})
	return n, err
}

func RevokeUserOAuth(ctx context.Context, database *db.DB, by, userID pgtype.UUID) (int64, error) {
	var grants int64
	err := database.InOwnerTx(ctx, func(q *dbsqlc.Queries) (err error) {
		if _, err = q.DeleteUnusedUserOAuthCodes(ctx, userID); err != nil {
			return err
		}
		grants, err = q.RevokeUserOAuthGrants(ctx, dbsqlc.RevokeUserOAuthGrantsParams{By: by, UserID: userID})
		return err
	})
	return grants, err
}

func (s *Service) Multi() bool {
	return s.cfg.Multi
}

type Reactivation struct {
	Name    string
	Changed bool
}

func (s *Service) Reactivate(ctx context.Context, q *dbsqlc.Queries, userID pgtype.UUID) (Reactivation, error) {
	user, err := s.userForDeactivation(ctx, q, userID)
	if err != nil {
		return Reactivation{}, err
	}
	if !user.DeactivatedAt.Valid {
		return Reactivation{Name: user.Name}, nil
	}
	if err := q.ReactivateUser(ctx, userID); err != nil {
		return Reactivation{}, err
	}
	return Reactivation{Name: user.Name, Changed: true}, nil
}
