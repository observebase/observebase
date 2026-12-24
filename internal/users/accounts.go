package users

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

var ErrSuperuser = errors.New("only a Superuser reactivates a Superuser")

type Accounts struct {
	db      *db.DB
	auth    *auth.Service
	userLog userLog
}

func NewAccounts(database *db.DB, authService *auth.Service) Accounts {
	return Accounts{db: database, auth: authService, userLog: userLogFor(authService.Multi())}
}

func (a Accounts) Deactivate(ctx context.Context, by auth.Principal, id pgtype.UUID) (auth.Deactivation, error) {
	grants, err := auth.CountUserOAuthGrants(ctx, a.db, id)
	if err != nil {
		return auth.Deactivation{}, err
	}
	var done auth.Deactivation
	err = a.db.InOwnerTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		if done, err = a.auth.Deactivate(ctx, q, by, id); err != nil {
			return err
		}
		done.Grants = grants
		return a.userLog.recordDeactivated(ctx, q, by, id, done)
	})
	if err != nil {
		return auth.Deactivation{}, err
	}
	_, err = auth.RevokeUserOAuth(ctx, a.db, by.UserID(), id)
	return done, err
}

func (a Accounts) Reactivate(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	return a.db.InOwnerTx(ctx, func(q *dbsqlc.Queries) error {
		done, err := a.auth.Reactivate(ctx, q, id)
		if err != nil {
			return err
		}
		user, err := q.GetUserStanding(ctx, id)
		if err != nil {
			return err
		}
		if user.InstallSuperuserSource.Valid && !by.InstallSuperuser {
			return ErrSuperuser
		}
		return a.userLog.recordReactivated(ctx, q, by, id, done)
	})
}

type Provisioning struct{ accounts Accounts }

func (a Accounts) Provisioning() Provisioning {
	return Provisioning{accounts: a}
}

func (p Provisioning) Deactivate(ctx context.Context, by auth.Principal, userID uuid.UUID) error {
	_, err := p.accounts.Deactivate(ctx, by, pgtype.UUID{Bytes: userID, Valid: true})
	return err
}

func (p Provisioning) Reactivate(ctx context.Context, by auth.Principal, userID uuid.UUID) error {
	return p.accounts.Reactivate(ctx, by, pgtype.UUID{Bytes: userID, Valid: true})
}
