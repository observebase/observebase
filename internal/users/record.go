package users

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type invitedData struct {
	Email string    `json:"email"`
	Role  auth.Role `json:"role"`
}

type inviteUpdatedData struct {
	Email string                      `json:"email"`
	Role  *activity.Change[auth.Role] `json:"role"`
}

type inviteWithdrawnData struct {
	Email string `json:"email"`
}

type deactivatedData struct {
	Name     string `json:"name"`
	Sessions int64  `json:"sessions"`
	Grants   int64  `json:"grants"`
}

type userData struct {
	Name string `json:"name"`
}

type identityChangedData struct {
	Name    string   `json:"name"`
	Changed []string `json:"changed"`
}

func recordInvite(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, row dbsqlc.UpsertInviteRow, previous auth.Role) error {
	if row.Inserted {
		return activity.AppendAdmin(ctx, q, activity.By(ctx, by), activity.TypeUserInvited, row.ID, invitedData{Email: row.Email, Role: auth.Role(row.Role)})
	}
	change := activity.Changed(previous, auth.Role(row.Role))
	if change == nil {
		return nil
	}
	return activity.AppendAdmin(ctx, q, activity.By(ctx, by), activity.TypeUserInviteUpdated, row.ID, inviteUpdatedData{Email: row.Email, Role: change})
}

func recordInviteWithdrawn(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, id pgtype.UUID, email string) error {
	return activity.AppendAdmin(ctx, q, activity.By(ctx, by), activity.TypeUserInviteWithdrawn, id, inviteWithdrawnData{Email: email})
}

type userLog func(ctx context.Context, q *dbsqlc.Queries, by actor.Actor, typ string, target pgtype.UUID, data any) error

func userLogFor(multi bool) userLog {
	if multi {
		return activity.AuditAdminOnly
	}
	return activity.AppendAdmin
}

func (log userLog) recordDeactivated(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, id pgtype.UUID, d auth.Deactivation) error {
	if !d.Changed {
		return nil
	}
	return log(ctx, q, activity.By(ctx, by), activity.TypeUserDeactivated, id, deactivatedData{Name: d.Name, Sessions: d.Sessions, Grants: d.Grants})
}

func (log userLog) recordProvisioned(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, id pgtype.UUID, name string) error {
	return log(ctx, q, activity.By(ctx, by), activity.TypeUserProvisioned, id, userData{Name: name})
}

func (log userLog) recordIdentityChanged(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, done auth.Provisioning) error {
	return log(ctx, q, activity.By(ctx, by), activity.TypeUserIdentityChanged, done.UserID, identityChangedData{Name: done.Name, Changed: done.Changed})
}

func (log userLog) recordReactivated(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, id pgtype.UUID, r auth.Reactivation) error {
	if !r.Changed {
		return nil
	}
	return log(ctx, q, activity.By(ctx, by), activity.TypeUserReactivated, id, userData{Name: r.Name})
}

func (log userLog) recordRemoved(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, id pgtype.UUID, name string) error {
	return log(ctx, q, activity.By(ctx, by), activity.TypeUserRemoved, id, userData{Name: name})
}
