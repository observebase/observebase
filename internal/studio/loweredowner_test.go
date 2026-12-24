package studio

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/observations"
)

func (e *env) setRole(name string, role auth.Role) {
	who := e.users[name]
	who.Role = role
	e.users[name], e.known[who.ID] = who, who
}

func (e *triggerEnv) changedAgentIn(folder pgtype.UUID, name string) (Agent, Trigger) {
	e.t.Helper()
	agent := e.create("Ed", basic(name))
	e.d.Exec(e.t, `UPDATE observations SET folder_id = $1 WHERE id = $2::uuid`, folder, agent.ObservationID)
	instructions := "Watch payments too."
	if _, err := e.service.Update(e.t.Context(), e.users["Ed"], e.id(agent), Patch{Instructions: &instructions}); err != nil {
		e.t.Fatal(err)
	}
	return agent, e.trigger("Ed", agent, schedule(3600))
}

func TestAnOwnerBelowEditorMayOnlyViewPauseAndDeleteTheirAgent(t *testing.T) {
	e := newTriggerEnv(t)
	shared := foldertest.Open(t, e.d, "Shared")
	type access int
	const (
		viewing access = iota
		keeping
		changing
	)
	const aSchedule = `{"kind":"schedule","schedule":{"interval_seconds":3600}}`
	actions := []struct {
		name, method, path, body string
		needs                    access
		status                   int
		paused                   bool
	}{
		{"read", http.MethodGet, "/custom-agents/{id}", "", viewing, http.StatusOK, false},
		{"list triggers", http.MethodGet, "/custom-agents/{id}/triggers", "", viewing, http.StatusOK, false},
		{"list wakes", http.MethodGet, "/custom-agents/{id}/wakes", "", viewing, http.StatusOK, false},
		{"list versions", http.MethodGet, "/custom-agents/{id}/versions", "", viewing, http.StatusOK, false},
		{"pause", http.MethodPost, "/custom-agents/{id}/pause", "", keeping, http.StatusOK, false},
		{"delete", http.MethodDelete, "/custom-agents/{id}", "", keeping, http.StatusNoContent, false},
		{"rename", http.MethodPatch, "/custom-agents/{id}", `{"name":"Renamed {id}"}`, changing, http.StatusOK, false},
		{"resume", http.MethodPost, "/custom-agents/{id}/resume", "", changing, http.StatusOK, true},
		{"run", http.MethodPost, "/custom-agents/{id}/run", "", changing, http.StatusAccepted, false},
		{"run a paused one", http.MethodPost, "/custom-agents/{id}/run", "", changing, http.StatusConflict, true},
		{"revert", http.MethodPost, "/custom-agents/{id}/versions/1/revert", "", changing, http.StatusOK, false},
		{"list its tools", http.MethodGet, "/custom-agent-tools?agent_id={id}", "", changing, http.StatusOK, false},
		{"add a trigger", http.MethodPost, "/custom-agents/{id}/triggers", aSchedule, changing, http.StatusCreated, false},
		{"backtest a trigger", http.MethodPost, "/custom-agents/{id}/triggers/backtest", aSchedule, changing, http.StatusOK, false},
		{"pause a trigger", http.MethodPatch, "/custom-agents/{id}/triggers/{trigger}", `{"state":"paused"}`, changing, http.StatusOK, false},
		{"delete a trigger", http.MethodDelete, "/custom-agents/{id}/triggers/{trigger}", "", changing, http.StatusNoContent, false},
	}
	for _, caller := range []struct {
		name, as string
		owner    auth.Role
		may      access
		refusal  string
	}{
		{"the owner as an Editor", "Ed", auth.RoleEditor, changing, ""},
		{"the owner as a Commenter", "Ed", auth.RoleCommenter, keeping, ownerBelowEditorMessage},
		{"the owner as a Viewer", "Ed", auth.RoleViewer, keeping, ownerBelowEditorMessage},
		{"an Admin", "Ada", auth.RoleEditor, changing, ""},
		{"an Admin while the owner is a Viewer", "Ada", auth.RoleViewer, changing, ""},
		{"another Editor", "Eve", auth.RoleEditor, viewing, ownerOrAdminMessage},
	} {
		for _, a := range actions {
			t.Run(caller.name+"/"+a.name, func(t *testing.T) {
				e.setRole("Ed", auth.RoleEditor)
				agent, trigger := e.changedAgentIn(shared, caller.name+" "+a.name)
				if a.paused {
					if _, err := e.service.Pause(t.Context(), e.users["Ada"], e.id(agent)); err != nil {
						t.Fatal(err)
					}
				}
				e.setRole("Ed", caller.owner)
				fill := strings.NewReplacer("{id}", agent.ID, "{trigger}", trigger.ID)
				rec := e.do(caller.as, a.method, fill.Replace(a.path), fill.Replace(a.body))
				if a.name == "run" && caller.as == "Ada" && caller.owner == auth.RoleViewer {
					if got := decodeBody(t, rec, http.StatusConflict); got["code"] != ReasonOwnerBelowEditor {
						t.Errorf("refused with %v, want %s", got, ReasonOwnerBelowEditor)
					}
					return
				}
				if a.needs <= caller.may {
					if rec.Code != a.status {
						t.Fatalf("status %d %s, want %d", rec.Code, rec.Body, a.status)
					}
					return
				}
				got := decodeBody(t, rec, http.StatusForbidden)
				if got["code"] != forbidden.Code || got["error"] != caller.refusal {
					t.Errorf("refused with %v, want %s: %s", got, forbidden.Code, caller.refusal)
				}
			})
		}
	}
}

func TestAnAgentOffersItsLoweredOwnerOnlyPauseAndDelete(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	offered := func(as string) []Action {
		t.Helper()
		got, err := e.service.Get(t.Context(), e.users[as], e.id(agent))
		if err != nil {
			t.Fatal(err)
		}
		return got.AllowedActions
	}
	whole := []Action{ActionUpdate, ActionPause, ActionRun, ActionDelete}
	for role, want := range map[auth.Role][]Action{
		auth.RoleEditor:    whole,
		auth.RoleCommenter: {ActionPause, ActionDelete},
		auth.RoleViewer:    {ActionPause, ActionDelete},
	} {
		e.setRole("Ed", role)
		if got := offered("Ed"); !slices.Equal(got, want) {
			t.Errorf("an owner who is %s is offered %v, want %v", role, got, want)
		}
		if got := offered("Ada"); !slices.Equal(got, whole) {
			t.Errorf("an Admin is offered %v while the owner is %s, want %v", got, role, whole)
		}
	}
}

func TestATriggerDoesNotWakeAnAgentWhileItsOwnerIsBelowEditor(t *testing.T) {
	for name, in := range map[string]TriggerInput{
		KindSchedule: schedule(60),
		KindRule:     ruleInput("checkout", 5),
		KindEvent:    eventInput(activity.TypeObservationCreated),
	} {
		t.Run(name, func(t *testing.T) {
			e := newTriggerEnv(t)
			e.rules.value = constant(9)
			agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
			e.trigger("Ed", agent, in)
			var shared pgtype.UUID
			if err := shared.Scan(e.scalar(`SELECT folder_id::text FROM observations WHERE id = $1::uuid`, agent.ObservationID)); err != nil {
				t.Fatal(err)
			}
			happen := func(title string) {
				if name != KindEvent {
					return
				}
				if _, err := e.notes.Create(t.Context(), e.users["Ada"], observations.CreateInput{Title: title, FolderID: shared}); err != nil {
					t.Fatal(err)
				}
			}

			e.setRole("Ed", auth.RoleViewer)
			happen("First")
			e.after(2 * time.Minute)
			e.evaluate()
			if n := e.runs.count(); n != 0 {
				t.Fatalf("%d runs while the owner is a Viewer, want none", n)
			}
			refused := e.wakes(agent)
			if len(refused) != 1 || refused[0].Outcome != OutcomeRefused || refused[0].Reason != ReasonOwnerBelowEditor {
				t.Fatalf("wakes %+v, want one refused for the owner's role", refused)
			}
			if items := e.inbox("Eve"); len(items) != 1 || !strings.Contains(items[0].Excerpt, ReasonText(ReasonOwnerBelowEditor)) {
				t.Errorf("Eve's inbox %+v, want the refusal with its reason", items)
			}
			if got, err := e.service.Get(t.Context(), e.users["Ada"], e.id(agent)); err != nil || got.State != StateActive {
				t.Errorf("state %v %v, want still active", got.State, err)
			}

			e.setRole("Ed", auth.RoleEditor)
			happen("Second")
			e.after(4 * time.Minute)
			e.evaluate()
			if n := e.runs.count(); n != 1 || e.runs.by[0].ID != e.users["Ed"].ID {
				t.Errorf("%d runs as %v once the owner is an Editor again, want one as the owner", n, e.runs.by)
			}
		})
	}
}
