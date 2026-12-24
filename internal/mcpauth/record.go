package mcpauth

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/origin"
)

type recordedGrant struct {
	Client   string `json:"client"`
	UserID   string `json:"user_id"`
	UserName string `json:"user_name"`
	Mode     string `json:"mode"`
	Reason   string `json:"reason,omitempty"`
}

func recordGrant(ctx context.Context, q *dbsqlc.Queries, typ string, grantID pgtype.UUID, reason string, by *actor.Actor) error {
	subject, err := q.GetOAuthGrantSubject(ctx, grantID)
	if err != nil {
		return err
	}
	who := actor.Actor{Kind: auth.KindUser, ID: subject.UserID.String(), Name: subject.UserName, Origin: origin.From(ctx)}
	if by != nil {
		who = *by
	}
	return activity.AppendAdmin(ctx, q, who, typ, grantID, recordedGrant{
		Client: subject.ClientName.String, UserID: subject.UserID.String(), UserName: subject.UserName,
		Mode: subject.Mode, Reason: reason,
	})
}

func recordConnected(ctx context.Context, q *dbsqlc.Queries, grantID pgtype.UUID) error {
	return recordGrant(ctx, q, activity.TypeMCPClientConnected, grantID, "", nil)
}

func recordDisconnected(ctx context.Context, q *dbsqlc.Queries, grantID pgtype.UUID, reason string, by *actor.Actor) error {
	return recordGrant(ctx, q, activity.TypeMCPClientDisconnected, grantID, reason, by)
}

func (s *Server) revokeRecorded(ctx context.Context, grantID pgtype.UUID, reason string, by *actor.Actor, revoke func(q *dbsqlc.Queries) (int64, error)) (revoked int64, err error) {
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		revoked, err = revoke(q)
		if err != nil || revoked == 0 {
			return err
		}
		return recordDisconnected(ctx, q, grantID, reason, by)
	})
	return revoked, err
}

func revokeReused(ctx context.Context, q *dbsqlc.Queries, grantID pgtype.UUID, reason string) error {
	n, err := q.RevokeOAuthGrant(ctx, dbsqlc.RevokeOAuthGrantParams{ID: grantID, Reason: reason})
	if err != nil || n == 0 {
		return err
	}
	return recordDisconnected(ctx, q, grantID, reason, nil)
}
