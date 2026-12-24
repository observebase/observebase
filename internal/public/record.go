package public

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type recordedObject struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type recordedLink struct {
	Object    recordedObject `json:"object"`
	Title     string         `json:"title"`
	Prefix    string         `json:"prefix"`
	ExpiresAt *time.Time     `json:"expires_at,omitempty"`
}

type recordedExpiry struct {
	From *time.Time `json:"from"`
	To   *time.Time `json:"to"`
}

type recordedLinkUpdate struct {
	recordedLink
	Expiry recordedExpiry `json:"expiry"`
}

func recordLink(ctx context.Context, q *dbsqlc.Queries, typ string, by auth.Principal, linkID pgtype.UUID) error {
	data, owner, err := linkEvent(ctx, q, linkID)
	if err != nil {
		return err
	}
	_, err = activity.Append(ctx, q, activity.Entry{Type: typ, TargetID: linkID, Owner: owner, Actor: activity.By(ctx, by), Data: data}, nil)
	return err
}

func recordLinkUpdated(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, linkID pgtype.UUID, from *time.Time) error {
	data, owner, err := linkEvent(ctx, q, linkID)
	if err != nil {
		return err
	}
	update := recordedLinkUpdate{recordedLink: data, Expiry: recordedExpiry{From: from, To: data.ExpiresAt}}
	_, err = activity.Append(ctx, q, activity.Entry{Type: activity.TypePublicLinkUpdated, TargetID: linkID, Owner: owner, Actor: activity.By(ctx, by), Data: update}, nil)
	return err
}

func linkEvent(ctx context.Context, q *dbsqlc.Queries, linkID pgtype.UUID) (recordedLink, activity.Owner, error) {
	row, err := q.GetPublicLinkEvent(ctx, linkID)
	if err != nil {
		return recordedLink{}, activity.Owner{}, err
	}
	data := recordedLink{Title: row.Title, Prefix: row.DisplayPrefix, ExpiresAt: timeOf(row.ExpiresAt)}
	owner := activity.OnDashboard(row.DashboardID)
	data.Object = recordedObject{Kind: "dashboard", ID: row.DashboardID.String()}
	if row.ObservationID.Valid {
		owner = activity.OnObservation(row.ObservationID)
		data.Object = recordedObject{Kind: "observation", ID: row.ObservationID.String()}
	}
	return data, owner, nil
}
