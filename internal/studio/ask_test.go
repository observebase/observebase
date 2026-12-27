package studio

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/revisions"
)

func wantRefusal(t *testing.T, err error, code string) string {
	t.Helper()
	var refusal *revisions.AgentRefusal
	if !errors.As(err, &refusal) || refusal.Code != code {
		t.Fatalf("error %v, want a refusal with the code %s", err, code)
	}
	return refusal.Message
}

func (e *env) wantState(agent Agent, want State) {
	e.t.Helper()
	if got := e.scalar(`SELECT state FROM agents WHERE id = $1`, e.id(agent)); got != string(want) {
		e.t.Errorf("state %s, want %s", got, want)
	}
}

func (e *env) createShared(as string, in Input) Agent {
	e.t.Helper()
	agent := e.create(as, in)
	e.d.Exec(e.t, `UPDATE observations SET folder_id = $2 WHERE id = $1::uuid`, agent.ObservationID, foldertest.Open(e.t, e.d, in.Name+" folder"))
	return agent
}

func TestAQuestionGetsTheAgentsLimitsNarrowedToWhatTheAskerCanRead(t *testing.T) {
	e := newEnv(t)
	open, closed := foldertest.Open(t, e.d, "Shared"), foldertest.Restricted(t, e.d, "Payroll", "finance")
	agent := e.createShared("Ada", Input{
		Name: "Watcher", Instructions: "x", DatasourceUIDs: []string{"loki", "secret"}, FolderIDs: []pgtype.UUID{open, closed},
		Tools: []string{"query_range"}, Model: ptr("fast"), Effort: ptr("low"), CostCapUSD: LimitOf(ptr(2.5)),
	})
	e.unreadable["Eve"] = []string{"secret"}

	got, err := e.service.AskRunScope(t.Context(), e.users["Eve"], e.id(agent))
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != agent.ID || !got.Asked || got.CostCapUSD != 2.5 || *got.Model != "fast" || *got.Effort != "low" || !slices.Equal(got.Tools, []string{"query_range"}) {
		t.Errorf("scope %+v, want the agent's tools, model, effort and cap on a question", got)
	}
	if !slices.Equal(got.DatasourceUIDs, []string{"loki"}) || !slices.Equal(got.FolderIDs, []string{open.String()}) {
		t.Errorf("Eve gets datasources %v and folders %v, want only what Eve can read", got.DatasourceUIDs, got.FolderIDs)
	}
	owned, err := e.service.AskRunScope(t.Context(), e.users["Ada"], e.id(agent))
	if err != nil || len(owned.DatasourceUIDs) != 2 || len(owned.FolderIDs) != 2 {
		t.Errorf("Ada gets %+v, %v; want the whole scope", owned, err)
	}

	wide := e.createShared("Ed", basic("Wide"))
	if got, err := e.service.AskRunScope(t.Context(), e.users["Eve"], e.id(wide)); err != nil || len(got.DatasourceUIDs) != 0 || len(got.FolderIDs) != 0 {
		t.Errorf("an agent with no lists gives %+v, %v; want no narrowing", got, err)
	}
}

func TestAnAskerWhoCanReadNoneOfAnAgentsScopeIsRefusedAndTheAgentStaysActive(t *testing.T) {
	e := newEnv(t)
	closed := foldertest.Restricted(t, e.d, "Payroll", "finance")
	e.unreadable["Eve"] = []string{"secret"}
	for what, in := range map[string]Input{
		"datasources": {Name: "Sources", Instructions: "x", DatasourceUIDs: []string{"secret"}},
		"folders":     {Name: "Places", Instructions: "x", FolderIDs: []pgtype.UUID{closed}},
	} {
		agent := e.createShared("Ada", in)
		_, err := e.service.AskRunScope(t.Context(), e.users["Eve"], e.id(agent))
		message := wantRefusal(t, err, CodeScopeNotRead)
		if !strings.Contains(message, what) || strings.Contains(message, "secret") || strings.Contains(message, closed.String()) || strings.Contains(message, "Payroll") {
			t.Errorf("message %q, want it to say %s and name none", message, what)
		}
		e.wantState(agent, StateActive)
	}
}

func TestAClaimedQuestionIsCheckedAgainForItsAskerAndNeverStopsTheAgent(t *testing.T) {
	e := newEnv(t)
	agent := e.createShared("Ed", Input{Name: "Watcher", Instructions: "x", DatasourceUIDs: []string{"loki"}})
	eve := e.users["Eve"]
	scope, err := e.service.AskRunScope(t.Context(), eve, e.id(agent))
	if err != nil {
		t.Fatal(err)
	}
	delete(e.known, e.users["Ed"].ID)
	if err := e.service.Admit(t.Context(), scope, eve); err != nil {
		t.Errorf("a question whose asker can still read the scope: %v", err)
	}

	e.unreadable["Eve"] = []string{"loki"}
	var refused *revisions.CustomAgentRefusal
	if err := e.service.Admit(t.Context(), scope, eve); !errors.As(err, &refused) || strings.Contains(refused.Message, "loki") {
		t.Errorf("a question whose asker lost access: %v, want a refusal that names no datasource", err)
	}
	e.wantState(agent, StateActive)
	e.unreadable["Eve"] = nil

	e.d.Exec(t, `UPDATE agents SET state = 'paused_admin' WHERE id = $1`, e.id(agent))
	if err := e.service.Admit(t.Context(), scope, eve); !errors.As(err, &refused) {
		t.Errorf("a question to an agent an Admin paused: %v, want a refusal", err)
	}

	e.d.Exec(t, `UPDATE agents SET deleted_at = now() WHERE id = $1`, e.id(agent))
	if err := e.service.Admit(t.Context(), scope, eve); !errors.As(err, &refused) {
		t.Errorf("a question to a deleted agent: %v, want a refusal", err)
	}
}

func TestAMemberWhoCannotViewTheObservationAsksWithinTheirOwnAccess(t *testing.T) {
	e := newEnv(t)
	payroll := foldertest.Restricted(t, e.d, "Payroll", "finance")
	agent := e.create("Ada", Input{Name: "Watcher", Instructions: "x", DatasourceUIDs: []string{"loki", "secret"}})
	e.d.Exec(t, `UPDATE observations SET folder_id = $2 WHERE id = $1::uuid`, agent.ObservationID, payroll)
	vic := e.users["Vic"]
	e.unreadable["Vic"] = []string{"secret"}

	scope, err := e.service.AskRunScope(t.Context(), vic, e.id(agent))
	if err != nil || !scope.Asked || !slices.Equal(scope.DatasourceUIDs, []string{"loki"}) {
		t.Fatalf("scope %+v, %v; want only the datasource Vic can read", scope, err)
	}
	if err := e.service.Admit(t.Context(), scope, vic); err != nil {
		t.Errorf("the run of the question: %v", err)
	}

	e.unreadable["Vic"] = []string{"loki", "secret"}
	_, err = e.service.AskRunScope(t.Context(), vic, e.id(agent))
	if wantRefusal(t, err, CodeScopeNotRead); strings.Contains(err.Error(), "loki") || strings.Contains(err.Error(), "secret") {
		t.Errorf("the refusal names a datasource Vic cannot read: %v", err)
	}

	e.d.Exec(t, `UPDATE agents SET datasource_uids = '{}', folder_ids = $2 WHERE id = $1`, e.id(agent), []pgtype.UUID{payroll})
	_, err = e.service.AskRunScope(t.Context(), vic, e.id(agent))
	if wantRefusal(t, err, CodeScopeNotRead); strings.Contains(err.Error(), "Payroll") || strings.Contains(err.Error(), payroll.String()) {
		t.Errorf("the refusal names a folder Vic cannot read: %v", err)
	}
}

func TestADeletedAgentAnswersAQuestionLikeAnUnknownOne(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ada", basic("Watcher"))
	e.d.Exec(t, `UPDATE agents SET deleted_at = now() WHERE id = $1`, e.id(agent))
	for name, id := range map[string]pgtype.UUID{"deleted": e.id(agent), "unknown": mustUUID(t, "0190a5c0-0000-7000-8000-00000000dead")} {
		if _, err := e.service.AskRunScope(t.Context(), e.users["Eve"], id); !errors.Is(err, revisions.ErrAssigneeUnavailable) {
			t.Errorf("%s: %v, want the answer for an unknown agent", name, err)
		}
	}
}

func TestAnAgentThatMayNotRunRefusesQuestions(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Watcher"))
	ask := func() error {
		_, err := e.service.AskRunScope(t.Context(), e.users["Ed"], e.id(agent))
		return err
	}
	for state, code := range map[State]string{StatePaused: CodeStopped, StatePausedAdmin: CodeStopped, StateStoppedLostAccess: CodeStopped, StatePausedBudget: CodeBudgetSpent} {
		e.d.Exec(t, `UPDATE agents SET state = $2 WHERE id = $1`, e.id(agent), string(state))
		wantRefusal(t, ask(), code)
	}
	e.d.Exec(t, `UPDATE agents SET state = 'active' WHERE id = $1`, e.id(agent))
	e.unpriced = true
	wantRefusal(t, ask(), CodeModelUnpriced)
}

func TestAQuestionIsLimitedByTheAgentsCostLimitAndRefusedOnceTheMonthIsSpent(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.createShared("Ed", Input{Name: "Watcher", Instructions: "x", CostCapUSD: LimitOf(ptr(2.0)), MonthlyCapUSD: LimitOf(ptr(3.0))})
	e.spend(agent, "succeeded", `{"cost_usd":2.5,"model_calls":3}`, "", june.Add(-time.Hour))
	got, err := e.service.AskRunScope(t.Context(), e.users["Eve"], e.id(agent))
	if err != nil || got.CostCapUSD != 2 {
		t.Fatalf("scope %+v, %v; want the agent's own limit of $2", got, err)
	}
	e.spend(agent, "succeeded", `{"cost_usd":0.5,"model_calls":3}`, "", june.Add(-time.Hour))
	_, err = e.service.AskRunScope(t.Context(), e.users["Eve"], e.id(agent))
	wantRefusal(t, err, CodeBudgetSpent)
}

func TestTwoQuestionsAtOnceNearTheBudgetBothStartAndTheNextIsRefused(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.createShared("Ed", Input{Name: "Watcher", Instructions: "x", MonthlyCapUSD: LimitOf(ptr(3.0))})
	e.spend(agent, "succeeded", `{"cost_usd":2.9,"model_calls":3}`, "", june.Add(-time.Hour))

	scopes, errs := make([]revisions.AgentScope, 2), make([]error, 2)
	var asked sync.WaitGroup
	for i := range scopes {
		asked.Go(func() { scopes[i], errs[i] = e.service.AskRunScope(t.Context(), e.users["Eve"], e.id(agent)) })
	}
	asked.Wait()
	for i := range scopes {
		if errs[i] != nil || scopes[i].CostCapUSD != 0 {
			t.Errorf("question %d gets the limit %v, %v; want it to start without what is left of the month as its limit", i+1, scopes[i].CostCapUSD, errs[i])
		}
	}

	for range scopes {
		e.spend(agent, "running", "", `{"live":{"cost_usd":0.75,"model_calls":2}}`, june.Add(-time.Minute))
	}
	_, err := e.service.AskRunScope(t.Context(), e.users["Eve"], e.id(agent))
	wantRefusal(t, err, CodeBudgetSpent)
	if got := e.spent(agent); got < 4.4-1e-9 || got > 4.4+1e-9 {
		t.Errorf("spent %v of a budget of 3, want 4.4: both questions finish", got)
	}
}
