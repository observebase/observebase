package studio

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/revisions"
)

func (e *triggerEnv) endedRun(agent Agent, triggerID, state string) revisions.Run {
	e.t.Helper()
	id := e.scalar(`INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, agent_id, input)
		VALUES ('00000000-0000-0000-0000-000000000001', 'investigate', 'ask', 'user', $1, 'Ed', 'agent', $4, $2::uuid,
			jsonb_build_object('prompt', 'p', 'scope', jsonb_build_object('agent', jsonb_build_object('id', $2::text, 'trigger_id', $3::text, 'hop', 1))))
		RETURNING id::text`, e.users["Ed"].ID, agent.ID, triggerID, state)
	var runID pgtype.UUID
	if err := runID.Scan(id); err != nil {
		e.t.Fatal(err)
	}
	run, err := revisions.LoadRun(e.t.Context(), e.d.Queries(), runID)
	if err != nil {
		e.t.Fatal(err)
	}
	return run
}

func (e *triggerEnv) answered(run revisions.Run, title string, noIncident bool) {
	e.t.Helper()
	e.d.Exec(e.t, `INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name, no_incident)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $1, $2, 'm', now() - interval '1 hour', now(), 'user', $3, 'Ed', $4)`,
		run.ID, title, e.users["Ed"].ID, noIncident)
}

func (e *triggerEnv) ended(run revisions.Run) {
	e.t.Helper()
	if err := e.service.RunEnded(e.t.Context(), e.d.Queries(), run); err != nil {
		e.t.Fatal(err)
	}
}

func TestAWokenRunTellsTheListOnlyWhenItEndsWithAFindingThatReportsSomething(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
	trigger := e.trigger("Ed", agent, schedule(60))

	quiet := e.endedRun(agent, trigger.ID, "succeeded")
	e.ended(quiet)
	healthy := e.endedRun(agent, trigger.ID, "succeeded")
	e.answered(healthy, "Checkout is fine", true)
	e.ended(healthy)
	failed := e.endedRun(agent, trigger.ID, "failed")
	e.answered(failed, "Half an answer", false)
	e.ended(failed)
	runNow := e.endedRun(agent, "", "succeeded")
	e.answered(runNow, "Asked by hand", false)
	e.ended(runNow)
	if items := e.inbox("Eve"); len(items) != 0 {
		t.Fatalf("Eve's inbox %+v, want nothing for a quiet, healthy, failed or Run now run", items)
	}

	found := e.endedRun(agent, trigger.ID, "succeeded")
	e.answered(found, "Checkout errors doubled after the deploy", false)
	e.ended(found)
	items := e.inbox("Eve")
	if len(items) != 1 || items[0].Reason != activity.ReasonCustomAgentFound || items[0].Type != activity.TypeCustomAgentFound {
		t.Fatalf("Eve's inbox %+v, want one custom_agent_finding item", items)
	}
	if items[0].Excerpt != "Checkout errors doubled after the deploy" || items[0].TargetID != agent.ID {
		t.Errorf("the item %+v, want the agent as its target and the finding's title as its excerpt", items[0])
	}
	if items := e.inbox("Vic"); len(items) != 0 {
		t.Errorf("a user not on the Tell list got %d items", len(items))
	}
}

func TestAFindingOfAnAgentWithNobodyToTellAddsNoActivity(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"))
	trigger := e.trigger("Ed", agent, schedule(60))
	found := e.endedRun(agent, trigger.ID, "succeeded")
	e.answered(found, "Checkout errors doubled", false)
	e.ended(found)
	if n := e.scalar(`SELECT count(*)::text FROM activity WHERE type = 'custom_agent.found'`); n != "0" {
		t.Errorf("%s found rows for an agent that tells nobody, want 0", n)
	}
}

func TestAFindingIsToldOnlyToTellRecipientsWhoCanViewTheAgentsFolder(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve", "Ada")
	closed := foldertest.AdminsOnly(e.t, e.d, "Closed")
	e.d.Exec(e.t, `UPDATE observations SET folder_id = $1 WHERE id = $2::uuid`, closed, agent.ObservationID)
	trigger := e.trigger("Ed", agent, schedule(60))
	found := e.endedRun(agent, trigger.ID, "succeeded")
	e.answered(found, "Checkout errors doubled", false)
	e.ended(found)

	if items := e.inbox("Eve"); len(items) != 0 {
		t.Errorf("Eve cannot view the folder and got %d items: %+v", len(items), items)
	}
	if items := e.inbox("Ada"); len(items) != 1 || items[0].Reason != activity.ReasonCustomAgentFound {
		t.Errorf("Ada, an Admin on the Tell list, got %+v, want the finding", items)
	}
}

func TestAUsersContinueOfAWokenRunTellsNobody(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
	trigger := e.trigger("Ed", agent, schedule(60))
	woken := e.endedRun(agent, trigger.ID, "succeeded")
	followUp := e.endedRun(agent, trigger.ID, "succeeded")
	e.d.Exec(e.t, `UPDATE runs SET continues_id = $1 WHERE id = $2`, woken.ID, followUp.ID)
	followUp.ContinuesID = woken.ID
	e.answered(followUp, "Checkout errors doubled", false)
	e.ended(followUp)
	if items := e.inbox("Eve"); len(items) != 0 {
		t.Errorf("Eve's inbox %+v, want nothing for a user's follow-up of a woken run", items)
	}
}
