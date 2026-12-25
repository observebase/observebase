package services_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/services"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type fakeSource struct {
	datasource.Datasource
	kind   string
	listed []string
	fails  error
}

func (s *fakeSource) Type() string { return s.kind }

func (s *fakeSource) Services(context.Context, datasource.ServiceRequest) (datasource.ServiceList, error) {
	return datasource.ServiceList{Values: s.listed}, s.fails
}

type graphSource struct {
	fakeSource
	edges  []datasource.ServiceDependency
	broken error
}

func (s *graphSource) Dependencies(context.Context, datasource.TimeRange) ([]datasource.ServiceDependency, error) {
	return s.edges, s.broken
}

type traceSource struct {
	fakeSource
	traces map[string]datasource.Frame
}

func (s *traceSource) ListTraces(context.Context, datasource.TraceListRequest) (datasource.TraceList, error) {
	list := datasource.TraceList{Traces: []datasource.TraceSummary{{ID: "gone"}}}
	for id := range s.traces {
		list.Traces = append(list.Traces, datasource.TraceSummary{ID: id})
	}
	return list, nil
}

func (s *traceSource) Trace(_ context.Context, id string, _ datasource.TimeRange, _ int) (datasource.Frame, error) {
	if frame, ok := s.traces[id]; ok {
		return frame, nil
	}
	return datasource.Frame{}, datasource.ErrNotFound
}

type fakeSources []datasource.Instance

func (f fakeSources) Visible(ctx context.Context) []datasource.Instance {
	access, _ := datasource.AccessFrom(ctx)
	return slices.DeleteFunc(slices.Clone(f), func(in datasource.Instance) bool { return !access.Reads(in.Audience) })
}

func (f fakeSources) Services(ctx context.Context, req queryproxy.ServicesRequest) (queryproxy.Services, error) {
	for _, in := range f.Visible(ctx) {
		if in.UID == req.Datasource {
			found, err := in.Datasource.(datasource.ServiceSource).Services(ctx, datasource.ServiceRequest{})
			return queryproxy.Services{Services: found.Values}, err
		}
	}
	return queryproxy.Services{}, datasource.ErrNotFound
}

func (fakeSources) AcquireUpstreamBounded(context.Context, string) (func(), error) {
	return func() {}, nil
}

const (
	storedNames = `SELECT name FROM services ORDER BY name`
	storedCalls = `SELECT a.name || ' > ' || b.name || ' on ' || d.datasource_uid FROM service_dependencies d
		JOIN services a ON a.id = d.caller_id JOIN services b ON b.id = d.callee_id ORDER BY 1`
	storedSources = `SELECT s.name || ' on ' || x.datasource_uid || ' ' || x.signal FROM service_sources x JOIN services s ON s.id = x.service_id ORDER BY 1`
)

type world struct {
	*testing.T
	db        *dbtest.Database
	directory *services.Directory
}

func newWorld(t *testing.T, sources ...datasource.Instance) *world {
	t.Helper()
	d := dbtest.New(t)
	return &world{T: t, db: d, directory: services.New(d.DB, fakeSources(sources), fakeSources(sources), slog.New(slog.DiscardHandler))}
}

func (w *world) discover() {
	w.Helper()
	if err := w.directory.Discover(w.Context()); err != nil {
		w.Fatal(err)
	}
}

func (w *world) stored(query string) []string {
	w.Helper()
	rows, err := w.db.SQLDB(w.T).QueryContext(w.Context(), query)
	if err != nil {
		w.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			w.Fatal(err)
		}
		out = append(out, line)
	}
	if err := rows.Err(); err != nil {
		w.Fatal(err)
	}
	return out
}

func want[T any](t testing.TB, what string, got, wanted T) {
	t.Helper()
	g, _ := json.Marshal(got)
	x, _ := json.Marshal(wanted)
	if string(g) != string(x) {
		t.Errorf("%s = %s, want %s", what, g, x)
	}
}

func source(uid string, audience datasource.Audience, ds datasource.Datasource) datasource.Instance {
	return datasource.Instance{UID: uid, Audience: audience, Datasource: ds}
}

func edge(parent, child string) datasource.ServiceDependency {
	return datasource.ServiceDependency{Parent: parent, Child: child}
}

func span(id, parent, service string) []any { return []any{id, parent, service} }

func trace(spans ...[]any) datasource.Frame {
	frame := datasource.Frame{Fields: []datasource.Field{{Name: "SpanId"}, {Name: "ParentSpanId"}, {Name: "ServiceName"}}}
	for _, s := range spans {
		for i := range frame.Fields {
			frame.Fields[i].Values = append(frame.Fields[i].Values, s[i])
		}
	}
	return frame
}

func TestDiscoveryKeepsWhatTelemetryShows(t *testing.T) {
	t.Parallel()
	jaeger := &graphSource{fakeSource: fakeSource{kind: "jaeger", listed: []string{"web", "checkout", " spaced"}}, edges: []datasource.ServiceDependency{edge("WEB", "Checkout"), edge("checkout", "checkout"), edge("web", "bad\x00name")}}
	tempo := &traceSource{fakeSource: fakeSource{kind: "tempo", listed: []string{"checkout"}}, traces: map[string]datasource.Frame{
		"a": trace(span("1", "", "checkout"), span("2", "1", "checkout"), span("3", "2", "payments"), span("4", "2", "payments"), span("5", "lost", "bank")),
	}}
	w := newWorld(t,
		source("jaeger", datasource.AudienceEveryone, jaeger),
		source("tempo", datasource.AudienceEveryone, tempo),
		source("closed", datasource.AudienceAdmins, &fakeSource{kind: "loki", listed: []string{"vault"}}),
		source("down", datasource.AudienceEveryone, &fakeSource{kind: "jaeger", fails: errors.New("down")}),
		source("half", datasource.AudienceEveryone, &graphSource{fakeSource: fakeSource{kind: "prometheus"}, broken: errors.New("no graph")}),
	)
	w.discover()
	w.discover()
	want(t, "services", w.stored(storedNames), []string{"checkout", "payments", "vault", "web"})
	want(t, "calls", w.stored(storedCalls), []string{"checkout > payments on tempo", "web > checkout on jaeger"})
	want(t, "sources", w.stored(storedSources), []string{"checkout on jaeger traces", "checkout on tempo traces", "payments on tempo traces", "vault on closed logs", "web on jaeger traces"})

	w.db.Exec(t, `UPDATE services SET declared = true WHERE name = 'payments'`)
	w.db.Exec(t, `UPDATE service_sources SET last_seen_at = now() - interval '91 days'`)
	w.db.Exec(t, `UPDATE service_dependencies SET last_seen_at = now() - interval '91 days'`)
	jaeger.edges, jaeger.listed, tempo.listed, tempo.traces = nil, []string{"web"}, nil, nil
	w.discover()
	want(t, "after 90 days", w.stored(storedNames), []string{"payments", "vault", "web"})
	want(t, "calls after 90 days", w.stored(storedCalls), []string{})
}

func TestTheDirectoryStopsGrowingAtItsLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t, source("loki", datasource.AudienceEveryone, &fakeSource{kind: "loki", listed: []string{"one-more"}}))
	w.db.Exec(t, `INSERT INTO services (workspace_id, name, declared) SELECT '00000000-0000-0000-0000-000000000001', 'service-' || n, true FROM generate_series(1, 5000) n`)
	w.discover()
	want(t, "found", w.stored(`SELECT name FROM services WHERE name = 'one-more'`), []string{})
}

func TestADiscoveryThatCannotSaveFails(t *testing.T) {
	t.Parallel()
	w := newWorld(t, source("loki", datasource.AudienceEveryone, &fakeSource{kind: "loki", listed: []string{"web"}}))
	ctx, cancel := context.WithDeadline(w.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if err := w.directory.Discover(ctx); err == nil {
		t.Error("discovered with no time left")
	}
	w.db.Exec(t, `DROP TABLE service_dependencies, service_sources, services`)
	if err := w.directory.Discover(w.Context()); err == nil {
		t.Error("saved with no tables")
	}
}
