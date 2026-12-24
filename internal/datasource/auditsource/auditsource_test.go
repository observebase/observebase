package auditsource_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/audit/trail/trailtest"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/auditsource"
	"github.com/observebase/observebase/internal/datasource/elasticsearch"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

var (
	t0 = time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	r1 = datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}
)

type seeded struct {
	ds  *elasticsearch.Datasource
	ids []string
}

func seed(t *testing.T) seeded {
	t.Helper()
	d := dbtest.New(t)
	for day := -1; day <= 1; day++ {
		d.Exec(t, `SELECT audit_events_add_partition($1::date)`, t0.AddDate(0, 0, day))
	}
	ids := trailtest.Insert(t, d,
		trailtest.Event{At: t0.Add(1 * time.Minute), Action: "dashboard.update", TargetKind: "dashboard", TargetName: "Sales", Status: 200},
		trailtest.Event{At: t0.Add(2 * time.Minute), Action: "dashboard.update", Outcome: "denied", Actor: "Bo", Status: 403},
		trailtest.Event{At: t0.Add(12 * time.Minute), Action: "folder.create", Outcome: "failed", Origin: "cli", Status: 500},
		trailtest.Event{At: t0.Add(13 * time.Minute), Action: "dashboard.update", Initiator: "agent", Origin: "mcp", Status: 200},
		trailtest.Event{At: t0.Add(40 * time.Minute), Action: "dashboard.view", Status: 200},
		trailtest.Event{At: t0.Add(-time.Hour), Action: "dashboard.view", Status: 200},
	)
	logger, _ := logtest.New()
	in, err := auditsource.Instance(trail.NewReader(d.DB, logger), logger)
	if err != nil {
		t.Fatal(err)
	}
	if in.UID != auditsource.UID || in.Name != auditsource.Name {
		t.Fatalf("instance = %+v", in)
	}
	return seeded{ds: in.Datasource.(*elasticsearch.Datasource), ids: ids}
}

func column(t *testing.T, f datasource.Frame, name string) []any {
	t.Helper()
	for _, field := range f.Fields {
		if field.Name == name {
			return field.Values
		}
	}
	t.Fatalf("no column %s in %v", name, f.Fields)
	return nil
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestTheAuditTrailAnswersLikeAnOpenSearchIndex(t *testing.T) {
	t.Parallel()
	s := seed(t)
	ctx := t.Context()
	if err := s.ds.CheckHealth(ctx); err != nil {
		t.Fatalf("health = %v", err)
	}
	if s.ds.Type() != "opensearch" {
		t.Errorf("type = %s", s.ds.Type())
	}
	roles, err := s.ds.Roles(ctx)
	if err != nil || roles.Time != auditsource.TimeField || roles.Message != auditsource.MessageField || roles.Level != auditsource.LevelField || roles.TraceID != "trace_id" {
		t.Errorf("roles = %+v %v", roles, err)
	}
	m, err := s.ds.Mapping(ctx)
	if err != nil || m.Window != 10000 || m.Fields["status"].Kind != elasticsearch.KindNumber || m.Fields["client_ip"].Kind != elasticsearch.KindIP || m.Fields["action"].Kind != elasticsearch.KindKeyword || m.Fields["target"].Aggregatable {
		t.Errorf("mapping = %+v %v", m, err)
	}
	cat, err := s.ds.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverTables})
	if err != nil || !reflect.DeepEqual(cat.Tables, []datasource.Table{{Name: auditsource.Index, Kind: "index"}}) {
		t.Errorf("tables = %+v %v", cat, err)
	}
}

func TestEventsAreReadAsLogLinesNewestFirst(t *testing.T) {
	t.Parallel()
	s := seed(t)
	frames, err := s.ds.QueryInstant(t.Context(), datasource.Query{Text: "action: dashboard.*"}, r1)
	if err != nil {
		t.Fatal(err)
	}
	f := frames[0]
	want := []any{
		`dashboard.view success by Ada via web`,
		`dashboard.update success by Ada via mcp`,
		`dashboard.update denied by Bo via web`,
		`dashboard.update success by Ada via web on dashboard "Sales"`,
	}
	if got := column(t, f, "Body"); !reflect.DeepEqual(got, want) {
		t.Errorf("bodies = %v", got)
	}
	if got := column(t, f, "level"); !reflect.DeepEqual(got, []any{"success", "success", "denied", "success"}) {
		t.Errorf("levels = %v", got)
	}
	if got := column(t, f, "Time")[3]; got != t0.Add(time.Minute) {
		t.Errorf("time = %v", got)
	}
	if got := column(t, f, "ID")[3]; got != s.ids[0] {
		t.Errorf("id = %v", got)
	}
	if f.Meta == nil || f.Meta.RowsTotal != 4 || f.Meta.Truncated {
		t.Errorf("meta = %+v", f.Meta)
	}

	frames, err = s.ds.QueryInstant(t.Context(), datasource.Query{Text: `{"query":{"term":{"outcome":"success"}},"sort":[{"occurred_at":{"order":"asc"}},"_doc"],"size":2}`}, r1)
	if err != nil || !reflect.DeepEqual(column(t, frames[0], "ID"), []any{s.ids[0], s.ids[3]}) {
		t.Errorf("ascending = %s %v", jsonOf(t, frames), err)
	}
	frames, err = s.ds.QueryInstant(t.Context(), datasource.Query{Text: `lucene:outcome:failed OR actor:Bo`}, r1)
	if err != nil || len(column(t, frames[0], "ID")) != 2 {
		t.Errorf("lucene = %s %v", jsonOf(t, frames), err)
	}
	frames, err = s.ds.QueryInstant(t.Context(), datasource.Query{Text: `{"query":{"bool":{"should":[{"query_string":{"query":"outcome:failed"}},{"query_string":{"query":""}}]}}}`}, r1)
	if err != nil || len(column(t, frames[0], "ID")) != 5 {
		t.Errorf("nested lucene = %s %v", jsonOf(t, frames), err)
	}
	frames, err = s.ds.QueryInstant(t.Context(), datasource.Query{Text: `{"sort":"occurred_at","size":0}`}, r1)
	if err != nil || len(column(t, frames[0], "ID")) != 0 || frames[0].Meta.RowsTotal != 5 {
		t.Errorf("count only = %s %v", jsonOf(t, frames), err)
	}
}

func TestPagesAndLinesReadTheTrailInOrder(t *testing.T) {
	t.Parallel()
	s := seed(t)
	frames, info, err := s.ds.QueryPage(t.Context(), datasource.PageRequest{Query: datasource.Query{Text: ""}, Range: r1, Page: 2, PageSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(column(t, frames[0], "ID"), []any{s.ids[2], s.ids[1]}) || info.Total != 5 || info.TotalRelation != datasource.TotalExact || !info.HasNext || info.Window != 10000 {
		t.Errorf("page = %v %+v", column(t, frames[0], "ID"), info)
	}
	lines, err := s.ds.Lines(t.Context(), datasource.LinesRequest{Query: datasource.Query{Text: "status >= 400"}, Range: r1, Direction: datasource.Forward, Limit: 1})
	if err != nil || !reflect.DeepEqual(column(t, lines[0], "ID"), []any{s.ids[1]}) || !lines[0].Meta.Truncated {
		t.Errorf("lines = %s %v", jsonOf(t, lines), err)
	}
	if _, _, err := s.ds.QueryPage(t.Context(), datasource.PageRequest{Range: r1, Page: 101, PageSize: 100}); err == nil || !strings.Contains(err.Error(), "pages past 10,000 results") {
		t.Errorf("past window = %v", err)
	}
}

func TestCountsPerStepFillEveryBucket(t *testing.T) {
	t.Parallel()
	s := seed(t)
	frames, err := s.ds.QueryRange(t.Context(), datasource.Query{Text: "action: dashboard.update"}, r1, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonOf(t, column(t, frames[0], "Value")); got != `[2,1,0,0,0,0,0]` || len(column(t, frames[0], "Time")) != 7 || column(t, frames[0], "Time")[0] != t0 {
		t.Errorf("counts = %s", jsonOf(t, frames))
	}
	frames, err = s.ds.QueryRange(t.Context(), datasource.Query{Text: "action: dashboard.update", TimeZone: "Asia/Kolkata"}, r1, time.Hour)
	if err != nil || jsonOf(t, column(t, frames[0], "Value")) != `[3,0]` {
		t.Errorf("zoned = %s %v", jsonOf(t, frames), err)
	}
}

func TestAggregationsAreFoldedFromTheTrail(t *testing.T) {
	t.Parallel()
	s := seed(t)
	frames, err := s.ds.QueryInstant(t.Context(), datasource.Query{Text: `{"aggs":{"by":{"terms":{"field":"action","size":2},"aggs":{"worst":{"max":{"field":"status"}},"took":{"percentiles":{"field":"duration_ms","percents":[50,99.5]}},"n":{"value_count":{"field":"id"}}}}}}`}, r1)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]any{}
	for _, field := range frames[0].Fields {
		got[field.Name] = field.Values
	}
	if jsonOf(t, got["action"]) != `["dashboard.update","dashboard.view"]` || jsonOf(t, got["count"]) != `[3,1]` || jsonOf(t, got["worst"]) != `[403,200]` || jsonOf(t, got["n"]) != `[3,1]` || got["took 50"] == nil || got["took 99.5"] == nil {
		t.Errorf("table = %s", jsonOf(t, frames))
	}

	frames, err = s.ds.QueryInstant(t.Context(), datasource.Query{Text: `{"aggs":{"by":{"terms":{"field":"status","order":{"_key":"desc"}},"aggs":{"origins":{"terms":{"field":"origin","order":{"_count":"asc"}}}}}}}`}, r1)
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonOf(t, frames[0].Fields); got != `[{"name":"status","type":"string","values":["500","403","200","200"]},{"name":"origin","type":"string","values":["cli","web","mcp","web"]},{"name":"count","type":"number","values":[1,1,1,2]}]` {
		t.Errorf("nested terms = %s", got)
	}

	frames, err = s.ds.QueryRange(t.Context(), datasource.Query{Text: `{"aggs":{"by":{"terms":{"field":"outcome"},"aggs":{"t":{"date_histogram":{"field":"occurred_at","fixed_interval":"30m","min_doc_count":1}}}}}}`}, r1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var series []string
	for _, f := range frames {
		series = append(series, fmt.Sprintf("%s=%s", f.Labels["outcome"], jsonOf(t, f.Fields[1].Values)))
	}
	if strings.Join(series, " ") != "denied=[1] failed=[1] success=[2,1]" {
		t.Errorf("series = %v", series)
	}

	frames, err = s.ds.QueryInstant(t.Context(), datasource.Query{Text: `{"aggs":{"lo":{"min":{"field":"status"}},"n":{"cardinality":{"field":"action"}}},"query":{"term":{"action":"nothing"}}}`}, r1)
	if err != nil || jsonOf(t, frames[0].Fields) != `[{"name":"count","type":"number","values":[0]},{"name":"lo","type":"number","values":[null]},{"name":"n","type":"number","values":[0]}]` {
		t.Errorf("metrics = %s %v", jsonOf(t, frames), err)
	}
	frames, err = s.ds.QueryRange(t.Context(), datasource.Query{Text: `{"aggs":{"t":{"date_histogram":{"field":"occurred_at","fixed_interval":"20m","extended_bounds":{"min":"` + t0.Add(-time.Hour).Format(time.RFC3339) + `","max":"` + t0.Add(59*time.Minute).Format(time.RFC3339) + `"}}}}}`}, r1, time.Minute)
	if err != nil || jsonOf(t, frames[0].Fields[1].Values) != `[0,0,0,4,0,1]` {
		t.Errorf("bounded = %s %v", jsonOf(t, frames), err)
	}
}

func TestTheVolumeMapsOutcomesToLevels(t *testing.T) {
	t.Parallel()
	s := seed(t)
	hist, err := s.ds.LogVolume(t.Context(), datasource.VolumeRequest{Query: datasource.Query{Text: ""}, Range: r1, Step: 20 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	v := hist.Volume()
	if v.Total != 5 || v.Buckets[0].Info != 2 || v.Buckets[0].Warning != 1 || v.Buckets[0].Error != 1 || v.Buckets[2].Info != 1 {
		t.Errorf("volume = %+v", v)
	}
	facets, err := s.ds.LogFacets(t.Context(), datasource.FacetRequest{Query: datasource.Query{Text: ""}, Range: r1, Fields: []string{"action", "origin"}})
	if err != nil || jsonOf(t, facets.Fields[0].Values) != `[{"value":"dashboard.update","count":3},{"value":"dashboard.view","count":1},{"value":"folder.create","count":1}]` || facets.Fields[0].Cardinality != 3 {
		t.Errorf("facets = %s %v", jsonOf(t, facets), err)
	}
	values, err := s.ds.VariableValues(t.Context(), datasource.Query{Text: "label_values(outcome: success, origin)"}, r1)
	if err != nil || !reflect.DeepEqual(values, []string{"mcp", "web"}) {
		t.Errorf("values = %v %v", values, err)
	}
	if _, err := s.ds.LogPatterns(t.Context(), datasource.PatternRequest{Range: r1, Step: time.Minute}); !errors.Is(err, datasource.ErrNotFound) {
		t.Errorf("patterns = %v", err)
	}
}

func TestLintChecksQueriesWithoutReadingTheTrail(t *testing.T) {
	t.Parallel()
	s := seed(t)
	for query, want := range map[string]int{
		"lucene: outcome:success":                  0,
		"lucene: nofield:x":                        1,
		`{"query":{"term":{"outcome":"success"}}}`: 0,
		`{"query":{"term":{"nofield":"x"}}}`:       1,
		"outcome: success":                         0,
	} {
		diags, err := s.ds.Lint(t.Context(), query)
		if err != nil || len(diags) != want {
			t.Errorf("%s = %+v %v", query, diags, err)
		}
	}
}

func TestQueriesTheEmulatorCannotAnswerAreRefused(t *testing.T) {
	t.Parallel()
	s := seed(t)
	for query, want := range map[string]string{
		`{"_source":["action"]}`:                               `invalid query: the audit datasource does not support "_source" in a search body; it reads query, size, from, sort, track_total_hits, timeout, aggs, aggregations`,
		`{"sort":[{"action":"asc"}]}`:                          `invalid query: the audit datasource sorts only by occurred_at, not "action"`,
		`{"sort":[{"a":"asc","b":"asc"}]}`:                     `invalid query: a sort entry is a field name or an object with one field`,
		`{"sort":[5]}`:                                         `invalid query: a sort entry is a field name or an object with one field`,
		`{"query":{"term":{"nofield":"x"}}}`:                   ``,
		`{"aggs":{"x":{"terms":{"field":"action","size":0}}}}`: `invalid query: terms size must be a whole number of 1 or more`,
		`{"aggs":{"t":{"date_histogram":{"field":"occurred_at","fixed_interval":"1s","extended_bounds":{"min":0,"max":"2026-12-01T12:00:00Z"}}}}}`:                                                               ``,
		`{"aggs":{"t":{"date_histogram":{"field":"occurred_at","fixed_interval":"1m","extended_bounds":{"min":true,"max":1}}}}}`:                                                                                 `invalid query: extended_bounds min and max must be epoch milliseconds or RFC 3339 times`,
		`{"aggs":{"t":{"date_histogram":{"field":"occurred_at","fixed_interval":"1s","extended_bounds":{"min":"` + t0.Add(-24*time.Hour).Format(time.RFC3339) + `","max":"` + t0.Format(time.RFC3339) + `"}}}}}`: `query limit exceeded: more than 11000 buckets between the date_histogram bounds`,
		`{"aggs":{"t":{"date_histogram":{"field":"occurred_at","fixed_interval":"1m"}},"u":{"date_histogram":{"field":"occurred_at","fixed_interval":"1m"}}}}`:                                                   ``,
	} {
		_, err := s.ds.QueryInstant(t.Context(), datasource.Query{Text: query}, r1)
		if err == nil || (want != "" && err.Error() != want) {
			t.Errorf("%s = %v", query, err)
		}
	}
	many := map[string]any{}
	for i := range 21 {
		many[fmt.Sprintf("m%d", i)] = map[string]any{"max": map[string]any{"field": "status"}}
	}
	raw, _ := json.Marshal(map[string]any{"aggs": many})
	if _, err := s.ds.QueryInstant(t.Context(), datasource.Query{Text: string(raw)}, r1); err == nil || !strings.Contains(err.Error(), "at most 20 aggregations") {
		t.Errorf("many = %v", err)
	}
}

type failingStore struct{ err error }

func (f failingStore) Rows(context.Context, filter.Query, filter.Window, filter.Page) ([]trail.Event, error) {
	return nil, f.err
}

func (f failingStore) Count(context.Context, filter.Query, filter.Window, int) (int64, error) {
	return 0, f.err
}

func (f failingStore) ReadAggregation(context.Context, trail.Prepared) (trail.Aggregation, error) {
	return trail.Aggregation{}, f.err
}

func TestAStoreFailureIsMappedWithoutItsText(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err    error
		want   error
		text   string
		logged bool
	}{
		"timeout": {trail.ErrTimeout, datasource.ErrTimeout, "", false},
		"refused": {&trail.QueryRefused{Msg: "too wide"}, datasource.ErrInvalidQuery, "invalid query: too wide", false},
		"broken":  {errors.New("pq: password XQZ for 10.0.0.9 rejected"), datasource.ErrUnavailable, "datasource unavailable: the audit trail could not be read", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			logger, logs := logtest.New()
			in, err := auditsource.Instance(failingStore{err: tc.err}, logger)
			if err != nil {
				t.Fatal(err)
			}
			ds := in.Datasource.(*elasticsearch.Datasource)
			_, err = ds.QueryInstant(t.Context(), datasource.Query{Text: ""}, r1)
			if !errors.Is(err, tc.want) || (tc.text != "" && err.Error() != tc.text) || strings.Contains(err.Error(), "XQZ") {
				t.Errorf("err = %v", err)
			}
			if tc.logged {
				record := logs.Find(t, "audit datasource read failed")
				logs.AssertSafeFailure(t, record, "audit_datasource_read_failed", "XQZ", "10.0.0.9")
			} else if strings.Contains(logs.String(), "audit datasource read failed") {
				t.Errorf("logged = %s", logs.String())
			}
			_, err = ds.QueryInstant(t.Context(), datasource.Query{Text: `{"aggs":{"m":{"max":{"field":"status"}}},"size":0}`}, r1)
			if !errors.Is(err, tc.want) {
				t.Errorf("agg err = %v", err)
			}
		})
	}
}

func TestACancelledReadIsNotAnswered(t *testing.T) {
	t.Parallel()
	s := seed(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.ds.QueryInstant(ctx, datasource.Query{Text: ""}, r1); err == nil {
		t.Error("a cancelled read answered")
	}
}

func TestALineNamesTheActorAgentAndTarget(t *testing.T) {
	t.Parallel()
	str := func(s string) *string { return &s }
	for want, e := range map[string]trail.Event{
		`query.run failed (timeout) by Ada with agent "helper" via mcp on datasource "prom"`: {Action: "query.run", Outcome: "failed", Reason: str("timeout"), ActorName: str("Ada"), AgentName: str("helper"), Initiator: "agent", Origin: "mcp", TargetKind: str("datasource"), TargetID: str("prom")},
		`login.start success by anonymous via web on session`:                                {Action: "login.start", Outcome: "success", ActorKind: "anonymous", ActorName: str(""), AgentName: str("x"), Initiator: "user", Origin: "web", TargetKind: str("session")},
	} {
		if got := auditsource.Line(e); got != want {
			t.Errorf("line = %q, want %q", got, want)
		}
	}
}
