package activity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/workspace"
)

type Entry struct {
	Type        string
	TargetID    pgtype.UUID
	Owner       Owner
	Actor       actor.Actor
	Agent       audit.Agent
	Data        any
	AuditOnly   map[string]any
	AuditAction audit.Action
}

func Append(ctx context.Context, q *dbsqlc.Queries, e Entry, live *events.Event) (int64, error) {
	if !Known(e.Type) {
		return 0, fmt.Errorf("unknown activity type %q", e.Type)
	}
	columns, err := e.Actor.Columns()
	if err != nil {
		return 0, fmt.Errorf("activity actor: %w", err)
	}
	data, err := marshalData(e.Data)
	if err != nil {
		return 0, err
	}
	var home pgtype.UUID
	if w, ok := workspace.From(ctx); ok {
		home = pgtype.UUID{Bytes: w.ID, Valid: true}
	}
	seq, err := insertAfterOwnerMoves(ctx, q, e.Owner, dbsqlc.InsertActivityParams{
		WorkspaceID:  home,
		Type:         e.Type,
		TargetKind:   targetKind(e.Type),
		TargetID:     e.TargetID,
		OwnerKind:    string(e.Owner.kind),
		OwnerID:      e.Owner.id,
		ActorKind:    columns.Kind,
		ActorID:      columns.ID,
		ActorName:    columns.Name,
		Origin:       columns.Origin,
		OriginClient: columns.Client,
		RunID:        columns.RunID,
		Data:         data,
	})
	if err != nil {
		return 0, err
	}
	if err := recordAudit(ctx, q, seq, e, columns, data); err != nil {
		return 0, err
	}
	if err := events.Notify(ctx, q, seq, live); err != nil {
		return 0, err
	}
	return seq, nil
}

func insertAfterOwnerMoves(ctx context.Context, q *dbsqlc.Queries, owner Owner, row dbsqlc.InsertActivityParams) (int64, error) {
	if owner.locks() {
		if err := q.ShareActivityOwner(ctx, dbsqlc.ShareActivityOwnerParams{OwnerKind: string(owner.kind), OwnerID: owner.id}); err != nil {
			return 0, fmt.Errorf("lock activity owner: %w", err)
		}
	}
	seq, err := q.InsertActivity(ctx, row)
	if err != nil {
		return 0, fmt.Errorf("insert activity: %w", err)
	}
	return seq, nil
}

func AppendAdmin(ctx context.Context, q *dbsqlc.Queries, by actor.Actor, typ string, target pgtype.UUID, data any) error {
	if !IsAdminType(typ) {
		return fmt.Errorf("activity type %q is not an administrative type", typ)
	}
	_, err := Append(ctx, q, Entry{Type: typ, TargetID: target, Actor: by, Data: data}, nil)
	return err
}

func AuditAdminOnly(ctx context.Context, q *dbsqlc.Queries, by actor.Actor, typ string, target pgtype.UUID, data any) error {
	if !IsAdminType(typ) {
		return fmt.Errorf("activity type %q is not an administrative type", typ)
	}
	return AuditAlone(ctx, q, Entry{Type: typ, TargetID: target, Actor: by, Data: data})
}

func AuditAlone(ctx context.Context, q *dbsqlc.Queries, e Entry) error {
	columns, err := e.Actor.Columns()
	if err != nil {
		return fmt.Errorf("activity actor: %w", err)
	}
	raw, err := marshalData(e.Data)
	if err != nil {
		return err
	}
	return recordAudit(ctx, q, 0, e, columns, raw)
}

func Move(ctx context.Context, q *dbsqlc.Queries, owner Owner, folderID pgtype.UUID) error {
	if !owner.locks() {
		return fmt.Errorf("activity of a %q owner does not move", owner.kind)
	}
	if err := q.LockActivityOwner(ctx, dbsqlc.LockActivityOwnerParams{OwnerKind: string(owner.kind), OwnerID: owner.id}); err != nil {
		return fmt.Errorf("lock activity owner: %w", err)
	}
	var err error
	switch owner.kind {
	case ownerDashboard:
		_, err = q.MoveDashboardActivity(ctx, dbsqlc.MoveDashboardActivityParams{FolderID: folderID, DashboardID: owner.id})
	case ownerSavedSearch:
		_, err = q.MoveSavedSearchActivity(ctx, dbsqlc.MoveSavedSearchActivityParams{FolderID: folderID, SavedSearchID: owner.id})
	case ownerObservation:
		_, err = q.MoveObservationActivity(ctx, dbsqlc.MoveObservationActivityParams{FolderID: folderID, ObservationID: owner.id})
	}
	if err != nil {
		return fmt.Errorf("move %s activity: %w", owner.kind, err)
	}
	return nil
}

func marshalData(data any) ([]byte, error) {
	if data == nil {
		return []byte("{}"), nil
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("marshal activity data: %w", err)
	}
	if bytes.Equal(raw, []byte("null")) {
		return []byte("{}"), nil
	}
	return raw, nil
}
