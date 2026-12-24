package revisions

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

func TestTwoWorkersRacingForRevisionsOfOneDashboardRunOnlyOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	for _, prompt := range []string{"Add a latency panel", "Add an error panel"} {
		if _, err := w.svc.submitFollowUp(t.Context(), EnqueueParams{DashboardID: dash, Prompt: prompt, BaseVersion: 1, By: ada}, nil); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	claimed := 0
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			_, found, err := w.svc.Claim(t.Context(), builtin)
			if err != nil {
				t.Error(err)
				return
			}
			if found {
				mu.Lock()
				claimed++
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if claimed != 1 {
		t.Errorf("%d workers took a revision of one dashboard, want 1", claimed)
	}
	var running, queued int
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FILTER (WHERE state = 'running'), count(*) FILTER (WHERE state = 'queued') FROM runs WHERE dashboard_id = $1`, dash).Scan(&running, &queued); err != nil {
		t.Fatal(err)
	}
	if running != 1 || queued != 1 {
		t.Errorf("%d running and %d queued, want 1 and 1", running, queued)
	}
}

func TestAResendOnTwoConnectionsGivesOneMessageAndOneRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	client := uuid.NewString()

	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() {
			codes[i], _ = w.do(ada, http.MethodPost, "/runs", map[string]any{"prompt": "Why is checkout slow?", "client_id": client})
		})
	}
	wg.Wait()

	for _, code := range codes {
		if code != http.StatusAccepted && code != http.StatusOK {
			t.Errorf("a send answered %d", code)
		}
	}
	var messages, runs int
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM messages WHERE client_id = $1), (SELECT count(*) FROM runs r JOIN messages m ON m.id = r.message_id WHERE m.client_id = $1)`, client).Scan(&messages, &runs); err != nil {
		t.Fatal(err)
	}
	if messages != 1 || runs != 1 {
		t.Errorf("%d messages and %d runs for one client id, want 1 and 1", messages, runs)
	}
}

func TestACancelFromAnotherConnectionStopsTheRunAtItsNextRenewalAndNamesWhoAsked(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	id := w.ask(ada, "Why is checkout slow?")
	held := w.claim(builtin)

	w.want(ada, http.MethodPost, "/runs/"+id+"/cancel", nil, http.StatusOK)

	renewal, err := w.svc.RenewLease(t.Context(), held.Row)
	if err != nil || !renewal.Canceled {
		t.Fatalf("the renewal after a cancel = %+v, %v", renewal, err)
	}
	var by string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT data #>> '{by,id}' FROM run_events WHERE run_id = $1 AND kind = 'state' AND data ->> 'state' = 'canceling'`, id).Scan(&by); err != nil {
		t.Fatal(err)
	}
	if by != ada.ID {
		t.Errorf("the cancel names %s, want %s", by, ada.ID)
	}
}

func TestEventNumbersHaveNoGapsUnderConcurrentAppends(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.ask(w.user("Ada", auth.RoleEditor), "Why is checkout slow?")
	held := w.claim(builtin)
	steps := NewSteps(w.d.DB, w.svc.logger)

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			steps.RecordStep(t.Context(), held.Request, Step{Phase: "query", Tool: fmt.Sprint("tool", i), Status: "ok"})
		})
	}
	wg.Wait()

	var events, highest, counter, stepEvents int
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*), coalesce(max(seq), 0), (SELECT last_event_seq FROM runs WHERE id = $1), count(*) FILTER (WHERE kind = 'step') FROM run_events WHERE run_id = $1`, id).Scan(&events, &highest, &counter, &stepEvents); err != nil {
		t.Fatal(err)
	}
	if stepEvents != 20 || events != highest || highest != counter {
		t.Errorf("%d step events, %d events numbered up to %d with the counter at %d", stepEvents, events, highest, counter)
	}
}

func TestAClaimKeepsTheSessionOfTheAttempt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.ask(w.user("Ada", auth.RoleEditor), "Why is checkout slow?")
	first := w.claim(builtin)
	w.d.Exec(t, `UPDATE runs SET session = '{"turn": 3, "attempt": 1}' WHERE id = $1`, id)
	if err := w.svc.Release(t.Context(), first.Row); err != nil {
		t.Fatal(err)
	}

	again := w.claim(builtin)

	if again.Row.Attempts != 1 || again.Row.ClaimEpoch <= first.Row.ClaimEpoch {
		t.Fatalf("the next claim = attempt %d epoch %d after epoch %d", again.Row.Attempts, again.Row.ClaimEpoch, first.Row.ClaimEpoch)
	}
	var session string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT session::text FROM runs WHERE id = $1`, id).Scan(&session); err != nil {
		t.Fatal(err)
	}
	if session != `{"turn": 3, "attempt": 1}` {
		t.Errorf("the session after a claim = %s", session)
	}
}

func TestARunAssignedToAnAccountOrGrantWithNoAgentRowGetsOneOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	sql := w.d.SQLDB(t)
	var account, grant pgtype.UUID
	var client string
	if err := sql.QueryRowContext(t.Context(), `INSERT INTO service_accounts (name, takes_runs, workspace_id) VALUES ('runner', true, $1) RETURNING id`, workspace.DefaultID).Scan(&account); err != nil {
		t.Fatal(err)
	}
	if err := sql.QueryRowContext(t.Context(), `INSERT INTO oauth_clients (name, redirect_uris) VALUES ('Cursor', ARRAY['https://a.example/cb']) RETURNING id`).Scan(&client); err != nil {
		t.Fatal(err)
	}
	if err := sql.QueryRowContext(t.Context(), `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ($1, $2, $3, 'r', now() + interval '1 day') RETURNING id`, workspace.DefaultID, client, ada.ID).Scan(&grant); err != nil {
		t.Fatal(err)
	}

	for _, assignee := range []Assignee{{Kind: AssignServiceAccount, ID: account}, {Kind: AssignMCP, ID: grant}} {
		var agents []string
		for range 2 {
			row, err := w.svc.submitFollowUp(t.Context(), EnqueueParams{DashboardID: dash, Prompt: "Add a panel", BaseVersion: 1, By: ada, Assignee: assignee}, nil)
			if err != nil {
				t.Fatal(err)
			}
			agents = append(agents, row.AgentID.String())
			w.d.Exec(t, `UPDATE runs SET state = 'failed', finished_at = now() WHERE id = $1`, row.ID)
		}
		var rows int
		if err := sql.QueryRowContext(t.Context(), `SELECT count(*) FROM agents WHERE grant_id = $1 OR service_account_id = $1`, assignee.ID).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != 1 || agents[0] != agents[1] || agents[0] == "" {
			t.Errorf("%s: %d agent rows, runs on %v", assignee.Kind, rows, agents)
		}
	}
}

func TestAQueuedTurnStartsOnceFromItsQueuedMessage(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	chat := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["chat_id"].(string)
	w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "Then compare to last week"}, http.StatusOK)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); w.svc.RunQueuedTurns(ctx, workspace.NewServed(workspace.Default())) }()
	defer func() { cancel(); <-done }()
	held := w.claim(builtin)
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}

	raw := w.d.SQLDB(t)
	eventually(t, "the queued turn to start", func() bool {
		var n int
		err := raw.QueryRowContext(t.Context(), `SELECT count(*) FROM runs WHERE conversation_id = $1`, chat).Scan(&n)
		return err == nil && n == 2
	})
	var sent, queued, runs int
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FILTER (WHERE m.state = 'sent'), count(*) FILTER (WHERE m.state = 'queued'), count(r.id)
		FROM messages m LEFT JOIN runs r ON r.message_id = m.id WHERE m.conversation_id = $1 AND m.body = 'Then compare to last week'`, chat).Scan(&sent, &queued, &runs); err != nil {
		t.Fatal(err)
	}
	if sent != 1 || queued != 0 || runs != 1 {
		t.Errorf("the started turn has %d sent and %d queued messages and %d runs, want 1, 0 and 1", sent, queued, runs)
	}
}

func TestAGrantWhoseClientNameIsTakenMeanwhileGetsTheSuffixedName(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	sql := w.d.SQLDB(t)
	var client string
	var grant pgtype.UUID
	if err := sql.QueryRowContext(t.Context(), `INSERT INTO oauth_clients (name, redirect_uris) VALUES ('Cursor', ARRAY['https://a.example/cb']) RETURNING id`).Scan(&client); err != nil {
		t.Fatal(err)
	}
	if err := sql.QueryRowContext(t.Context(), `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ($1, $2, $3, 'r', now() + interval '1 day') RETURNING id`, workspace.DefaultID, client, ada.ID).Scan(&grant); err != nil {
		t.Fatal(err)
	}
	other, err := sql.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback() }()
	if _, err := other.ExecContext(t.Context(), `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, kind) VALUES ($1, 'Cursor', 'user', 1, 'mcp')`, workspace.DefaultID); err != nil {
		t.Fatal(err)
	}

	started := make(chan error, 1)
	go func() {
		_, err := w.svc.submitFollowUp(t.Context(), EnqueueParams{DashboardID: dash, Prompt: "Add a panel", BaseVersion: 1, By: ada, Assignee: Assignee{Kind: AssignMCP, ID: grant}}, nil)
		started <- err
	}()
	eventually(t, "the start to wait on the other agent's name", func() bool {
		var waiting int
		err := sql.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query LIKE '%INSERT INTO agents%'`).Scan(&waiting)
		return err == nil && waiting > 0
	})
	if err := other.Commit(); err != nil {
		t.Fatal(err)
	}

	if err := <-started; err != nil {
		t.Fatalf("a start whose agent name was taken meanwhile = %v", err)
	}
	var name string
	if err := sql.QueryRowContext(t.Context(), `SELECT name FROM agents WHERE grant_id = $1`, grant).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if want := "Cursor (" + grant.String()[:8] + ")"; name != want {
		t.Errorf("the grant's agent is named %q, want %q", name, want)
	}
}

func TestAnAnswerSavedWithoutARunMakesNoRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	admin := w.superuser("Root")
	dash := w.dashboard("Checkout", pgtype.UUID{})
	ctx := workspace.With(t.Context(), workspace.Default())
	q := w.d.Queries()
	saved, err := q.InsertFinding(ctx, dbsqlc.InsertFindingParams{
		DashboardID: dash, ObservationID: w.observation(pgtype.UUID{}, ada), Title: "Slow checkout", Markdown: "The cache is cold.", Evidence: []byte(`[]`),
		TimeFrom: pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}, TimeTo: pgtype.Timestamptz{Time: time.Now(), Valid: true},
		CreatedByKind: "user", CreatedByID: mustUUID(t, ada.ID), CreatedByName: "Ada",
	})
	if err != nil {
		t.Fatal(err)
	}
	finding := saved.ID

	for path, p := range map[string]auth.Principal{"/runs": ada, "/runs?scope=all": admin} {
		list := w.want(p, http.MethodGet, path, nil, http.StatusOK)
		if got := ids(list); len(got) != 0 || list["summary"].(map[string]any)["total"] != 0.0 {
			t.Errorf("%s = %v, %v", path, got, list["summary"])
		}
	}
	if started, err := q.CountBuiltinRunsStartedSince(ctx, pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}); err != nil || started != 0 {
		t.Errorf("built-in runs started = %d, %v", started, err)
	}
	stats, err := q.AgentRunStats(ctx, dbsqlc.AgentRunStatsParams{AssignedKind: string(AssignBuiltin)})
	if err != nil || stats.Runs != 0 {
		t.Errorf("the built-in agent's stats count %d runs, %v", stats.Runs, err)
	}
	listed, err := q.ListAgentRuns(ctx, dbsqlc.ListAgentRunsParams{AssignedKind: string(AssignBuiltin), Folders: []pgtype.UUID{}, RowLimit: 10})
	if err != nil || len(listed) != 0 {
		t.Errorf("the built-in agent lists %d runs, %v", len(listed), err)
	}
	w.want(ada, http.MethodGet, "/runs/"+finding.String(), nil, http.StatusNotFound)
}
