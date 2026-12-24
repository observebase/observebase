package imports

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func bylineOf(a actor.JSON) dbtest.Byline {
	b := dbtest.Byline{Label: a.Label, HasAgent: a.Agent != nil, HasRunID: a.RunID != nil}
	if a.Agent != nil {
		b.Kind, b.Name = a.Agent.Kind, a.Agent.Name
	}
	return b
}

func TestAnImportNamesTheAgentOfTheRunThatMadeItToWhoMaySeeIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t, source{uid: "prom-a"})
	eddie := e.user("ed", auth.RoleEditor)
	nina := e.user("nina", auth.RoleEditor)
	admin := e.user("ada", auth.RoleAdmin)

	for i, c := range dbtest.AgentCases {
		agent := e.d.AgentOfKind(t, eddie.ID, c)
		run := e.d.RunOfAgent(t, eddie.ID, agent)
		uid := fmt.Sprintf("g%d", i)
		imported, err := e.svc.ImportFrom(e.ctx(eddie), eddie, func() (Request, error) {
			return Request{JSON: []byte(grafanaJSON(uid, "Checkout", "prom")), RequestID: run}, nil
		})
		if err != nil {
			t.Fatalf("%s: %v", c.Kind, err)
		}
		if c.Origin == "" {
			saved := dashboards.NewDashboardVersionJSON(imported.Dashboard, imported.Version)
			for what, got := range map[string]actor.JSON{"record": imported.Record.Actor.JSON(), "creator": saved.Dashboard.Creator.Actor, "version": saved.Version.Actor} {
				if msg := c.Wrong(true, bylineOf(got)); msg != "" {
					t.Errorf("a fresh import, %s run, %s: %s", c.Kind, what, msg)
				}
			}
		} else {
			e.d.Exec(t, `UPDATE dashboard_versions SET origin = $2, origin_client = $3 WHERE dashboard_id = $1`, uuid(t, imported.Dashboard.ID), c.Origin, c.Client)
		}
		for _, reader := range []struct {
			who  auth.Principal
			sees bool
		}{{eddie, true}, {admin, true}, {nina, false}} {
			read, err := e.svc.ReadForDashboard(e.ctx(reader.who), reader.who, uuid(t, imported.Dashboard.ID))
			if err != nil {
				t.Fatalf("%s: %v", c.Kind, err)
			}
			if msg := c.Wrong(reader.sees, bylineOf(read.Actor.JSON())); msg != "" {
				t.Errorf("%s reads the import of a %s run: %s", reader.who.Name, c.Kind, msg)
			}
		}
		served := e.do(eddie, http.MethodGet, "/api/v1/dashboards/"+imported.Dashboard.ID+"/import", nil)
		if served.code != http.StatusOK || path(served.body, "actor", "agent", "kind") != c.Kind {
			t.Errorf("the import route, %s run: %d %s", c.Kind, served.code, served.raw)
		}
		if c.Origin != "" {
			e.d.Exec(t, `UPDATE dashboards SET created_origin = $2, created_origin_client = $3 WHERE id = $1`, uuid(t, imported.Dashboard.ID), c.Origin, c.Client)
		}
		updated := e.do(eddie, http.MethodPost, "/api/v1/imports", map[string]any{"json": grafanaJSON(uid, "Checkout again", "prom"), "update_dashboard": imported.Dashboard.ID})
		if updated.code != http.StatusOK {
			t.Fatalf("the import route updating a dashboard made by a %s run: %d %s", c.Kind, updated.code, updated.raw)
		}
		wanted := c.Wrong(true, dbtest.Byline{Kind: str(path(updated.body, "dashboard", "creator", "actor", "agent", "kind")), Name: str(path(updated.body, "dashboard", "creator", "actor", "agent", "name")), Label: str(path(updated.body, "dashboard", "creator", "actor", "label")), HasAgent: path(updated.body, "dashboard", "creator", "actor", "agent") != nil, HasRunID: path(updated.body, "dashboard", "creator", "actor", "run_id") != nil})
		if wanted != "" {
			t.Errorf("the importer updates the import of a %s run, and the creator reads: %s", c.Kind, wanted)
		}
	}
}

func str(v any) string {
	s, _ := v.(string)
	return s
}
