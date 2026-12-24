package db_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func activityOn(ctx context.Context, q *dbsqlc.Queries, dashboard, by pgtype.UUID) (int64, error) {
	return q.InsertActivity(ctx, dbsqlc.InsertActivityParams{
		Type: "dashboard.created", TargetKind: "dashboard", TargetID: dashboard, OwnerKind: "dashboard", OwnerID: dashboard,
		ActorKind: "user", ActorID: by, ActorName: "Ada", Data: []byte(`{}`),
	})
}

func accessRequestFor(ctx context.Context, q *dbsqlc.Queries, dashboard, by pgtype.UUID, seq int64) error {
	_, err := q.InsertAccessRequest(ctx, dbsqlc.InsertAccessRequestParams{
		ID: pgUUID2(), DashboardID: dashboard, RequesterKind: "user", RequesterID: by, RequesterName: "Ada",
		Granters: []pgtype.UUID{by}, ActivitySeq: seq,
	})
	return err
}

func TestActivityInboxAndAccessRequestsOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	boardA := dashboardIn(w.a, t, q, folderIn(w.a, t, q, "Ops").ID, w.user, "Board")
	boardB := dashboardIn(w.b, t, q, folderIn(w.b, t, q, "Ops").ID, w.user, "Board")

	seqA, err := activityOn(w.a, q, boardA.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	seqB, err := activityOn(w.b, q, boardB.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM activity WHERE seq = $1`, seqB); got != w.bID {
		t.Errorf("activity appended in workspace B landed in %s", got)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM activity`); n != 1 {
		t.Errorf("workspace A sees %d activity rows, want its own 1", n)
	}
	if got := rawScalar[string](t, raw, `SELECT folder_id::text FROM activity WHERE seq = $1`, seqB); got != rawScalar[string](t, raw, `SELECT folder_id::text FROM dashboards WHERE id = $1`, boardB.ID) {
		t.Errorf("activity of workspace B names folder %s", got)
	}
	if _, err := activityOn(w.a, q, boardB.ID, w.user); err != nil {
		t.Fatalf("an append naming another workspace's dashboard = %v, want a row with no folder", err)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM activity WHERE workspace_id = $1 AND folder_id IS NULL`, w.aID); n != 1 {
		t.Errorf("%d rows of workspace A have no folder, want the one that named workspace B's dashboard", n)
	}
	if _, err := db.ScopedPool(w.d).Exec(w.a, `INSERT INTO activity (type, target_kind, target_id, actor_kind, actor_id, actor_name, folder_id) VALUES ('dashboard.created', 'dashboard', gen_random_uuid(), 'user', gen_random_uuid(), 'Ada', $1)`, rawScalar[string](t, raw, `SELECT folder_id::text FROM dashboards WHERE id = $1`, boardB.ID)); sqlState(err) != foreignKeyViolation {
		t.Errorf("activity of workspace A in workspace B's folder = %v, want a foreign key refusal", err)
	}

	read := pgtype.Uint64{Uint64: 5, Valid: true}
	for _, ctx := range []context.Context{w.a, w.b} {
		if err := q.MarkInboxRead(ctx, dbsqlc.MarkInboxReadParams{UserID: w.user, ReadXid: read, ReadSeq: 5}); err != nil {
			t.Fatal(err)
		}
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM user_inbox_cursors WHERE user_id = $1`, w.user); n != 2 {
		t.Errorf("a user has %d inbox cursors across two workspaces, want one in each", n)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM user_inbox_cursors`); n != 1 {
		t.Errorf("workspace A sees %d cursors, want its own 1", n)
	}
	if err := q.MarkInboxRead(w.a, dbsqlc.MarkInboxReadParams{UserID: w.user, ReadXid: pgtype.Uint64{Uint64: 9, Valid: true}, ReadSeq: 9}); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[int](t, raw, `SELECT read_seq::int FROM user_inbox_cursors WHERE user_id = $1 AND workspace_id = $2`, w.user, w.bID); got != 5 {
		t.Errorf("moving workspace A's cursor moved workspace B's to %d", got)
	}

	if err := q.SetInboxItemUnread(w.a, dbsqlc.SetInboxItemUnreadParams{UserID: w.user, Seq: seqA, Unread: true}); err != nil {
		t.Fatal(err)
	}
	if err := q.SetInboxItemUnread(w.a, dbsqlc.SetInboxItemUnreadParams{UserID: w.user, Seq: seqB, Unread: true}); sqlState(err) != foreignKeyViolation {
		t.Errorf("an inbox state of workspace A on workspace B's activity = %v, want a foreign key refusal", err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM user_inbox_items WHERE seq = $1`, seqA); got != w.aID {
		t.Errorf("an inbox state made in workspace A landed in %s", got)
	}
	if n := w.countIn(w.b, t, `SELECT count(*) FROM user_inbox_items`); n != 0 {
		t.Errorf("workspace B sees %d inbox states of workspace A", n)
	}

	if err := accessRequestFor(w.a, q, boardA.ID, w.user, seqA); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM access_requests`); got != w.aID {
		t.Errorf("an access request made in workspace A landed in %s", got)
	}
	if err := accessRequestFor(w.a, q, boardB.ID, w.user, seqA); sqlState(err) != foreignKeyViolation {
		t.Errorf("an access request of workspace A for workspace B's dashboard = %v, want a foreign key refusal", err)
	}
	if err := accessRequestFor(w.a, q, boardA.ID, w.user, seqB); sqlState(err) != foreignKeyViolation {
		t.Errorf("an access request of workspace A noting workspace B's activity = %v, want a foreign key refusal", err)
	}
	if n := w.countIn(w.b, t, `SELECT count(*) FROM access_requests`); n != 0 {
		t.Errorf("workspace B sees %d access requests of workspace A", n)
	}

	raw.Exec(t, `DELETE FROM activity WHERE seq = $1`, seqA)
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text || ',' || (activity_seq IS NULL)::text FROM access_requests`); got != w.aID+",true" {
		t.Errorf("pruning the activity left the access request as %s, want its workspace kept and the link cleared", got)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM user_inbox_items WHERE seq = $1`, seqA); n != 0 {
		t.Errorf("%d inbox states outlive the activity they point to", n)
	}
}
