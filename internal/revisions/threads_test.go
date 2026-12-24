package revisions

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type threadsFake struct {
	chatWriter
	mu    sync.Mutex
	fail  bool
	ended []string
}

func (f *threadsFake) RunEnded(ctx context.Context, q *dbsqlc.Queries, run Run) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ended = append(f.ended, run.ID.String())
	if f.fail {
		return errors.New("thread store down")
	}
	thread, err := q.GetThreadOfMessage(ctx, run.ThreadMessageID)
	if err != nil {
		return err
	}
	stamp, err := q.NewMessageStamp(ctx)
	if err != nil {
		return err
	}
	conversation, err := q.GetThreadConversation(ctx, thread)
	if err != nil {
		return err
	}
	_, err = q.InsertRunReplyMessage(ctx, dbsqlc.InsertRunReplyMessageParams{
		ID: stamp.ID, ConversationID: conversation, ThreadID: thread, RunID: run.ID,
		AuthorKind: run.RequestedByKind, AuthorID: run.RequestedByID, AuthorName: run.RequestedByName, Body: "answered",
	})
	return err
}

func (f *threadsFake) RetryReplies(ctx context.Context, q *dbsqlc.Queries) ([]Run, error) {
	ids, err := q.ListRunsAwaitingReply(ctx, dbsqlc.ListRunsAwaitingReplyParams{Terminal: terminalStates(), WithinSeconds: ReplyRetryFor.Seconds(), MaxRows: 50})
	return LoadRunsOf(ctx, q, ids, err)
}

func (f *threadsFake) AbandonReplies(ctx context.Context, q *dbsqlc.Queries) (int64, error) {
	return q.AbandonThreadReplies(ctx, dbsqlc.AbandonThreadRepliesParams{Terminal: terminalStates(), WithinSeconds: ReplyRetryFor.Seconds()})
}

func terminalStates() []string {
	names := make([]string, len(RunMachine.Terminal))
	for i, state := range RunMachine.Terminal {
		names[i] = string(state)
	}
	return names
}

func (f *threadsFake) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.ended)
}

type abandonedMetrics struct {
	recordedMetrics
	abandoned int
}

func (m *abandonedMetrics) ThreadRepliesAbandoned(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.abandoned += n
}

func (w *world) threadMessage(dash pgtype.UUID, by auth.Principal) pgtype.UUID {
	w.t.Helper()
	var conversation pgtype.UUID
	db := w.d.SQLDB(w.t)
	if err := db.QueryRowContext(w.t.Context(), `WITH added AS (INSERT INTO conversations (workspace_id, subject_kind, dashboard_id, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'dashboard', $1, 'shared') ON CONFLICT DO NOTHING RETURNING id)
		SELECT id FROM added UNION ALL SELECT id FROM conversations WHERE dashboard_id = $1 AND visibility = 'shared' LIMIT 1`, dash).Scan(&conversation); err != nil {
		w.t.Fatal(err)
	}
	var thread pgtype.UUID
	err := db.QueryRowContext(w.t.Context(), `INSERT INTO messages (workspace_id, conversation_id, dashboard_id, dashboard_version, author_kind, author_id, author_name, body)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 1, 'user', $3, $4, '@observer add a panel') RETURNING id`, conversation, dash, mustUUID(w.t, by.ID), by.Name).Scan(&thread)
	if err != nil {
		w.t.Fatal(err)
	}
	return thread
}

func TestAThreadReplyIsRetriedUntilItPostsAndAbandonedAfterADay(t *testing.T) {
	t.Parallel()
	threads, metrics := &threadsFake{fail: true}, &abandonedMetrics{}
	w := newWorld(t, WithConversations(threads), WithMetrics(metrics))
	ada, vic := w.user("Ada", auth.RoleCommenter), w.user("Vic", auth.RoleViewer)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	submit := func(by auth.Principal) (Run, error) {
		return w.svc.submitFollowUp(t.Context(), EnqueueParams{DashboardID: dash, ThreadMessageID: w.threadMessage(dash, by), Prompt: "Add a panel", BaseVersion: 1, By: by, Trigger: "mention"}, nil)
	}
	if _, err := submit(vic); !errors.Is(err, ErrForbidden) {
		t.Errorf("a viewer's mention = %v", err)
	}
	run, err := submit(ada)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.get(ada, run.ID.String()); got["reply"].(map[string]any)["state"] != "owed" || got["trigger"] != "mention" {
		t.Errorf("a mention = %v", got)
	}
	held := w.claim(builtin)
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "answer in the thread of an ended agent request"), "agent_request_thread_end_failed", "thread store down")
	if got := w.get(ada, run.ID.String())["reply"].(map[string]any)["state"]; got != "owed" {
		t.Errorf("after a failed reply = %v", got)
	}

	threads.fail = false
	w.sweep()
	if got := w.get(ada, run.ID.String())["reply"].(map[string]any)["state"]; got != "replied" || threads.calls() != 2 {
		t.Errorf("after the retry = %v, %d calls", got, threads.calls())
	}
	w.sweep()
	if threads.calls() != 2 {
		t.Errorf("a replied run was retried: %d calls", threads.calls())
	}

	threads.fail = true
	late, err := submit(ada)
	if err != nil {
		t.Fatal(err)
	}
	held = w.claim(builtin)
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}
	w.d.Exec(t, `UPDATE runs SET finished_at = now() - interval '25 hours' WHERE id = $1`, late.ID)
	if got := w.get(ada, late.ID.String())["reply"].(map[string]any)["state"]; got != "abandoned" {
		t.Errorf("a reply past its window = %v", got)
	}
	w.sweep()
	if metrics.abandoned != 1 {
		t.Errorf("abandoned = %d", metrics.abandoned)
	}
	if got := w.logs.Find(t, "gave up posting thread replies of finished agent requests"); got["replies"] != 1.0 {
		t.Errorf("log = %v", got)
	}
	if !w.row(late.ID.String()).ThreadReplyAbandonedAt.Valid {
		t.Errorf("the abandoned reply is not stored")
	}
}

func TestARunAssignedToAServiceAccountGoesOnlyToItAndExpiresUnclaimed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	var account, idle pgtype.UUID
	db := w.d.SQLDB(t)
	if err := db.QueryRowContext(t.Context(), `INSERT INTO service_accounts (name, takes_runs, workspace_id) VALUES ('runner', true, '00000000-0000-0000-0000-000000000001') RETURNING id`).Scan(&account); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(t.Context(), `INSERT INTO service_accounts (name, workspace_id) VALUES ('idle', '00000000-0000-0000-0000-000000000001') RETURNING id`).Scan(&idle); err != nil {
		t.Fatal(err)
	}
	assigned := func() Run {
		row, err := w.svc.submitFollowUp(t.Context(), EnqueueParams{DashboardID: dash, Prompt: "Add a panel", BaseVersion: 1, By: ada, Assignee: Assignee{Kind: AssignServiceAccount, ID: account}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	runner := Claimant{Kind: AssignServiceAccount, ID: account.String()}

	first := assigned()
	got := w.get(ada, first.ID.String())
	if a := got["assigned_to"].(map[string]any); a["kind"] != "service_account" || a["name"] != "runner" {
		t.Errorf("assigned_to = %v", a)
	}
	w.noClaim(builtin)
	w.noClaim(Claimant{Kind: AssignServiceAccount, ID: idle.String()})
	if _, _, err := w.svc.Claim(t.Context(), Claimant{Kind: AssignServiceAccount, ID: "nope"}); !errors.Is(err, ErrInvalidClaimant) {
		t.Errorf("a claimant without an id = %v", err)
	}
	held := w.claim(runner)
	if held.Request.ID != first.ID.String() || runner.Key() != "service_account:"+account.String() || builtin.Key() != "builtin" {
		t.Errorf("claimed %s by %s", held.Request.ID, runner.Key())
	}
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}

	w.d.Exec(t, `UPDATE service_accounts SET takes_runs = false WHERE id = $1`, account)
	if got := w.want(ada, http.MethodPost, "/runs/"+first.ID.String()+"/retry", nil, http.StatusConflict); got["code"] != "assignee_unavailable" {
		t.Errorf("retrying for a gone assignee = %v", got)
	}
	w.d.Exec(t, `UPDATE service_accounts SET takes_runs = true WHERE id = $1`, account)
	retried := w.want(ada, http.MethodPost, "/runs/"+first.ID.String()+"/retry", nil, http.StatusAccepted)["request"].(map[string]any)
	if retried["assigned_to"].(map[string]any)["id"] != account.String() || w.get(ada, first.ID.String())["retried_by"] != retried["id"] {
		t.Errorf("retried = %v", retried)
	}

	w.d.Exec(t, `UPDATE runs SET created_at = now() - interval '25 hours' WHERE state = 'queued'`)
	w.sweep()
	expired := w.get(ada, retried["id"].(string))
	if expired["state"] != "failed" || expired["failure_code"] != string(FailureAgentUnavailable) {
		t.Errorf("an unclaimed outside run = %v", expired)
	}
}
