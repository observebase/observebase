package folders

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const maxRecordedGrants = 200

type changedGrant struct {
	recordedGrant
	From string `json:"from_level"`
}

type recordedGrant struct {
	Kind  string `json:"kind"`
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Level string `json:"level"`
}

func folderTarget(id pgtype.UUID, title string) audit.Target {
	return audit.Target{Kind: "folder", ID: id.String(), Name: title, FolderID: uuid.NullUUID{UUID: id.Bytes, Valid: true}}
}

func recordFolder(ctx context.Context, q *dbsqlc.Queries, action audit.Action, id pgtype.UUID, title, reason string, data map[string]any) error {
	return audit.Record(ctx, q, audit.Event{Action: action, Reason: reason, Target: folderTarget(id, title), Data: data})
}

type grantRow = dbsqlc.ListFolderGrantsForAuditRow

func grantKey(r grantRow) string {
	if r.TeamID.Valid {
		return "team:" + r.TeamID.String()
	}
	if r.GroupName.Valid {
		return "group:" + r.GroupName.String
	}
	return "user:" + r.UserID.String()
}

func recordedGrantOf(r grantRow) recordedGrant {
	if r.TeamID.Valid {
		return recordedGrant{Kind: "group", ID: r.TeamID.String(), Name: r.TeamName, Level: r.Level}
	}
	if r.GroupName.Valid {
		return recordedGrant{Kind: "group", Name: r.GroupName.String, Level: r.Level}
	}
	return recordedGrant{Kind: "user", ID: r.UserID.String(), Name: r.UserName, Level: r.Level}
}

func capped[T any](list []T, room *int) []T {
	n := min(len(list), *room)
	*room -= n
	return list[:n]
}

func permissionChange(before, after []grantRow) (data map[string]any, unchanged bool) {
	was := make(map[string]grantRow, len(before))
	for _, r := range before {
		was[grantKey(r)] = r
	}
	added, removed, changed := []recordedGrant{}, []recordedGrant{}, []changedGrant{}
	now := make(map[string]bool, len(after))
	for _, r := range after {
		key := grantKey(r)
		now[key] = true
		prev, existed := was[key]
		switch {
		case !existed:
			added = append(added, recordedGrantOf(r))
		case prev.Level != r.Level:
			changed = append(changed, changedGrant{recordedGrant: recordedGrantOf(r), From: prev.Level})
		}
	}
	for _, r := range before {
		if !now[grantKey(r)] {
			removed = append(removed, recordedGrantOf(r))
		}
	}
	total := len(added) + len(removed) + len(changed)
	room := maxRecordedGrants
	return map[string]any{
		"added":        capped(added, &room),
		"removed":      capped(removed, &room),
		"changed":      capped(changed, &room),
		"count_before": len(before),
		"count_after":  len(after),
		"truncated":    total > maxRecordedGrants,
	}, total == 0
}

func noChangeReason(unchanged bool) string {
	if unchanged {
		return audit.ReasonNoChange
	}
	return ""
}
