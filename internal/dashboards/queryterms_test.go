package dashboards

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/queryterms"
	"github.com/observebase/observebase/internal/termsindex"
)

func (e *env) termsRow(id string) string {
	return e.scalar(`SELECT coalesce((SELECT version || ':' || extractor || ':' || array_to_string(metrics, ',') || ':' || array_to_string(datasource_types, ',') FROM query_terms WHERE dashboard_id = $1), 'none')`, id)
}

func TestQueryTermsFollowEveryVersionOfADashboard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	created := decode[DashboardVersionJSON](t, e.do("Ed", "POST", "", `{"spec":`+board("Shop", `rate(node_cpu_seconds_total[5m])`)+`}`), http.StatusCreated)
	id := created.Dashboard.ID
	if got := e.termsRow(id); got != "1:1:node_cpu_seconds_total:prometheus" {
		t.Errorf("after create = %q", got)
	}

	e.do("Ed", "POST", "/"+id+"/versions", saveBody(board("Shop", `up`), 1, ""))
	if got := e.termsRow(id); got != "2:1:up:prometheus" {
		t.Errorf("after save = %q", got)
	}

	e.do("Ed", "POST", "/"+id+"/versions/1/restore", `{"parent_version":2}`)
	if got := e.termsRow(id); got != "3:1:node_cpu_seconds_total:prometheus" {
		t.Errorf("after restore = %q", got)
	}

	copied := decode[DashboardVersionJSON](t, e.do("Ed", "POST", "/"+id+"/duplicate", `{"title":"Shop copy"}`), http.StatusCreated)
	if got := e.termsRow(copied.Dashboard.ID); got != "1:1:node_cpu_seconds_total:prometheus" {
		t.Errorf("after duplicate = %q", got)
	}

	if rec := e.do("Ed", "DELETE", "/"+id, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if got := e.termsRow(id); got != "3:1:node_cpu_seconds_total:prometheus" {
		t.Errorf("in the trash = %q, want the row kept", got)
	}
	if err := e.svc.Purge(e.ctx(ed), ed, uid(t, id)); err != nil {
		t.Fatal(err)
	}
	if got := e.termsRow(id); got != "none" {
		t.Errorf("after the purge = %q", got)
	}
}

func TestAnOlderWriteNeverReplacesNewerQueryTerms(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	id, _ := e.create(ed, e.general, board("Shop", `up`))
	e.do("Ed", "POST", "/"+id.String()+"/versions", saveBody(board("Shop", `node_load1`), 1, ""))
	write := func(version int, metric string) {
		t.Helper()
		if err := termsindex.Write(t.Context(), e.d.Queries(), termsindex.Subject{Dashboard: id}, version, queryterms.Terms{Metrics: []string{metric}}); err != nil {
			t.Fatal(err)
		}
	}

	write(1, "stale")
	if got := e.termsRow(id.String()); got != "2:1:node_load1:prometheus" {
		t.Errorf("after an older version = %q", got)
	}

	write(2, "same_version")
	if got := e.termsRow(id.String()); got != "2:1:node_load1:prometheus" {
		t.Errorf("after the same version and extractor = %q", got)
	}

	e.scalar(`WITH u AS (UPDATE query_terms SET extractor = 0 WHERE dashboard_id = $1 RETURNING 1) SELECT count(*)::text FROM u`, id)
	write(2, "upgraded")
	if got := e.termsRow(id.String()); got != "2:1:upgraded:" {
		t.Errorf("after an extractor upgrade = %q", got)
	}

	write(3, "newer")
	if got := e.termsRow(id.String()); got != "3:1:newer:" {
		t.Errorf("after a newer version = %q", got)
	}
}

func TestTheBackfillIndexesWhatHasNoTermsOrAnOlderExtractor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	fresh, _ := e.create(ed, e.general, board("Fresh", `up`))
	old, _ := e.create(ed, e.general, board("Old", `node_load1`))
	stale, _ := e.create(ed, e.general, board("Stale", `node_load5`))
	broken, _ := e.create(ed, e.general, board("Broken", `up`))
	e.scalar(`WITH d AS (DELETE FROM query_terms WHERE dashboard_id = $1 RETURNING 1) SELECT count(*)::text FROM d`, old)
	e.scalar(`WITH u AS (UPDATE query_terms SET extractor = 0, metrics = '{}' WHERE dashboard_id = $1 RETURNING 1) SELECT count(*)::text FROM u`, stale)
	e.scalar(`WITH u AS (UPDATE dashboard_versions SET spec = '{"panels":5}' WHERE dashboard_id = $1 RETURNING 1) SELECT count(*)::text FROM u`, broken)
	e.scalar(`WITH d AS (DELETE FROM query_terms WHERE dashboard_id = $1 RETURNING 1) SELECT count(*)::text FROM d`, broken)

	if err := e.svc.BackfillTerms(t.Context()); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[pgtype.UUID]string{
		fresh:  "1:1:up:prometheus",
		old:    "1:1:node_load1:prometheus",
		stale:  "1:1:node_load5:prometheus",
		broken: "1:1::",
	} {
		if got := e.termsRow(id.String()); got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}
	if got := e.scalar(`SELECT unparsed::text FROM query_terms WHERE dashboard_id = $1`, broken); got != "1" {
		t.Errorf("a stored spec that does not decode counts as unparsed, got %s", got)
	}
}
