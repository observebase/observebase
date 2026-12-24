package auth

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type MemberChange struct {
	Name  string
	Added bool
	From  Role
	To    Role
}

type MemberRemoval struct {
	Name   string
	Role   Role
	Teams  int64
	Grants int64
}

func (s *Service) SetMember(ctx context.Context, q *dbsqlc.Queries, by Principal, slug string, userID pgtype.UUID, role Role) (MemberChange, error) {
	admins, user, err := lockForMembership(ctx, q, userID)
	if err != nil {
		return MemberChange{}, err
	}
	if source := RoleSource(user.RoleSource); source.Locked() {
		return MemberChange{}, &RoleLockedError{Source: source}
	}
	place := s.placeOf(ctx, true)
	place.Slug = slug
	decision := ResolveRole(RoleInputs{Email: user.Email, Groups: user.Groups, FirstUser: user.FirstUser, Manual: &role, Place: place}, s.cfg.RolePolicy)
	if leavesNoAdmin(admins, userID, decision.Role) {
		return MemberChange{}, ErrLastAdmin
	}
	if err := s.allowRole(ctx, RoleGrant{By: by, UserID: userID.String(), From: Role(user.Role), To: decision.Role}); err != nil {
		return MemberChange{}, err
	}
	if err := s.writeRole(ctx, q, userID, decision); err != nil {
		return MemberChange{}, err
	}
	if err := q.SetManualRole(ctx, manualRoleParams(userID, by, &role)); err != nil {
		return MemberChange{}, err
	}
	change := MemberChange{Name: user.Name, Added: user.Role == "", From: Role(user.Role), To: decision.Role}
	if change.From == change.To {
		return change, nil
	}
	return change, s.changes.RoleChanged(ctx, q, by, RoleChange{UserID: userID, Name: user.Name, From: change.From, To: change.To, Manual: true})
}

func (s *Service) RemoveMember(ctx context.Context, q *dbsqlc.Queries, by Principal, userID pgtype.UUID) (MemberRemoval, error) {
	admins, user, err := lockForMembership(ctx, q, userID)
	if err != nil {
		return MemberRemoval{}, err
	}
	if user.Role == "" {
		return MemberRemoval{}, ErrNoUser
	}
	if source := RoleSource(user.RoleSource); source.Locked() {
		return MemberRemoval{}, &RoleLockedError{Source: source}
	}
	if leavesNoAdmin(admins, userID, "") {
		return MemberRemoval{}, ErrLastAdmin
	}
	if err := s.guardRole(ctx, RoleGrant{By: by, UserID: userID.String(), From: Role(user.Role)}); err != nil {
		return MemberRemoval{}, err
	}
	removed := MemberRemoval{Name: user.Name, Role: Role(user.Role)}
	if err := q.DeleteMembership(ctx, userID); err != nil {
		return MemberRemoval{}, err
	}
	if removed.Teams, err = q.DeleteMemberTeamMemberships(ctx, userID); err != nil {
		return MemberRemoval{}, err
	}
	if _, err := q.DeleteUnusedUserOAuthCodes(ctx, userID); err != nil {
		return MemberRemoval{}, err
	}
	var byID pgtype.UUID
	_ = byID.Scan(by.ID)
	if removed.Grants, err = q.RevokeUserOAuthGrants(ctx, dbsqlc.RevokeUserOAuthGrantsParams{By: byID, UserID: userID}); err != nil {
		return MemberRemoval{}, err
	}
	return removed, s.changes.RoleChanged(ctx, q, by, RoleChange{UserID: userID, Name: user.Name, From: removed.Role, Manual: true})
}

func lockForMembership(ctx context.Context, q *dbsqlc.Queries, userID pgtype.UUID) ([]pgtype.UUID, dbsqlc.GetUserForMembershipRow, error) {
	admins, err := q.LockAdmins(ctx)
	if err != nil {
		return nil, dbsqlc.GetUserForMembershipRow{}, err
	}
	user, err := q.GetUserForMembership(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, user, ErrNoUser
	}
	return admins, user, err
}

func (s *Service) GrantInstallSuperuser(ctx context.Context, q *dbsqlc.Queries, userID pgtype.UUID) (name string, changed bool, err error) {
	user, err := lockInstallSuperuser(ctx, q, userID)
	if err != nil || user.InstallSuperuserSource.Valid {
		return user.Name, false, err
	}
	err = q.SetInstallSuperuserSource(ctx, dbsqlc.SetInstallSuperuserSourceParams{ID: userID, Source: pgtype.Text{String: string(SourceManual), Valid: true}})
	return user.Name, err == nil, err
}

func (s *Service) RevokeInstallSuperuser(ctx context.Context, q *dbsqlc.Queries, userID pgtype.UUID) (name string, changed bool, err error) {
	admins, err := q.LockInstallSuperusers(ctx)
	if err != nil {
		return "", false, err
	}
	user, err := lockInstallSuperuser(ctx, q, userID)
	if err != nil || !user.InstallSuperuserSource.Valid {
		return user.Name, false, err
	}
	if source := RoleSource(user.InstallSuperuserSource.String); source != SourceManual {
		return user.Name, false, &RoleLockedError{Source: source}
	}
	if leavesNoAdmin(admins, userID, "") {
		return user.Name, false, ErrLastAdmin
	}
	err = q.SetInstallSuperuserSource(ctx, dbsqlc.SetInstallSuperuserSourceParams{ID: userID})
	return user.Name, err == nil, err
}

func lockInstallSuperuser(ctx context.Context, q *dbsqlc.Queries, userID pgtype.UUID) (dbsqlc.LockUserInstallSuperuserRow, error) {
	user, err := q.LockUserInstallSuperuser(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return user, ErrNoUser
	}
	return user, err
}
