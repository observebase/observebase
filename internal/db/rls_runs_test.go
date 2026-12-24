package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/workspace"
)

func runOnDashboardIn(ctx context.Context, q *dbsqlc.Queries, dashboard, by pgtype.UUID) (dbsqlc.Run, error) {
	id, err := q.InsertRun(ctx, dbsqlc.InsertRunParams{
		Kind: "revise", Intent: "apply", RequestedByKind: "user", RequestedByID: by, RequestedByName: "Ada", Origin: "user",
		DashboardID: dashboard, Input: []byte(`{"prompt": "why"}`), BaseVersion: pgtype.Int4{Int32: 1, Valid: true},
	})
	if err != nil {
		return dbsqlc.Run{}, err
	}
	return runIn(ctx, q, id)
}

func runIn(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (dbsqlc.Run, error) {
	rows, err := q.GetRuns(ctx, []pgtype.UUID{id})
	if err != nil {
		return dbsqlc.Run{}, err
	}
	if len(rows) == 0 {
		return dbsqlc.Run{}, pgx.ErrNoRows
	}
	return rows[0].Run, nil
}

func chatTurnIn(ctx context.Context, q *dbsqlc.Queries, chat, by pgtype.UUID, client string) (dbsqlc.Run, error) {
	id := pgUUID2()
	message, err := q.InsertChatTurnMessage(ctx, dbsqlc.InsertChatTurnMessageParams{
		ID: id, ConversationID: chat, AuthorKind: "user", AuthorID: by, AuthorName: "Ada", Body: "why", Refs: []byte(`{}`),
		ClientID: pgtype.Text{String: client, Valid: true},
	})
	if err != nil {
		return dbsqlc.Run{}, err
	}
	if _, err := q.InsertRun(ctx, dbsqlc.InsertRunParams{
		ID: id, ConversationID: chat, MessageID: message, Kind: "build", Intent: "ask",
		RequestedByKind: "user", RequestedByID: by, RequestedByName: "Ada", Origin: "user", Input: []byte(`{}`),
	}); err != nil {
		return dbsqlc.Run{}, err
	}
	return runIn(ctx, q, id)
}

func chatIn(ctx context.Context, q *dbsqlc.Queries, by, dashboard, observation pgtype.UUID) (pgtype.UUID, error) {
	id := pgUUID2()
	err := q.InsertChatConversation(ctx, dbsqlc.InsertChatConversationParams{ID: id, OwnerKind: "user", OwnerID: by, DashboardID: dashboard, ObservationID: observation})
	return id, err
}

func pgUUID2() pgtype.UUID {
	return pgtype.UUID{Bytes: uuid.New(), Valid: true}
}

func proposalIn(ctx context.Context, q *dbsqlc.Queries, dashboard, by, run pgtype.UUID) (dbsqlc.InsertProposalRow, error) {
	return q.InsertProposal(ctx, dbsqlc.InsertProposalParams{DashboardID: dashboard, Title: "Change", AuthorKind: "user", AuthorID: by, AuthorName: "Ada", RunID: run, Awaits: "requester"})
}

func TestRunsChatsAndProposalsOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	opsA := folderIn(w.a, t, q, "Ops")
	opsB := folderIn(w.b, t, q, "Ops")
	boardA := dashboardIn(w.a, t, q, opsA.ID, w.user, "Board")
	boardB := dashboardIn(w.b, t, q, opsB.ID, w.user, "Board")
	obsA := observationIn(w.a, t, q, opsA.ID, w.user, "Outage")
	obsB := observationIn(w.b, t, q, opsB.ID, w.user, "Outage")

	runA, err := runOnDashboardIn(w.a, q, boardA.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	runB, err := runOnDashboardIn(w.b, q, boardB.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM runs WHERE id = $1`, runB.ID); got != w.bID {
		t.Errorf("a run enqueued in workspace B landed in %s", got)
	}
	if _, err := runIn(w.a, q, runB.ID); err == nil {
		t.Error("workspace A reads workspace B's run")
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM runs`); n != 1 {
		t.Errorf("workspace A sees %d runs, want its own 1", n)
	}
	tag, err := db.ScopedPool(w.d).Exec(w.a, `UPDATE runs SET title = 'changed' WHERE id = $1`, runB.ID)
	if err != nil || tag.RowsAffected() != 0 {
		t.Errorf("workspace A updated workspace B's run: %v, %v", tag, err)
	}
	if _, err := runOnDashboardIn(w.a, q, boardB.ID, w.user); sqlState(err) != foreignKeyViolation {
		t.Errorf("a run of workspace A on workspace B's dashboard = %v, want a foreign key refusal", err)
	}

	chatB, err := chatIn(w.b, q, w.user, boardB.ID, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM conversations WHERE id = $1`, chatB); got != w.bID {
		t.Errorf("a chat created in workspace B landed in %s", got)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM conversations WHERE visibility = 'private'`); n != 0 {
		t.Errorf("workspace A sees %d chats of workspace B", n)
	}
	if _, err := chatIn(w.a, q, w.user, boardB.ID, pgtype.UUID{}); sqlState(err) != foreignKeyViolation {
		t.Errorf("a chat of workspace A on workspace B's dashboard = %v, want a foreign key refusal", err)
	}
	if _, err := chatIn(w.a, q, w.user, pgtype.UUID{}, obsB.ID); sqlState(err) != foreignKeyViolation {
		t.Errorf("a chat of workspace A on workspace B's observation = %v, want a foreign key refusal", err)
	}
	if _, err := chatIn(w.a, q, w.user, boardA.ID, pgtype.UUID{}); err != nil {
		t.Errorf("workspace A makes a chat on its own dashboard: %v", err)
	}
	if _, err := chatIn(w.a, q, w.user, pgtype.UUID{}, obsA.ID); err != nil {
		t.Errorf("workspace A makes a chat on its own observation: %v", err)
	}
	raw.Exec(t, `UPDATE runs SET conversation_id = $1 WHERE id = $2`, chatB, runB.ID)
	if _, err := db.ScopedPool(w.d).Exec(w.a, `UPDATE runs SET conversation_id = $1 WHERE id = $2`, chatB, runA.ID); sqlState(err) != foreignKeyViolation {
		t.Errorf("a run of workspace A joined to workspace B's chat = %v, want a foreign key refusal", err)
	}
	if _, err := q.UpsertChatQueuedTurn(w.a, dbsqlc.UpsertChatQueuedTurnParams{ChatID: chatB, Prompt: "next", Kind: "ask", RequestedByName: "Ada"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a queued turn of workspace A on workspace B's chat = %v, want no row", err)
	}
	if _, err := q.UpsertChatQueuedTurn(w.b, dbsqlc.UpsertChatQueuedTurnParams{ChatID: chatB, Prompt: "next", Kind: "ask", RequestedByName: "Ada"}); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM messages WHERE conversation_id = $1 AND state = 'queued'`, chatB); got != w.bID {
		t.Errorf("a queued turn made in workspace B landed in %s", got)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM messages WHERE state = 'queued'`); n != 0 {
		t.Errorf("workspace A sees %d queued turns of workspace B", n)
	}

	proposer, err := runOnDashboardIn(w.b, q, boardB.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	proposalB, err := proposalIn(w.b, q, boardB.ID, w.user, proposer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM proposals WHERE id = $1`, proposalB.ID); got != w.bID {
		t.Errorf("a proposal made in workspace B landed in %s", got)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM run_outputs WHERE run_id = $1 AND kind = 'proposal' AND ref_id = $2`, proposer.ID, proposalB.ID); got != w.bID {
		t.Errorf("the proposal's run output landed in %s", got)
	}
	if _, err := proposalIn(w.a, q, boardB.ID, w.user, pgtype.UUID{}); sqlState(err) != foreignKeyViolation {
		t.Errorf("a proposal of workspace A on workspace B's dashboard = %v, want a foreign key refusal", err)
	}
	if _, err := proposalIn(w.a, q, boardA.ID, w.user, runB.ID); sqlState(err) != foreignKeyViolation {
		t.Errorf("a proposal of workspace A from workspace B's run = %v, want a foreign key refusal", err)
	}
	revision := func(ctx context.Context, proposal pgtype.UUID) error {
		return q.InsertProposalRevision(ctx, dbsqlc.InsertProposalRevisionParams{ProposalID: proposal, Revision: 1, BaseVersion: 1, Spec: []byte(`{}`), Summary: "s"})
	}
	if err := revision(w.b, proposalB.ID); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM proposal_revisions WHERE proposal_id = $1`, proposalB.ID); got != w.bID {
		t.Errorf("a revision made in workspace B landed in %s", got)
	}
	revisionTwo := func(ctx context.Context, proposal pgtype.UUID) error {
		return q.InsertProposalRevision(ctx, dbsqlc.InsertProposalRevisionParams{ProposalID: proposal, Revision: 2, BaseVersion: 1, Spec: []byte(`{}`), Summary: "s"})
	}
	if err := revisionTwo(w.a, proposalB.ID); sqlState(err) != foreignKeyViolation {
		t.Errorf("a revision of workspace A on workspace B's proposal = %v, want a foreign key refusal", err)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM proposals`) + w.countIn(w.a, t, `SELECT count(*) FROM proposal_revisions`); n != 0 {
		t.Errorf("workspace A sees %d proposal rows of workspace B", n)
	}

	raw.Exec(t, `UPDATE runs SET state = 'running', attempt = 1, lease_until = now() + interval '1 hour' WHERE id = $1`, runB.ID)
	build := func(ctx context.Context, run pgtype.UUID) error {
		_, err := q.InsertAgentRequestBuild(ctx, dbsqlc.InsertAgentRequestBuildParams{AgentRequestID: run, Spec: []byte(`{}`), PlannedPanels: 1, Summary: "s", Panels: 1})
		return err
	}
	if err := build(w.b, runB.ID); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM run_drafts WHERE run_id = $1 AND kind = 'build'`, runB.ID); got != w.bID {
		t.Errorf("a build made in workspace B landed in %s", got)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM run_drafts WHERE kind = 'build'`); n != 0 {
		t.Errorf("workspace A sees %d build drafts of workspace B", n)
	}
	raw.Exec(t, `DELETE FROM run_drafts WHERE run_id = $1 AND kind = 'build'`, runB.ID)
	raw.Exec(t, `UPDATE runs SET state = 'running', attempt = 1, lease_until = now() + interval '1 hour' WHERE id = $1`, runA.ID)
	if err := build(w.a, runB.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a build of workspace A on workspace B's run = %v, want no row", err)
	}
	if err := build(w.b, runB.ID); err != nil {
		t.Errorf("workspace B builds on its own run again: %v", err)
	}
	folderB := pgUUID(t, rawScalar[string](t, raw, `SELECT id::text FROM folders WHERE workspace_id = $1 LIMIT 1`, w.bID))
	for name, params := range map[string]dbsqlc.InsertAgentRequestBuildParams{
		"dashboard": {AgentRequestID: runA.ID, DashboardID: boardB.ID, BaseVersion: pgtype.Int4{Int32: 1, Valid: true}},
		"folder":    {AgentRequestID: runA.ID, FolderID: folderB},
	} {
		params.Spec, params.PlannedPanels, params.Summary, params.Panels, params.ClaimEpoch = []byte(`{}`), 1, "s", 1, runA.ClaimEpoch
		if _, err := q.InsertAgentRequestBuild(w.a, params); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("a build of workspace A naming workspace B's %s = %v, want no row", name, err)
		}
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM run_drafts WHERE run_id = $1 AND kind = 'build'`, runA.ID); n != 0 {
		t.Errorf("%d drafts landed from a build that named another workspace", n)
	}

	if n, err := q.StoreRunSession(w.b, dbsqlc.StoreRunSessionParams{ID: runB.ID, Attempt: 1, ClaimEpoch: runB.ClaimEpoch, State: []byte(`{}`)}); err != nil || n != 1 {
		t.Fatalf("workspace B stores its run's session: %d, %v", n, err)
	}
	if n, err := q.StoreRunSession(w.b, dbsqlc.StoreRunSessionParams{ID: runB.ID, Attempt: 1, ClaimEpoch: runB.ClaimEpoch - 1, State: []byte(`{"stale": true}`)}); err != nil || n != 0 {
		t.Errorf("a holder of an older claim epoch stored the session: %d, %v", n, err)
	}
	if n, err := q.StoreRunSession(w.a, dbsqlc.StoreRunSessionParams{ID: runB.ID, Attempt: 1, ClaimEpoch: runB.ClaimEpoch, State: []byte(`{"stray": true}`)}); err != nil || n != 0 {
		t.Errorf("workspace A stored workspace B's run session: %d, %v", n, err)
	}
	if _, err := q.GetRunSession(w.a, dbsqlc.GetRunSessionParams{ID: runB.ID, Attempt: 1}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("workspace A reads workspace B's run session = %v, want no rows", err)
	}

	token := func(ctx context.Context, run pgtype.UUID, secret string) error {
		return q.InsertRunToken(ctx, dbsqlc.InsertRunTokenParams{TokenHash: opaquetoken.Hash(secret), RunID: run, Attempt: 1, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
	}
	if err := token(w.b, runB.ID, "obt_b"); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM run_tokens WHERE run_id = $1`, runB.ID); got != w.bID {
		t.Errorf("a run token made in workspace B landed in %s", got)
	}
	if err := token(w.a, runB.ID, "obt_stray"); sqlState(err) != foreignKeyViolation {
		t.Errorf("a run token of workspace A on workspace B's run = %v, want a foreign key refusal", err)
	}
	if _, err := q.GetRunTokenRun(w.a, opaquetoken.Hash("obt_b")); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("workspace A looks up workspace B's run token = %v, want no rows", err)
	}
	if got, err := q.GetRunTokenRun(w.b, opaquetoken.Hash("obt_b")); err != nil || got.ID != runB.ID {
		t.Errorf("workspace B looks up its run token = %v, %v", got.ID, err)
	}

	if !enforced(t, w.d) {
		t.Error("row security reads as not enforced")
	}
}

func TestACommittedBuildKeepsItsDashboardAndChatKeysInOneWorkspace(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	opsA := folderIn(w.a, t, q, "Ops")
	opsB := folderIn(w.b, t, q, "Ops")
	boardA := dashboardIn(w.a, t, q, opsA.ID, w.user, "Board")
	boardB := dashboardIn(w.b, t, q, opsB.ID, w.user, "Board")
	runA, err := runOnDashboardIn(w.a, q, boardA.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	runB, err := runOnDashboardIn(w.b, q, boardB.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	scoped := db.ScopedPool(w.d)
	if _, err := scoped.Exec(w.a, `UPDATE dashboard_versions SET run_id = $1 WHERE dashboard_id = $2`, runB.ID, boardA.ID); sqlState(err) != foreignKeyViolation {
		t.Errorf("a version of workspace A saved by workspace B's run = %v, want a foreign key refusal", err)
	}
	if _, err := scoped.Exec(w.a, `UPDATE dashboard_versions SET run_id = $1 WHERE dashboard_id = $2`, runA.ID, boardA.ID); err != nil {
		t.Errorf("a version of workspace A saved by its own run: %v", err)
	}
	if _, err := scoped.Exec(w.a, `UPDATE dashboards SET created_run_id = $1 WHERE id = $2`, runB.ID, boardA.ID); sqlState(err) != foreignKeyViolation {
		t.Errorf("a dashboard of workspace A created by workspace B's run = %v, want a foreign key refusal", err)
	}
	obsA := observationIn(w.a, t, q, opsA.ID, w.user, "Outage")
	if _, err := scoped.Exec(w.a, `UPDATE observations SET run_id = $1 WHERE id = $2`, runB.ID, obsA.ID); sqlState(err) != foreignKeyViolation {
		t.Errorf("an observation of workspace A made by workspace B's run = %v, want a foreign key refusal", err)
	}
	if _, err := scoped.Exec(w.a, `UPDATE runs SET continues_id = $1 WHERE id = $2`, runB.ID, runA.ID); sqlState(err) != foreignKeyViolation {
		t.Errorf("a run of workspace A continuing workspace B's run = %v, want a foreign key refusal", err)
	}
}

func TestTheClientKeyOfARunIsPerWorkspace(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	client := pgUUID2().String()
	chatA, err := chatIn(w.a, q, w.user, pgtype.UUID{}, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	chatB, err := chatIn(w.b, q, w.user, pgtype.UUID{}, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}

	first, err := chatTurnIn(w.a, q, chatA, w.user, client)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chatTurnIn(w.a, q, chatA, w.user, client); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("the same client id twice in workspace A = %v, want the second to be a no-op", err)
	}
	other, err := chatTurnIn(w.b, q, chatB, w.user, client)
	if err != nil {
		t.Fatalf("the same client id in workspace B: %v", err)
	}
	if other.ID == first.ID {
		t.Error("workspace B returned workspace A's run for the same client id")
	}
	if got, err := q.GetRunByClient(w.b, dbsqlc.GetRunByClientParams{RequestedByKind: "user", RequestedByID: w.user, ClientID: client}); err != nil || got != other.ID {
		t.Errorf("workspace B finds its run by client id as %v, %v", got, err)
	}
	if got, err := q.GetRunByClient(w.a, dbsqlc.GetRunByClientParams{RequestedByKind: "user", RequestedByID: w.user, ClientID: client}); err != nil || got != first.ID {
		t.Errorf("workspace A finds its run by client id as %v, %v", got, err)
	}
}

func TestRunLockKeysOfTwoWorkspacesNeverShareAKey(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	mine := workspace.With(t.Context(), workspace.Default())
	theirs := workspace.With(t.Context(), workspace.Workspace{ID: uuid.New()})
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- d.InTx(mine, func(q *dbsqlc.Queries) error {
			if err := q.LockRunQueue(mine, workspace.LockKey(mine, "agent_requests:claim")); err != nil {
				return err
			}
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	if err := d.InTx(theirs, func(q *dbsqlc.Queries) error {
		return q.LockRunQueue(theirs, workspace.LockKey(theirs, "agent_requests:claim"))
	}); err != nil {
		t.Errorf("the claim lock of another workspace waited: %v", err)
	}
	short, cancel := context.WithTimeout(mine, 200*time.Millisecond)
	defer cancel()
	err := d.InTx(short, func(q *dbsqlc.Queries) error {
		return q.LockRunQueue(short, workspace.LockKey(short, "agent_requests:claim"))
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the claim lock of the same workspace = %v, want to wait", err)
	}
	for _, name := range []string{"agent_requests:observebase", "agent_requests:suggest"} {
		if workspace.LockKey(mine, name) == workspace.LockKey(theirs, name) {
			t.Errorf("%s has the same key in two workspaces", name)
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestDeletingARunWritesInTheRunsWorkspace(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	scoped := db.ScopedPool(w.d)

	type world struct {
		ctx             context.Context
		id              string
		run             pgtype.UUID
		board, observed pgtype.UUID
		unsaved, saved  string
	}
	build := func(ctx context.Context, id string) world {
		ops := folderIn(ctx, t, q, "Ops")
		board := dashboardIn(ctx, t, q, ops.ID, w.user, "Board")
		obs := observationIn(ctx, t, q, ops.ID, w.user, "Outage")
		run, err := runOnDashboardIn(ctx, q, board.ID, w.user)
		if err != nil {
			t.Fatal(err)
		}
		raw.Exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, run.ID)
		raw.Exec(t, `UPDATE dashboards SET created_run_id = $1 WHERE id = $2`, run.ID, board.ID)
		raw.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, position, body, run_id, created_by_kind, created_by_id, created_by_name)
			VALUES ($1, $2, 'text', 0, '{}', $3, 'user', $4, 'Ada')`, id, obs.ID, run.ID, w.user)
		insert := func(run pgtype.UUID, observation any) string {
			return rawScalar[string](t, raw, `INSERT INTO answers (workspace_id, answer_id, run_id, dashboard_id, observation_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name)
				VALUES ($1, $2, $2, $3, $4, 'Cause', 'text', now() - interval '1 hour', now(), 'user', $5, 'Ada') RETURNING id::text`, id, run, board.ID, observation, w.user)
		}
		other, err := runOnDashboardIn(ctx, q, board.ID, w.user)
		if err != nil {
			t.Fatal(err)
		}
		return world{ctx: ctx, id: id, run: run.ID, board: board.ID, observed: obs.ID, unsaved: insert(run.ID, nil), saved: insert(other.ID, obs.ID)}
	}
	a := build(w.a, w.aID)
	b := build(w.b, w.bID)

	if _, err := scoped.Exec(b.ctx, `DELETE FROM runs WHERE id = $1`, b.run); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[bool](t, raw, `SELECT copied_restricted_answer FROM dashboards WHERE id = $1`, b.board); !got {
		t.Error("deleting a restricted run in workspace B did not mark its dashboard as holding a copy")
	}
	if got := rawScalar[bool](t, raw, `SELECT copied_restricted_answer FROM observations WHERE id = $1`, b.observed); !got {
		t.Error("deleting a restricted run in workspace B did not mark its observation as holding a copy")
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM answers WHERE id = $1`, b.unsaved); n != 0 {
		t.Error("deleting a run in workspace B left its unsaved finding")
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM answers WHERE id = $1`, b.saved); n != 1 {
		t.Error("deleting a run in workspace B removed a finding kept on an observation")
	}
	if got := rawScalar[bool](t, raw, `SELECT copied_restricted_answer FROM dashboards WHERE id = $1`, a.board); got {
		t.Error("deleting a run in workspace B marked workspace A's dashboard")
	}
	if got := rawScalar[bool](t, raw, `SELECT copied_restricted_answer FROM observations WHERE id = $1`, a.observed); got {
		t.Error("deleting a run in workspace B marked workspace A's observation")
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM answers WHERE id = $1`, a.unsaved); n != 1 {
		t.Error("deleting a run in workspace B removed workspace A's unsaved finding")
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM runs WHERE id = $1`, a.run); n != 1 {
		t.Error("deleting a run in workspace B removed workspace A's run")
	}

}
