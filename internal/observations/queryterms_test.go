package observations_test

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/observations"
)

func (w *world) termsOf(t *testing.T, observation string) string {
	t.Helper()
	return w.text(t, `SELECT coalesce((SELECT array_to_string(metrics, ',') || '|' || data_panels FROM query_terms WHERE observation_id = $1), 'none')`, observation)
}

func uptimePanel(query string) string {
	return `{"type":"timeseries","title":"Q","datasource":"prom","queries":[{"query":"` + query + `"}]}`
}

func TestAnObservationsQueryTermsFollowItsLivePanelBlocks(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)

	bare := w.create(t, ed, w.general, "Notes", textBlock("only words"))
	if got := w.termsOf(t, bare.ID); got != "|0" {
		t.Errorf("a new observation with no panel = %q", got)
	}

	o := w.create(t, ed, w.general, "Load", panelBlock(uptimePanel("node_load1")))
	if got := w.termsOf(t, o.ID); got != "node_load1|1" {
		t.Errorf("created with a panel = %q", got)
	}

	added := w.addBlock(t, "ed", o.ID, `{"kind":"panel","body":{"panel":`+uptimePanel("node_load5")+`}}`)
	if got := w.termsOf(t, o.ID); got != "node_load1,node_load5|2" {
		t.Errorf("after a panel block = %q", got)
	}

	w.addBlock(t, "ed", o.ID, `{"kind":"text","body":{"markdown":"words"}}`)
	if got := w.termsOf(t, o.ID); got != "node_load1,node_load5|2" {
		t.Errorf("a text block changes nothing, got %q", got)
	}

	requested := w.addBlock(t, "co", o.ID, `{"kind":"panel","body":{"panel":`+uptimePanel("node_load15")+`}}`)
	if got := w.termsOf(t, o.ID); got != "node_load1,node_load5|2" {
		t.Errorf("a requested panel is not indexed, got %q", got)
	}
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+requested.ID+"/keep", `{"version":1}`), http.StatusOK)
	if got := w.termsOf(t, o.ID); got != "node_load1,node_load15,node_load5|3" {
		t.Errorf("after keeping the requested panel = %q", got)
	}

	rec := w.api.do(t, "ed", http.MethodPatch, "/api/v1/blocks/"+added.ID, `{"version":1,"body":{"panel":`+uptimePanel("node_memory_MemFree_bytes")+`}}`)
	wantStatus(t, rec, http.StatusOK)
	if got := w.termsOf(t, o.ID); got != "node_load1,node_load15,node_memory_MemFree_bytes|3" {
		t.Errorf("after editing a panel = %q", got)
	}

	if err := w.svc.RemoveBlock(ctxAs(t, ed), ed, id(t, added.ID), 2, pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	if got := w.termsOf(t, o.ID); got != "node_load1,node_load15|2" {
		t.Errorf("after removing a panel = %q", got)
	}

	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/observations/"+o.ID, ""), http.StatusNoContent)
	if got := w.termsOf(t, o.ID); got != "node_load1,node_load15|2" {
		t.Errorf("in the trash = %q, want the row kept", got)
	}
	if err := w.svc.Purge(ctxAs(t, ed), ed, id(t, o.ID)); err != nil {
		t.Fatal(err)
	}
	if got := w.termsOf(t, o.ID); got != "none" {
		t.Errorf("after the purge = %q", got)
	}
}

func TestTheBackfillIndexesObservationsWithNoRowOrAnOlderExtractor(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	missing := w.create(t, ed, w.general, "Missing", panelBlock(uptimePanel("node_load1")))
	stale := w.create(t, ed, w.general, "Stale", panelBlock(uptimePanel("node_load5")))
	current := w.create(t, ed, w.general, "Current", panelBlock(uptimePanel("up")))
	w.db.Exec(t, `DELETE FROM query_terms WHERE observation_id = $1`, missing.ID)
	w.db.Exec(t, `UPDATE query_terms SET extractor = 0, metrics = '{}' WHERE observation_id = $1`, stale.ID)
	w.db.Exec(t, `UPDATE query_terms SET metrics = '{kept}' WHERE observation_id = $1`, current.ID)

	if err := w.svc.BackfillTerms(t.Context()); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		missing.ID: "node_load1|1",
		stale.ID:   "node_load5|1",
		current.ID: "kept|1",
	} {
		if got := w.termsOf(t, id); got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}
}

func TestAnObservationsQueryTermsIncludeAnAnswerHeldInARunBlock(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Held", panelBlock(uptimePanel("node_load1")))
	run := w.run(t, ed, nil, "why")
	if _, err := w.open(t, observations.RunOpen{Run: w.request(t, run), By: ed, ObservationID: id(t, o.ID), Strict: true}); err != nil {
		t.Fatal(err)
	}
	own := w.uuid(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name, run_id)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'text', 'live', 2, 'full', '{"markdown":"the run wrote this"}', 'user', $2, 'ed', $3) RETURNING id`, o.ID, ed.ID, run)
	w.db.Exec(t, `INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, evidence, time_from, time_to, created_by_kind, created_by_id, created_by_name, observation_id)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $1, 'f', 'm', jsonb_build_array($4::jsonb), now() - interval '1 hour', now(), 'user', $2, 'ed', $3)`, run, ed.ID, o.ID, uptimePanel("node_load5"))
	if err := w.svc.RemoveBlock(ctxAs(t, ed), ed, own, 1, pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	if got := w.termsOf(t, o.ID); got != "node_load1,node_load5|2" {
		t.Errorf("once the run's own text is removed = %q", got)
	}
	w.db.Exec(t, `UPDATE observation_blocks SET body = jsonb_set(body, '{cites}', '["x"]') WHERE observation_id = $1 AND kind = 'run'`, o.ID)
	w.db.Exec(t, `UPDATE query_terms SET extractor = 0 WHERE observation_id = $1`, o.ID)
	if err := w.svc.BackfillTerms(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := w.termsOf(t, o.ID); got != "node_load1|1" {
		t.Errorf("with the run block citing blocks = %q", got)
	}
}
