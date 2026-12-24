package filter

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

var window = Window{From: day(1, 0), To: day(2, 0)}

func mustParse(t *testing.T, text string) Query {
	t.Helper()
	q, err := Parse(text)
	if err != nil {
		t.Fatalf("Parse(%q): %v", text, err)
	}
	return q
}

func TestRowsPagesNewestFirstOrAfterACursor(t *testing.T) {
	t.Parallel()
	columns := strings.Join(eventColumns, ", ")
	denied := mustParse(t, `outcome:denied`)
	got, err := denied.Rows(window, Page{})
	want := Compiled{
		SQL:     "SELECT " + columns + " FROM audit_events WHERE occurred_at >= $1 AND occurred_at < $2 AND scope = 'workspace' AND COALESCE((outcome = $3), false) ORDER BY occurred_at DESC, id DESC LIMIT $4",
		Args:    []any{day(1, 0), day(2, 0), "denied", 101},
		Columns: eventColumns,
		Limit:   DefaultRows,
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Rows = %+v, %v", got, err)
	}
	after := &Cursor{OccurredAt: time.Date(2026, 11, 1, 3, 0, 0, 0, time.FixedZone("x", 3600)), ID: "6F1B9C3E-0000-4000-8000-000000000001"}
	got, err = Query{}.Rows(window, Page{Limit: 20, Offset: 40, Ascending: true, After: after})
	want = Compiled{
		SQL:  "SELECT " + columns + " FROM audit_events WHERE occurred_at >= $1 AND occurred_at < $2 AND scope = 'workspace' AND (occurred_at, id) > ($3, $4::uuid) ORDER BY occurred_at ASC, id ASC LIMIT $5 OFFSET $6",
		Args: []any{day(1, 0), day(2, 0), day(1, 2), "6f1b9c3e-0000-4000-8000-000000000001", 21, 40}, Columns: eventColumns, Limit: 20,
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Rows after = %+v, %v", got, err)
	}

	sizes := []struct {
		body       string
		asked      int
		limit, got int
	}{
		{`{"size":5}`, 0, 5, 6},
		{`{"size":5}`, 7, 7, 8},
		{`{"size":0}`, 0, 0, 0},
		{`{}`, MaxRows, MaxRows, MaxRows + 1},
	}
	for _, s := range sizes {
		c, err := mustParse(t, s.body).Rows(window, Page{Limit: s.asked})
		if err != nil || c.Limit != s.limit || c.Args[len(c.Args)-1] != s.got {
			t.Errorf("Rows(%s, limit %d) = limit %d fetch %v, %v", s.body, s.asked, c.Limit, c.Args[len(c.Args)-1], err)
		}
	}

	refusals := []struct {
		q    Query
		w    Window
		p    Page
		want string
	}{
		{Query{}, window, Page{Limit: -1}, "the limit cannot be negative"},
		{Query{}, window, Page{Limit: MaxRows + 1}, "the limit is at most 1000"},
		{Query{}, window, Page{Offset: -1}, "the offset cannot be negative"},
		{Query{}, window, Page{After: &Cursor{OccurredAt: day(1, 1), ID: "x"}}, "the cursor needs the occurred_at time and the id of the last row"},
		{Query{}, window, Page{After: &Cursor{ID: "6f1b9c3e-0000-4000-8000-000000000001"}}, "the cursor needs the occurred_at time and the id of the last row"},
		{Query{}, Window{From: day(2, 0), To: day(2, 0)}, Page{}, ErrWindow.Error()},
		{Query{}, Window{To: day(2, 0)}, Page{}, ErrWindow.Error()},
		{Query{Clause: map[string]any{"nope": map[string]any{}}}, window, Page{}, `unsupported query clause "nope"; supported: ` + supportedClauses},
	}
	for _, r := range refusals {
		if _, err := r.q.Rows(r.w, r.p); err == nil || err.Error() != r.want {
			t.Errorf("Rows(%+v) = %v, want %q", r.p, err, r.want)
		}
	}
}

func TestCountFollowAndFacetsReadTheSameMatches(t *testing.T) {
	t.Parallel()
	q := mustParse(t, `status:500`)
	scope := "FROM audit_events WHERE occurred_at >= $1 AND occurred_at < $2 AND scope = 'workspace' AND COALESCE((status = $3), false)"
	base := []any{day(1, 0), day(2, 0), int32(500)}

	count, err := q.Count(window, 0)
	if err != nil || count.SQL != "SELECT count(*) FROM (SELECT 1 "+scope+") matched" || !reflect.DeepEqual(count.Args, base) || count.Limit != 0 {
		t.Errorf("Count = %+v, %v", count, err)
	}
	count, err = q.Count(window, 500)
	if err != nil || count.SQL != "SELECT count(*) FROM (SELECT 1 "+scope+" LIMIT $4) matched" || count.Args[3] != 500 || !reflect.DeepEqual(count.Columns, []string{"count"}) {
		t.Errorf("Count up to 500 = %+v, %v", count, err)
	}

	follow, err := q.Follow(window, Position{Xid: 18446744073709551615, Seq: 7}, 50)
	wantFollow := "SELECT " + strings.Join(eventColumns, ", ") + ", xid::text, workspace_id::text " + scope + " AND xid < log_position(pg_snapshot_xmin(pg_current_snapshot()))" +
		" AND (xid, seq) > ($4::text::xid8, $5::bigint) ORDER BY audit_events.xid, audit_events.seq LIMIT $6"
	if err != nil || follow.SQL != wantFollow || !reflect.DeepEqual(follow.Args, append(base, "18446744073709551615", int64(7), 50)) ||
		follow.Columns[len(follow.Columns)-2] != "xid::text" || follow.Columns[len(follow.Columns)-1] != "workspace_id::text" || len(follow.Columns) != len(eventColumns)+2 || follow.Limit != 50 {
		t.Errorf("Follow = %+v, %v", follow, err)
	}

	facets := []struct{ field, expr, column string }{
		{"actor", "actor_name", "actor_name"},
		{"IP", "host(client_ip)", "client_ip"},
		{"status", "status::text", "status"},
	}
	for _, f := range facets {
		c, err := q.Facets(window, f.field, 0)
		want := "SELECT " + f.expr + " AS value, count(*) AS n " + scope + " AND " + f.column + " IS NOT NULL GROUP BY 1 ORDER BY n DESC, value ASC LIMIT $4"
		if err != nil || c.SQL != want || c.Args[3] != DefaultFacets || c.Limit != DefaultFacets || !reflect.DeepEqual(c.Columns, []string{"value", "n"}) {
			t.Errorf("Facets(%s) = %+v, %v", f.field, c, err)
		}
	}

	refusals := []struct {
		run  func() error
		want string
	}{
		{func() error { _, err := q.Count(window, -1); return err }, "the count limit cannot be negative"},
		{func() error { _, err := q.Count(Window{}, 0); return err }, ErrWindow.Error()},
		{func() error { _, err := q.Follow(window, Position{}, 0); return err }, "a follow reads 1 to 1000 rows at a time"},
		{func() error { _, err := q.Follow(window, Position{}, MaxRows+1); return err }, "a follow reads 1 to 1000 rows at a time"},
		{func() error { _, err := q.Follow(Window{}, Position{}, 1); return err }, ErrWindow.Error()},
		{func() error { _, err := q.Facets(window, "target", 0); return err }, `cannot count "target": it is not a field with values to count`},
		{func() error { _, err := q.Facets(window, "actor_email", 0); return err }, `cannot count "actor_email": it is not a field with values to count`},
		{func() error { _, err := q.Facets(window, "stauts", 0); return err }, `cannot count "stauts": unknown field "stauts"; did you mean "status"?`},
		{func() error { _, err := q.Facets(window, "status", MaxFacets+1); return err }, "the limit is at most 100"},
		{func() error { _, err := q.Facets(Window{}, "status", 0); return err }, ErrWindow.Error()},
	}
	for _, r := range refusals {
		if err := r.run(); err == nil || err.Error() != r.want {
			t.Errorf("got %v, want %q", err, r.want)
		}
	}
}

func TestHistogramBucketsMatchesByStep(t *testing.T) {
	t.Parallel()
	if _, err := (Query{}).Histogram(window, time.Microsecond); !errors.Is(err, ErrStep) {
		t.Errorf("a sub-millisecond step = %v", err)
	}
	got, err := mustParse(t, `outcome:failed`).Histogram(window, time.Hour)
	want := Aggregation{
		SQL: "WITH matched AS (SELECT date_bin(make_interval(secs => $4::double precision), occurred_at, $5::timestamptz) AS k1 FROM audit_events WHERE occurred_at >= $1 AND occurred_at < $2 AND scope = 'workspace' AND COALESCE((outcome = $3), false)) " +
			"SELECT matched.k1, count(*)::double precision AS doc_count FROM matched GROUP BY 1 ORDER BY 1 LIMIT $6",
		Args:     []any{day(1, 0), day(2, 0), "failed", 3600.0, time.Unix(0, 0).UTC(), MaxAggRows + 1},
		Levels:   []Level{{Name: "count", Type: "date_histogram", Field: occurredField}},
		RowLimit: MaxAggRows + 1,
	}
	if err != nil || !reflect.DeepEqual(got, want) || !got.HasTimeBucket() {
		t.Errorf("Histogram = %+v, %v", got, err)
	}
	if _, err := (Query{}).Histogram(Window{}, time.Hour); !errors.Is(err, ErrWindow) {
		t.Errorf("an empty window = %v", err)
	}
}

func TestTheInstallTrailReadsOnlyTheInstallRows(t *testing.T) {
	t.Parallel()
	q := mustParse(t, `outcome:denied`)
	q.Trail = InstallTrail
	rows, rowsErr := q.Rows(window, Page{})
	count, countErr := q.Count(window, 0)
	facets, facetsErr := q.Facets(window, "action", 0)
	hist, histErr := q.Histogram(window, time.Hour)
	for name, c := range map[string]struct {
		sql string
		err error
	}{"Rows": {rows.SQL, rowsErr}, "Count": {count.SQL, countErr}, "Facets": {facets.SQL, facetsErr}, "Histogram": {hist.SQL, histErr}} {
		if c.err != nil || !strings.Contains(c.sql, " FROM audit_events WHERE occurred_at >= $1 AND occurred_at < $2 AND scope = 'install' AND ") || strings.Contains(c.sql, "'workspace'") {
			t.Errorf("%s = %q, %v; want a read of the install rows of audit_events only", name, c.sql, c.err)
		}
	}
}
