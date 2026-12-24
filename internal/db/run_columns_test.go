package db_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

type runColumns struct {
	t     *testing.T
	raw   *dbtest.Database
	q     *dbsqlc.Queries
	w     twoWorkspaces
	board dbsqlc.Dashboard
	ops   dbsqlc.Folder
}

func newRunColumns(t *testing.T) runColumns {
	t.Helper()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	ops := folderIn(w.a, t, q, "Ops")
	return runColumns{t: t, raw: raw, q: q, w: w, ops: ops, board: dashboardIn(w.a, t, q, ops.ID, w.user, "Board")}
}

func (c runColumns) running() pgtype.UUID {
	c.t.Helper()
	board := dashboardIn(c.w.a, c.t, c.q, c.ops.ID, c.w.user, "Board "+uuid.NewString())
	run, err := runOnDashboardIn(c.w.a, c.q, board.ID, c.w.user)
	if err != nil {
		c.t.Fatal(err)
	}
	c.raw.Exec(c.t, `UPDATE runs SET state = 'running', claim_epoch = 1, started_at = now() WHERE id = $1`, run.ID)
	return run.ID
}

func (c runColumns) read(run pgtype.UUID, columns string) string {
	c.t.Helper()
	return rawScalar[string](c.t, c.raw, `SELECT concat_ws('|', `+columns+`) FROM runs WHERE id = $1`, run)
}

func (c runColumns) dashboardOf(run pgtype.UUID) pgtype.UUID {
	c.t.Helper()
	return pgUUID(c.t, c.read(run, `dashboard_id`))
}

func (c runColumns) commit(run pgtype.UUID, version int32) {
	c.t.Helper()
	if _, err := c.q.InsertDashboardVersion(c.w.a, dbsqlc.InsertDashboardVersionParams{
		DashboardID: c.dashboardOf(run), Version: version, Spec: []byte(`{}`), Summary: "s", AuthorKind: "user", AuthorID: c.w.user, AuthorName: "Ada", RunID: run,
	}); err != nil {
		c.t.Fatal(err)
	}
}

func (c runColumns) answer(run pgtype.UUID) {
	c.t.Helper()
	now := time.Now()
	if _, err := c.q.InsertFinding(c.w.a, dbsqlc.InsertFindingParams{
		ID: run, RunID: run, Title: "Cause", Markdown: "text", Evidence: []byte(`[]`),
		TimeFrom: pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true}, TimeTo: pgtype.Timestamptz{Time: now, Valid: true},
		CreatedByKind: "user", CreatedByID: c.w.user, CreatedByName: "Ada",
	}); err != nil {
		c.t.Fatal(err)
	}
}

var running = []string{"running", "canceling"}

func TestACommittedVersionIsStoredOnItsRunAndBecomesItsResultWhenItSucceeds(t *testing.T) {
	t.Parallel()
	c := newRunColumns(t)
	run := c.running()
	c.commit(run, 2)
	board := c.read(run, `dashboard_id`)
	if got := c.read(run, `committed_kind, committed_version, committed_dashboard_id, coalesce(result_version::text, '-'), result_kind`); got != "version|2|"+board+"|-|none" {
		t.Errorf("a running run that committed = %s", got)
	}
	if _, err := c.q.SucceedRun(c.w.a, dbsqlc.SucceedRunParams{ID: run, FromStates: running, ClaimEpoch: 1}); err != nil {
		t.Fatal(err)
	}
	if got := c.read(run, `state, result_version, result_kind`); got != "succeeded|2|version" {
		t.Errorf("a succeeded run = %s", got)
	}
}

func TestAFailedRunKeepsWhatItCommittedAsItsResultVersion(t *testing.T) {
	t.Parallel()
	c := newRunColumns(t)
	bare, committed := c.running(), c.running()
	c.commit(committed, 2)
	for _, run := range []pgtype.UUID{bare, committed} {
		if _, err := c.q.FailRun(c.w.a, dbsqlc.FailRunParams{ID: run, Error: "boom", FailureCode: pgtype.Text{String: "internal", Valid: true}, FromStates: running, ClaimEpoch: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if got := c.read(bare, `state, coalesce(result_version::text, '-'), result_kind`); got != "failed|-|none" {
		t.Errorf("a failed run that saved nothing = %s", got)
	}
	if got := c.read(committed, `state, result_version, result_kind`); got != "failed|2|none" {
		t.Errorf("a failed run that committed = %s", got)
	}
}

func TestTheFirstCancelRequestNamesWhoCanceled(t *testing.T) {
	t.Parallel()
	c := newRunColumns(t)
	run := c.running()
	first, second := pgtype.UUID{Bytes: uuid.New(), Valid: true}, pgtype.UUID{Bytes: uuid.New(), Valid: true}
	if err := c.q.RequestRunCancel(c.w.a, dbsqlc.RequestRunCancelParams{ID: run, ByKind: "user", ByID: first, ByName: "Ada", FirstRequest: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.q.RequestRunCancel(c.w.a, dbsqlc.RequestRunCancelParams{ID: run, ByKind: "service_account", ByID: second, ByName: "bot", FirstRequest: false}); err != nil {
		t.Fatal(err)
	}
	want := rawScalar[string](t, c.raw, `SELECT $1::uuid::text`, first)
	if got := c.read(run, `state, canceled_by_kind, canceled_by_id, canceled_by_name, cancel_requested_at IS NOT NULL`); got != "canceling|user|"+want+"|Ada|t" {
		t.Errorf("a canceled run = %s", got)
	}
}

func TestASavedBuildMarksItsRunPartialAndDropsTheCommittedVersion(t *testing.T) {
	t.Parallel()
	c := newRunColumns(t)
	run := c.running()
	c.commit(run, 2)
	if _, err := c.q.MarkRunBuildSaved(c.w.a, dbsqlc.MarkRunBuildSavedParams{ID: run, DashboardID: c.dashboardOf(run), ResultVersion: 2, FromStates: running}); err != nil {
		t.Fatal(err)
	}
	if got := c.read(run, `build_saved_at IS NOT NULL, coalesce(committed_kind, '-'), coalesce(committed_version::text, '-'), result_version, result_kind`); got != "t|-|-|2|partial_version" {
		t.Errorf("a run whose build was saved = %s", got)
	}
}

func TestASavedAnswerCommitsItsRunAsAFindingThatALaterVersionKeeps(t *testing.T) {
	t.Parallel()
	c := newRunColumns(t)
	run := c.running()
	c.answer(run)
	if got := c.read(run, `committed_kind`); got != "finding" {
		t.Errorf("a run with a saved answer = %s", got)
	}
	c.commit(run, 2)
	if _, err := c.q.SucceedFindingRun(c.w.a, dbsqlc.SucceedFindingRunParams{ID: run, FromStates: running, ClaimEpoch: 1}); err != nil {
		t.Fatal(err)
	}
	if got := c.read(run, `committed_kind, committed_version, result_kind`); got != "finding|2|observation" {
		t.Errorf("a run with an answer and a version = %s", got)
	}
	c.raw.Exec(t, `DELETE FROM answers WHERE run_id = $1`, run)
	if got := c.read(run, `committed_kind`); got != "finding" {
		t.Errorf("a run whose answer was deleted = %s", got)
	}
}

func TestAPostedReplyStampsItsRunOnce(t *testing.T) {
	t.Parallel()
	c := newRunColumns(t)
	h := discussions{t: t, raw: c.raw, ws: c.w.aID, user: c.w.user}
	talk := h.conversation("dashboard", c.board.ID, "shared")
	root := h.message(talk, nil, "message", nil)
	run := c.running()
	c.raw.Exec(t, `UPDATE runs SET input = input || jsonb_build_object('thread_message_id', $2::uuid) WHERE id = $1`, run, root)
	untold := c.running()

	post := func(run pgtype.UUID, thread any) pgtype.Timestamptz {
		t.Helper()
		var threadID pgtype.UUID
		if thread != nil {
			threadID = pgtype.UUID{Bytes: thread.(uuid.UUID), Valid: true}
		}
		at, err := c.q.InsertRunReplyMessage(c.w.a, dbsqlc.InsertRunReplyMessageParams{
			ID: pgtype.UUID{Bytes: uuid.New(), Valid: true}, ConversationID: pgtype.UUID{Bytes: talk, Valid: true}, ThreadID: threadID, RunID: run,
			AuthorKind: "agent", AuthorID: c.w.user, AuthorName: "Observer", Body: "done",
		})
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	at := post(run, root)
	post(untold, root)
	if got := rawScalar[bool](t, c.raw, `SELECT thread_replied_at = $2 FROM runs WHERE id = $1`, run, at); !got {
		t.Errorf("the reply's run has thread_replied_at %s, want the reply's time", c.read(run, `thread_replied_at`))
	}
	if got := c.read(untold, `coalesce(thread_replied_at::text, '-')`); got != "-" {
		t.Errorf("a run asked outside a thread was stamped replied at %s", got)
	}
}

func TestARunNamesTheFirstObservationItOpensUntilThatObservationGoes(t *testing.T) {
	t.Parallel()
	c := newRunColumns(t)
	run := c.running()
	first := observationIn(c.w.a, t, c.q, c.ops.ID, c.w.user, "First")
	second := observationIn(c.w.a, t, c.q, c.ops.ID, c.w.user, "Second")
	for _, obs := range []pgtype.UUID{first.ID, second.ID} {
		if err := c.q.SetRunObservation(c.w.a, dbsqlc.SetRunObservationParams{ID: run, ObservationID: obs}); err != nil {
			t.Fatal(err)
		}
	}
	want := rawScalar[string](t, c.raw, `SELECT $1::uuid::text`, first.ID)
	if got := c.read(run, `observation_id, (SELECT count(*) FROM run_outputs o WHERE o.run_id = runs.id AND o.kind = 'block')`); got != want+"|2" {
		t.Errorf("a run that opened two observations = %s", got)
	}
	c.raw.Exec(t, `DELETE FROM observations WHERE id = $1`, first.ID)
	if got := c.read(run, `state, coalesce(observation_id::text, '-')`); got != "running|-" {
		t.Errorf("a run whose observation was deleted = %s", got)
	}
}

func TestARunAskedAboutAnObservationOutlivesItAndKeepsItsAnswerWithAdmins(t *testing.T) {
	t.Parallel()
	c := newRunColumns(t)
	admins := folderIn(c.w.a, t, c.q, "Admins")
	c.raw.Exec(t, `UPDATE folders SET admins_only = true WHERE id = $1`, admins.ID)
	obs := observationIn(c.w.a, t, c.q, admins.ID, c.w.user, "Outage")
	run := pgUUID(t, rawScalar[string](t, c.raw, `INSERT INTO runs (workspace_id, kind, intent, subject_observation_id, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES ($1, 'ask', 'ask', $2, 'user', $3, 'Ada', 'user') RETURNING id::text`, c.w.aID, obs.ID, c.w.user))
	c.answer(run)
	c.raw.Exec(t, `DELETE FROM observations WHERE id = $1`, obs.ID)
	if got := c.read(run, `coalesce(subject_observation_id::text, '-'), read_restricted, (SELECT count(*) FROM answers a WHERE a.run_id = runs.id)`); got != "-|t|1" {
		t.Errorf("a run asked about a deleted observation = %s, want it kept with no subject, restricted, with its answer", got)
	}
}

func TestTheRunsChecksRefuseInconsistentColumns(t *testing.T) {
	t.Parallel()
	c := newRunColumns(t)
	run := c.running()
	sqlDB := c.raw.SQLDB(t)
	for name, statement := range map[string]string{
		"canceling with no request":             `UPDATE runs SET state = 'canceling' WHERE id = $1`,
		"a canceler with no request":            `UPDATE runs SET canceled_by_kind = 'user', canceled_by_id = gen_random_uuid(), canceled_by_name = 'Ada' WHERE id = $1`,
		"a committed version with no dashboard": `UPDATE runs SET committed_kind = 'version', committed_version = 2 WHERE id = $1`,
		"a committed version with no kind":      `UPDATE runs SET committed_version = 2, committed_dashboard_id = dashboard_id WHERE id = $1`,
		"an unknown committed kind":             `UPDATE runs SET committed_kind = 'sketch' WHERE id = $1`,
		"a reply stamp outside a thread":        `UPDATE runs SET thread_replied_at = now() WHERE id = $1`,
		"an abandoned reply outside a thread":   `UPDATE runs SET thread_reply_abandoned_at = now() WHERE id = $1`,
		"negative check failures":               `UPDATE runs SET check_failures = -1 WHERE id = $1`,
		"an unknown state":                      `UPDATE runs SET state = 'paused' WHERE id = $1`,
		"an unknown kind":                       `UPDATE runs SET kind = 'chat' WHERE id = $1`,
		"an unknown origin":                     `UPDATE runs SET origin = 'trigger' WHERE id = $1`,
		"an unknown intent":                     `UPDATE runs SET intent = 'investigate' WHERE id = $1`,
		"a failure code that is not a slug":     `UPDATE runs SET failure_code = 'Bad Code' WHERE id = $1`,
		"a title over 120 characters":           `UPDATE runs SET title = repeat('a', 121) WHERE id = $1`,
	} {
		if _, err := sqlDB.ExecContext(t.Context(), statement, run); sqlState(err) != "23514" {
			t.Errorf("%s = %v, want a check violation", name, err)
		}
	}
}
