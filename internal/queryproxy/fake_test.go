package queryproxy

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/pkg/spec"
)

var t0 = time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)

type call struct {
	Text      string
	Format    string
	Variables []datasource.Variable
	Filters   []datasource.AdhocFilter
	GroupBy   []string
	Limits    datasource.Limits
	TimeZone  string
	Min       time.Duration
	Range     datasource.TimeRange
	Step      time.Duration
	Instant   bool
}

type fakeDS struct {
	typ      string
	frames   func(q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error)
	values   func(q datasource.Query) ([]string, error)
	catalog  *datasource.Catalog
	discover error
	expanded string

	mu    sync.Mutex
	calls []call
	asked []datasource.DiscoverRequest
}

func (f *fakeDS) Type() string                                                  { return f.typ }
func (f *fakeDS) CheckHealth(context.Context) error                             { return nil }
func (f *fakeDS) Lint(context.Context, string) ([]datasource.Diagnostic, error) { return nil, nil }
func (f *fakeDS) Close() error                                                  { return nil }

func (f *fakeDS) Discover(_ context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	f.mu.Lock()
	f.asked = append(f.asked, req)
	f.mu.Unlock()
	return f.catalog, f.discover
}

func (f *fakeDS) VariableValues(_ context.Context, q datasource.Query, r datasource.TimeRange) ([]string, error) {
	f.note(q, r, 0, true)
	if f.values == nil {
		return []string{"a", "b"}, nil
	}
	return f.values(q)
}

func (f *fakeDS) QueryRange(_ context.Context, q datasource.Query, r datasource.TimeRange, step time.Duration) ([]datasource.Frame, error) {
	f.note(q, r, step, false)
	return f.answer(q, r)
}

func (f *fakeDS) QueryInstant(_ context.Context, q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
	f.note(q, r, 0, true)
	return f.answer(q, r)
}

func (f *fakeDS) answer(q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
	if f.expanded != "" {
		q.Expanded(f.expanded)
	}
	if f.frames == nil {
		return []datasource.Frame{series(nil, r.From, 1.0)}, nil
	}
	return f.frames(q, r)
}

func (f *fakeDS) note(q datasource.Query, r datasource.TimeRange, step time.Duration, instant bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{Text: q.Text, Format: q.Format, Variables: q.Variables, Filters: q.Filters, GroupBy: q.GroupBy, Limits: q.Limits, TimeZone: q.TimeZone, Min: q.MinInterval, Range: r, Step: step, Instant: instant})
}

func (f *fakeDS) seen() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

type minStepDS struct {
	*fakeDS
	min time.Duration
}

func (m minStepDS) MinStep() time.Duration { return m.min }

type exemplarDS struct {
	*fakeDS
	exemplars func() ([]datasource.Frame, error)
}

func (e exemplarDS) QueryExemplars(context.Context, datasource.Query, datasource.TimeRange, time.Duration) ([]datasource.Frame, error) {
	return e.exemplars()
}

func series(labels map[string]string, at time.Time, values ...any) datasource.Frame {
	times := make([]any, len(values))
	for i := range values {
		times[i] = at.Add(time.Duration(i) * time.Minute)
	}
	return datasource.Frame{Labels: labels, Fields: []datasource.Field{
		{Name: "Time", Type: datasource.FieldTime, Values: times},
		{Name: "Value", Type: datasource.FieldNumber, Values: values},
	}}
}

func newRegistry(t *testing.T, instances ...datasource.Instance) *datasource.Registry {
	t.Helper()
	reg, err := datasource.NewRegistry(slog.New(slog.DiscardHandler), instances...)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func inst(uid string, ds datasource.Datasource) datasource.Instance {
	return datasource.Instance{UID: uid, Datasource: ds}
}

func quiet() *slog.Logger { return slog.New(slog.DiscardHandler) }

func newRunner(t *testing.T, opts []RunnerOption, instances ...datasource.Instance) *Runner {
	t.Helper()
	return NewRunner(newRegistry(t, instances...), quiet(), append([]RunnerOption{WithSlots(NewSlots(nil, nil))}, opts...)...)
}

func viewer() context.Context {
	return datasource.WithAccess(context.Background(), datasource.Access{By: auth.Principal{Kind: auth.KindUser, ID: "u1", Role: auth.RoleViewer}})
}

var hour = datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}

func dash(panels []spec.Panel, variables ...spec.Variable) *spec.Dashboard {
	return &spec.Dashboard{SpecVersion: spec.Version, Title: "D", Time: spec.TimeRange{From: "now-1h", To: "now"}, Variables: variables, Panels: panels}
}

func panel(id string, typ spec.PanelType, ds string, queries ...spec.Query) spec.Panel {
	return spec.Panel{ID: id, Type: typ, Datasource: ds, GridPos: spec.GridPos{W: 12, H: 8}, Queries: queries}
}

func q(ref, text string) spec.Query { return spec.Query{Ref: ref, Query: text} }

func mathQ(ref, text string) spec.Query {
	return spec.Query{Ref: ref, Expression: &spec.Expression{Type: spec.ExpressionMath, Math: text}}
}
