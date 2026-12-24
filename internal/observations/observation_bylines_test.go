package observations_test

import (
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func (b byline) read() dbtest.Byline {
	out := dbtest.Byline{Label: b.Label, HasAgent: b.Agent != nil, HasRunID: b.RunID != nil}
	if b.Agent != nil {
		out.Kind, out.Name = b.Agent.Kind, b.Agent.Name
	}
	return out
}

func TestAnObservationItsSnapshotAndItsRCANameTheAgentOfTheRunThatMadeThemToWhoMaySeeIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	w.user(t, "ad", auth.RoleAdmin)
	readers := map[string]bool{"ed": true, "ad": true, "bo": false}

	for _, c := range dbtest.AgentCases {
		o := w.create(t, ed, w.general, c.Kind)
		run := w.run(t, ed, nil, "why")
		w.db.Exec(t, `UPDATE runs SET agent_id = COALESCE($2::uuid, agent_id) WHERE id = $1`, run, w.db.AgentOfKind(t, ed.ID, c))
		origin, client := any(nil), any(nil)
		if c.Origin != "" {
			origin, client = c.Origin, c.Client
		}
		w.db.Exec(t, `UPDATE observations SET run_id = $2, origin = $3, origin_client = $4 WHERE id = $1`, id(t, o.ID), run, origin, client)
		snapshot := w.uuid(t, `INSERT INTO snapshots (workspace_id, observation_id, panel, query, frames, time_from, time_to, created_by_kind, created_by_id, created_by_name, origin, origin_client, run_id)
			VALUES ('00000000-0000-0000-0000-000000000001', $1, '{}', '[]', '{}', now() - interval '1 hour', now(), 'user', $2, 'ed', $3, $4, $5) RETURNING id`, id(t, o.ID), ed.ID, origin, client, run)
		w.db.Exec(t, `INSERT INTO observation_rcas (workspace_id, observation_id, revision, title, observation_state, content, created_by_kind, created_by_id, created_by_name, origin, origin_client, run_id)
			VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, 'Words', 'open', '{"blocks":[]}', 'user', $2, 'ed', $3, $4, $5)`, id(t, o.ID), ed.ID, origin, client, run)

		for as, sees := range readers {
			check := func(site string, got byline) {
				t.Helper()
				if msg := c.Wrong(sees, got.read()); msg != "" {
					t.Errorf("%s reads %s of a %s run: %s", as, site, c.Kind, msg)
				}
			}
			one := decode[struct {
				Observation struct {
					CreatedBy byline `json:"created_by"`
				} `json:"observation"`
			}](t, w.api.do(t, as, http.MethodGet, "/api/v1/observations/"+o.ID, ""))
			check("the observation", one.Observation.CreatedBy)

			listed := decode[struct {
				Observations []struct {
					ID        string `json:"id"`
					CreatedBy byline `json:"created_by"`
				} `json:"observations"`
			}](t, w.api.do(t, as, http.MethodGet, "/api/v1/observations", ""))
			var found bool
			for _, item := range listed.Observations {
				if item.ID == o.ID {
					found = true
					check("the listed observation", item.CreatedBy)
				}
			}
			if !found {
				t.Errorf("%s does not list the observation of the %s run", as, c.Kind)
			}

			snap := decode[struct {
				CreatedBy byline `json:"created_by"`
			}](t, w.api.do(t, as, http.MethodGet, "/api/v1/snapshots/"+snapshot.String(), ""))
			check("the snapshot", snap.CreatedBy)

			rca := decode[struct {
				RCA struct {
					CreatedBy byline `json:"created_by"`
				} `json:"rca"`
			}](t, w.api.do(t, as, http.MethodGet, "/api/v1/observations/"+o.ID+"/rcas/1", ""))
			check("the RCA", rca.RCA.CreatedBy)

			rcas := decode[struct {
				RCAs []struct {
					CreatedBy byline `json:"created_by"`
				} `json:"rcas"`
			}](t, w.api.do(t, as, http.MethodGet, "/api/v1/observations/"+o.ID+"/rcas", ""))
			if len(rcas.RCAs) != 1 {
				t.Fatalf("%s lists %d RCAs", as, len(rcas.RCAs))
			}
			check("the listed RCA", rcas.RCAs[0].CreatedBy)
		}
	}
}
