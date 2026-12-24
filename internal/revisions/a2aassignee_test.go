package revisions

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestARunAssignedToAnA2AAgentIsNeverTreatedAsABuiltInRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	var agent pgtype.UUID
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, protocol, card_url, endpoint_url, kind)
		VALUES ('00000000-0000-0000-0000-000000000001', 'Pager bot', 'user', $1, '', 1, 'a2a', 'https://bot.example/card', 'https://bot.example/a2a', 'a2a') RETURNING id`, mustUUID(t, ada.ID)).Scan(&agent); err != nil {
		t.Fatal(err)
	}
	queued := w.ask(ada, "what is slow?")
	running := w.ask(ada, "what is failing?")
	w.assignTo(agent, queued, running)

	w.noClaim(builtin)
	if err := w.d.InTxWithSavepoints(t.Context(), func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		return w.svc.RefuseQueuedBuiltIn(t.Context(), q, savepoint)
	}); err != nil {
		t.Fatal(err)
	}
	if got := w.row(queued); got.State != string(StateQueued) {
		t.Errorf("turning the built-in agent off ended the A2A agent's run as %s, want it left queued", got.State)
	}

	w.d.Exec(t, `UPDATE runs SET created_at = now() - interval '25 hours' WHERE id = $1`, mustUUID(t, queued))
	w.sweep()
	if got := w.row(queued); got.State != string(StateFailed) || got.FailureCode.String != string(FailureAgentUnavailable) {
		t.Errorf("an unclaimed A2A run is %s with failure %q, want failed with %s", got.State, got.FailureCode.String, FailureAgentUnavailable)
	}

	since := pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}
	w.d.Exec(t, `UPDATE runs SET usage = '{"cost_usd": 2}', started_at = clock_timestamp() WHERE id = $1`, mustUUID(t, queued))
	w.d.Exec(t, `UPDATE runs SET state = 'running', started_at = clock_timestamp(), session = '{"attempt": 1, "live": {"cost_usd": 3}}', attempt = 1 WHERE id = $1`, mustUUID(t, running))
	started, err := w.d.Queries().CountBuiltinRunsStartedSince(t.Context(), since)
	if err != nil {
		t.Fatal(err)
	}
	if started != 0 {
		t.Errorf("the built-in agent's daily run count includes the A2A agent's runs: %d", started)
	}
	spent, err := w.d.Queries().BuiltinSpendSince(t.Context(), since)
	if err != nil {
		t.Fatal(err)
	}
	if spent != 0 {
		t.Errorf("the built-in agent's daily spend includes the A2A agent's runs: %v", spent)
	}
}

func TestARunOfADeletedServiceAccountIsNeverTheBuiltInAgents(t *testing.T) {
	t.Parallel()
	for _, c := range dbtest.AgentCases {
		link := map[string]string{"service_account": "service_accounts", "mcp": "oauth_grants"}[c.Kind]
		if link == "" {
			continue
		}
		t.Run(c.Kind, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			ada := w.user("Ada", auth.RoleAdmin)
			agent := w.d.AgentOfKind(t, ada.ID, c)
			queued, done := w.ask(ada, "what is slow?"), w.ask(ada, "what is failing?")
			w.d.Exec(t, `UPDATE runs SET agent_id = $1, agent_kind = $2, agent_name = $3 WHERE id IN ($4, $5)`, agent, c.Kind, c.Name, mustUUID(t, queued), mustUUID(t, done))
			w.d.Exec(t, `UPDATE runs SET state = 'succeeded', started_at = now(), finished_at = now(), usage = '{"cost_usd": 2}' WHERE id = $1`, mustUUID(t, done))

			w.d.Exec(t, `DELETE FROM `+link)

			w.noClaim(builtin)
			since := pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}
			spent, err := w.d.Queries().BuiltinSpendSince(t.Context(), since)
			if err != nil || spent != 0 {
				t.Errorf("the built-in agent's daily spend = %v %v, want none of the deleted agent's", spent, err)
			}
			started, err := w.d.Queries().CountBuiltinRunsStartedSince(t.Context(), since)
			if err != nil || started != 0 {
				t.Errorf("the built-in agent's daily runs = %d %v, want none of the deleted agent's", started, err)
			}
			assignee, _ := w.get(ada, done)["assigned_to"].(map[string]any)
			if assignee["kind"] != c.Kind || assignee["name"] != c.Name || assignee["id"] != agent.String() {
				t.Errorf("the finished run's assignee = %v", assignee)
			}
			w.d.Exec(t, `UPDATE runs SET created_at = now() - interval '11 minutes' WHERE id = $1`, mustUUID(t, queued))
			w.sweep()
			if got := w.row(queued); got.State != string(StateFailed) {
				t.Errorf("the queued run = %s, want failed", got.State)
			}
		})
	}
}

func (w *world) a2aAgent(owner auth.Principal, name string) pgtype.UUID {
	w.t.Helper()
	var agent pgtype.UUID
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, protocol, card_url, endpoint_url, kind)
		VALUES ('00000000-0000-0000-0000-000000000001', $2, 'user', $1, '', 1, 'a2a', 'https://bot.example/card', 'https://bot.example/a2a', 'a2a') RETURNING id`, mustUUID(w.t, owner.ID), name).Scan(&agent); err != nil {
		w.t.Fatal(err)
	}
	return agent
}

func (w *world) assignTo(agent pgtype.UUID, ids ...string) {
	w.t.Helper()
	for _, id := range ids {
		w.d.Exec(w.t, `UPDATE runs SET (agent_id, agent_kind, agent_name) = (SELECT id, kind, name FROM agents WHERE id = $1) WHERE id = $2`, agent, mustUUID(w.t, id))
	}
}

func TestARunOfAnA2AAgentIsAssignedToThatAgentAndOnlyItClaimsIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	pager, other := w.a2aAgent(ada, "Pager bot"), w.a2aAgent(ada, "Other bot")
	id := w.ask(ada, "what is slow?")
	w.assignTo(pager, id)

	var kind string
	var assigned pgtype.UUID
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT assignee_kind(a.kind), a.id FROM runs r JOIN agents a ON a.id = r.agent_id WHERE r.id = $1`, mustUUID(t, id)).Scan(&kind, &assigned); err != nil {
		t.Fatal(err)
	}
	if kind != string(AssignA2A) || assigned != pager {
		t.Errorf("the run reads %s %v, want a2a %v", kind, assigned, pager)
	}

	w.noClaim(builtin)
	w.noClaim(Claimant{Kind: AssignA2A, ID: other.String()})
	held := w.claim(Claimant{Kind: AssignA2A, ID: pager.String()})
	if held.Request.ID != id {
		t.Errorf("claimed %s, want %s", held.Request.ID, id)
	}
	if held, err := w.d.Queries().ListHeldRuns(t.Context(), "a2a:"+pager.String()); err != nil || len(held) != 1 {
		t.Errorf("runs held by the agent = %d, %v", len(held), err)
	}
	if got := w.get(ada, id)["assigned_to"].(map[string]any); got["kind"] != "a2a" || got["name"] != "Pager bot" {
		t.Errorf("assigned_to = %v", got)
	}
}

func TestAnA2AAgentHoldsAtMostTenRunsAtOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	pager := w.a2aAgent(ada, "Pager bot")
	c := Claimant{Kind: AssignA2A, ID: pager.String()}
	ids := make([]string, MaxA2AInFlight+1)
	for i := range ids {
		ids[i] = w.ask(w.user(fmt.Sprintf("Asker %d", i), auth.RoleEditor), "question")
	}
	w.assignTo(pager, ids...)
	var first Claimed
	for i := range MaxA2AInFlight {
		held := w.claim(c)
		if i == 0 {
			first = held
		}
	}
	w.noClaim(c)
	if _, err := w.svc.End(t.Context(), first.Row, Ending{Failure: FailureAgentFailed, Message: "gave up"}); err != nil {
		t.Fatal(err)
	}
	if last := w.claim(c); last.Request.ID != ids[MaxA2AInFlight] {
		t.Errorf("claimed %s once a run ended, want the eleventh %s", last.Request.ID, ids[MaxA2AInFlight])
	}
}

func TestTwoClaimsOfOneA2ARunTakeItOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	pager := w.a2aAgent(ada, "Pager bot")
	c := Claimant{Kind: AssignA2A, ID: pager.String()}
	w.assignTo(pager, w.ask(ada, "question"))
	var wg sync.WaitGroup
	var taken atomic.Int32
	for range 4 {
		wg.Go(func() {
			if _, found, err := w.svc.Claim(t.Context(), c); err != nil {
				t.Error(err)
			} else if found {
				taken.Add(1)
			}
		})
	}
	wg.Wait()
	if taken.Load() != 1 {
		t.Errorf("one run was claimed %d times", taken.Load())
	}
}

func TestAStoredSessionKeepsTheA2ATask(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	pager := w.a2aAgent(ada, "Pager bot")
	w.assignTo(pager, w.ask(ada, "question"))
	held := w.claim(Claimant{Kind: AssignA2A, ID: pager.String()})
	q := w.d.Queries()
	if n, err := q.SetRunA2A(t.Context(), dbsqlc.SetRunA2AParams{ID: held.Row.ID, ClaimEpoch: held.Row.ClaimEpoch + 1, A2a: []byte(`{"task_id":"stale"}`)}); err != nil || n != 0 {
		t.Fatalf("an older claim set the task: %d, %v", n, err)
	}
	if n, err := q.SetRunA2A(t.Context(), dbsqlc.SetRunA2AParams{ID: held.Row.ID, ClaimEpoch: held.Row.ClaimEpoch, A2a: []byte(`{"task_id":"t-1"}`)}); err != nil || n != 1 {
		t.Fatalf("set the task: %d, %v", n, err)
	}
	if n, err := q.StoreRunSession(t.Context(), dbsqlc.StoreRunSessionParams{ID: held.Row.ID, State: []byte(`{"live": {}}`), Attempt: held.Row.Attempts, ClaimEpoch: held.Row.ClaimEpoch}); err != nil || n != 1 {
		t.Fatalf("store the session: %d, %v", n, err)
	}
	got, err := q.GetRunA2A(t.Context(), dbsqlc.GetRunA2AParams{ID: held.Row.ID, ClaimEpoch: held.Row.ClaimEpoch})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"task_id": "t-1"}` {
		t.Errorf("after storing a session the task is %s", got)
	}
}

type a2aRunners struct {
	may   bool
	asked []string
}

func (r *a2aRunners) MayRunA2A(_ context.Context, by auth.Principal, agentID pgtype.UUID) (bool, error) {
	r.asked = append(r.asked, by.ID+"/"+agentID.String())
	return r.may, nil
}

func TestOnlyWhoMayRunAnA2AAgentRetriesOrReRunsItsRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	pager := w.a2aAgent(ada, "Pager bot")
	prompt := "what is slow?"
	if _, err := w.svc.Start(WithAgent(t.Context(), AgentScope{ID: pager.String(), Name: "Pager bot", CostCapUSD: 1, A2A: true}), ada, StartRequest{Prompt: &prompt}); err != nil {
		t.Fatal(err)
	}
	held := w.claim(Claimant{Kind: AssignA2A, ID: pager.String()}).Row
	if _, err := w.svc.End(t.Context(), held, Ending{Failure: FailureAgentFailed, Message: "the agent stopped"}); err != nil {
		t.Fatal(err)
	}

	if _, err := w.svc.Retry(t.Context(), held.ID, ada); !errors.Is(err, ErrAssigneeUnavailable) {
		t.Errorf("retry with no one to ask who may run the agent = %v, want ErrAssigneeUnavailable", err)
	}
	refusing := &a2aRunners{}
	w.svc.A2ARunnersWith(refusing)
	zone := "Europe/Berlin"
	if _, err := w.svc.Retry(t.Context(), held.ID, ada); !errors.Is(err, ErrAssigneeUnavailable) {
		t.Errorf("retry by someone who may not run the agent = %v, want ErrAssigneeUnavailable", err)
	}
	if _, err := w.svc.Rerun(t.Context(), held.ID, ada, RerunParams{TimeZone: &zone}); !errors.Is(err, ErrAssigneeUnavailable) {
		t.Errorf("re-run by someone who may not run the agent = %v, want ErrAssigneeUnavailable", err)
	}
	if want := ada.ID + "/" + pager.String(); len(refusing.asked) != 2 || refusing.asked[0] != want {
		t.Errorf("asked %v, want %s twice", refusing.asked, want)
	}

	w.svc.A2ARunnersWith(&a2aRunners{may: true})
	next, err := w.svc.Retry(t.Context(), held.ID, ada)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.row(next.ID.String()); got.AssignedKind != string(AssignA2A) || got.AssignedID != pager {
		t.Errorf("the retry is assigned to %s %v, want the A2A agent", got.AssignedKind, got.AssignedID)
	}
}
