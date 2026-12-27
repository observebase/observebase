package revisions

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/workspace"
)

func (w *world) failWith(id string, code FailureCode) {
	w.t.Helper()
	held := w.claim(builtin)
	if held.Request.ID != id {
		w.t.Fatalf("claimed %s, want %s", held.Request.ID, id)
	}
	if _, err := w.svc.End(w.t.Context(), held.Row, Ending{Failure: code, Message: string(code)}); err != nil {
		w.t.Fatal(err)
	}
}

func TestOnlyTheRequesterOrASuperuserCancelsAndACanceledRunSettles(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.superuser("Root")
	queued := w.ask(ada, "Queued question")
	w.want(grace, http.MethodPost, "/runs/"+queued+"/cancel", nil, http.StatusNotFound)
	linus := w.user("Linus", auth.RoleAdmin)
	w.want(linus, http.MethodGet, "/runs/"+queued, nil, http.StatusNotFound)
	w.want(linus, http.MethodPost, "/runs/"+queued+"/cancel", nil, http.StatusNotFound)
	w.want(linus, http.MethodPost, "/runs/"+queued+"/rerun", map[string]any{}, http.StatusNotFound)
	w.want(linus, http.MethodGet, "/runs?scope=all", nil, http.StatusForbidden)
	w.want(linus, http.MethodGet, "/chats?scope=all", nil, http.StatusForbidden)
	stopped := w.ask(ada, "Stopped by a Superuser")
	if got := w.want(root, http.MethodPost, "/runs/"+stopped+"/cancel", nil, http.StatusOK)["request"].(map[string]any); got["state"] != "canceled" || got["canceled_by"].(map[string]any)["name"] != "Root" {
		t.Errorf("a run a Superuser canceled = %v", got)
	}
	got := w.want(ada, http.MethodPost, "/runs/"+queued+"/cancel", nil, http.StatusOK)["request"].(map[string]any)
	if got["state"] != "canceled" || got["canceled_by"].(map[string]any)["name"] != "Ada" || got["can_cancel"] != false {
		t.Errorf("canceled queued run = %v", got)
	}
	if again := w.want(ada, http.MethodPost, "/runs/"+queued+"/cancel", nil, http.StatusOK)["request"].(map[string]any); again["state"] != "canceled" {
		t.Errorf("canceling twice = %v", again)
	}

	running := w.ask(ada, "Running question")
	held := w.claim(builtin)
	if got := w.want(ada, http.MethodPost, "/runs/"+running+"/cancel", nil, http.StatusOK)["request"].(map[string]any); got["state"] != "canceling" || got["cancel_requested_at"] == nil {
		t.Errorf("canceling a live run = %v", got)
	}
	if renewal, err := w.svc.RenewLease(t.Context(), held.Row); err != nil || !renewal.Canceled {
		t.Errorf("renewal = %+v, %v; want the cancel", renewal, err)
	}
	ended, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError})
	if err != nil || ended.State != "canceled" || ended.FailureCode.String != string(FailureCanceled) {
		t.Errorf("a canceled run ends %s %s, %v", ended.State, ended.FailureCode.String, err)
	}

	stale := w.ask(ada, "Abandoned question")
	held = w.claim(builtin)
	w.expireLease(held.Row.ID)
	if got := w.want(ada, http.MethodPost, "/runs/"+stale+"/cancel", nil, http.StatusOK)["request"].(map[string]any); got["state"] != "canceled" {
		t.Errorf("canceling a run with an expired lease = %v", got)
	}

	done := w.ask(ada, "Finished question")
	w.failWith(done, FailureProviderError)
	got = w.want(ada, http.MethodPost, "/runs/"+done+"/cancel", nil, http.StatusConflict)
	if got["code"] != CodeRequestFinished || got["state"] != "failed" {
		t.Errorf("canceling a finished run = %v", got)
	}
	w.want(ada, http.MethodPost, "/runs/"+done+"/conclude", nil, http.StatusConflict)
	w.want(ada, http.MethodPost, "/runs/nope/cancel", nil, http.StatusBadRequest)
}

func TestAnInvestigationConcludesContinuesAndResumesOnlyAfterTheRightFailure(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	investigate := func(prompt string) string {
		return w.start(ada, map[string]any{"prompt": prompt, "kind": "investigate"})["id"].(string)
	}

	live := investigate("Why did errors spike?")
	held := w.claim(builtin)
	first := w.want(ada, http.MethodPost, "/runs/"+live+"/conclude", nil, http.StatusOK)["request"].(map[string]any)
	if first["conclude_requested_at"] == nil || first["investigation"] != true {
		t.Fatalf("conclude = %v", first)
	}
	if again := w.want(ada, http.MethodPost, "/runs/"+live+"/conclude", nil, http.StatusOK)["request"].(map[string]any); again["conclude_requested_at"] != first["conclude_requested_at"] {
		t.Errorf("a second conclude moved the request time: %v", again)
	}
	if renewal, err := w.svc.RenewLease(t.Context(), held.Row); err != nil || !renewal.Conclude {
		t.Errorf("renewal = %+v, %v", renewal, err)
	}
	ended, err := w.svc.End(t.Context(), held.Row, Ending{})
	if err != nil || ended.FailureCode.String != string(FailureNoFinding) {
		t.Errorf("an investigation without a finding ends %s, %v", ended.FailureCode.String, err)
	}
	if got := w.want(ada, http.MethodPost, "/runs/"+live+"/resume", nil, http.StatusConflict); got["code"] != CodeNotContinuable || got["reason"] != ReasonFailureCode {
		t.Errorf("resuming after no_finding = %v", got)
	}

	budget := investigate("Why is p99 up?")
	w.failWith(budget, FailureCallCeiling)
	view := w.get(ada, budget)
	if got := fmt.Sprint(strs(view["allowed_actions"])); got != "[conclude continue retry rerun pin archive]" {
		t.Errorf("a budget stop offers %s", got)
	}
	for _, bad := range []string{`{"extra_calls":5}`, `{"note":"` + strings.Repeat("n", 5000) + `"}`, `[`} {
		w.want(ada, http.MethodPost, "/runs/"+budget+"/continue", bad, http.StatusBadRequest)
	}
	next := w.want(ada, http.MethodPost, "/runs/"+budget+"/continue", map[string]any{"note": "look at the database"}, http.StatusCreated)["request"].(map[string]any)
	if next["continues_id"] != budget || next["continue_note"] != "look at the database" {
		t.Errorf("continued = %v", next)
	}
	if got := w.want(ada, http.MethodPost, "/runs/"+budget+"/conclude", nil, http.StatusConflict); got["reason"] != ReasonContinued {
		t.Errorf("concluding a continued run = %v", got)
	}
	w.want(ada, http.MethodPost, "/runs/"+next["id"].(string)+"/cancel", nil, http.StatusOK)

	concluding := investigate("Why is the queue deep?")
	w.failWith(concluding, FailureModelCallLimit)
	successor := w.want(ada, http.MethodPost, "/runs/"+concluding+"/conclude", nil, http.StatusCreated)["request"].(map[string]any)
	if successor["id"] == concluding || successor["conclude_requested_at"] == nil {
		t.Errorf("conclude after a budget stop = %v", successor)
	}
	w.want(ada, http.MethodPost, "/runs/"+successor["id"].(string)+"/cancel", nil, http.StatusOK)

	provider := investigate("Why is disk full?")
	w.failWith(provider, FailureRateLimited)
	if got := w.want(ada, http.MethodPost, "/runs/"+provider+"/continue", nil, http.StatusConflict); got["reason"] != ReasonInvestigation {
		t.Errorf("continuing after a provider failure = %v", got)
	}
	resumed := w.want(ada, http.MethodPost, "/runs/"+provider+"/resume", `{"note":"try again"}`, http.StatusCreated)["request"].(map[string]any)
	if resumed["continues_id"] != provider || resumed["investigation"] != true {
		t.Errorf("resumed = %v", resumed)
	}
	w.want(ada, http.MethodPost, "/runs/"+provider+"/resume", nil, http.StatusConflict)
}

func TestAnInvestigationThatFoundNothingNewContinuesOrConcludesWithItsEvidence(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	for _, action := range []string{"continue", "conclude"} {
		id := w.start(ada, map[string]any{"prompt": "Why is p99 up?", "kind": "investigate"})["id"].(string)
		w.failWith(id, FailureNothingNew)
		if got := fmt.Sprint(strs(w.get(ada, id)["allowed_actions"])); got != "[conclude continue retry rerun pin archive]" {
			t.Errorf("a run that found nothing new offers %s", got)
		}
		next := w.want(ada, http.MethodPost, "/runs/"+id+"/"+action, nil, http.StatusCreated)["request"].(map[string]any)
		if next["continues_id"] != id || (next["conclude_requested_at"] != nil) != (action == "conclude") {
			t.Errorf("%s = %v", action, next)
		}
		w.want(ada, http.MethodPost, "/runs/"+next["id"].(string)+"/cancel", nil, http.StatusOK)
	}
}

func TestAChatQuestionResumesOnlyAfterItMadeCalls(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	id := w.ask(ada, "Why is checkout slow?")
	w.failWith(id, FailureProviderError)
	if got := w.want(ada, http.MethodPost, "/runs/"+id+"/resume", nil, http.StatusConflict); got["reason"] != ReasonNoCalls {
		t.Errorf("resuming a question that made no calls = %v", got)
	}
	if got := w.want(ada, http.MethodPost, "/runs/"+id+"/continue", nil, http.StatusConflict); got["reason"] != ReasonNoBuild {
		t.Errorf("continuing without a build = %v", got)
	}
}

func TestARerunChangesTheWindowAndNamesTheFirstRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, root := w.user("Ada", auth.RoleEditor), w.superuser("Root")
	id := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "from": "now-1h", "to": "now", "time_zone": "Europe/Berlin"})["id"].(string)
	w.want(ada, http.MethodPost, "/runs/"+id+"/rerun", map[string]any{"from": "now-2h", "to": "now"}, http.StatusConflict)
	w.failWith(id, FailureProviderError)
	for _, bad := range []string{`{}`, `{"from":"now-2h"}`, `{"time_zone":"Nowhere/Land"}`, `{"as_of":5}`} {
		w.want(ada, http.MethodPost, "/runs/"+id+"/rerun", bad, http.StatusBadRequest)
	}
	w.want(ada, http.MethodPost, "/runs/"+id+"/rerun", map[string]any{"as_of": "2026-01-01T00:00:00Z"}, http.StatusForbidden)
	first := w.want(ada, http.MethodPost, "/runs/"+id+"/rerun", map[string]any{"from": "now-6h", "to": "now-5h"}, http.StatusAccepted)["request"].(map[string]any)
	if first["rerun_of"] != id || first["scope"].(map[string]any)["from"] != "now-6h" || first["scope"].(map[string]any)["time_zone"] != "Europe/Berlin" {
		t.Errorf("rerun = %v", first)
	}
	w.failWith(first["id"].(string), FailureProviderError)
	second := w.want(ada, http.MethodPost, "/runs/"+first["id"].(string)+"/rerun", map[string]any{"time_zone": "UTC"}, http.StatusAccepted)["request"].(map[string]any)
	if second["rerun_of"] != id {
		t.Errorf("a rerun of a rerun names %v, want the first run", second["rerun_of"])
	}
	if versions := w.get(ada, id)["versions"].([]any); len(versions) != 3 {
		t.Errorf("versions = %v", versions)
	}
	copied := w.want(root, http.MethodPost, "/runs/"+id+"/rerun", map[string]any{"time_zone": "UTC"}, http.StatusAccepted)["request"].(map[string]any)
	if copied["requested_by"].(map[string]any)["name"] != "Root" || copied["chat_id"] == w.get(ada, id)["chat_id"] {
		t.Errorf("an Admin's re-run = %v, want the Admin's own in a chat of their own", copied)
	}
	if versions := w.get(ada, id)["versions"].([]any); len(versions) != 3 {
		t.Errorf("an Admin's re-run joined the requester's versions: %v", versions)
	}
}

func TestAnAdminControlsAnyRunAndTakesOverOnlyOneWhoseResultItsRequesterStillSees(t *testing.T) {
	t.Parallel()
	fake := &observationsFake{}
	w := newWorld(t, WithObservations(fake))
	fake.open = func(in RunObservationOpen) (pgtype.UUID, error) { return in.ObservationID, nil }
	ada, grace, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.superuser("Root")
	observation := w.observation(pgtype.UUID{}, ada).String()
	shared := w.start(ada, map[string]any{"prompt": "Why is p99 up?", "kind": "investigate", "observation_id": observation})["id"].(string)
	w.failWith(shared, FailureCallCeiling)
	private := w.start(ada, map[string]any{"prompt": "Why did errors spike?", "kind": "investigate"})["id"].(string)
	w.failWith(private, FailureCallCeiling)
	for run, want := range map[string]string{shared: "[conclude continue retry rerun]", private: "[retry rerun]"} {
		if got := fmt.Sprint(strs(w.get(root, run)["allowed_actions"])); got != want {
			t.Errorf("an Admin is offered %s, want %s", got, want)
		}
		w.want(grace, http.MethodPost, "/runs/"+run+"/rerun", map[string]any{"time_zone": "UTC"}, map[string]int{shared: http.StatusForbidden, private: http.StatusNotFound}[run])
		w.want(root, http.MethodPatch, "/runs/"+run, map[string]any{"pinned": true}, map[string]int{shared: http.StatusForbidden, private: http.StatusNotFound}[run])
	}
	for _, move := range []string{"continue", "conclude", "resume"} {
		if got := w.want(root, http.MethodPost, "/runs/"+private+"/"+move, nil, http.StatusForbidden); got["error"] != ErrPrivateRun.Error() {
			t.Errorf("%s on a private run = %v", move, got)
		}
	}
	if got := fmt.Sprint(strs(w.get(ada, private)["allowed_actions"])); got != "[conclude continue retry rerun pin archive]" {
		t.Errorf("its requester is offered %s after an Admin tried", got)
	}
	next := w.want(root, http.MethodPost, "/runs/"+shared+"/continue", nil, http.StatusCreated)["request"].(map[string]any)
	if next["observation_id"] != observation || next["requested_by"].(map[string]any)["name"] != "Root" {
		t.Errorf("an Admin's continuation = %v", next)
	}
	retried := w.want(root, http.MethodPost, "/runs/"+private+"/retry", nil, http.StatusAccepted)["request"].(map[string]any)
	if retried["requested_by"].(map[string]any)["name"] != "Root" {
		t.Errorf("an Admin's retry of a private run = %v", retried)
	}
}

func TestASuperuserStartsNoRunWhereTheRunItselfCouldNotReach(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, root := w.user("Ada", auth.RoleEditor), w.superuser("Root")
	var personalID string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT id::text FROM folders WHERE personal AND owner_id = $1`, ada.ID).Scan(&personalID); err != nil {
		t.Fatal(err)
	}
	private := w.dashboard("Ada's own", mustUUID(t, personalID))
	shared := w.dashboard("Shared", pgtype.UUID{})
	ctx := workspace.With(t.Context(), workspace.Default())

	if err := w.svc.CheckRun(ctx, RunTarget{Intent: IntentApply, DashboardID: private}, root); err == nil {
		t.Error("a Superuser starts a run on a dashboard in someone's My Dashboards, which the run, acting as an Admin, cannot open")
	}
	if err := w.svc.CheckRun(ctx, RunTarget{Intent: IntentApply, DashboardID: shared}, root); err != nil {
		t.Errorf("a Superuser starts a run on a shared dashboard: %v", err)
	}
	if err := w.svc.CheckRun(ctx, RunTarget{Intent: IntentApply, DashboardID: private}, ada); err != nil {
		t.Errorf("the owner starts a run in their My Dashboards: %v", err)
	}
}

func TestASuperuserIsNeverOfferedNorAllowedToContinueAFollowUpThatHoldsSomeonesDraft(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, root := w.user("Ada", auth.RoleEditor), w.superuser("Root")
	dashboard := w.dashboard("Shop", pgtype.UUID{})
	var id string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO runs (workspace_id, kind, intent, dashboard_id, input, base_version, state, failure_code, origin, requested_by_kind, requested_by_id, requested_by_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'revise', 'apply', $1, '{"prompt": "add a sum"}', 1, 'failed', 'timeout', 'user', 'user', $2, 'Ada') RETURNING id::text`, dashboard, ada.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	w.d.Exec(t, `INSERT INTO run_drafts (workspace_id, run_id, kind, dashboard_id, base_version, body) VALUES ('00000000-0000-0000-0000-000000000001', $1::uuid, 'build', $2::uuid, 1, '{"spec":{"title":"Shop","panels":[]},"summary":"one panel","panels":1,"saves":1,"unsaved":true}')`, id, dashboard)
	if got := strs(w.get(root, id)["allowed_actions"]); slices.Contains(got, string(ActionContinue)) {
		t.Errorf("a Superuser is offered %v on Ada's draft", got)
	}
	if got := strs(w.get(ada, id)["allowed_actions"]); !slices.Contains(got, string(ActionContinue)) {
		t.Errorf("Ada is offered %v on her own draft", got)
	}
	w.want(root, http.MethodPost, "/runs/"+id+"/continue", nil, http.StatusConflict)
	var holder string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT run_id::text FROM run_drafts WHERE dashboard_id = $1`, dashboard).Scan(&holder); err != nil || holder != id {
		t.Errorf("Ada's draft moved to %s, %v", holder, err)
	}
}
