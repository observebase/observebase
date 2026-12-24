package webhooks

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
)

const workspaceID = "00000000-0000-0000-0000-000000000001"

type agents struct {
	saved, grant, grantID, account, accountID, observer, other string
}

func (e *env) one(sql string, args ...any) string {
	e.t.Helper()
	var out string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), sql, args...).Scan(&out); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (e *env) agents() agents {
	e.t.Helper()
	var a agents
	a.saved = e.one(`INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, builtin, kind) VALUES ($1, 'Saved', 'user', $2, 'watch', 1, true, 'custom') RETURNING id`, workspaceID, e.admin.ID)
	a.other = e.one(`INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, builtin, kind) VALUES ($1, 'Other', 'user', $2, 'watch', 1, true, 'custom') RETURNING id`, workspaceID, e.admin.ID)
	client := e.one(`INSERT INTO oauth_clients (name, redirect_uris) VALUES ('Claude Code', '{http://127.0.0.1/cb}') RETURNING id`)
	a.grantID = e.one(`INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ($1, $2, $3, 'https://observebase.example/mcp', now() + interval '1 day') RETURNING id`, workspaceID, client, e.admin.ID)
	a.grant = e.one(`INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, kind) VALUES ($1, 'Grant', 'user', 1, $2, 'mcp') RETURNING id`, workspaceID, a.grantID)
	a.accountID = e.one(`INSERT INTO service_accounts (name, takes_runs, workspace_id) VALUES ('ci', true, $1) RETURNING id`, workspaceID)
	a.account = e.one(`INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, service_account_id, kind) VALUES ($1, 'Account', 'user', 1, $2, 'service_account') RETURNING id`, workspaceID, a.accountID)
	a.observer = e.one(`SELECT id FROM agents WHERE builtin AND owner_id IS NULL`)
	return a
}

func (e *env) runOf(agent string) string {
	e.t.Helper()
	return e.one(`INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, state, failure_code, agent_id, started_at)
		VALUES ($1, 'ask', 'ask', '{"prompt":"why"}', 'user', $2, $3, 'user', 'failed', 'agent_error', nullif($4, '')::uuid, now()) RETURNING id`,
		workspaceID, e.admin.ID, e.admin.Name, agent)
}

func (e *env) emit(typ, target string) {
	e.t.Helper()
	err := e.d.InTx(e.t.Context(), func(q *dbsqlc.Queries) error {
		_, err := activity.Append(e.t.Context(), q, activity.Entry{Type: typ, TargetID: uuidOf(e.t, target), Actor: activity.By(e.t.Context(), e.admin), Data: map[string]any{"intent": "ask"}}, nil)
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) assigned(name, assignedTo string, types ...string) string {
	e.t.Helper()
	created, err := e.svc.Create(e.t.Context(), e.admin, Input{Name: name, URL: hookURL, EventTypes: types, AssignedTo: assignedTo})
	if err != nil {
		e.t.Fatal(err)
	}
	return created.Webhook.ID
}

func (e *env) runsSent(sent []egress.SendRequest) map[string][]string {
	e.t.Helper()
	got := map[string][]string{}
	for _, req := range sent {
		hook, _, _ := strings.Cut(req.Header.Get("X-Observebase-Delivery"), ".")
		got[hook] = append(got[hook], req.Header.Get("X-Observebase-Event"))
	}
	return got
}

func TestAWebhookAssignedToAnAgentSendsOnlyThatAgentsRunEvents(t *testing.T) {
	e := newEnv(t)
	a := e.agents()
	types := []string{activity.TypeRunFailed, activity.TypeWebhookUpdated}
	forAgent := e.assigned("agent", "agent:"+a.saved, types...)
	forGrant := e.assigned("grant", "mcp:"+a.grantID, types...)
	forAccount := e.assigned("account", "service_account:"+a.accountID, types...)
	forObserver := e.assigned("observer", "agent:"+a.observer, types...)
	everything := e.assigned("everything", "", types...)

	for _, agent := range []string{a.saved, a.grant, a.account, a.other, ""} {
		e.emit(activity.TypeRunFailed, e.runOf(agent))
	}
	e.rename(forAgent, "renamed")
	e.emit(activity.TypeRunSucceeded, e.runOf(a.saved))

	got := e.runsSent(e.pass())
	want := map[string][]string{
		forAgent:    {activity.TypeRunFailed},
		forGrant:    {activity.TypeRunFailed},
		forAccount:  {activity.TypeRunFailed},
		forObserver: {activity.TypeRunFailed},
		everything:  {activity.TypeRunFailed, activity.TypeRunFailed, activity.TypeRunFailed, activity.TypeRunFailed, activity.TypeRunFailed, activity.TypeWebhookUpdated},
	}
	for hook, types := range want {
		if !slices.Equal(got[hook], types) {
			t.Errorf("%s sent %v, want %v", hook, got[hook], types)
		}
	}
	if len(got) != len(want) {
		t.Errorf("sent to %d webhooks, want %d", len(got), len(want))
	}
	if again := e.pass(); len(again) != 0 {
		t.Errorf("a second pass sent %d", len(again))
	}
}

func TestAnAssignedWebhookKeepsGoingPastAPageOfEventsItDrops(t *testing.T) {
	e := newEnv(t)
	a := e.agents()
	hook := e.assigned("agent", "agent:"+a.saved, activity.TypeRunFailed)
	other := e.runOf(a.other)
	for range 2*pageSize + 1 {
		e.emit(activity.TypeRunFailed, other)
	}
	mine := e.runOf(a.saved)
	e.emit(activity.TypeRunFailed, mine)
	if got := e.runsSent(e.pass())[hook]; len(got) != 1 {
		t.Fatalf("sent %v", got)
	}
}

func TestAnAssignedWebhookSkipsAndCountsOnlyItsOwnEvents(t *testing.T) {
	e := newEnv(t)
	a := e.agents()
	hook := e.assigned("agent", "agent:"+a.saved, activity.TypeRunFailed)
	other := e.runOf(a.other)
	mine := e.runOf(a.saved)
	e.emit(activity.TypeRunFailed, other)
	e.emit(activity.TypeRunFailed, mine)
	e.emit(activity.TypeRunFailed, other)
	e.emit(activity.TypeRunFailed, mine)
	e.recv.reply(http.StatusInternalServerError, 0, nil)
	if sent := e.pass(); len(sent) != 1 {
		t.Fatalf("a failure stops the claim: sent %d", len(sent))
	}
	list := e.do(e.router, http.MethodGet, "", "")
	if !strings.Contains(list.raw, `"waiting_events":{"count":2,"more":false}`) {
		t.Errorf("list = %s", list.raw)
	}
	skipped := e.do(e.router, http.MethodPost, "/"+hook+"/skip", "")
	if skipped.status != 200 {
		t.Fatalf("skip = %d %s", skipped.status, skipped.raw)
	}
	e.recv.reply(http.StatusNoContent, 0, nil)
	if got := e.runsSent(e.pass())[hook]; len(got) != 1 {
		t.Errorf("after the skip sent %v, want the one event left", got)
	}
	if got := e.attempts(hook); !slices.Equal(got, []string{"run.failed failed status 500", "run.failed skipped skipped_by_admin", "run.failed delivered 204"}) {
		t.Errorf("attempts = %v", got)
	}
}

func TestAssignedToIsCheckedChangedAndShownThroughTheAPI(t *testing.T) {
	e := newEnv(t)
	a := e.agents()
	for _, bad := range []string{"agent", "agent:", "agent:nope", "user:" + a.saved, "agentt:" + a.saved, ":" + a.saved, "agent:" + a.saved + "x"} {
		body := fmt.Sprintf(`{"name":"x","url":%q,"event_types":["run.failed"],"assigned_to":%q}`, hookURL, bad)
		if r := e.do(e.router, http.MethodPost, "", body); r.status != 400 || r.body["code"] != "invalid_request" || !strings.Contains(r.raw, "assigned_to must be") {
			t.Errorf("create with %q = %d %s", bad, r.status, r.raw)
		}
	}
	created := e.do(e.router, http.MethodPost, "", fmt.Sprintf(`{"name":"x","url":%q,"event_types":["run.failed"],"assigned_to":" Grant:%s "}`, hookURL, strings.ToUpper(a.grantID)))
	if created.status == 201 {
		t.Fatalf("an upper case kind is refused, got %s", created.raw)
	}
	created = e.do(e.router, http.MethodPost, "", fmt.Sprintf(`{"name":"x","url":%q,"event_types":["run.failed"],"assigned_to":" mcp:%s "}`, hookURL, strings.ToUpper(a.grantID)))
	hook, _ := created.body["webhook"].(map[string]any)
	if created.status != 201 || hook["assigned_to"] != "mcp:"+a.grantID {
		t.Fatalf("create = %d %s", created.status, created.raw)
	}
	id, _ := hook["id"].(string)
	plain := e.do(e.router, http.MethodPost, "", fmt.Sprintf(`{"name":"y","url":%q,"event_types":["run.failed"]}`, hookURL))
	if shown, _ := plain.body["webhook"].(map[string]any); plain.status != 201 || shown["assigned_to"] != nil {
		t.Errorf("without it = %d %s", plain.status, plain.raw)
	}

	if r := e.do(e.router, http.MethodPatch, "/"+id, `{"assigned_to":"agent:nope"}`); r.status != 400 {
		t.Errorf("a bad change = %d %s", r.status, r.raw)
	}
	if r := e.do(e.router, http.MethodPatch, "/"+id, `{"name":"renamed"}`); r.status != 200 || r.body["assigned_to"] != "mcp:"+a.grantID {
		t.Errorf("a change that leaves it = %d %s", r.status, r.raw)
	}
	if r := e.do(e.router, http.MethodPatch, "/"+id, `{"assigned_to":"agent:`+a.saved+`"}`); r.status != 200 || r.body["assigned_to"] != "agent:"+a.saved {
		t.Errorf("a new agent = %d %s", r.status, r.raw)
	}
	if r := e.do(e.router, http.MethodPatch, "/"+id, `{"assigned_to":""}`); r.status != 200 || r.body["assigned_to"] != nil {
		t.Errorf("cleared = %d %s", r.status, r.raw)
	}

	changes := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM activity WHERE type = 'webhook.updated' AND data -> 'changes' ? 'assigned_to'`)
	var recorded int
	if err := changes.Scan(&recorded); err != nil || recorded != 2 {
		t.Errorf("recorded changes = %d, %v", recorded, err)
	}
}

func TestAnAssignmentChangedMidClaimStopsTheClaim(t *testing.T) {
	e := newEnv(t)
	a := e.agents()
	e.assigned("agent", "agent:"+a.saved, activity.TypeRunFailed)
	row, err := e.d.Queries().ClaimWebhook(t.Context(), dbsqlc.ClaimWebhookParams{
		InstanceID: pgtype.Text{String: "test", Valid: true}, LeaseSeconds: 60, Done: []pgtype.UUID{},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `UPDATE webhooks SET assigned_to = $2 WHERE id = $1`, row.ID, "agent:"+a.other)
	if e.worker.send(t.Context(), &claim{row: row}, activity.Event{Type: activity.TypeRunFailed, TargetID: e.runOf(a.saved)}) {
		t.Error("the claim went on with an assignment that changed")
	}
	if sent := e.recv.take(); len(sent) != 0 {
		t.Errorf("sent %d after the assignment changed", len(sent))
	}
}

func TestChangingWhatAWebhookSendsMidClaimLosesNoEvent(t *testing.T) {
	cases := []struct {
		name   string
		emit   func(e *env, a agents)
		change func(e *env, hook string, a agents)
		want   string
	}{
		{"assignment", func(e *env, a agents) { e.emit(activity.TypeRunFailed, e.runOf(a.other)) }, func(e *env, hook string, a agents) {
			to := "agent:" + a.other
			e.update(hook, Patch{AssignedTo: &to})
		}, activity.TypeRunFailed},
		{"event types", func(e *env, a agents) { e.emit(activity.TypeRunSucceeded, e.runOf(a.saved)) }, func(e *env, hook string, a agents) {
			types := []string{activity.TypeRunFailed, activity.TypeRunSucceeded}
			e.update(hook, Patch{EventTypes: &types})
		}, activity.TypeRunSucceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			a := e.agents()
			hook := e.assigned("agent", "agent:"+a.saved, activity.TypeRunFailed)
			tc.emit(e, a)
			claimed, err := e.d.Queries().ClaimWebhook(t.Context(), dbsqlc.ClaimWebhookParams{
				InstanceID: pgtype.Text{String: "test", Valid: true}, LeaseSeconds: 60, Done: []pgtype.UUID{},
			})
			if err != nil {
				t.Fatal(err)
			}
			tc.change(e, hook, a)
			e.worker.serve(t.Context(), claimed)
			if sent := e.recv.take(); len(sent) != 0 {
				t.Fatalf("the stale claim sent %d", len(sent))
			}
			if got := e.runsSent(e.pass())[hook]; !slices.Equal(got, []string{tc.want}) {
				t.Errorf("after the change the webhook sent %v, want %s once", got, tc.want)
			}
		})
	}
}

func TestTheWaitingCountStopsScanningAfterAFewPagesAndSaysThereIsMore(t *testing.T) {
	e := newEnv(t)
	a := e.agents()
	e.assigned("agent", "agent:"+a.saved, activity.TypeRunFailed)
	e.emit(activity.TypeRunFailed, e.runOf(a.saved))
	e.recv.reply(http.StatusInternalServerError, 0, nil)
	if sent := e.pass(); len(sent) != 1 {
		t.Fatalf("sent %d", len(sent))
	}
	other := e.runOf(a.other)
	for range 3 * (maxWaitingCount + 1) {
		e.emit(activity.TypeRunFailed, other)
	}
	if list := e.do(e.router, http.MethodGet, "", ""); !strings.Contains(list.raw, `"waiting_events":{"count":1,"more":false}`) {
		t.Fatalf("a short scan = %s", list.raw)
	}
	previous := pendingPages
	pendingPages = 2
	t.Cleanup(func() { pendingPages = previous })
	if list := e.do(e.router, http.MethodGet, "", ""); !strings.Contains(list.raw, `"waiting_events":{"count":1,"more":true}`) {
		t.Errorf("a capped scan = %s", list.raw)
	}
}

func TestAnAssignedAgentMustExistWhenSetAndMatchesNothingOnceDeleted(t *testing.T) {
	e := newEnv(t)
	a := e.agents()
	missing := "00000000-0000-4000-8000-000000000999"
	for kind, noun := range map[string]string{"agent": "agent", "mcp": "connected agent", "service_account": "service account"} {
		body := fmt.Sprintf(`{"name":"x","url":%q,"event_types":["run.failed"],"assigned_to":"%s:%s"}`, hookURL, kind, missing)
		if r := e.do(e.router, http.MethodPost, "", body); r.status != 400 || r.body["code"] != "invalid_request" || r.body["error"] != "assigned_to: no such "+noun+" in this workspace" {
			t.Errorf("create with a missing %s = %d %s", kind, r.status, r.raw)
		}
	}
	hook := e.assigned("agent", "mcp:"+a.grantID, activity.TypeRunFailed)
	if r := e.do(e.router, http.MethodPatch, "/"+hook, `{"assigned_to":"agent:`+missing+`"}`); r.status != 400 || r.body["error"] != "assigned_to: no such agent in this workspace" {
		t.Errorf("update to a missing agent = %d %s", r.status, r.raw)
	}
	if r := e.do(e.router, http.MethodPatch, "/"+hook, `{"assigned_to":"service_account:`+a.accountID+`"}`); r.status != 200 {
		t.Errorf("update to a service account = %d %s", r.status, r.raw)
	}

	e.d.Exec(t, `DELETE FROM service_accounts WHERE id = $1`, a.accountID)
	e.emit(activity.TypeRunFailed, e.runOf(a.account))
	if sent := e.pass(); len(sent) != 0 {
		t.Errorf("a deleted service account still matched %d events", len(sent))
	}
	if r := e.do(e.router, http.MethodPatch, "/"+hook, `{"name":"renamed"}`); r.status != 200 {
		t.Errorf("a change that leaves a deleted agent in place = %d %s", r.status, r.raw)
	}
}
