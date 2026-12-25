package knowledge

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func lock(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (dbsqlc.Knowledge, error) {
	row, err := q.LockKnowledge(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, ErrNotFound
	}
	return row, err
}

func LockEditable(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (dbsqlc.Knowledge, error) {
	row, err := lock(ctx, q, id)
	if err == nil && fromFile(row) {
		return row, ErrProvisioned
	}
	return row, err
}

func LockAt(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, version int) (dbsqlc.Knowledge, error) {
	row, err := LockEditable(ctx, q, id)
	if err == nil && int(row.Version) != version {
		return row, &ChangedError{Version: int(row.Version)}
	}
	return row, err
}

func Insert(ctx context.Context, q *dbsqlc.Queries, in Input, author, approver actor.Actor) (dbsqlc.Knowledge, error) {
	params, err := insertParams(in, author)
	if err != nil {
		return dbsqlc.Knowledge{}, err
	}
	if params.ApprovedByID, params.ApprovedByName, err = approval(approver); err != nil {
		return dbsqlc.Knowledge{}, err
	}
	return insert(ctx, q, params, approver)
}

func insertParams(in Input, author actor.Actor) (dbsqlc.InsertKnowledgeParams, error) {
	cols, err := author.Columns()
	return dbsqlc.InsertKnowledgeParams{
		Kind: in.Kind, Title: in.Title, Body: in.Body, Services: in.Services,
		CreatedByKind: cols.Kind, CreatedByID: cols.ID, CreatedByName: cols.Name, Origin: cols.Origin, OriginClient: cols.Client, RunID: cols.RunID,
	}, err
}

func approval(by actor.Actor) (pgtype.UUID, pgtype.Text, error) {
	cols, err := by.Columns()
	return cols.ID, pgtype.Text{String: cols.Name, Valid: true}, err
}

func insert(ctx context.Context, q *dbsqlc.Queries, params dbsqlc.InsertKnowledgeParams, by actor.Actor) (dbsqlc.Knowledge, error) {
	row, err := q.InsertKnowledge(ctx, params)
	if err != nil {
		return row, err
	}
	return row, appendEvent(ctx, q, activity.TypeKnowledgeCreated, by, row, nil)
}

func Change(ctx context.Context, q *dbsqlc.Queries, before dbsqlc.Knowledge, next Input, by actor.Actor) (dbsqlc.Knowledge, error) {
	changed := Diff(InputOf(before), next)
	if len(changed) == 0 {
		return before, nil
	}
	params := updateParams(before.ID, next)
	var err error
	if params.ApprovedByID, params.ApprovedByName, err = approval(by); err != nil {
		return before, err
	}
	return change(ctx, q, params, changed, by)
}

func updateParams(id pgtype.UUID, next Input) dbsqlc.UpdateKnowledgeParams {
	return dbsqlc.UpdateKnowledgeParams{ID: id, Kind: next.Kind, Title: next.Title, Body: next.Body, Services: next.Services}
}

func change(ctx context.Context, q *dbsqlc.Queries, params dbsqlc.UpdateKnowledgeParams, changed []string, by actor.Actor) (dbsqlc.Knowledge, error) {
	row, err := q.UpdateKnowledge(ctx, params)
	if err != nil {
		return row, err
	}
	return row, appendEvent(ctx, q, activity.TypeKnowledgeUpdated, by, row, changed)
}

func deleted(ctx context.Context, q *dbsqlc.Queries, by actor.Actor, row dbsqlc.Knowledge) error {
	return appendEvent(ctx, q, activity.TypeKnowledgeDeleted, by, row, nil)
}

type eventData struct {
	Version int      `json:"version"`
	Changed []string `json:"changed,omitempty"`
}

func appendEvent(ctx context.Context, q *dbsqlc.Queries, typ string, by actor.Actor, row dbsqlc.Knowledge, changed []string) error {
	_, err := activity.Append(ctx, q, activity.Entry{
		Type: typ, TargetID: row.ID, Owner: activity.General(), Actor: by,
		Data:      eventData{Version: int(row.Version), Changed: changed},
		AuditOnly: map[string]any{"title": row.Title, "kind": row.Kind},
	}, nil)
	return err
}
