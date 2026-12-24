package activity

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/httpapi"
)

type Change[T any] struct {
	From T `json:"from"`
	To   T `json:"to"`
}

func Changed[T comparable](from, to T) *Change[T] {
	if from == to {
		return nil
	}
	return &Change[T]{From: from, To: to}
}

func By(ctx context.Context, p auth.Principal) actor.Actor {
	return actor.In(ctx, p, "")
}

type AuthChanges struct{}

var _ auth.ChangeLog = AuthChanges{}

type roleChangedData struct {
	Name     string    `json:"name"`
	FromRole auth.Role `json:"from_role"`
	ToRole   auth.Role `json:"to_role"`
	Manual   bool      `json:"manual"`
	Source   string    `json:"source,omitempty"`
}

func (AuthChanges) RoleChanged(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, c auth.RoleChange) error {
	entry := Entry{Type: TypeUserRoleChanged, TargetID: c.UserID, Actor: By(ctx, by), Data: roleChangedData{Name: c.Name, FromRole: c.From, ToRole: c.To, Manual: c.Manual, Source: string(c.Source)}}
	_, err := Append(ctx, q, entry, &events.Event{Type: events.TypeRoleChanged, UserID: c.UserID.String()})
	return err
}

type serviceAccountCreatedData struct {
	Name          string    `json:"name"`
	Role          auth.Role `json:"role"`
	TakesRuns     bool      `json:"takes_runs"`
	TakesA2ATasks bool      `json:"takes_a2a_tasks"`
}

func (AuthChanges) ServiceAccountCreated(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, a dbsqlc.ServiceAccount) error {
	return AppendAdmin(ctx, q, By(ctx, by), TypeServiceAccountCreated, a.ID, serviceAccountCreatedData{Name: a.Name, Role: auth.Role(a.Role), TakesRuns: a.TakesRuns, TakesA2ATasks: a.TakesA2aTasks})
}

type serviceAccountUpdatedData struct {
	Name               string             `json:"name"`
	Renamed            *Change[string]    `json:"renamed,omitempty"`
	DescriptionChanged bool               `json:"description_changed,omitempty"`
	Role               *Change[auth.Role] `json:"role,omitempty"`
	TakesRuns          *Change[bool]      `json:"takes_runs,omitempty"`
	TakesA2ATasks      *Change[bool]      `json:"takes_a2a_tasks,omitempty"`
}

func (AuthChanges) ServiceAccountUpdated(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, before, after dbsqlc.ServiceAccount) error {
	data := serviceAccountUpdatedData{
		Name:               after.Name,
		Renamed:            Changed(before.Name, after.Name),
		DescriptionChanged: before.Description != after.Description,
		Role:               Changed(auth.Role(before.Role), auth.Role(after.Role)),
		TakesRuns:          Changed(before.TakesRuns, after.TakesRuns),
		TakesA2ATasks:      Changed(before.TakesA2aTasks, after.TakesA2aTasks),
	}
	if data.Renamed == nil && !data.DescriptionChanged && data.Role == nil && data.TakesRuns == nil && data.TakesA2ATasks == nil {
		return nil
	}
	return AppendAdmin(ctx, q, By(ctx, by), TypeServiceAccountUpdated, after.ID, data)
}

type serviceAccountDeletedData struct {
	Name string `json:"name"`
}

func (AuthChanges) ServiceAccountDeleted(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, a dbsqlc.ServiceAccount) error {
	return AppendAdmin(ctx, q, By(ctx, by), TypeServiceAccountDeleted, a.ID, serviceAccountDeletedData{Name: a.Name})
}

type keyData struct {
	Name      string  `json:"name"`
	KeyID     string  `json:"key_id"`
	KeyName   string  `json:"key_name"`
	ExpiresAt *string `json:"expires_at,omitempty"`
}

func (AuthChanges) KeyCreated(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, a dbsqlc.ServiceAccount, key dbsqlc.CreateServiceAccountKeyRow) error {
	data := keyData{Name: a.Name, KeyID: key.ID.String(), KeyName: key.Name}
	if key.ExpiresAt.Valid {
		expires := httpapi.FormatTime(key.ExpiresAt.Time)
		data.ExpiresAt = &expires
	}
	return AppendAdmin(ctx, q, By(ctx, by), TypeServiceAccountKeyCreated, a.ID, data)
}

type keyUpdatedData struct {
	Name    string           `json:"name"`
	KeyID   string           `json:"key_id"`
	KeyName string           `json:"key_name"`
	Renamed *Change[string]  `json:"renamed,omitempty"`
	Expiry  *Change[*string] `json:"expiry,omitempty"`
}

func optionalExpiry(t pgtype.Timestamptz) *string {
	if !t.Valid {
		return nil
	}
	s := httpapi.FormatTime(t.Time)
	return &s
}

func (AuthChanges) KeyUpdated(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, a dbsqlc.ServiceAccount, before, after dbsqlc.CreateServiceAccountKeyRow) error {
	data := keyUpdatedData{Name: a.Name, KeyID: after.ID.String(), KeyName: after.Name, Renamed: Changed(before.Name, after.Name)}
	if from, to := optionalExpiry(before.ExpiresAt), optionalExpiry(after.ExpiresAt); !equalExpiry(from, to) {
		data.Expiry = &Change[*string]{From: from, To: to}
	}
	if data.Renamed == nil && data.Expiry == nil {
		return nil
	}
	return AppendAdmin(ctx, q, By(ctx, by), TypeServiceAccountKeyUpdated, a.ID, data)
}

func equalExpiry(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func (AuthChanges) KeyRevoked(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, a dbsqlc.ServiceAccount, keyID pgtype.UUID, keyName string) error {
	return AppendAdmin(ctx, q, By(ctx, by), TypeServiceAccountKeyRevoked, a.ID, keyData{Name: a.Name, KeyID: keyID.String(), KeyName: keyName})
}

var domainNamespace = uuid.MustParse("5b0c1f0e-6a54-5d57-9c4e-6a3f0b6c2d11")

func DomainID(domain string) pgtype.UUID {
	return pgtype.UUID{Bytes: uuid.NewSHA1(domainNamespace, []byte(domain)), Valid: true}
}

type domainData struct {
	Domain string `json:"domain"`
}

func DomainChange(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, typ, domain string) error {
	return AppendAdmin(ctx, q, By(ctx, by), typ, DomainID(domain), domainData{Domain: domain})
}
