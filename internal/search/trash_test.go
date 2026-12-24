package search

import (
	"net/url"
	"testing"

	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/links"
)

func TestNothingInTheTrashIsFoundListedOrResolved(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := New(e.d.DB, folders.NewAccess(e.d.DB), links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false))
	ed := e.users["Ed"]
	general := e.scalar(`SELECT id::text FROM folders WHERE general`)
	dash := e.dashboard("Checkout Latency", "")
	e.indexed(dash, 1, nodeTerms(40))
	obs := e.scalar(`INSERT INTO observations (workspace_id, folder_id, title, summary, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'Checkout node outage', 'checkout failed', 'user', gen_random_uuid(), 'Ed') RETURNING id::text`, general)
	e.indexed(obs, 0, nodeTerms(0))
	e.d.Exec(t, `UPDATE dashboards SET deleted_at = now(), deleted_by_kind = 'user', deleted_by_id = gen_random_uuid(), deleted_by_name = 'Ed' WHERE id = $1`, dash)
	e.d.Exec(t, `UPDATE observations SET deleted_at = now(), deleted_by_kind = 'user', deleted_by_id = gen_random_uuid(), deleted_by_name = 'Ed' WHERE id = $1`, obs)

	if code, body, raw := e.search("Ed", "q=checkout"); code != 200 || len(body.Results) != 0 {
		t.Errorf("search finds %s", raw)
	}
	got, err := svc.Existing(t.Context(), ed, ExistingRequest{AskInput: AskInput{Text: "checkout node exporter dashboard", DatasourceTypes: []string{"prometheus"}}})
	if err != nil || len(got.Matches) != 0 {
		t.Errorf("find_existing = %+v %v", got.Matches, err)
	}
	resolved, err := svc.Resolve(t.Context(), ed, []Ref{{KindDashboard, dash}, {KindObservation, obs}})
	if err != nil || len(resolved) != 0 {
		t.Errorf("resolved = %+v %v", resolved, err)
	}
}
