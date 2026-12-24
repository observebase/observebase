package db_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db/dbtest"
)

const (
	uniqueViolationState = "23505"
	checkViolationState  = "23514"
	seededUser           = `(SELECT id FROM users WHERE oidc_subject = $1::text)`
	seededDashboard      = `(SELECT id FROM dashboards WHERE workspace_id = $1)`
	seededObservation    = `(SELECT id FROM observations WHERE workspace_id = $1)`
	seededAnnotation     = `(SELECT id FROM annotations WHERE workspace_id = $1)`
	seededBlock          = `(SELECT id FROM observation_blocks WHERE workspace_id = $1)`
	seededActivity       = `(SELECT seq FROM activity WHERE workspace_id = $1)`
)

type stateCase struct {
	name  string
	setup []string
	stmt  string
	want  string
}

func runStateCases(t *testing.T, cases []stateCase) {
	t.Helper()
	d := dbtest.New(t)
	db := d.SQLDB(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ws := dbtest.SeedWorkspace(t, d)
			for _, setup := range c.setup {
				if _, err := db.ExecContext(t.Context(), typed(setup), ws); err != nil {
					t.Fatalf("setup %q: %v", setup, err)
				}
			}
			err := execState(t.Context(), db, typed(c.stmt), ws)
			if got := sqlState(err); got != c.want {
				t.Fatalf("state = %q (%v), want %q", got, err, c.want)
			}
		})
	}
}

func typed(stmt string) string {
	return strings.ReplaceAll(stmt, "$1", "$1::uuid")
}

func execState(ctx context.Context, db *sql.DB, stmt string, ws uuid.UUID) error {
	_, err := db.ExecContext(ctx, stmt, ws)
	return err
}

const (
	seededConversation = `(SELECT id FROM conversations WHERE workspace_id = $1)`
	seededRun          = `(SELECT id FROM runs WHERE workspace_id = $1)`
	seededMessage      = `(SELECT id FROM messages WHERE workspace_id = $1)`
)

func bookmark(kind, target, id string) string {
	return `INSERT INTO user_bookmarks (workspace_id, user_id, kind, ` + target + `) VALUES ($1, ` + seededUser + `, '` + kind + `', ` + id + `)`
}

func TestABookmarkNamesOneTargetOfItsKindOnce(t *testing.T) {
	t.Parallel()
	star := bookmark("star", "dashboard_id", seededDashboard)
	home := bookmark("home", "dashboard_id", seededDashboard)
	runStateCases(t, []stateCase{
		{name: "every kind on each target it takes is accepted", setup: []string{
			bookmark("pin", "conversation_id", seededConversation),
			bookmark("pin", "run_id", seededRun),
			bookmark("archive", "conversation_id", seededConversation),
			bookmark("archive", "run_id", seededRun),
			bookmark("mute", "conversation_id", seededConversation),
			bookmark("read", "conversation_id", seededConversation),
			bookmark("read", "message_id", seededMessage),
		}, stmt: home},
		{name: "a user stars a target once, as the seed did", stmt: star, want: uniqueViolationState},
		{name: "a user reads a message once", setup: []string{bookmark("read", "message_id", seededMessage)}, stmt: bookmark("read", "message_id", seededMessage), want: uniqueViolationState},
		{name: "a user has one home", setup: []string{home, `INSERT INTO dashboards (workspace_id, folder_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
			SELECT $1, folder_id, 'Other', 1, 'user', ` + seededUser + `, 'Seed', 'direct' FROM dashboards WHERE workspace_id = $1`},
			stmt: bookmark("home", "dashboard_id", `(SELECT id FROM dashboards WHERE workspace_id = $1 AND title = 'Other')`), want: uniqueViolationState},
		{name: "a star on a conversation is refused", stmt: bookmark("star", "conversation_id", seededConversation), want: checkViolationState},
		{name: "a pin on a dashboard is refused", stmt: bookmark("pin", "dashboard_id", seededDashboard), want: checkViolationState},
		{name: "a mute on a run is refused", stmt: bookmark("mute", "run_id", seededRun), want: checkViolationState},
		{name: "a read of a run is refused", stmt: bookmark("read", "run_id", seededRun), want: checkViolationState},
		{name: "a kind that is not one is refused", stmt: bookmark("follow", "dashboard_id", seededDashboard), want: checkViolationState},
		{name: "a bookmark with no target is refused", stmt: `INSERT INTO user_bookmarks (workspace_id, user_id, kind) VALUES ($1, ` + seededUser + `, 'star')`, want: checkViolationState},
		{name: "a bookmark with two targets is refused", stmt: `INSERT INTO user_bookmarks (workspace_id, user_id, kind, conversation_id, run_id) VALUES ($1, ` + seededUser + `, 'pin', ` + seededConversation + `, ` + seededRun + `)`, want: checkViolationState},
	})
}

func preference(columns, values string) string {
	return `INSERT INTO user_preferences (workspace_id, user_id, ` + columns + `) VALUES ($1, ` + seededUser + `, ` + values + `)`
}

func TestUserStateKeepsOneRowOfPreferencesPerUser(t *testing.T) {
	t.Parallel()
	forget := []string{`DELETE FROM user_preferences WHERE workspace_id = $1`}
	runStateCases(t, []stateCase{
		{name: "a user has one row, as the seed made", stmt: preference("model", "'m'"), want: uniqueViolationState},
		{name: "a model with an effort is accepted", setup: forget, stmt: preference("model, effort", "'m', 'high'")},
		{name: "an effort without a model is refused", setup: forget, stmt: preference("effort", "'high'"), want: checkViolationState},
		{name: "an empty zone is refused", setup: forget, stmt: preference("time_zone", "''"), want: checkViolationState},
		{name: "an empty model is refused", setup: forget, stmt: preference("model", "''"), want: checkViolationState},
	})
}

func TestTheInboxKeepsOneCursorPerUserAndOneItemPerActivity(t *testing.T) {
	t.Parallel()
	cursor := `INSERT INTO user_inbox_cursors (workspace_id, user_id, read_xid, read_seq) VALUES ($1, ` + seededUser + `, '1'::xid8, 0)`
	runStateCases(t, []stateCase{
		{name: "a user has one inbox cursor, as the seed set", stmt: cursor, want: uniqueViolationState},
		{name: "an inbox item is kept once per activity, as the seed did", stmt: `INSERT INTO user_inbox_items (workspace_id, user_id, seq, unread, done) VALUES ($1, ` + seededUser + `, ` + seededActivity + `, false, false)`, want: uniqueViolationState},
	})
}

func observationLink(columns, values string) string {
	return `INSERT INTO observation_links (workspace_id, observation_id, dashboard_id, ` + columns + `) VALUES ($1, ` + seededObservation + `, ` + seededDashboard + `, ` + values + `)`
}

func TestObservationLinksKeepOneLinkPerBlockAndOnePinPerDashboard(t *testing.T) {
	t.Parallel()
	creator := `'link', 'user', ` + seededUser
	runStateCases(t, []stateCase{
		{name: "a link and a block link are accepted together", setup: []string{
			observationLink("kind, created_by_kind, created_by_id", creator),
		}, stmt: observationLink("kind, created_by_kind, created_by_id, block_id", creator+`, `+seededBlock)},
		{name: "a dashboard is pinned to an observation once", stmt: observationLink("kind, annotation_id", `'pin', `+seededAnnotation), want: uniqueViolationState},
		{name: "a user links one dashboard to an observation once", setup: []string{observationLink("kind, created_by_kind, created_by_id", creator)}, stmt: observationLink("kind, created_by_kind, created_by_id", creator), want: uniqueViolationState},
		{name: "a user links one dashboard to a block once", setup: []string{observationLink("kind, created_by_kind, created_by_id, block_id", creator+`, `+seededBlock)}, stmt: observationLink("kind, created_by_kind, created_by_id, block_id", creator+`, `+seededBlock), want: uniqueViolationState},
	})
}

func TestObservationLinksIndexEveryKeyTheirCascadesFollow(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	for index, want := range map[string]string{
		"observation_links_observation_idx": "(observation_id)",
		"observation_links_block_idx":       "(block_id) WHERE (block_id IS NOT NULL)",
		"observation_links_dashboard_idx":   "(dashboard_id)",
		"observation_links_annotation_idx":  "(annotation_id) WHERE (annotation_id IS NOT NULL)",
	} {
		var def string
		if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, index).Scan(&def); err != nil {
			t.Fatalf("%s: %v", index, err)
		}
		if !strings.Contains(def, want) {
			t.Errorf("%s = %s, want it on %s", index, def, want)
		}
	}
}

func TestAccessRequestsTakeDatasourceRequestsBesideDashboardAndObservationOnes(t *testing.T) {
	t.Parallel()
	datasource := func(extra string) string {
		return `INSERT INTO access_requests (workspace_id, id, requester_kind, requester_id, requester_name, granters, datasource_id` + extra + `)
			VALUES ($1, gen_random_uuid(), 'user', ` + seededUser + `, 'Seed', '{}', (SELECT id FROM datasources WHERE workspace_id = $1 AND kind = 'query')`
	}
	open := datasource("") + `)`
	decided := datasource(", decision, decided_at") + `, 'declined', now())`
	runStateCases(t, []stateCase{
		{name: "a datasource request names no dashboard or observation", stmt: open},
		{name: "a user has one open request per datasource", setup: []string{open}, stmt: open, want: uniqueViolationState},
		{name: "a decided request does not block a new one", setup: []string{decided}, stmt: open},
		{name: "a request for two objects is refused", stmt: datasource(", dashboard_id") + `, (SELECT id FROM dashboards WHERE workspace_id = $1))`, want: checkViolationState},
		{name: "a request with no object is refused", stmt: `INSERT INTO access_requests (workspace_id, id, requester_kind, requester_id, requester_name, granters) VALUES ($1, gen_random_uuid(), 'user', ` + seededUser + `, 'Seed', '{}')`, want: checkViolationState},
	})
}

func TestWorkspaceMembersCarryAnIdAndAStateThatMatchesTheirUser(t *testing.T) {
	t.Parallel()
	runStateCases(t, []stateCase{
		{name: "a member written as before is active with an id", stmt: `UPDATE workspace_members SET role = 'viewer' WHERE workspace_id = $1 AND state = 'active' AND id IS NOT NULL`},
		{name: "an invited row with a user is refused", stmt: `UPDATE workspace_members SET state = 'invited', email = 'a@b.test', invited_by_kind = 'user', invited_by_id = gen_random_uuid() WHERE workspace_id = $1`, want: checkViolationState},
	})
	d := dbtest.New(t)
	ws := dbtest.SeedWorkspace(t, d)
	var distinct, rows int
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(DISTINCT id), count(*) FROM workspace_members WHERE workspace_id = $1`, ws).Scan(&distinct, &rows); err != nil || rows == 0 || distinct != rows {
		t.Fatalf("distinct ids = %d of %d rows (%v)", distinct, rows, err)
	}
}

func TestDashboardViewsTakeADayACountAndALastView(t *testing.T) {
	t.Parallel()
	runStateCases(t, []stateCase{
		{name: "a view is counted for its day", stmt: `UPDATE dashboard_views SET day = current_date, views = 3, last_viewed_at = now() WHERE workspace_id = $1`},
	})
}
