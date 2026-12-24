package activity

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

type FolderChanges struct{}

var _ folders.ChangeLog = FolderChanges{}

type folderCreatedData struct {
	Title string `json:"title"`
}

type folderRenamedData struct {
	Title     string `json:"title"`
	FromTitle string `json:"from_title"`
}

func (FolderChanges) FolderCreated(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, id pgtype.UUID, title string) error {
	return appendFolder(ctx, q, by, TypeFolderCreated, id, folderCreatedData{Title: title})
}

func (FolderChanges) FolderRenamed(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, id pgtype.UUID, from, to string) error {
	return appendFolder(ctx, q, by, TypeFolderRenamed, id, folderRenamedData{Title: to, FromTitle: from})
}

func appendFolder(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, typ string, id pgtype.UUID, data any) error {
	_, err := Append(ctx, q, Entry{Type: typ, TargetID: id, Owner: OnFolder(id), Actor: By(ctx, by), Data: data}, nil)
	return err
}
