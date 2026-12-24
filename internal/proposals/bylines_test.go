package proposals_test

import (
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/pkg/spec"
)

type bylined struct {
	Actor actor.JSON `json:"actor"`
}

func bylineOf(a actor.JSON) dbtest.Byline {
	b := dbtest.Byline{Label: a.Label, HasAgent: a.Agent != nil, HasRunID: a.RunID != nil}
	if a.Agent != nil {
		b.Kind, b.Name = a.Agent.Kind, a.Agent.Name
	}
	return b
}

func TestAProposalNamesTheAgentOfItsRunToWhoMaySeeIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	for _, c := range dbtest.AgentCases {
		run := e.uuid(t, `INSERT INTO runs (workspace_id, dashboard_id, kind, intent, input, base_version, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'revise', 'apply', '{"prompt": "reword a"}', 1, 'user', $2, 'cy', 'user') RETURNING id`, e.board, e.commenter.ID)
		e.db.Exec(t, `UPDATE runs SET agent_id = COALESCE($2::uuid, agent_id) WHERE id = $1`, run, e.db.AgentOfKind(t, e.editor.ID, c))
		next, err := spec.Parse(board("Checkout", "a=one"+c.Kind, "b=two"))
		if err != nil {
			t.Fatal(err)
		}
		ref, err := e.svc.Propose(ctxAs(t, e.commenter), e.commenter, dashboards.ProposeInput{DashboardID: e.board, BaseVersion: 1, Spec: next, Summary: "Reword a", RequestID: run})
		if err != nil {
			t.Fatalf("%s: %v", c.Kind, err)
		}
		if c.Origin != "" {
			e.db.Exec(t, `UPDATE proposals SET origin = $2, origin_client = $3 WHERE id = $1`, mustUUID(t, ref.ID), c.Origin, c.Client)
		}
		for as, sees := range map[string]bool{"editor": true, "admin": true, "viewer": false} {
			one := decode[bylined](t, e.api.do(t, as, http.MethodGet, "/api/v1/proposals/"+ref.ID, ""))
			if msg := c.Wrong(sees, bylineOf(one.Actor)); msg != "" {
				t.Errorf("%s reads the proposal of a %s run: %s", as, c.Kind, msg)
			}
			listed := decode[struct{ Proposals []bylined }](t, e.api.do(t, as, http.MethodGet, "/api/v1/dashboards/"+e.board.String()+"/proposals?run_id="+run.String(), "")).Proposals
			if len(listed) != 1 {
				t.Fatalf("%s lists %d proposals of the %s run", as, len(listed), c.Kind)
			}
			if msg := c.Wrong(sees, bylineOf(listed[0].Actor)); msg != "" {
				t.Errorf("%s lists the proposal of a %s run: %s", as, c.Kind, msg)
			}
		}
		closed := decode[bylined](t, e.api.do(t, "admin", http.MethodPost, "/api/v1/proposals/"+ref.ID+"/discard", `{"reason":"not needed"}`))
		if msg := c.Wrong(true, bylineOf(closed.Actor)); msg != "" {
			t.Errorf("an admin discards the proposal of a %s run, and the response reads: %s", c.Kind, msg)
		}
	}
}
