package answers_test

import (
	"encoding/json"
	"testing"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func bylineOfJSON(a actor.JSON) dbtest.Byline {
	b := dbtest.Byline{Label: a.Label, HasAgent: a.Agent != nil, HasRunID: a.RunID != nil}
	if a.Agent != nil {
		b.Kind, b.Name = a.Agent.Kind, a.Agent.Name
	}
	return b
}

func bylineOf(t *testing.T, finding map[string]any) dbtest.Byline {
	t.Helper()
	raw, err := json.Marshal(finding["actor"])
	if err != nil {
		t.Fatal(err)
	}
	var who actor.JSON
	if err := json.Unmarshal(raw, &who); err != nil {
		t.Fatal(err)
	}
	return bylineOfJSON(who)
}

func TestAnAnswerNamesTheAgentOfItsRunToWhoMaySeeIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	vi := w.user(t, "vi", auth.RoleViewer)
	owner := w.user(t, "ed", auth.RoleEditor)
	w.superuser(t, "ad")

	for _, c := range dbtest.AgentCases {
		run := w.chatRun(t, vi)
		w.exec(t, `UPDATE runs SET agent_id = COALESCE($2::uuid, agent_id) WHERE id = $1`, run, w.db.AgentOfKind(t, owner.ID, c))
		saved := w.save(t, vi, answers.SaveInput{AgentRequestID: run})
		if c.Origin == "" {
			if msg := c.Wrong(false, bylineOfJSON(saved.Actor.JSON())); msg != "" {
				t.Errorf("a fresh save, %s run: %s", c.Kind, msg)
			}
		} else {
			w.exec(t, `UPDATE answers SET origin = $2, origin_client = nullif($3, '') WHERE run_id = $1`, run, c.Origin, c.Client)
		}
		for as, sees := range map[string]bool{"vi": false, "ad": true} {
			read := decode[envelope](t, w.api.do(t, as, "GET", "/api/v1/runs/"+saved.ID+"/answer"))
			if msg := c.Wrong(sees, bylineOf(t, read.Finding)); msg != "" {
				t.Errorf("%s reads the answer of a %s run: %s", as, c.Kind, msg)
			}
		}
	}
}
