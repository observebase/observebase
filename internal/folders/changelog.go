package folders

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type ChangeLog interface {
	FolderCreated(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, id pgtype.UUID, title string) error
	FolderRenamed(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, id pgtype.UUID, from, to string) error
}

type auditLog struct{}

func (auditLog) FolderCreated(ctx context.Context, q *dbsqlc.Queries, _ auth.Principal, id pgtype.UUID, title string) error {
	return recordFolder(ctx, q, "folder.create", id, title, "", map[string]any{"title": title})
}

func (auditLog) FolderRenamed(ctx context.Context, q *dbsqlc.Queries, _ auth.Principal, id pgtype.UUID, from, to string) error {
	return recordFolder(ctx, q, "folder.rename", id, to, "", renamedData(from, to))
}

func renamedData(from, to string) map[string]any {
	return map[string]any{"from_title": from, "title": to}
}

func (a *Access) RecordChanges(log ChangeLog) { a.changes = log }
