package studio

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
)

func TestApplyingAChangeSetsFieldsAndTriggersInOneVersion(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", withTriggers(basic("Checkout"), schedule(300)))
	old := e.triggersOf(agent)
	instructions := "Watch payments instead."
	got, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{
		BaseVersion:    1,
		Patch:          Patch{Instructions: &instructions},
		AddTriggers:    []TriggerInput{schedule(600)},
		RemoveTriggers: []pgtype.UUID{mustUUID(t, old[0].ID)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 2 || got.Instructions != instructions {
		t.Errorf("applied %+v, want version 2 with the new instructions", got)
	}
	now := e.triggersOf(agent)
	if len(now) != 1 || now[0].ID == old[0].ID || now[0].Schedule == nil || now[0].Schedule.IntervalSeconds != 600 {
		t.Errorf("triggers %+v, want only the new schedule", now)
	}
	listing := e.versions("Ed", agent, httpapi.PageRequest{Limit: 10})
	if listing.Total != 2 {
		t.Fatalf("versions %+v, want two", listing)
	}
	v := listing.Versions[0]
	if v.Version != 2 || len(v.Changed) != 2 || v.Changed[0] != "instructions" || v.Changed[1] != "triggers" {
		t.Errorf("version %+v", v)
	}
	if len(v.Before.Triggers) != 1 || len(v.After.Triggers) != 1 || v.After.Instructions != instructions {
		t.Errorf("version before %+v after %+v", v.Before, v.After)
	}
}

func TestApplyingOnlyTriggersRaisesTheVersionOnce(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	got, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 1, AddTriggers: []TriggerInput{schedule(60), schedule(120)}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 2 || len(e.triggersOf(agent)) != 2 {
		t.Errorf("applied %+v", got)
	}
}

func TestAStaleChangeIsRefusedAndChangesNothing(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	name := "Checkout 2"
	if _, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{Name: &name}); err != nil {
		t.Fatal(err)
	}
	instructions := "Watch payments instead."
	_, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 1, Patch: Patch{Instructions: &instructions}, AddTriggers: []TriggerInput{schedule(60)}})
	wantInvalid(t, err, CodeVersionConflict)
	if got := e.version(agent); got != 2 {
		t.Errorf("version %d, want 2", got)
	}
	if len(e.triggersOf(agent)) != 0 {
		t.Error("a stale change added a trigger")
	}
}

func TestAChangeThatFailsPartWayLeavesTheAgentAsItWas(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	instructions := "Watch payments instead."
	_, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{
		BaseVersion: 1, Patch: Patch{Instructions: &instructions}, AddTriggers: []TriggerInput{schedule(60)},
		RemoveTriggers: []pgtype.UUID{mustUUID(t, "00000000-0000-0000-0000-0000000000aa")},
	})
	if !errors.Is(err, ErrTriggerNotFound) {
		t.Fatalf("removing an unknown trigger: %v", err)
	}
	got, _ := e.service.Get(t.Context(), e.users["Ed"], e.id(agent))
	if got.Version != 1 || got.Instructions == instructions || len(e.triggersOf(agent)) != 0 {
		t.Errorf("after a failed change %+v", got)
	}
}

func TestApplyRefusesWhatUpdateRefuses(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	if _, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 1}); !errors.Is(err, ErrNothingChanged) {
		t.Errorf("an empty change: %v", err)
	}
	same := agent.Instructions
	if _, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 1, Patch: Patch{Instructions: &same}}); !errors.Is(err, ErrNothingChanged) {
		t.Errorf("a change to the same value: %v", err)
	}
	empty := ""
	_, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 1, Patch: Patch{Instructions: &empty}})
	wantInvalid(t, err, CodeInvalid)
	if _, err := e.service.Apply(t.Context(), e.users["Eve"], e.id(agent), Change{BaseVersion: 1, Patch: Patch{Instructions: &same}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone who cannot see it: %v", err)
	}
	e.create("Eve", basic("Payments"))
	taken := "payments"
	_, err = e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 1, Patch: Patch{Name: &taken}})
	wantInvalid(t, err, CodeNameTaken)
	if _, err := e.service.Apply(t.Context(), e.users["Ada"], e.id(agent), Change{BaseVersion: 1, AddTriggers: []TriggerInput{schedule(60)}}); err != nil {
		t.Errorf("an Admin: %v", err)
	}
}

func (e *triggerEnv) triggersOf(agent Agent) []Trigger {
	e.t.Helper()
	got, err := e.service.ListTriggers(e.t.Context(), e.users["Ed"], e.id(agent))
	if err != nil {
		e.t.Fatal(err)
	}
	return got
}

func TestANewRuleIsCheckedAgainstTheDatasourcesOfTheSameChange(t *testing.T) {
	e := newTriggerEnv(t)
	in := basic("Checkout")
	in.DatasourceUIDs = []string{"loki"}
	agent := e.create("Ed", in)
	_, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 1, AddTriggers: []TriggerInput{ruleInput("checkout", 0.05)}})
	wantInvalid(t, err, CodeInvalidTrigger)
	got, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{
		BaseVersion: 1, Patch: Patch{DatasourceUIDs: &[]string{"prom"}}, AddTriggers: []TriggerInput{ruleInput("checkout", 0.05)},
	})
	if err != nil {
		t.Fatalf("a rule on a datasource the change adds: %v", err)
	}
	if got.Version != 2 || len(e.triggersOf(agent)) != 1 {
		t.Errorf("applied %+v", got)
	}
	_, err = e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 2, Patch: Patch{DatasourceUIDs: &[]string{"loki"}}})
	wantInvalid(t, err, CodeInvalidTrigger)
	rule := e.triggersOf(agent)[0]
	if _, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{
		BaseVersion: 2, Patch: Patch{DatasourceUIDs: &[]string{"loki"}}, RemoveTriggers: []pgtype.UUID{mustUUID(t, rule.ID)},
	}); err != nil {
		t.Errorf("taking a datasource away with its rule: %v", err)
	}
}

func TestATriggerNamedTwiceOrAGoneOwnerIsRefused(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", withTriggers(basic("Checkout"), schedule(300)))
	id := mustUUID(t, e.triggersOf(agent)[0].ID)
	_, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 1, RemoveTriggers: []pgtype.UUID{id, id}})
	wantInvalid(t, err, CodeInvalidTrigger)
	e.lookup = auth.ErrPrincipalGone
	_, err = e.service.Apply(t.Context(), e.users["Ada"], e.id(agent), Change{BaseVersion: 1, AddTriggers: []TriggerInput{schedule(60)}})
	wantInvalid(t, err, CodeScopeNotRead)
	instructions := "Watch payments instead."
	if _, err := e.service.Apply(t.Context(), e.users["Ada"], e.id(agent), Change{BaseVersion: 1, Patch: Patch{Instructions: &instructions}}); err != nil {
		t.Errorf("an Admin changing the instructions of an agent whose owner is gone: %v", err)
	}
}

func TestTheAPIAnswersAStaleChangeWithAConflict(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	instructions := "Watch payments instead."
	_, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 3, Patch: Patch{Instructions: &instructions}})
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	NewHandler(e.service, slog.New(slog.DiscardHandler)).fail(c, "apply", err)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), CodeVersionConflict) {
		t.Errorf("status %d %s", rec.Code, rec.Body)
	}
}
