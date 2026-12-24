package studio

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/a2a/a2atest"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/revisions"
)

func TestWithTheBuiltInAgentOffAnA2AAgentKeepsItsStateAndARunWhileABuiltInAgentIsRefused(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	remote := e.create("Ada", a2aInput(fake, "", ""))
	local := e.create("Ed", basic("Checkout watcher"))
	e.service.BuiltIn = func(context.Context) bool { return false }

	read, err := e.service.Get(t.Context(), e.users["Ada"], e.id(remote))
	if err != nil || read.State != StateActive || read.StateReason != "" || !contains(read.AllowedActions, ActionRun) {
		t.Errorf("an A2A agent reads %v / %q with %v (%v), want active and runnable", read.State, read.StateReason, read.AllowedActions, err)
	}
	read, err = e.service.Get(t.Context(), e.users["Ed"], e.id(local))
	if err != nil || read.State != StatePausedAdmin || read.StateReason != ReasonBuiltinAgentOff || contains(read.AllowedActions, ActionRun) {
		t.Errorf("a built-in agent reads %v / %q with %v (%v), want paused_admin and no Run now", read.State, read.StateReason, read.AllowedActions, err)
	}
	listed, err := e.service.List(t.Context(), e.users["Ada"], ListFilter{State: StateActive}, httpapi.PageRequest{Limit: 20})
	if err != nil || listed.Total != 1 || len(listed.Agents) != 1 || listed.Agents[0].ID != remote.ID {
		t.Errorf("state=active lists %+v (%v), want only the A2A agent", listed, err)
	}

	if _, err := e.service.RunNow(t.Context(), e.users["Ada"], e.id(remote)); err != nil {
		t.Fatalf("run now of an A2A agent: %v", err)
	}
	if len(e.runs.started) != 1 || !e.runs.scopes[0].A2A {
		t.Errorf("started %v with scope %+v, want one A2A run", e.runs.started, e.runs.scopes)
	}
	_, err = e.service.RunNow(t.Context(), e.users["Ed"], e.id(local))
	wantInvalid(t, err, ReasonBuiltinAgentOff)
	if len(e.runs.started) != 1 {
		t.Error("Run now started a built-in run with the built-in agent off")
	}
	if err := e.service.Admit(t.Context(), remote.ID); err != nil {
		t.Errorf("admit of an A2A agent: %v", err)
	}
	var refused *revisions.CustomAgentRefusal
	if err := e.service.Admit(t.Context(), local.ID); !errors.As(err, &refused) {
		t.Errorf("admit of a built-in agent: %v, want a refusal", err)
	}
}

func TestTheRoutesRunAnA2AAgentButRefuseABuiltInAgentWithTheBuiltInAgentOff(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	remote := e.create("Ada", a2aInput(fake, "", ""))
	local := e.create("Ed", basic("Checkout watcher"))
	e.service.BuiltIn = func(context.Context) bool { return false }

	decodeBody(t, e.do("Ada", http.MethodPost, "/custom-agents/"+remote.ID+"/run", ""), http.StatusAccepted)
	refused := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents/"+local.ID+"/run", ""), http.StatusConflict)
	if refused["code"] != ReasonBuiltinAgentOff {
		t.Errorf("refused %v, want %s", refused, ReasonBuiltinAgentOff)
	}
	if got := decodeBody(t, e.do("Ada", http.MethodGet, "/custom-agents/"+remote.ID, ""), http.StatusOK); got["state"] != string(StateActive) {
		t.Errorf("an A2A agent reads %v", got["state"])
	}
	if got := decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+local.ID, ""), http.StatusOK); got["state"] != string(StatePausedAdmin) || got["state_reason"] != ReasonBuiltinAgentOff {
		t.Errorf("a built-in agent reads %v / %v", got["state"], got["state_reason"])
	}
}

func TestTheTriggerJobWithTheBuiltInAgentOffStillWakesAnA2AAgentAndSkipsABuiltInOne(t *testing.T) {
	e := newTriggerEnv(t)
	fake := e.withA2A(a2atest.Script{})
	remote := e.create("Ada", a2aInput(fake, "", ""))
	local := e.create("Ed", basic("Checkout watcher"))
	e.trigger("Ada", remote, schedule(60))
	e.trigger("Ed", local, schedule(60))
	e.builtIn(false)

	e.after(2 * time.Minute)
	e.evaluate()

	if len(e.runs.started) != 1 || !e.runs.scopes[0].A2A || e.runs.scopes[0].ID != remote.ID {
		t.Fatalf("started %v with scopes %+v, want one run of the A2A agent", e.runs.started, e.runs.scopes)
	}
	woke, _, err := e.service.Wakes(t.Context(), e.users["Ada"], e.id(remote), nil, "", 50)
	if err != nil || len(woke) != 1 || woke[0].Outcome != OutcomeWoke || woke[0].RunID == "" {
		t.Errorf("wakes of the A2A agent %+v (%v), want one that woke with a run", woke, err)
	}
	if got := e.wakes(local); len(got) != 0 {
		t.Errorf("wakes of the built-in agent %+v, want none while the built-in agent is off", got)
	}
}
