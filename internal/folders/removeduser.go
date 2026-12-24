package folders

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

func CloseListingOnly(ctx context.Context, q *dbsqlc.Queries, lockedUser pgtype.UUID) error {
	if err := q.LockFoldersListing(ctx, lockedUser); err != nil {
		return err
	}
	closed, err := q.CloseFoldersListingOnly(ctx, lockedUser)
	if err != nil {
		return err
	}
	for _, f := range closed {
		data, _ := permissionChange([]grantRow{{UserID: lockedUser, Level: f.Level, UserName: f.UserName}}, nil)
		data["admins_only"], data["admins_only_before"] = true, false
		there := workspace.With(ctx, workspace.Workspace{ID: uuid.UUID(f.WorkspaceID.Bytes)})
		if err := recordFolder(there, q, "folder.permissions_change", f.ID, f.Title, "", data); err != nil {
			return err
		}
	}
	return nil
}

func RemoveMember(ctx context.Context, q *dbsqlc.Queries, lockedUser pgtype.UUID) (int64, error) {
	if err := CloseListingOnly(ctx, q, lockedUser); err != nil {
		return 0, err
	}
	return q.DeleteMemberFolderPermissions(ctx, lockedUser)
}
