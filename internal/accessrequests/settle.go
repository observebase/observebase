package accessrequests

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

func canCommentNow(r dbsqlc.AccessRequestsToSettleRow) bool {
	facts := folders.Facts{Restricted: folders.Restricted(r.AdminsOnly, r.Listed), AdminsOnly: r.AdminsOnly, Grants: levelsOf(r.Grants), Creator: r.Creator, Personal: r.Personal, Owner: r.Owner}
	return folders.AbilitiesFor(folders.LevelFor(roleOf(r.Role), facts)).Comment
}

func (s *Service) SettleFolder(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, folder pgtype.UUID) error {
	return settle(ctx, q, by, dbsqlc.AccessRequestsToSettleParams{FolderID: folder})
}

func (s *Service) SettleRequester(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, kind auth.PrincipalKind, id pgtype.UUID) error {
	return settle(ctx, q, by, dbsqlc.AccessRequestsToSettleParams{RequesterKind: string(kind), RequesterID: id})
}

func settle(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, params dbsqlc.AccessRequestsToSettleParams) error {
	rows, err := q.AccessRequestsToSettle(ctx, params)
	if err != nil {
		return fmt.Errorf("list access requests to settle: %w", err)
	}
	grantedBy, _ := db.ParseUUID(by.ID)
	for _, r := range rows {
		if !canCommentNow(r) {
			continue
		}
		_, err := q.DecideAccessRequest(ctx, dbsqlc.DecideAccessRequestParams{
			ID: r.ID, Decision: string(StateGranted), DecidedByKind: string(by.Kind), DecidedByID: grantedBy, DecidedByName: nameOf(by),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("grant access request: %w", err)
		}
		obj := Object{Kind: Kind(r.TargetKind), ID: r.TargetID}
		_, err = activity.Append(ctx, q, activity.Entry{
			Type:     activity.TypeAccessRequestGranted,
			TargetID: r.ID,
			Owner:    ownerOf(obj),
			Actor:    activity.By(ctx, by),
			Data: grantedData{
				Object:      objectData{Kind: obj.Kind, ID: obj.ID.String()},
				Title:       r.Title,
				RequestedBy: requesterData{Kind: r.RequesterKind, ID: r.RequesterID.String(), Name: r.RequesterName},
			},
		}, nil)
		if err != nil {
			return err
		}
	}
	return nil
}

type ChangeLog struct {
	auth.ChangeLog
	Requests *Service
}

func (c ChangeLog) RoleChanged(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, change auth.RoleChange) error {
	if err := c.ChangeLog.RoleChanged(ctx, q, by, change); err != nil {
		return err
	}
	return c.Requests.SettleRequester(ctx, q, by, auth.KindUser, change.UserID)
}

func (c ChangeLog) ServiceAccountUpdated(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, before, after dbsqlc.ServiceAccount) error {
	if err := c.ChangeLog.ServiceAccountUpdated(ctx, q, by, before, after); err != nil {
		return err
	}
	if before.Role == after.Role {
		return nil
	}
	return c.Requests.SettleRequester(ctx, q, by, auth.KindServiceAccount, after.ID)
}
