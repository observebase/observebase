package dashboards

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders/foldertest"
)

func bylineOf(a actor.JSON) dbtest.Byline {
	b := dbtest.Byline{Label: a.Label, HasAgent: a.Agent != nil, HasRunID: a.RunID != nil}
	if a.Agent != nil {
		b.Kind, b.Name = a.Agent.Kind, a.Agent.Name
	}
	return b
}

func TestADashboardAndItsVersionsNameTheAgentOfTheRunThatMadeThemToWhoMaySeeIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	e.user("Ada", auth.RoleAdmin)
	e.user("Vic", auth.RoleViewer)

	for _, c := range dbtest.AgentCases {
		run := e.scalar(`INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES ('00000000-0000-0000-0000-000000000001', 'build', 'ask', '{"prompt": "build"}', 'user', $1, 'Ed', 'user') RETURNING id::text`, ed.ID)
		e.d.Exec(t, `UPDATE runs SET agent_id = COALESCE($2::uuid, agent_id) WHERE id = $1`, uid(t, run), e.d.AgentOfKind(t, ed.ID, c))
		dash, _, _, err := e.svc.CreateRequestDashboard(e.ctx(ed), ed, e.general, []byte(board(c.Kind, "up")), "", uid(t, run))
		if err != nil {
			t.Fatalf("%s: %v", c.Kind, err)
		}
		if c.Origin != "" {
			e.d.Exec(t, `UPDATE dashboards SET created_origin = $2, created_origin_client = $3 WHERE id = $1`, uid(t, dash.ID), c.Origin, c.Client)
			e.d.Exec(t, `UPDATE dashboard_versions SET origin = $2, origin_client = $3 WHERE dashboard_id = $1`, uid(t, dash.ID), c.Origin, c.Client)
		}
		for as, sees := range map[string]bool{"Ed": true, "Ada": true, "Vic": false} {
			one := decode[DashboardVersionJSON](t, e.do(as, http.MethodGet, "/"+dash.ID, ""), http.StatusOK)
			if msg := c.Wrong(sees, bylineOf(one.Dashboard.Creator.Actor)); msg != "" {
				t.Errorf("%s reads the creator of a dashboard made by a %s run: %s", as, c.Kind, msg)
			}
			if msg := c.Wrong(sees, bylineOf(one.Version.Actor)); msg != "" {
				t.Errorf("%s reads the version of a dashboard made by a %s run: %s", as, c.Kind, msg)
			}
			numbered := decode[DashboardVersionJSON](t, e.do(as, http.MethodGet, "/"+dash.ID+"/versions/1", ""), http.StatusOK)
			if msg := c.Wrong(sees, bylineOf(numbered.Version.Actor)); msg != "" {
				t.Errorf("%s reads version 1 made by a %s run: %s", as, c.Kind, msg)
			}
			versions := decode[versionListJSON](t, e.do(as, http.MethodGet, "/"+dash.ID+"/versions", ""), http.StatusOK).Versions
			if len(versions) != 1 {
				t.Fatalf("%s lists %d versions", as, len(versions))
			}
			if msg := c.Wrong(sees, bylineOf(versions[0].Actor)); msg != "" {
				t.Errorf("%s lists the version made by a %s run: %s", as, c.Kind, msg)
			}
		}
		for as, sees := range map[string]bool{"Ed": true, "Ada": true, "Vic": false} {
			listed := decode[dashboardListJSON](t, e.do(as, http.MethodGet, "", ""), http.StatusOK).Dashboards
			var found bool
			for _, item := range listed {
				if item.ID == dash.ID {
					found = true
					if msg := c.Wrong(sees, bylineOf(item.Creator.Actor)); msg != "" {
						t.Errorf("%s lists the dashboard made by a %s run: %s", as, c.Kind, msg)
					}
				}
			}
			if !found {
				t.Errorf("%s does not list the dashboard of the %s run", as, c.Kind)
			}
		}
		audit := foldertest.AdminsOnly(t, e.d, "Audit "+c.Kind)
		moved := decode[DashboardVersionJSON](t, e.do("Ada", http.MethodPatch, "/"+dash.ID, fmt.Sprintf(`{"folder_id":%q}`, audit)), http.StatusOK)
		if msg := c.Wrong(true, bylineOf(moved.Dashboard.Creator.Actor)); msg != "" {
			t.Errorf("Ada moves the dashboard made by a %s run, and its creator reads: %s", c.Kind, msg)
		}
		if msg := c.Wrong(true, bylineOf(moved.Version.Actor)); msg != "" {
			t.Errorf("Ada moves the dashboard made by a %s run, and its version reads: %s", c.Kind, msg)
		}
	}
}
