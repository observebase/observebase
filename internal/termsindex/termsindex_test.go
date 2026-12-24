package termsindex_test

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/queryterms"
	"github.com/observebase/observebase/internal/termsindex"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

func TestWriteKeepsTheLatestDashboardVersionAndTheLatestObservationWrite(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `WITH u AS (INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ('00000000-0000-0000-0000-0000000000a1', 't', 's', 's@example.com', 'S') RETURNING id) INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, 'editor' FROM u`)
	d.Exec(t, `INSERT INTO dashboards (workspace_id, id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
		VALUES ('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-0000000000d1', 'D', 1, 'user', '00000000-0000-0000-0000-0000000000a1', 'S', 'direct')`)
	d.Exec(t, `INSERT INTO observations (workspace_id, id, folder_id, title, created_by_kind, created_by_id, created_by_name)
		VALUES ('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-0000000000e1', general_folder_id(), 'O', 'user', '00000000-0000-0000-0000-0000000000a1', 'S')`)
	dashboard := pgtype.UUID{Bytes: [16]byte{15: 0xd1}, Valid: true}
	observation := pgtype.UUID{Bytes: [16]byte{15: 0xe1}, Valid: true}
	ctx := t.Context()

	for _, s := range []termsindex.Subject{{Dashboard: dashboard}, {Observation: observation}} {
		if err := termsindex.Write(ctx, d.Queries(), s, 2, queryterms.Terms{Metrics: []string{"up"}, DataPanels: 1}); err != nil {
			t.Fatal(err)
		}
		if err := termsindex.Write(ctx, d.Queries(), s, 1, queryterms.Terms{Metrics: []string{"stale"}}); err != nil {
			t.Fatal(err)
		}
	}

	rows, err := d.SQLDB(t).QueryContext(ctx, `SELECT subject_kind, version, array_to_string(metrics, ','), data_panels FROM query_terms ORDER BY subject_kind`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var kind, metrics string
		var version, panels int
		if err := rows.Scan(&kind, &version, &metrics, &panels); err != nil {
			t.Fatal(err)
		}
		got = append(got, kind+" "+metrics)
		if want := map[string][2]int{"dashboard": {2, 1}, "observation": {1, 0}}[kind]; version != want[0] || panels != want[1] {
			t.Errorf("%s: version %d, panels %d", kind, version, panels)
		}
	}
	if want := []string{"dashboard up", "observation stale"}; len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("rows = %v, want %v", got, want)
	}
}
