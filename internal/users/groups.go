package users

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/workspace"
)

var (
	ErrNoGroup       = errors.New("user group not found")
	ErrGroupExists   = errors.New("a user group with this name already exists")
	ErrTooManyGroups = errors.New("200 user groups already exist")
	ErrGroupName     = errors.New("the name of a user group must be 1 to 100 characters without control characters")
)

type groups struct{ db *db.DB }

func (g groups) create(ctx context.Context, by auth.Principal, name string) (row dbsqlc.Team, err error) {
	err = g.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		n, err := q.CountTeams(ctx)
		if err != nil {
			return err
		}
		if n >= maxTeams {
			return ErrTooManyGroups
		}
		row, err = q.CreateTeam(ctx, dbsqlc.CreateTeamParams{Name: name, CreatedByName: by.Name})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrGroupExists
		}
		if err != nil {
			return err
		}
		return recordTeam(ctx, q, by, "team.create", row.ID, row.Name)
	})
	return row, err
}

func (g groups) rename(ctx context.Context, by auth.Principal, id pgtype.UUID, name string) error {
	err := g.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		before, err := q.GetTeam(ctx, id)
		if err != nil || before.Name == name {
			return err
		}
		row, err := q.RenameTeam(ctx, dbsqlc.RenameTeamParams{ID: id, Name: name})
		if err != nil {
			return err
		}
		return recordTeamRenamed(ctx, q, by, row.ID, before.Name, row.Name)
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNoGroup
	case db.ViolatedUnique(err) != "":
		return ErrGroupExists
	}
	return err
}

func (g groups) delete(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	return g.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		team, err := q.LockTeam(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoGroup
		}
		if err != nil {
			return err
		}
		if err := folders.CloseListingOnlyTeam(ctx, q, id); err != nil {
			return err
		}
		if _, err := q.DeleteTeam(ctx, id); err != nil {
			return err
		}
		return recordTeam(ctx, q, by, "team.delete", id, team.Name)
	})
}

type membership struct {
	action audit.Action
	apply  func(ctx context.Context, q *dbsqlc.Queries, teamID, userID pgtype.UUID) (int64, error)
}

var (
	joining = membership{"team.member_add", func(ctx context.Context, q *dbsqlc.Queries, teamID, userID pgtype.UUID) (int64, error) {
		return q.AddTeamMember(ctx, dbsqlc.AddTeamMemberParams{TeamID: teamID, UserID: userID})
	}}
	leaving = membership{"team.member_remove", func(ctx context.Context, q *dbsqlc.Queries, teamID, userID pgtype.UUID) (int64, error) {
		return q.RemoveTeamMember(ctx, dbsqlc.RemoveTeamMemberParams{TeamID: teamID, UserID: userID})
	}}
)

func (g groups) change(ctx context.Context, by auth.Principal, m membership, teamID, userID pgtype.UUID) error {
	return g.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		n, err := m.apply(ctx, q, teamID, userID)
		if err != nil {
			return err
		}
		if n > 0 {
			return recordTeamMember(ctx, q, by, m.action, teamID, userID, "")
		}
		err = recordTeamMember(ctx, q, by, m.action, teamID, userID, audit.ReasonNoChange)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
}

type UserGroup struct {
	ID      uuid.UUID
	Name    string
	Members []uuid.UUID
}

type ProvisionedGroups struct{ groups groups }

func NewProvisionedGroups(database *db.DB) ProvisionedGroups {
	return ProvisionedGroups{groups{database}}
}

func inFirstWorkspace(ctx context.Context) context.Context {
	return workspace.With(ctx, workspace.Default())
}

func groupID(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }

func (p ProvisionedGroups) Create(ctx context.Context, by auth.Principal, name string) (uuid.UUID, error) {
	if teamNameProblem(name) != "" {
		return uuid.Nil, ErrGroupName
	}
	row, err := p.groups.create(inFirstWorkspace(ctx), by, name)
	return row.ID.Bytes, err
}

func (p ProvisionedGroups) Rename(ctx context.Context, by auth.Principal, id uuid.UUID, name string) error {
	if teamNameProblem(name) != "" {
		return ErrGroupName
	}
	return p.groups.rename(inFirstWorkspace(ctx), by, groupID(id), name)
}

func (p ProvisionedGroups) Delete(ctx context.Context, by auth.Principal, id uuid.UUID) error {
	return p.groups.delete(inFirstWorkspace(ctx), by, groupID(id))
}

func (p ProvisionedGroups) SetMembers(ctx context.Context, by auth.Principal, id uuid.UUID, add, remove []uuid.UUID) error {
	ctx = inFirstWorkspace(ctx)
	err := p.groups.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if _, err := q.LockTeam(ctx, groupID(id)); err != nil {
			return err
		}
		for _, change := range []struct {
			membership
			users []uuid.UUID
		}{{leaving, remove}, {joining, add}} {
			for _, userID := range change.users {
				n, err := change.apply(ctx, q, groupID(id), groupID(userID))
				if err == nil && n > 0 {
					err = recordTeamMember(ctx, q, by, change.action, groupID(id), groupID(userID), "")
				}
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNoGroup
	case missingReference(err) != "":
		return auth.ErrNoUser
	}
	return err
}

func (p ProvisionedGroups) List(ctx context.Context, ids []uuid.UUID) ([]UserGroup, error) {
	ctx = inFirstWorkspace(ctx)
	teamIDs := make([]pgtype.UUID, len(ids))
	for i, id := range ids {
		teamIDs[i] = groupID(id)
	}
	q := p.groups.db.Queries()
	rows, err := q.ListTeamsByID(ctx, teamIDs)
	if err != nil {
		return nil, err
	}
	members, err := q.ListTeamMembers(ctx, teamIDs)
	if err != nil {
		return nil, err
	}
	out, at := make([]UserGroup, len(rows)), map[pgtype.UUID]int{}
	for i, r := range rows {
		out[i], at[r.ID] = UserGroup{ID: r.ID.Bytes, Name: r.Name}, i
	}
	for _, m := range members {
		if i, known := at[m.TeamID]; known {
			out[i].Members = append(out[i].Members, m.ID.Bytes)
		}
	}
	return out, nil
}
