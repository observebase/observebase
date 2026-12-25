package users

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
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

func (a Accounts) inWorkspace(ctx context.Context) context.Context {
	if _, ok := workspace.From(ctx); ok || a.auth.Multi() {
		return ctx
	}
	return workspace.With(ctx, workspace.Default())
}

func (a Accounts) provision(ctx context.Context, settle func(context.Context, *dbsqlc.Queries) (auth.Provisioning, error)) (uuid.UUID, error) {
	inTx := a.db.InOwnerTx
	if !a.auth.Multi() {
		inTx = a.db.InTx
	}
	ctx = a.inWorkspace(ctx)
	var done auth.Provisioning
	err := inTx(ctx, func(q *dbsqlc.Queries) (err error) {
		done, err = settle(ctx, q)
		return err
	})
	if err != nil {
		return uuid.Nil, err
	}
	return done.UserID.Bytes, nil
}

func (a Accounts) Create(ctx context.Context, by auth.Principal, user auth.ProvisionedUser) (uuid.UUID, error) {
	return a.provision(ctx, func(ctx context.Context, q *dbsqlc.Queries) (auth.Provisioning, error) {
		done, err := a.auth.CreateProvisioned(ctx, q, user)
		if err != nil {
			return done, err
		}
		return done, a.userLog.recordProvisioned(ctx, q, by, done.UserID, done.Name)
	})
}

func (a Accounts) Update(ctx context.Context, by auth.Principal, id uuid.UUID, user auth.ProvisionedUser) error {
	_, err := a.provision(ctx, func(ctx context.Context, q *dbsqlc.Queries) (auth.Provisioning, error) {
		done, err := a.auth.UpdateProvisioned(ctx, q, pgtype.UUID{Bytes: id, Valid: true}, user)
		if err != nil || len(done.Changed) == 0 {
			return done, err
		}
		return done, a.userLog.recordIdentityChanged(ctx, q, by, done)
	})
	return err
}

type Provisioning struct{ accounts Accounts }

func (a Accounts) Provisioning() Provisioning {
	return Provisioning{accounts: a}
}

func (p Provisioning) Deactivate(ctx context.Context, by auth.Principal, userID uuid.UUID) error {
	_, err := p.accounts.Deactivate(p.accounts.inWorkspace(ctx), by, pgtype.UUID{Bytes: userID, Valid: true})
	return err
}

func (p Provisioning) Reactivate(ctx context.Context, by auth.Principal, userID uuid.UUID) error {
	return p.accounts.Reactivate(p.accounts.inWorkspace(ctx), by, pgtype.UUID{Bytes: userID, Valid: true})
}

func (p Provisioning) Create(ctx context.Context, by auth.Principal, user auth.ProvisionedUser) (uuid.UUID, error) {
	return p.accounts.Create(ctx, by, user)
}

func (p Provisioning) Update(ctx context.Context, by auth.Principal, userID uuid.UUID, user auth.ProvisionedUser) error {
	return p.accounts.Update(ctx, by, userID, user)
}

func (p Provisioning) Find(ctx context.Context, issuer, subject string) (uuid.UUID, error) {
	return p.accounts.auth.FindProvisioned(ctx, issuer, subject)
}

func (p Provisioning) Accounts(ctx context.Context, issuer string, userIDs []uuid.UUID) ([]auth.ProvisionedAccount, error) {
	return p.accounts.auth.Provisioned(ctx, issuer, userIDs)
}
