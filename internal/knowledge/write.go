package knowledge

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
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

type File struct {
	ID   string
	Path string
	Gone bool
}

func (s *Service) Files(ctx context.Context) ([]File, error) {
	rows, err := s.db.Queries().ListKnowledgeFiles(ctx)
	files := make([]File, len(rows))
	for i, r := range rows {
		files[i] = File{ID: r.ID.String(), Path: r.SourcePath, Gone: r.SourceGone}
	}
	return files, err
}

func (s *Service) SaveFile(ctx context.Context, by auth.Principal, path string, in Input) (id string, saved bool, err error) {
	if in, err = Clean(in); err != nil {
		return "", false, err
	}
	who := actor.In(ctx, by, "")
	source := pgtype.Text{String: path, Valid: true}
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		row, err := q.LockKnowledgeFile(ctx, path)
		if errors.Is(err, pgx.ErrNoRows) {
			params, err := insertParams(in, who)
			if err != nil {
				return err
			}
			params.SourcePath = source
			row, err = insert(ctx, q, params, who)
			id, saved = row.ID.String(), true
			return err
		}
		if err != nil {
			return err
		}
		id = row.ID.String()
		if changed := Diff(InputOf(row), in); len(changed) > 0 {
			params := updateParams(row.ID, in)
			params.SourcePath, saved = source, true
			_, err = change(ctx, q, params, changed, who)
			return err
		}
		if row.SourceGone {
			return markFile(ctx, q, row, false, who)
		}
		return nil
	})
	return id, saved, err
}

func (s *Service) FileGone(ctx context.Context, by auth.Principal, id string) error {
	parsed := pgtype.UUID{}
	if err := parsed.Scan(id); err != nil {
		return err
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		row, err := lock(ctx, q, parsed)
		if err != nil {
			return err
		}
		return markFile(ctx, q, row, true, actor.In(ctx, by, ""))
	})
}

func markFile(ctx context.Context, q *dbsqlc.Queries, row dbsqlc.Knowledge, gone bool, by actor.Actor) error {
	if err := q.SetKnowledgeSourceGone(ctx, dbsqlc.SetKnowledgeSourceGoneParams{ID: row.ID, Gone: gone}); err != nil {
		return err
	}
	return appendEvent(ctx, q, activity.TypeKnowledgeUpdated, by, row, []string{"source"})
}
