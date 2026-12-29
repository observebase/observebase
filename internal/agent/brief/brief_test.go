package brief

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/prompts"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/imports"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/pkg/grafana"
	"github.com/observebase/observebase/pkg/spec"
)

const fixture = `{
  "specVersion": "0",
  "title": "Checkout",
  "time": {"from": "now-1h", "to": "now"},
  "panels": [
    {"id": "p1", "type": "stat", "title": "Rows", "gridPos": {"x": 0, "y": 0, "w": 6, "h": 4}, "datasource": "ch",
     "queries": [{"query": "SELECT count() FROM otel_logs WHERE $__timeFilter(Timestamp)"}]},
    {"id": "r1", "type": "row", "title": "More", "gridPos": {"x": 0, "y": 4, "w": 24, "h": 1}}
  ]
}`

func dashboard(t *testing.T) *spec.Dashboard {
	t.Helper()
	d, err := spec.Parse([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

type fakeDashboards struct {
	spec *spec.Dashboard
	err  error
}

func (f fakeDashboards) Get(_ context.Context, _ pgtype.UUID) (dashboards.Dashboard, dashboards.Version, error) {
	return f.GetVersion(context.Background(), pgtype.UUID{}, 3)
}

func (f fakeDashboards) GetVersion(_ context.Context, _ pgtype.UUID, n int) (dashboards.Dashboard, dashboards.Version, error) {
	return dashboards.Dashboard{ID: "d1"}, dashboards.Version{VersionMeta: dashboards.VersionMeta{Number: n}, Spec: f.spec}, f.err
}

type fakeImports struct {
	record imports.Record
	err    error
}

func (f fakeImports) ForDashboard(context.Context, pgtype.UUID) (imports.Record, error) {
	return f.record, f.err
}

func loader(d DashboardReader, i ImportReader) (Loader, *bytes.Buffer) {
	var logs bytes.Buffer
	return Loader{Dashboards: d, Imports: i, Logger: slog.New(slog.NewTextHandler(&logs, nil))}, &logs
}

func TestLatestCarriesTheConversionNotesOfItsOwnImportVersion(t *testing.T) {
	t.Parallel()
	report := grafana.Report{Panels: []grafana.PanelLine{
		{PanelID: "p1", Title: "Rows", Status: "partial", Reasons: []string{"legend dropped", "x"}},
		{PanelID: "p2", Status: "imported"},
		{PanelID: "p3", Status: "unverified"},
	}}
	cases := []struct {
		name    string
		imports ImportReader
		want    []tools.Attention
		log     string
	}{
		{"same version", fakeImports{record: imports.Record{Version: 3, Report: report}}, []tools.Attention{{PanelID: "p1", Title: "Rows", Status: "partial", Reason: "legend dropped"}}, ""},
		{"older import", fakeImports{record: imports.Record{Version: 2, Report: report}}, nil, ""},
		{"not imported", fakeImports{err: imports.ErrNotFound}, nil, ""},
		{"dashboard gone", fakeImports{err: dashboards.ErrNotFound}, nil, ""},
		{"no import reader", nil, nil, ""},
		{"read failed", fakeImports{err: errors.New("conn reset")}, nil, "error_code=import_read_failed"},
	}
	for _, c := range cases {
		l, logs := loader(fakeDashboards{spec: dashboard(t)}, c.imports)
		rev, err := l.Latest(context.Background(), pgtype.UUID{}, "req-1")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if rev.DashboardID != "d1" || rev.Number != 3 || !reflect.DeepEqual(rev.Conversion, c.want) {
			t.Errorf("%s: revision %+v", c.name, rev)
		}
		if c.log != "" && (!strings.Contains(logs.String(), c.log) || strings.Contains(logs.String(), "conn reset")) {
			t.Errorf("%s: logs %s", c.name, logs)
		}
	}
}

func TestALoadFailureIsCodedWithoutItsText(t *testing.T) {
	t.Parallel()
	l, _ := loader(fakeDashboards{err: dashboards.ErrNotFound}, nil)
	if _, err := l.Latest(context.Background(), pgtype.UUID{}, "r"); !errors.Is(err, dashboards.ErrNotFound) {
		t.Errorf("not found err = %v", err)
	}
	cause := errors.New("password=hunter2")
	l, logs := loader(fakeDashboards{err: cause}, nil)
	_, err := l.Latest(context.Background(), pgtype.UUID{}, "r")
	var le *LoadError
	if !errors.As(err, &le) || le.Code != revisions.FailureLoadFailed || err.Error() != "could not load the dashboard" || !errors.Is(err, cause) {
		t.Errorf("err = %#v", err)
	}
	if !strings.Contains(logs.String(), "error_code=load_failed agent_request_id=r") || strings.Contains(logs.String(), "hunter2") {
		t.Errorf("logs = %s", logs)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := l.Latest(ctx, pgtype.UUID{}, "r"); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled err = %v", err)
	}
	l, _ = loader(fakeDashboards{}, nil)
	if _, err := l.Base(context.Background(), pgtype.UUID{}, 2, "p1", nil, "r"); !errors.As(err, &le) || le.Err.Error() != "base version has no spec" {
		t.Errorf("no spec err = %v", err)
	}
}

func TestBaseChecksThePanelAndAppliesTheDraft(t *testing.T) {
	t.Parallel()
	draft := json.RawMessage(`{"id":"p1","type":"stat","title":"Renamed","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":"ch","queries":[{"query":"SELECT 1"}]}`)
	l, _ := loader(fakeDashboards{spec: dashboard(t)}, nil)
	rev, err := l.Base(context.Background(), pgtype.UUID{}, 2, "p1", draft, "r")
	if err != nil {
		t.Fatal(err)
	}
	if entry, _ := rev.Spec.FindPanel("p1"); rev.Number != 2 || entry.Panel.Title != "Renamed" {
		t.Errorf("draft not applied: %+v", entry.Panel)
	}
	if rev, err := l.Base(context.Background(), pgtype.UUID{}, 2, "p1", nil, "r"); err != nil || rev.Spec.Title != "Checkout" {
		t.Errorf("no draft: %v", err)
	}
	cases := []struct {
		name, panel string
		draft       json.RawMessage
		want        error
		msg         string
	}{
		{"missing panel", "nope", nil, ErrInvalidTask, "invalid agent task: the panel is not in that version of the dashboard"},
		{"row panel", "r1", nil, ErrInvalidTask, "invalid agent task: the panel is not a data, text or dashboard list panel"},
		{"draft for another panel", "p1", json.RawMessage(`{"id":"p9"}`), ErrDraftInvalid, ErrDraftInvalid.Error()},
		{"invalid draft", "p1", json.RawMessage(`{"id":"p1","type":"stat"}`), ErrDraftInvalid, ErrDraftInvalid.Error()},
		{"draft that is not an object", "p1", json.RawMessage(`[]`), ErrDraftInvalid, ErrDraftInvalid.Error()},
	}
	for _, c := range cases {
		l, logs := loader(fakeDashboards{spec: dashboard(t)}, nil)
		_, err := l.Base(context.Background(), pgtype.UUID{}, 2, c.panel, c.draft, "r")
		if !errors.Is(err, c.want) || err.Error() != c.msg {
			t.Errorf("%s: err = %v", c.name, err)
		}
		if errors.Is(c.want, ErrDraftInvalid) && !strings.Contains(logs.String(), "error_code=draft_invalid") {
			t.Errorf("%s: logs = %s", c.name, logs)
		}
	}
	l, logs := loader(fakeDashboards{spec: dashboard(t)}, nil)
	if _, err := l.Base(context.Background(), pgtype.UUID{}, 2, "p1", json.RawMessage(`{"id":"p1","type":"stat"}`), "r"); err == nil || !strings.Contains(logs.String(), "issue_count=") {
		t.Errorf("patch issues were not logged: %s", logs)
	}
}

func TestStructuredScopesTheDatasourcesAndGuide(t *testing.T) {
	t.Parallel()
	statuses := []datasource.Status{
		{UID: "prom", Type: "prometheus"},
		{UID: "audit", Type: "opensearch", Source: datasource.SourceBuiltin},
		{UID: "loki", Type: "loki"},
	}
	from := time.Date(2026, 6, 1, 12, 0, 0, 0, time.FixedZone("x", 7200))
	asOf := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	task := Task{
		Mode: tools.ModeSuggest, Source: "web", Prompt: "why", PanelID: "p1", From: &from, TimeZone: "Europe/Berlin", AsOf: &asOf,
		Attempt: 2, Observations: []string{"o1"}, Datasources: []string{"prom", "audit"}, Pointer: Pointer{BlockID: "b1", ThreadAsk: true}, BuildNew: true, KindChanges: []string{"investigate"},
		Context: []revisions.ContextRef{{Kind: revisions.ContextDashboard, ID: "d1", Name: "Checkout"}},
	}
	d := dashboard(t)
	build := &dashboards.Build{BaseVersion: 4, Spec: d, Saves: 2, PlannedPanels: 3}
	draft := json.RawMessage(`{"id":"p1"}`)
	got := Structured(statuses, func(uid string) bool { return uid == "prom" }, task, View{Current: &Revision{DashboardID: "d1", Number: 4, Spec: d}, Build: build}, draft)

	s := func(v string) *string { return &v }
	fromUTC := from.UTC()
	wantRequest := tools.BriefRequest{
		Mode: tools.ModeSuggest, Source: "web", Prompt: "why", PanelID: s("p1"), From: &fromUTC, TimeZone: s("Europe/Berlin"),
		Zone: &tools.BriefZone{Label: "CET", OffsetSeconds: 3600}, AsOf: &asOf, Attempt: 2, Observations: []string{"o1"},
		Pointer:        tools.BriefPointer{BlockID: s("b1"), ThreadAsk: true},
		DatasourceUIDs: []string{"prom", "audit"}, Services: []string{}, BuildNew: true, KindChanges: []string{"investigate"}, Questions: []tools.BriefQuestion{},
		Context: []revisions.ContextRef{{Kind: revisions.ContextDashboard, ID: "d1", Name: "Checkout"}},
	}
	if !reflect.DeepEqual(got.Request, wantRequest) {
		t.Errorf("request = %+v\nwant %+v", got.Request, wantRequest)
	}
	wantDS := []tools.BriefDatasource{{Status: statuses[0], Everyone: true}, {Status: statuses[1]}}
	if !reflect.DeepEqual(got.Datasources, wantDS) {
		t.Errorf("datasources = %+v", got.Datasources)
	}
	if want := prompts.GuideFor([]spec.DatasourceType{spec.Prometheus, spec.OpenSearch, prompts.AuditTrail}); got.Guide.Text != want || len(got.Guide.Schema) == 0 {
		t.Errorf("guide does not match the datasources in scope")
	}
	if got.Current == nil || got.Current.Number != 4 || got.Build == nil || got.Build.BaseVersion != 4 || got.Build.Progress.Saves != 2 || got.Build.Progress.PlannedPanels != 3 {
		t.Errorf("current %+v build %+v", got.Current, got.Build)
	}
	if string(got.Draft) != `{"id":"p1"}` {
		t.Errorf("draft = %s", got.Draft)
	}

	task.Mode, task.Datasources, task.TimeZone = tools.ModeCreate, nil, "Not/AZone"
	plain := Structured(statuses, nil, task, View{}, draft)
	if plain.Draft != nil || plain.Current != nil || plain.Build != nil || len(plain.Datasources) != 3 || plain.Datasources[0].Everyone || plain.Request.Zone != nil {
		t.Errorf("plain brief = %+v", plain)
	}
}

func TestReasonsParseAndAResumeContinuesOnlyOnItsFirstAttempt(t *testing.T) {
	t.Parallel()
	for _, r := range append([]Reason{Fresh}, reasons...) {
		if got, ok := ParseReason(string(r)); !ok || got != r {
			t.Errorf("ParseReason(%q) = %q, %v", r, got, ok)
		}
	}
	if _, ok := ParseReason("bogus"); ok {
		t.Errorf("an unknown reason parsed")
	}
	cases := []struct {
		task  Task
		draft bool
		want  Reason
	}{
		{Task{Continues: true, Attempt: 1}, false, Continue},
		{Task{Continues: true, Attempt: 2}, false, Restart},
		{Task{Attempt: 1}, false, Restart},
		{Task{Attempt: 1}, true, Draft},
		{Task{Attempt: 2}, true, Restart},
	}
	for _, c := range cases {
		if got := ResumeReason(c.task, c.draft); got != c.want {
			t.Errorf("ResumeReason(%+v) = %q", c.task, got)
		}
	}
	if (Task{}).now().IsZero() {
		t.Errorf("a task without as_of has no clock")
	}
}

func TestStructuredRequestAlwaysListsItsContext(t *testing.T) {
	t.Parallel()
	if got := structuredRequest(Task{}).Context; got == nil || len(got) != 0 {
		t.Errorf("a task with no references lists %#v, want an empty list", got)
	}
}
