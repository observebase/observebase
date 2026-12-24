package revisions

import (
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func TestARunNamesItsAgentAsDeletedOnlyOnceTheAgentIsGone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	var agent pgtype.UUID
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind)
		VALUES ('00000000-0000-0000-0000-000000000001', 'Checkout watcher', 'user', $1, '', 1, 'custom') RETURNING id`, mustUUID(t, ada.ID)).Scan(&agent); err != nil {
		t.Fatal(err)
	}
	builtIn := w.ask(ada, "what is slow?")
	custom := w.ask(ada, "what is failing?")
	w.d.Exec(t, `UPDATE runs SET agent_id = $1, agent_kind = 'custom', agent_name = 'Checkout watcher' WHERE id = $2`, agent, mustUUID(t, custom))

	for _, run := range []string{builtIn, custom} {
		if got, ok := w.get(ada, run)["deleted_agent"]; !ok || got != nil {
			t.Errorf("run %s of a live agent names a deleted agent %v (present %v), want null", run, got, ok)
		}
	}

	w.d.Exec(t, `DELETE FROM agents WHERE id = $1`, agent)
	if got, want := w.get(ada, custom)["deleted_agent"], map[string]any{"name": "Checkout watcher"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the run of a deleted agent names %v, want %v", got, want)
	}
	if got := w.get(ada, builtIn)["deleted_agent"]; got != nil {
		t.Errorf("a built-in run names a deleted agent %v", got)
	}
}

func TestARunOfADeletedAgentOffersNothingThatNeedsTheAgent(t *testing.T) {
	t.Parallel()
	offered := []string{"cancel", "rerun", "pin", "retry", "continue", "archive", "resume", "answer", "discard_draft"}
	if got, want := withoutActionsThatNeedTheAgent(offered), []string{"cancel", "pin", "archive", "discard_draft"}; !reflect.DeepEqual(got, want) {
		t.Errorf("a run of a deleted agent offers %v, want %v", got, want)
	}
	if offered[1] != "rerun" {
		t.Errorf("the offered actions were changed in place: %v", offered)
	}
}
