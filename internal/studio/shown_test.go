package studio

import (
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
)

func (e *triggerEnv) shown(as string) (types []string, data string) {
	e.t.Helper()
	log := e.service.Activity.(*activity.Store)
	audience, err := log.Audience(e.t.Context(), e.users[as])
	if err != nil {
		e.t.Fatal(err)
	}
	events, _, err := log.List(e.t.Context(), audience, activity.Filter{}, "", 100)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, event := range slices.Backward(events) {
		if strings.HasPrefix(event.Type, "custom_agent.") {
			types = append(types, event.Type)
			data += string(event.Data)
		}
	}
	return types, data
}

func TestChangesToACustomAgentAreShownToThoseWhoCanReadItsObservation(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	id := e.id(agent)
	secret := "Page the on-call about the secret launch."
	if _, err := e.service.Update(t.Context(), e.users["Ed"], id, Patch{Instructions: &secret}); err != nil {
		t.Fatal(err)
	}
	trigger := e.trigger("Ed", agent, schedule(60))
	for _, state := range []string{TriggerPaused, TriggerPaused, TriggerActive} {
		if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], id, mustUUID(t, trigger.ID), TriggerPatch{State: &state}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.service.Pause(t.Context(), e.users["Ed"], id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.service.Resume(t.Context(), e.users["Ed"], id); err != nil {
		t.Fatal(err)
	}

	want := []string{
		activity.TypeCustomAgentCreated, activity.TypeCustomAgentUpdated, activity.TypeCustomAgentUpdated, activity.TypeCustomAgentUpdated, activity.TypeCustomAgentUpdated,
		activity.TypeCustomAgentPaused, activity.TypeCustomAgentResumed,
	}
	got, data := e.shown("Ed")
	if !slices.Equal(got, want) {
		t.Errorf("Ed sees %q, want %q", got, want)
	}
	for _, hidden := range []string{"secret launch", "Watch checkout", "before", "after"} {
		if strings.Contains(data, hidden) {
			t.Errorf("the log holds %q: %s", hidden, data)
		}
	}
	for _, part := range []string{`"instructions"`, `"version": 2`, `"trigger_state": "paused"`, `"trigger_state": "active"`} {
		if !strings.Contains(data, part) {
			t.Errorf("the log has no %s: %s", part, data)
		}
	}
	if got, _ := e.shown("Vic"); len(got) != 0 {
		t.Errorf("Vic, who cannot read the observation, sees %q", got)
	}
	observation := mustUUID(t, agent.ObservationID)
	if _, err := e.notes.Move(t.Context(), e.users["Ed"], observation, foldertest.Open(t, e.d, "Shared")); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.shown("Vic"); !slices.Equal(got, want) {
		t.Errorf("Vic, who can now read the observation, sees %q, want %q", got, want)
	}

	for action, n := range map[string]int{
		"custom_agent.create": 1, "custom_agent.update": 2, "custom_agent.pause": 1, "custom_agent.resume": 1,
		"custom_agent.trigger_create": 1, "custom_agent.trigger_pause": 1, "custom_agent.trigger_resume": 1, "custom_agent.trigger_update": 1,
	} {
		if events := e.d.AuditEvents(t, action); len(events) != n {
			t.Errorf("%d %s audit events, want %d", len(events), action, n)
		}
	}
	if update := e.d.AuditEvents(t, "custom_agent.update")[0]; update.Data["after"].(map[string]any)["instructions"] != secret {
		t.Errorf("the audit event %+v lost the new definition", update.Data)
	}
}

func TestATriggerReadsFolderChangesButNotAgentOrHomeDashboardChanges(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Folder watcher"))
	for _, typ := range []string{activity.TypeCustomAgentCreated, activity.TypeCustomAgentUpdated, activity.TypeHomeDashboardSet, activity.TypeHomeDashboardCleared} {
		_, err := e.service.CreateTrigger(t.Context(), e.users["Ed"], e.id(agent), eventInput(typ))
		wantInvalid(t, err, CodeInvalidTrigger)
	}
	e.trigger("Ed", agent, eventInput(activity.TypeFolderCreated))
	access := folders.NewAccess(e.d.DB)
	access.RecordChanges(activity.FolderChanges{})
	create := func(runID, title string) {
		t.Helper()
		ctx := t.Context()
		if runID != "" {
			ctx = actor.WithRun(ctx, runID)
		}
		if _, _, err := access.CreateFolder(ctx, e.users["Ed"], title); err != nil {
			t.Fatal(err)
		}
		e.evaluate()
	}

	create(e.rawRun(agent.ID, 1), "Made by its own run")
	if len(e.runs.started) != 0 {
		t.Fatal("a folder the agent's own run made woke it")
	}
	create("", "Made by a person")
	if len(e.runs.started) != 1 {
		t.Errorf("%d runs after a person made a folder, want 1", len(e.runs.started))
	}
}
