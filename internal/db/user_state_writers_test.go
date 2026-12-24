package db_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestTheUserStateWritersKeepOneRowPerMark(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	board := dashboardIn(w.a, t, q, folderIn(w.a, t, q, "Ops").ID, w.user, "Board")
	other := dashboardIn(w.a, t, q, folderIn(w.a, t, q, "More").ID, w.user, "Other")
	seq, err := activityOn(w.a, q, board.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	xid, err := q.ActivityXid(w.a, seq)
	if err != nil {
		t.Fatal(err)
	}

	if found, err := q.StarDashboard(w.a, dbsqlc.StarDashboardParams{UserID: w.user, DashboardID: board.ID}); err != nil || !found {
		t.Fatalf("star = %v, %v", found, err)
	}
	if found, err := q.StarDashboard(w.a, dbsqlc.StarDashboardParams{UserID: w.user, DashboardID: board.ID}); err != nil || !found {
		t.Fatalf("starring twice = %v, %v", found, err)
	}
	for _, d := range []pgtype.UUID{board.ID, other.ID, other.ID} {
		if err := q.SetHomeDashboard(w.a, dbsqlc.SetHomeDashboardParams{UserID: w.user, DashboardID: d}); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.SetInboxItemUnread(w.a, dbsqlc.SetInboxItemUnreadParams{UserID: w.user, Seq: seq, Unread: true}); err != nil {
		t.Fatal(err)
	}
	if err := q.SetInboxItemDone(w.a, dbsqlc.SetInboxItemDoneParams{UserID: w.user, Seq: seq}); err != nil {
		t.Fatal(err)
	}
	if err := q.ReopenInboxItem(w.a, dbsqlc.ReopenInboxItemParams{UserID: w.user, Seq: seq}); err != nil {
		t.Fatal(err)
	}
	if err := q.MarkInboxRead(w.a, dbsqlc.MarkInboxReadParams{UserID: w.user, ReadXid: xid, ReadSeq: seq}); err != nil {
		t.Fatal(err)
	}

	for rows, want := range map[string]int{
		`SELECT count(*)::int FROM user_bookmarks WHERE kind = 'star'`: 1,
		`SELECT count(*)::int FROM user_bookmarks WHERE kind = 'home'`: 1,
		`SELECT count(*)::int FROM user_inbox_cursors`:                 1,
		`SELECT count(*)::int FROM user_inbox_items`:                   0,
	} {
		if n := rawScalar[int](t, raw, rows); n != want {
			t.Errorf("%s = %d, want %d", rows, n, want)
		}
	}
	if got := rawScalar[string](t, raw, `SELECT dashboard_id::text FROM user_bookmarks WHERE kind = 'home'`); got != uuid.UUID(other.ID.Bytes).String() {
		t.Errorf("the home dashboard is %s, want the last one set", got)
	}
}

func TestUserStatePreferencesStayInTheirWorkspaceAndEndWithTheUser(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	zone := func(name string) dbsqlc.SetUserPreferencesParams {
		return dbsqlc.SetUserPreferencesParams{UserID: w.user, SetsTimeZone: true, TimeZone: pgtype.Text{String: name, Valid: true}}
	}
	if _, err := q.SetUserPreferences(w.a, zone("Asia/Kolkata")); err != nil {
		t.Fatal(err)
	}
	if _, err := q.GetUserPreferences(w.b, w.user); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("the other workspace reads the preferences: %v", err)
	}
	if _, err := q.SetUserPreferences(w.b, zone("UTC")); err != nil {
		t.Fatal(err)
	}
	if got, err := q.GetUserPreferences(w.a, w.user); err != nil || got.TimeZone.String != "Asia/Kolkata" {
		t.Errorf("the first workspace's zone = %v, %v", got.TimeZone, err)
	}

	raw.Exec(t, `DELETE FROM users WHERE id = $1`, w.user)

	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM user_preferences`); n != 0 {
		t.Errorf("%d rows of preferences outlive their user", n)
	}
}

func TestAStarDuringADashboardDeleteAnswersNotFoundAndLeavesNoOrphan(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	board := dashboardIn(w.a, t, q, folderIn(w.a, t, q, "Ops").ID, w.user, "Board")

	locked := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	letTheDeleteGo := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(letTheDeleteGo)
	deleted := make(chan error, 1)
	go func() {
		deleted <- raw.InTx(w.a, func(tq *dbsqlc.Queries) error {
			if _, err := tq.LockDashboardForDelete(w.a, board.ID); err != nil {
				return err
			}
			close(locked)
			<-release
			_, err := tq.DeleteDashboard(w.a, board.ID)
			return err
		})
	}()
	<-locked

	type starred struct {
		found bool
		err   error
	}
	starring := make(chan starred, 1)
	go func() {
		found, err := q.StarDashboard(w.a, dbsqlc.StarDashboardParams{UserID: w.user, DashboardID: board.ID})
		starring <- starred{found, err}
	}()
	select {
	case got := <-starring:
		t.Fatalf("a star finished while the dashboard delete held the row: %+v", got)
	case <-time.After(500 * time.Millisecond):
	}
	letTheDeleteGo()
	if err := <-deleted; err != nil {
		t.Fatal(err)
	}
	if got := <-starring; got.err != nil || got.found {
		t.Errorf("a star that waited for the delete = %+v, want not found", got)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM user_bookmarks WHERE kind = 'star'`); n != 0 {
		t.Errorf("%d stars outlive the dashboard", n)
	}
}

func TestDeletingAUserDeletesTheStarsOnTheirPersonalDashboards(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	bea := rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email, name, groups) VALUES ('test', 'bea', 'bea@example.com', 'Bea', '{}') RETURNING id::text`)
	raw.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'editor')`, w.aID, bea)
	personal := rawScalar[string](t, raw, `SELECT id::text FROM folders WHERE owner_id = $1`, bea)
	mine := dashboardIn(w.a, t, q, pgUUID(t, personal), pgUUID(t, bea), "Beas")
	kept := dashboardIn(w.a, t, q, folderIn(w.a, t, q, "Ops").ID, w.user, "Kept")
	for _, d := range []pgtype.UUID{mine.ID, kept.ID} {
		if found, err := q.StarDashboard(w.a, dbsqlc.StarDashboardParams{UserID: w.user, DashboardID: d}); err != nil || !found {
			t.Fatalf("star = %v, %v", found, err)
		}
	}

	raw.Exec(t, `DELETE FROM users WHERE id = $1`, bea)

	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM dashboards WHERE id = $1`, mine.ID); n != 0 {
		t.Fatal("the personal dashboard outlives its owner")
	}
	if got := rawScalar[string](t, raw, `SELECT string_agg(dashboard_id::text, ',') FROM user_bookmarks WHERE kind = 'star'`); got != uuid.UUID(kept.ID.Bytes).String() {
		t.Errorf("stars left = %s, want only the one on the kept dashboard", got)
	}
}

func TestDeletingATargetDeletesItsBookmarks(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	board := uuid.UUID(dashboardIn(w.a, t, q, folderIn(w.a, t, q, "Ops").ID, w.user, "Board").ID.Bytes).String()
	user := uuid.UUID(w.user.Bytes).String()
	chat := rawScalar[string](t, raw, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', $2) RETURNING id::text`, w.aID, user)
	message := rawScalar[string](t, raw, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES ($1, $2, 'user', $3, 'Ada', 'Hi') RETURNING id::text`, w.aID, chat, user)
	run := rawScalar[string](t, raw, `INSERT INTO runs (workspace_id, conversation_id, message_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES ($1, $2, $3, 'ask', 'ask', 'user', $4, 'Ada', 'user') RETURNING id::text`, w.aID, chat, message, user)
	raw.Exec(t, `INSERT INTO user_bookmarks (workspace_id, user_id, kind, dashboard_id, conversation_id, run_id, message_id) VALUES
		($1, $2, 'star', $3, NULL, NULL, NULL), ($1, $2, 'home', $3, NULL, NULL, NULL),
		($1, $2, 'pin', NULL, $4, NULL, NULL), ($1, $2, 'mute', NULL, $4, NULL, NULL),
		($1, $2, 'pin', NULL, NULL, $5, NULL), ($1, $2, 'archive', NULL, NULL, $5, NULL),
		($1, $2, 'read', NULL, NULL, NULL, $6)`, w.aID, user, board, chat, run, message)

	for _, step := range []struct {
		target, deletion, id string
		left                 int
	}{
		{"run_id", `DELETE FROM runs WHERE id = $1`, run, 5},
		{"message_id", `DELETE FROM messages WHERE id = $1`, message, 4},
		{"conversation_id", `DELETE FROM conversations WHERE id = $1`, chat, 2},
		{"dashboard_id", `DELETE FROM dashboards WHERE id = $1`, board, 0},
	} {
		raw.Exec(t, step.deletion, step.id)
		if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM user_bookmarks WHERE `+step.target+` IS NOT NULL`); n != 0 {
			t.Errorf("%d bookmarks keep their %s after it was deleted", n, step.target)
		}
		if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM user_bookmarks`); n != step.left {
			t.Errorf("after deleting the %s, %d bookmarks are left, want %d", step.target, n, step.left)
		}
	}
}
