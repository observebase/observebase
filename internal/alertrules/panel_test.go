package alertrules

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/loki"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/queryproxy"
)

const lokiDashboard = `{
  "specVersion": "0", "title": "Logs", "time": {"from": "now-1h", "to": "now"},
  "panels": [
    {"id": "errors", "type": "timeseries", "title": "Errors", "gridPos": {"x": 0, "y": 0, "w": 12, "h": 8}, "datasource": "loki",
     "queries": [{"query": "sum by (service) (count_over_time({env=\"prod\"} |= \"error\" [$__interval]))"}]},
    {"id": "lines", "type": "logs", "title": "Lines", "gridPos": {"x": 0, "y": 8, "w": 12, "h": 8}, "datasource": "loki",
     "queries": [{"query": "{env=\"prod\"}"}]},
    {"id": "secret", "type": "timeseries", "title": "Secret", "gridPos": {"x": 0, "y": 16, "w": 12, "h": 8}, "datasource": "admins",
     "queries": [{"query": "sum(count_over_time({env=\"prod\"}[$__interval]))"}]}
  ]
}`

type panelEnv struct {
	*env
	value     atomic.Int64
	dashboard string
}

func runnerOver(t *testing.T, source datasource.Datasource, secret datasource.Audience) *queryproxy.Runner {
	t.Helper()
	registry, err := datasource.NewRegistry(slog.New(slog.DiscardHandler),
		datasource.Instance{UID: "loki", Name: "Loki", Datasource: source},
		datasource.Instance{UID: "admins", Name: "Admins", Datasource: source, Audience: secret})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	return queryproxy.NewRunner(registry, nil)
}

func newPanelEnv(t *testing.T) *panelEnv {
	t.Helper()
	e := &panelEnv{env: newEnv(t)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if e.value.Load() < 0 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		at := e.reads.now.Unix()
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"service":"checkout"},"values":[[%d,"1"],[%d,"%d"]]}]}}`, at-180, at-120, e.value.Load())
	}))
	t.Cleanup(server.Close)
	source, err := loki.New(loki.Options{URL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	access := folders.NewAccess(e.d.DB)
	saver := dashboards.New(e.d.DB, runnerOver(t, source, datasource.AudienceEveryone), access, slog.New(slog.DiscardHandler))
	runner := runnerOver(t, source, datasource.AudienceAdmins)
	e.rules = New(Deps{DB: e.d.DB, Alerts: alerts.New(e.d.DB, access), Signals: e.reads, Panels: Panels{Dashboards: saver, Folders: access, Runner: runner}, Logger: slog.New(slog.DiscardHandler), Now: func() time.Time { return e.reads.now }})
	ctx := datasource.WithAccess(auth.WithPrincipal(t.Context(), e.as), datasource.Access{By: auth.Principal{Role: auth.RoleAdmin}})
	made, _, err := saver.Create(ctx, e.as, pgtype.UUID{}, []byte(lokiDashboard), "")
	if err != nil {
		t.Fatal(err)
	}
	e.dashboard = made.ID
	return e
}

func (e *panelEnv) onPanel(panel string) func(*Input) {
	return func(in *Input) {
		in.Kind, in.Source = KindPanel, json.RawMessage(fmt.Sprintf(`{"dashboard_id":%q,"panel_id":%q}`, e.dashboard, panel))
	}
}

func TestALokiPanelOpensAndResolvesAnAlert(t *testing.T) {
	t.Parallel()
	e := newPanelEnv(t)
	made := e.make(e.onPanel("errors"))
	if !strings.Contains(string(made.Source), `"window_seconds": 900`) {
		t.Errorf("source = %s", made.Source)
	}
	e.value.Store(7)
	if got := e.check(0, nil); got.Status != StatusFiring {
		t.Fatalf("rule = %+v", got)
	}
	const firing = "alert_rule|Errors|Errors|checkout|critical|firing|The panel's value is 7. The rule fires when it is above 5."
	e.wantAlerts(firing)
	page, err := e.rules.alerts.List(t.Context(), alerts.Query{Limit: 1})
	if err != nil || page.Alerts[0].Annotations["dashboard_id"] != e.dashboard || page.Alerts[0].Annotations["panel_id"] != "errors" {
		t.Errorf("alert = %+v, %v", page, err)
	}
	e.value.Store(-1)
	if got := e.check(time.Minute, nil); got.Problem != ProblemReadFailed {
		t.Errorf("rule on a broken datasource = %+v", got)
	}
	e.wantAlerts(firing)
	e.value.Store(2)
	if got := e.check(time.Minute, nil); got.Status != StatusOK {
		t.Errorf("rule = %+v", got)
	}
	e.wantAlerts(strings.NewReplacer("firing", "resolved", "is 7", "is 2").Replace(firing))
}

func TestARuleStopsWithAProblemWhenNotEveryoneCanReadItsPanel(t *testing.T) {
	t.Parallel()
	for name, hide := range map[string]string{
		"deleted dashboard": `UPDATE dashboards SET deleted_at = now(), deleted_by_kind = 'user', deleted_by_id = gen_random_uuid(), deleted_by_name = 'Ada'`,
		"folder for Admins": `WITH hidden AS (INSERT INTO folders (workspace_id, title, admins_only, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', 'Hidden', true, 'user', gen_random_uuid(), 'Ada') RETURNING id) UPDATE dashboards SET folder_id = (SELECT id FROM hidden)`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newPanelEnv(t)
			e.make(e.onPanel("errors"))
			e.value.Store(7)
			e.check(0, nil)
			e.d.Exec(t, hide)
			if got := e.check(time.Minute, nil); got.Status != StatusError || got.Problem != ProblemUnreadable || len(got.Series) != 1 {
				t.Errorf("rule = %+v", got)
			}
		})
	}
}

func TestARuleTakesOnlyPanelsThatEveryoneCanRead(t *testing.T) {
	t.Parallel()
	e := newPanelEnv(t)
	id := e.dashboard
	for source, want := range map[string]string{
		`{"dashboard_id":"nope","panel_id":"errors"}`:                                 "needs a dashboard_id",
		`{"dashboard_id":"` + id + `"}`:                                               "needs a dashboard_id",
		`{"dashboard_id":"` + id + `","panel_id":"errors","window_seconds":60}`:       "window_seconds",
		`{"dashboard_id":"` + id + `","panel_id":"errors","query":"up"}`:              "does not fit",
		`{"dashboard_id":"` + id + `","panel_id":"gone"}`:                             errPanelGone.Error(),
		`{"dashboard_id":"` + id + `","panel_id":"secret"}`:                           errPanelGone.Error(),
		`{"dashboard_id":"01900000-0000-7000-8000-000000000000","panel_id":"errors"}`: errPanelGone.Error(),
		`{"dashboard_id":"` + id + `","panel_id":"lines"}`:                            "holds no numbers",
	} {
		_, err := e.rules.Create(t.Context(), e.as, errorsAbove5(func(in *Input) { in.Kind, in.Source = KindPanel, json.RawMessage(source) }))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", source, err, want)
		}
	}
}

func frame(fields ...datasource.Field) datasource.Frame { return datasource.Frame{Fields: fields} }

func column(name string, kind datasource.FieldType, values ...any) datasource.Field {
	return datasource.Field{Name: name, Type: kind, Values: values}
}

func TestAPanelResultBecomesOneValueForEachSeries(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 30, 0, time.UTC)
	ago := func(minutes int) any { return now.Truncate(time.Minute).Add(-time.Duration(minutes) * time.Minute) }
	hosts := column("host", datasource.FieldString, "a", "b\x00")
	truncated, partial := frame(), frame()
	truncated.Meta, partial.Meta = &datasource.FrameMeta{Truncated: true}, &datasource.FrameMeta{Partial: true}
	for name, c := range map[string]struct {
		kind   queryproxy.Kind
		frames []datasource.Frame
		again  bool
		want   map[string]float64
		err    error
	}{
		"the newest full step":      {queryproxy.KindRange, []datasource.Frame{frame(column("t", datasource.FieldTime, ago(2), ago(1), ago(0)), column("v", datasource.FieldNumber, 1.0, 2.0, 3.0))}, false, map[string]float64{`{}`: 2}, nil},
		"the last real number":      {queryproxy.KindRange, []datasource.Frame{frame(column("t", datasource.FieldTime, ago(3), ago(2), ago(1)), column("v", datasource.FieldNumber, 1.0, nil, datasource.Number(math.NaN())))}, false, map[string]float64{`{}`: 1}, nil},
		"nothing old":               {queryproxy.KindRange, []datasource.Frame{frame(column("t", datasource.FieldTime, ago(9)), column("v", datasource.FieldNumber, 1.0))}, false, map[string]float64{}, nil},
		"rows over time":            {queryproxy.KindRange, []datasource.Frame{frame(column("t", datasource.FieldTime, ago(1), ago(2)), column("host", datasource.FieldString, "a", "a"), column("v", datasource.FieldNumber, 5.0, 6.0))}, false, map[string]float64{`{"host":"a"}`: 5}, nil},
		"a table":                   {queryproxy.KindInstant, []datasource.Frame{frame(hosts, column("v", datasource.FieldNumber, 1.0, 2.0))}, false, map[string]float64{`{"host":"a"}`: 1, `{"host":"b "}`: 2}, nil},
		"several number columns":    {queryproxy.KindInstant, []datasource.Frame{frame(column("x", datasource.FieldNumber, 1.0), column("y", datasource.FieldNumber, 2.0))}, false, map[string]float64{`{"column":"x"}`: 1, `{"column":"y"}`: 2}, nil},
		"several queries":           {queryproxy.KindInstant, []datasource.Frame{frame(column("x", datasource.FieldNumber, 1.0))}, true, map[string]float64{`{"query":"A"}`: 1, `{"query":"B"}`: 1}, nil},
		"rows that look the same":   {queryproxy.KindInstant, []datasource.Frame{frame(column("x", datasource.FieldNumber, 1.0, 2.0))}, false, nil, errDuplicateSeries},
		"frames that look the same": {queryproxy.KindInstant, []datasource.Frame{frame(column("x", datasource.FieldNumber, 1.0)), frame(column("x", datasource.FieldNumber, 1.0))}, false, nil, errDuplicateSeries},
		"a cut result":              {queryproxy.KindInstant, []datasource.Frame{truncated}, false, nil, errTooManySeries},
		"a partial result":          {queryproxy.KindInstant, []datasource.Frame{partial}, false, nil, errIncomplete},
	} {
		result := queryproxy.Result{Queries: []queryproxy.QueryResult{{Ref: "A", Kind: c.kind, Step: time.Minute, Frames: c.frames}}}
		if c.again {
			result.Queries = append(result.Queries, queryproxy.QueryResult{Ref: "B", Kind: c.kind, Frames: c.frames})
		}
		samples, err := panelSamples(result, now)
		if !errors.Is(err, c.err) {
			t.Errorf("%s: err = %v", name, err)
		}
		got := map[string]float64{}
		for _, one := range samples {
			got[labelKey(one.labels)] = one.value
		}
		if c.err == nil && fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s = %v, want %v", name, got, c.want)
		}
	}
}
