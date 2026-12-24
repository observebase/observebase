package db_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

type discussions struct {
	t    *testing.T
	raw  *dbtest.Database
	ws   string
	user pgtype.UUID
}

func (h discussions) conversation(kind string, subject pgtype.UUID, visibility string) uuid.UUID {
	h.t.Helper()
	column := map[string]string{"dashboard": "dashboard_id", "observation": "observation_id", "proposal": "proposal_id"}[kind]
	id := uuid.New()
	if visibility == "private" {
		h.raw.Exec(h.t, fmt.Sprintf(`INSERT INTO conversations (id, workspace_id, subject_kind, %s, visibility, owner_kind, owner_id) VALUES ($1, $2, $3, $4, 'private', 'user', $5)`, column),
			id, h.ws, kind, subject, h.user)
		return id
	}
	h.raw.Exec(h.t, fmt.Sprintf(`INSERT INTO conversations (id, workspace_id, subject_kind, %s, visibility) VALUES ($1, $2, $3, $4, 'shared')`, column), id, h.ws, kind, subject)
	return id
}

func (h discussions) message(conversation uuid.UUID, thread any, kind string, run any) uuid.UUID {
	h.t.Helper()
	id := uuid.New()
	h.raw.Exec(h.t, `INSERT INTO messages (id, workspace_id, conversation_id, thread_id, kind, run_id, author_kind, author_id, author_name, body)
		VALUES ($1, $2, $3, $4, $5, $6, 'user', $7, 'Ada', 'text')`, id, h.ws, conversation, thread, kind, run, h.user)
	return id
}

func (h discussions) panelThread(conversation uuid.UUID, dashboard pgtype.UUID, panel string, resolved bool) uuid.UUID {
	h.t.Helper()
	id := uuid.New()
	h.raw.Exec(h.t, `INSERT INTO messages (id, workspace_id, conversation_id, kind, author_kind, author_id, author_name, body, refs, dashboard_id, dashboard_version,
			resolved_at, resolved_by_kind, resolved_by_id, resolved_by_name)
		VALUES ($1, $2, $3, 'message', 'user', $4, 'Ada', 'look', jsonb_build_object('anchor', jsonb_build_object('panel_id', $5::text)), $6, 1,
			CASE WHEN $7::boolean THEN now() END, CASE WHEN $7::boolean THEN 'user' END, CASE WHEN $7::boolean THEN $4::uuid END, CASE WHEN $7::boolean THEN 'Ada' END)`,
		id, h.ws, conversation, h.user, panel, dashboard, resolved)
	return id
}

func TestTheCommentCountsFollowTheMessagesOfTheSharedConversations(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	h := discussions{t: t, raw: raw, ws: w.aID, user: w.user}
	ops := folderIn(w.a, t, q, "Ops")
	board := dashboardIn(w.a, t, q, ops.ID, w.user, "Board")
	quiet := dashboardIn(w.a, t, q, ops.ID, w.user, "Quiet")
	obs := observationIn(w.a, t, q, ops.ID, w.user, "Outage")
	other := observationIn(w.a, t, q, ops.ID, w.user, "Other")

	boardTalk := h.conversation("dashboard", board.ID, "shared")
	quietTalk := h.conversation("dashboard", quiet.ID, "shared")
	first := h.panelThread(boardTalk, board.ID, "p1", false)
	h.message(boardTalk, first, "message", nil)
	h.message(boardTalk, first, "run", nil)
	h.panelThread(boardTalk, board.ID, "p2", true)
	h.panelThread(boardTalk, board.ID, "p3", false)
	h.panelThread(quietTalk, quiet.ID, "p1", true)

	rows, err := q.ListDashboards(w.a, dbsqlc.ListDashboardsParams{
		ViewsSince: pgtype.Date{Time: time.Now().AddDate(0, 0, -30), Valid: true}, Folders: []pgtype.UUID{ops.ID},
		UnopenedBefore: pgtype.Timestamptz{Time: time.Now(), Valid: true}, RepairPrefix: "repair", RowLimit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	unresolved := map[pgtype.UUID]int64{}
	for _, row := range rows {
		unresolved[row.Dashboard.ID] = row.OpenCommentCount
	}
	if len(unresolved) != 2 || unresolved[board.ID] != 2 || unresolved[quiet.ID] != 0 {
		t.Errorf("open comments = %v, want 2 on the board and none on the other dashboard", unresolved)
	}

	panels, err := q.CountPanelComments(w.a, dbsqlc.CountPanelCommentsParams{DashboardID: board.ID, PanelIds: []string{"p1", "p2", "p4"}})
	if err != nil {
		t.Fatal(err)
	}
	comments := map[string]int32{}
	for _, row := range panels {
		comments[row.PanelID] = row.Comments
	}
	if len(comments) != 2 || comments["p1"] != 3 || comments["p2"] != 1 {
		t.Errorf("panel comments = %v, want 3 on p1 and 1 on p2", comments)
	}

	reply, err := runOnDashboardIn(w.a, q, board.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	obsTalk := h.conversation("observation", obs.ID, "shared")
	h.conversation("observation", other.ID, "shared")
	privateTalk := h.conversation("observation", obs.ID, "private")
	h.message(obsTalk, nil, "message", nil)
	h.message(obsTalk, nil, "run", reply.ID)
	block := h.message(obsTalk, nil, "message", nil)
	h.message(obsTalk, block, "message", nil)
	h.message(obsTalk, nil, "wake", nil)
	h.message(privateTalk, nil, "message", nil)
	page := h.message(obsTalk, nil, "page", nil)

	counted, err := q.CountObservationMessages(w.a, []pgtype.UUID{obs.ID, other.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(counted) != 1 || counted[0].ObservationID != obs.ID || counted[0].Messages != 4 {
		t.Errorf("observation messages = %+v, want 4 on the observation with a discussion", counted)
	}
	got, err := q.ObservationThread(w.a, obs.ID)
	if err != nil || got.Bytes != page {
		t.Errorf("page thread = %v, %v, want %s", got, err, page)
	}
	pages, err := q.ObservationThreads(w.a, []pgtype.UUID{obs.ID, other.ID})
	if err != nil || len(pages) != 1 || pages[0].ObservationID != obs.ID || pages[0].ID.Bytes != page {
		t.Errorf("page threads = %+v, %v", pages, err)
	}
}

func TestTheRestrictedAnswerReadersCountOnlyRunRepliesInSharedConversations(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	h := discussions{t: t, raw: raw, ws: w.aID, user: w.user}
	ops := folderIn(w.a, t, q, "Ops")
	elsewhere := dashboardIn(w.a, t, q, ops.ID, w.user, "Elsewhere")
	board := dashboardIn(w.a, t, q, ops.ID, w.user, "Board")
	annotated := dashboardIn(w.a, t, q, ops.ID, w.user, "Annotated")
	proposed := dashboardIn(w.a, t, q, ops.ID, w.user, "Proposed")
	private := dashboardIn(w.a, t, q, ops.ID, w.user, "Private")
	obs := observationIn(w.a, t, q, ops.ID, w.user, "Outage")
	hidden := observationIn(w.a, t, q, ops.ID, w.user, "Hidden")
	proposal, err := proposalIn(w.a, q, proposed.ID, w.user, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	run, err := runOnDashboardIn(w.a, q, elsewhere.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	raw.Exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, run.ID)
	dashboardHolds := func(id pgtype.UUID) bool {
		return rawScalar[bool](t, raw, `SELECT dashboard_holds_restricted_answer($1)`, id)
	}
	observationHolds := func(id pgtype.UUID) bool {
		return rawScalar[bool](t, raw, `SELECT observation_holds_restricted_answer($1)`, id)
	}
	copied := func(table string, id pgtype.UUID) bool {
		return rawScalar[bool](t, raw, fmt.Sprintf(`SELECT copied_restricted_answer FROM %s WHERE id = $1`, table), id)
	}

	boardTalk := h.conversation("dashboard", board.ID, "shared")
	proposalTalk := h.conversation("proposal", proposal.ID, "shared")
	obsTalk := h.conversation("observation", obs.ID, "shared")
	privateTalk := h.conversation("dashboard", private.ID, "private")
	hiddenPrivate := h.conversation("observation", hidden.ID, "private")
	h.message(boardTalk, nil, "message", nil)
	h.message(privateTalk, nil, "run", run.ID)
	h.message(hiddenPrivate, nil, "run", run.ID)
	for _, tc := range []struct {
		name string
		got  bool
	}{
		{"a dashboard whose discussion has no run reply", dashboardHolds(board.ID)},
		{"a dashboard whose private chat has the reply", dashboardHolds(private.ID)},
		{"an observation whose private chat has it", observationHolds(hidden.ID)},
	} {
		if tc.got {
			t.Errorf("%s holds a restricted answer", tc.name)
		}
	}

	h.message(boardTalk, nil, "run", run.ID)
	h.message(proposalTalk, nil, "run", run.ID)
	h.message(obsTalk, nil, "run", run.ID)
	for _, tc := range []struct {
		name string
		got  bool
	}{
		{"a dashboard with a reply in its discussion", dashboardHolds(board.ID)},
		{"a dashboard with a reply in its proposal thread", dashboardHolds(proposed.ID)},
		{"an observation with a reply in its discussion", observationHolds(obs.ID)},
	} {
		if !tc.got {
			t.Errorf("%s does not hold a restricted answer", tc.name)
		}
	}
	if dashboardHolds(annotated.ID) || observationHolds(hidden.ID) {
		t.Error("a subject with no run reply holds a restricted answer")
	}

	raw.Exec(t, `SELECT keep_copies_of_run($1)`, run.ID)
	for _, tc := range []struct {
		name string
		got  bool
		want bool
	}{
		{"a dashboard with a reply in its discussion", copied("dashboards", board.ID), true},
		{"a dashboard with a reply in its proposal thread", copied("dashboards", proposed.ID), true},
		{"an observation with a reply in its discussion", copied("observations", obs.ID), true},
		{"the dashboard the run was asked on", copied("dashboards", elsewhere.ID), false},
		{"a dashboard with only a private chat", copied("dashboards", private.ID), false},
		{"a dashboard with no reply", copied("dashboards", annotated.ID), false},
		{"an observation with a private chat", copied("observations", hidden.ID), false},
	} {
		if tc.got != tc.want {
			t.Errorf("%s is marked as holding a copy = %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}

func TestTheRunReadersFindTheirThreadThroughMessages(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	h := discussions{t: t, raw: raw, ws: w.aID, user: w.user}
	ops := folderIn(w.a, t, q, "Ops")
	secret := folderIn(w.a, t, q, "Secret")
	raw.Exec(t, `UPDATE folders SET admins_only = true WHERE id = $1`, secret.ID)
	board := dashboardIn(w.a, t, q, secret.ID, w.user, "Board")
	visible := dashboardIn(w.a, t, q, ops.ID, w.user, "Visible")
	boardTalk := h.conversation("dashboard", board.ID, "shared")
	visibleTalk := h.conversation("dashboard", visible.ID, "shared")

	thread := func(conversation uuid.UUID, dashboard pgtype.UUID) uuid.UUID {
		return h.panelThread(conversation, dashboard, "p1", false)
	}
	asked := func(root uuid.UUID, dashboard pgtype.UUID) dbsqlc.Run {
		run, err := runOnDashboardIn(w.a, q, dashboard, w.user)
		if err != nil {
			t.Fatal(err)
		}
		raw.Exec(t, `UPDATE runs SET input = input || jsonb_build_object('thread_message_id', $1::uuid) WHERE id = $2`, root, run.ID)
		return run
	}

	secretRoot := thread(boardTalk, board.ID)
	visibleRoot := thread(visibleTalk, visible.ID)
	inSecret, inVisible := asked(secretRoot, board.ID), asked(visibleRoot, visible.ID)
	if err := q.ShareRunTargets(w.a, inSecret.ID); err != nil {
		t.Errorf("locking the folders of a run asked in a thread: %v", err)
	}
	writes, err := q.GetRunWrites(w.a, inSecret.ID)
	if err != nil || !writes.InThread || !writes.ThreadAdminsOnly || writes.ThreadFolderID != secret.ID {
		t.Errorf("writes in an Admin-only thread = %+v, %v", writes, err)
	}
	writes, err = q.GetRunWrites(w.a, inVisible.ID)
	if err != nil || !writes.InThread || writes.ThreadAdminsOnly || writes.ThreadFolderID != ops.ID {
		t.Errorf("writes in a thread anyone reads = %+v, %v", writes, err)
	}

	earlier, err := runOnDashboardIn(w.a, q, visible.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	raw.Exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, earlier.ID)
	h.message(visibleTalk, visibleRoot, "run", earlier.ID)
	for _, tc := range []struct {
		name string
		run  pgtype.UUID
		want bool
	}{
		{"a run asked in a thread where a restricted run replied", inVisible.ID, true},
		{"a run asked in a thread with no restricted run", inSecret.ID, false},
		{"a run asked outside any thread", earlier.ID, false},
	} {
		if got, err := q.RunInheritsReadRestricted(w.a, tc.run); err != nil || got != tc.want {
			t.Errorf("%s inherits restriction = %v, %v, want %v", tc.name, got, err, tc.want)
		}
	}
}

func TestAThreadReplyIsOnlyOwedWhenNoSharedConversationHoldsTheRunsMessage(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	h := discussions{t: t, raw: raw, ws: w.aID, user: w.user}
	ops := folderIn(w.a, t, q, "Ops")
	board := dashboardIn(w.a, t, q, ops.ID, w.user, "Board")
	talk := h.conversation("dashboard", board.ID, "shared")
	chat := h.conversation("dashboard", board.ID, "private")

	finished := func() pgtype.UUID {
		run, err := runOnDashboardIn(w.a, q, board.ID, w.user)
		if err != nil {
			t.Fatal(err)
		}
		raw.Exec(t, `UPDATE runs SET state = 'succeeded', started_at = now() - interval '3 days', finished_at = now() - interval '2 days',
			input = input || jsonb_build_object('thread_message_id', gen_random_uuid()) WHERE id = $1`, run.ID)
		return run.ID
	}
	replied, silent, onlyInChat := finished(), finished(), finished()
	h.message(talk, nil, "run", replied)
	h.message(chat, nil, "run", onlyInChat)

	abandoned, err := q.AbandonThreadReplies(w.a, dbsqlc.AbandonThreadRepliesParams{Terminal: []string{"succeeded", "failed", "canceled"}, WithinSeconds: 86400})
	if err != nil || abandoned != 2 {
		t.Fatalf("abandoned %d replies, %v, want the two with no reply in a shared conversation", abandoned, err)
	}
	for run, want := range map[pgtype.UUID]bool{replied: false, silent: true, onlyInChat: true} {
		if got := rawScalar[bool](t, raw, `SELECT thread_reply_abandoned_at IS NOT NULL FROM runs WHERE id = $1`, run); got != want {
			t.Errorf("run %v abandoned its reply = %v, want %v", run, got, want)
		}
	}
	if again, err := q.AbandonThreadReplies(w.a, dbsqlc.AbandonThreadRepliesParams{Terminal: []string{"succeeded", "failed", "canceled"}, WithinSeconds: 86400}); err != nil || again != 0 {
		t.Errorf("a second sweep abandoned %d replies, %v", again, err)
	}
}
