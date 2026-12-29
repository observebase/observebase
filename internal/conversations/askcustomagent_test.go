package conversations_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/revisions"
)

func (w *world) limitedAgent(t *testing.T, owner auth.Principal, observation pgtype.UUID, datasources []string, folders []pgtype.UUID) pgtype.UUID {
	t.Helper()
	return w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind, observation_id, tools, datasource_uids, folder_ids, model, effort)
		VALUES (`+workspaceLiteral+`, 'Watcher', 'user', $1, 'x', 1, 'custom', $2, '{query_range}', $3, $4, 'model-b', 'high') RETURNING id`, id(t, owner.ID), observation, datasources, folders)
}

func (w *world) scopeOfRun(t *testing.T, run string) string {
	t.Helper()
	return w.text(t, `SELECT concat_ws('|', input #>> '{scope,agent,tools}', input #>> '{scope,agent,datasource_uids}', input #>> '{scope,agent,folder_ids}', input #>> '{scope,agent,cost_cap_usd}', input #>> '{scope,agent,asked}', model, effort, requested_by_id) FROM runs WHERE id = $1`, id(t, run))
}

func TestAQuestionInAPrivateChatOrAnObservationsChatRunsWithTheSameNarrowedAccess(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "ada", auth.RoleAdmin)
	bo := w.user(t, "bo", auth.RoleEditor)
	shared, closed := foldertest.Open(t, w.db, "Shared"), foldertest.Restricted(t, w.db, "Payroll", "finance")
	observation := w.observation(t, ada, w.general, "Outage")
	agent := w.limitedAgent(t, ada, observation, []string{"prom", "audit"}, []pgtype.UUID{shared, closed})
	want := `["query_range"]|["prom"]|["` + shared.String() + `"]|1|true|model-b|high|` + bo.ID

	first, err := w.queue.Start(ctxAs(t, bo), bo, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	private := w.postTo(t, "bo", first.ChatID.String(), `{"body":"And payments?","model":"model-a","effort":"low","agent":{"kind":"custom","id":"`+agent.String()+`"}}`, http.StatusCreated)
	if private.Run == nil {
		t.Fatalf("a question in a private chat = %+v", private)
	}
	if got := w.scopeOfRun(t, private.Run.ID); got != want {
		t.Errorf("a question in a private chat runs with %s, want %s", got, want)
	}

	mention := w.open(t, "bo", `{"target":"observation:`+observation.String()+`","body":"`+savedToken("Watcher", agent)+` what broke?"}`)
	if mention.Message.Run == nil {
		t.Fatalf("a mention in the observation's chat = %+v", mention.Message)
	}
	if got := w.scopeOfRun(t, mention.Message.Run.ID); got != want {
		t.Errorf("a mention in the observation's chat runs with %s, want %s", got, want)
	}

	runs, err := w.queue.CustomAgentRuns(t.Context(), agent.String(), 10)
	if err != nil || len(runs) != 0 {
		t.Errorf("the owner's run list shows %+v, %v; want none of another person's questions", runs, err)
	}
}

func TestAnAskerWithNoneOfTheAgentsAccessIsRefusedInBothChatsAndTheAgentStaysActive(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "ada", auth.RoleAdmin)
	bo := w.user(t, "bo", auth.RoleEditor)
	observation := w.observation(t, ada, w.general, "Outage")
	agent := w.limitedAgent(t, ada, observation, []string{"audit"}, []pgtype.UUID{})
	first, err := w.queue.Start(ctxAs(t, bo), bo, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}

	wantCode(t, w, "bo", "/api/v1/chats/"+first.ChatID.String()+"/messages", `{"body":"And payments?","agent":{"kind":"custom","id":"`+agent.String()+`"}}`, http.StatusUnprocessableEntity, "scope_not_readable")
	mention := w.open(t, "bo", `{"target":"observation:`+observation.String()+`","body":"`+savedToken("Watcher", agent)+` what broke?"}`)
	refusal := mention.Message.RunRefusal
	if mention.Message.Run != nil || refusal == nil || refusal.Code != "scope_not_readable" || strings.Contains(refusal.Message, "audit") {
		t.Errorf("a mention = %+v, refusal %+v; want a refusal that names no datasource", mention.Message, refusal)
	}
	if got := w.text(t, `SELECT state FROM agents WHERE id = $1`, agent); got != "active" {
		t.Errorf("the agent is %s after the refusals, want active", got)
	}
	if n := w.count(t, `SELECT count(*) FROM runs WHERE agent_id = $1`, agent); n != 0 {
		t.Errorf("%d runs started for a refused asker", n)
	}
}
