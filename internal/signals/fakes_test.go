package signals

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy"
)

type fakeDS struct {
	kind   string
	answer func(text string) ([]datasource.Frame, error)

	mu      sync.Mutex
	queries []string
}

func (f *fakeDS) Type() string                      { return f.kind }
func (f *fakeDS) CheckHealth(context.Context) error { return nil }
func (f *fakeDS) Close() error                      { return nil }
func (f *fakeDS) Discover(context.Context, datasource.DiscoverRequest) (*datasource.Catalog, error) {
	return &datasource.Catalog{}, nil
}
func (f *fakeDS) Lint(context.Context, string) ([]datasource.Diagnostic, error) { return nil, nil }
func (f *fakeDS) VariableValues(context.Context, datasource.Query, datasource.TimeRange) ([]string, error) {
	return nil, nil
}
func (f *fakeDS) QueryRange(_ context.Context, q datasource.Query, _ datasource.TimeRange, _ time.Duration) ([]datasource.Frame, error) {
	return f.run(q)
}
func (f *fakeDS) QueryInstant(_ context.Context, q datasource.Query, _ datasource.TimeRange) ([]datasource.Frame, error) {
	return f.run(q)
}

func (f *fakeDS) run(q datasource.Query) ([]datasource.Frame, error) {
	f.mu.Lock()
	f.queries = append(f.queries, q.Text)
	f.mu.Unlock()
	if q.Limits != readLimits {
		return nil, errors.New("a read was sent without the read limits")
	}
	if f.answer == nil {
		return nil, nil
	}
	return f.answer(q.Text)
}

func (f *fakeDS) sent() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queries)
}

type traceDS struct {
	*fakeDS
	stats func(req datasource.TraceStatsRequest) (datasource.TraceStats, error)
}

func (t traceDS) TraceStats(_ context.Context, req datasource.TraceStatsRequest) (datasource.TraceStats, error) {
	if req.Limits != readLimits || req.Step != req.Range.To.Sub(req.Range.From) {
		return datasource.TraceStats{}, errors.New("trace stats were asked without the read limits or one step")
	}
	return t.stats(req)
}

type indexDS struct {
	*fakeDS
	format, pattern string
}

var _ datasource.IndexSource = indexDS{}

func (i indexDS) SpanFormat() string                 { return i.format }
func (i indexDS) Index() (pattern, timeField string) { return i.pattern, "startTimeMillis" }

func (indexDS) QueryLanguage() string { return "kql" }

type listedDS struct{ *fakeDS }

func (listedDS) Services(context.Context, datasource.ServiceRequest) (datasource.ServiceList, error) {
	return datasource.ServiceList{}, nil
}

type signalDS struct {
	listedDS
	signals []string
}

func (s signalDS) Signals() []string { return s.signals }

type visible []datasource.Instance

func (v visible) Visible(context.Context) []datasource.Instance { return slices.Clone(v) }

type fakeRunner struct {
	busy     map[string]bool
	lists    map[string]queryproxy.Services
	failures map[string]error
	patterns func(uid string, req queryproxy.PatternsRequest) (queryproxy.LogPatterns, error)

	mu       sync.Mutex
	acquired map[string]int
	held     int
	windows  []time.Duration
}

func (r *fakeRunner) AcquireUpstreamBounded(_ context.Context, uid string) (func(), error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.acquired == nil {
		r.acquired = map[string]int{}
	}
	r.acquired[uid]++
	if r.busy[uid] {
		return nil, queryproxy.ErrUpstreamBusy
	}
	r.held++
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.held--
	}, nil
}

func (r *fakeRunner) Services(_ context.Context, req queryproxy.ServicesRequest) (queryproxy.Services, error) {
	r.mu.Lock()
	r.windows = append(r.windows, req.Window)
	r.mu.Unlock()
	key := req.Datasource + "/" + req.Signal
	if err := r.failures[key]; err != nil {
		return queryproxy.Services{}, err
	}
	return r.lists[key], nil
}

func (r *fakeRunner) LogPatterns(_ context.Context, in datasource.Instance, req queryproxy.PatternsRequest) (queryproxy.LogPatterns, error) {
	if req.Query.Limits != readLimits {
		return queryproxy.LogPatterns{}, errors.New("patterns were asked without the read limits")
	}
	if r.patterns == nil {
		return queryproxy.LogPatterns{}, nil
	}
	return r.patterns(in.UID, req)
}

func instance(uid string, ds datasource.Datasource) datasource.Instance {
	return datasource.Instance{UID: uid, Datasource: ds}
}

func labels(pairs ...string) map[string]string {
	out := map[string]string{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out[pairs[i]] = pairs[i+1]
	}
	return out
}

func series(l map[string]string, points ...any) datasource.Frame {
	var at, values []any
	for i := 0; i+1 < len(points); i += 2 {
		at, values = append(at, points[i]), append(values, points[i+1])
	}
	return datasource.Frame{Labels: l, Fields: []datasource.Field{{Name: "time", Values: at}, {Name: "value", Values: values}}}
}

func tableFrame(columns []string, rows ...[]any) datasource.Frame {
	f := datasource.Frame{}
	for c, name := range columns {
		field := datasource.Field{Name: name}
		for _, row := range rows {
			field.Values = append(field.Values, row[c])
		}
		f.Fields = append(f.Fields, field)
	}
	return f
}
