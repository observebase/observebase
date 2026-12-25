package auth

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const maxSubjectBytes = 1024

var (
	ErrUserExists      = errors.New("the identity provider's user already has an account")
	ErrNoFirstUser     = errors.New("nobody has signed in yet, so the first user would not become Admin")
	ErrAdminIdentity   = errors.New("the user ID of an Admin or a Superuser changes only when they sign in")
	ErrIdentityRefused = errors.New("the user ID or the email address is not accepted")
)

type ProvisionedUser struct {
	Issuer  string
	Subject string
	Email   string
	Name    string
}

type ProvisionedAccount struct {
	ProvisionedUser
	ID     uuid.UUID
	Active bool
}

type Provisioning struct {
	UserID  pgtype.UUID
	Name    string
	Changed []string
}

func (u ProvisionedUser) identity() identity {
	return identity{Issuer: ssoPrefix + u.Issuer, Subject: u.Subject, Email: u.Email, Name: displayName(u.Name)}
}

func (s *Service) provisionable(u ProvisionedUser) error {
	if u.Issuer == "" || u.Subject == "" || len(u.Subject) > maxSubjectBytes || s.emailRefusal(u.Email, true) != nil {
		return ErrIdentityRefused
	}
	return nil
}

func (s *Service) CreateProvisioned(ctx context.Context, q *dbsqlc.Queries, u ProvisionedUser) (Provisioning, error) {
	if err := s.provisionable(u); err != nil {
		return Provisioning{}, err
	}
	if len(s.cfg.RolePolicy.AdminEmails) == 0 {
		known, err := q.HasUsers(ctx)
		if err != nil {
			return Provisioning{}, err
		}
		if !known {
			return Provisioning{}, ErrNoFirstUser
		}
	}
	id := u.identity()
	moved, err := q.MoveLinkUserToProvider(ctx, dbsqlc.MoveLinkUserToProviderParams{OidcIssuer: id.Issuer, OidcSubject: id.Subject, LinkIssuer: linkIssuer, Email: id.Email})
	if err != nil {
		return Provisioning{}, err
	}
	if moved > 0 {
		userID, err := q.FindProvisionedUser(ctx, dbsqlc.FindProvisionedUserParams{OidcIssuer: id.Issuer, OidcSubject: id.Subject})
		if err != nil {
			return Provisioning{}, err
		}
		return Provisioning{UserID: userID, Name: id.Name}, refuseAdmin(ctx, q, userID)
	}
	userID, err := q.InsertProvisionedUser(ctx, dbsqlc.InsertProvisionedUserParams{OidcIssuer: id.Issuer, OidcSubject: id.Subject, Email: id.Email, Name: id.Name})
	if errors.Is(err, pgx.ErrNoRows) {
		return Provisioning{}, ErrUserExists
	}
	if err != nil {
		return Provisioning{}, err
	}
	done := Provisioning{UserID: userID, Name: id.Name}
	if s.cfg.Multi {
		return done, nil
	}
	if invited, err := q.IsInvited(ctx, id.Email); err != nil || invited {
		return done, err
	}
	return done, s.settleRole(ctx, q, userID, RoleInputs{Email: id.Email}, false)
}

func refuseAdmin(ctx context.Context, q *dbsqlc.Queries, userID pgtype.UUID) error {
	admin, err := q.UserHoldsAdmin(ctx, userID)
	if err == nil && admin {
		return ErrAdminIdentity
	}
	return err
}

func (s *Service) UpdateProvisioned(ctx context.Context, q *dbsqlc.Queries, userID pgtype.UUID, u ProvisionedUser) (Provisioning, error) {
	if err := s.provisionable(u); err != nil {
		return Provisioning{}, err
	}
	id := u.identity()
	before, err := q.LockProvisionedUser(ctx, dbsqlc.LockProvisionedUserParams{ID: userID, OidcIssuer: id.Issuer})
	if errors.Is(err, pgx.ErrNoRows) {
		return Provisioning{}, ErrNoUser
	}
	if err != nil {
		return Provisioning{}, err
	}
	if before.OidcSubject != id.Subject {
		if err := refuseAdmin(ctx, q, userID); err != nil {
			return Provisioning{}, err
		}
	}
	done := Provisioning{UserID: userID, Name: id.Name}
	for _, field := range []struct{ name, before, after string }{
		{"user_id", before.OidcSubject, id.Subject}, {"email", before.Email, id.Email}, {"name", before.Name, id.Name},
	} {
		if field.before != field.after {
			done.Changed = append(done.Changed, field.name)
		}
	}
	if len(done.Changed) == 0 {
		return done, nil
	}
	err = q.UpdateProvisionedUser(ctx, dbsqlc.UpdateProvisionedUserParams{ID: userID, OidcIssuer: id.Issuer, OidcSubject: id.Subject, Email: id.Email, Name: id.Name})
	if isUniqueViolation(err) {
		return Provisioning{}, ErrUserExists
	}
	return done, err
}

func (s *Service) FindProvisioned(ctx context.Context, issuer, subject string) (uuid.UUID, error) {
	id, err := s.queries.FindProvisionedUser(ctx, dbsqlc.FindProvisionedUserParams{OidcIssuer: ssoPrefix + issuer, OidcSubject: subject})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNoUser
	}
	return id.Bytes, err
}

func (s *Service) Provisioned(ctx context.Context, issuer string, ids []uuid.UUID) ([]ProvisionedAccount, error) {
	params := dbsqlc.ListProvisionedUsersParams{OidcIssuer: ssoPrefix + issuer, Ids: make([]pgtype.UUID, len(ids))}
	for i, id := range ids {
		params.Ids[i] = pgtype.UUID{Bytes: id, Valid: true}
	}
	rows, err := s.queries.ListProvisionedUsers(ctx, params)
	if err != nil {
		return nil, err
	}
	out := make([]ProvisionedAccount, len(rows))
	for i, r := range rows {
		out[i] = ProvisionedAccount{
			ProvisionedUser: ProvisionedUser{Issuer: issuer, Subject: r.OidcSubject, Email: r.Email, Name: r.Name},
			ID:              r.ID.Bytes,
			Active:          !r.DeactivatedAt.Valid,
		}
	}
	return out, nil
}
