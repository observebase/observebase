package queryproxy

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy/expr"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/spec"
)

func run(t *testing.T, r *Runner, req Request) (Result, error) {
	t.Helper()
	if req.Range == (datasource.TimeRange{}) {
		req.Range = hour
	}
	if req.MaxDataPoints == 0 {
		req.MaxDataPoints = 60
	}
	if req.Selections == nil {
		req.Selections = map[string]Selection{}
	}
	return r.RunPanel(viewer(), req)
}

func TestRunPanelRunsARangeQueryAtTheStepForMaxDataPoints(t *testing.T) {
	t.Parallel()
	prom := &fakeDS{typ: "prometheus", expanded: "up{}"}
	r := newRunner(t, nil, inst("prom", prom))
	d := dash([]spec.Panel{panel("p", spec.Timeseries, "prom", q("A", "up"), spec.Query{Ref: "B", Query: "down", Hide: true})})
	res, err := run(t, r, Request{Dashboard: d, PanelID: "p", Limits: datasource.Limits{MaxRows: 7}, User: UserFor(auth.Principal{ID: "u", Name: "Ann"})})
	if err != nil {
		t.Fatal(err)
	}
	want := Result{Kind: KindRange, Step: time.Minute, Range: hour, Queries: []QueryResult{{
		Ref: "A", Kind: KindRange, Step: time.Minute, Frames: []datasource.Frame{series(nil, t0, 1.0)}, Executed: "up{}",
	}}}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("RunPanel = %+v, want %+v", res, want)
	}
	if got := res.Frames(); len(got) != 1 {
		t.Fatalf("Frames = %v", got)
	}
	calls := prom.seen()
	if len(calls) != 1 || calls[0].Range != hour || calls[0].Step != time.Minute || calls[0].Limits.MaxRows != 7 || calls[0].Text != "up" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestRunPanelAlignsAWiderStepToTheZone(t *testing.T) {
	t.Parallel()
	prom := &fakeDS{typ: "prometheus"}
	r := newRunner(t, nil, inst("prom", minStepDS{prom, 30 * time.Second}))
	p := panel("p", spec.Timeseries, "prom", spec.Query{Ref: "A", Query: "up", Interval: "1h"}, spec.Query{Ref: "B", Query: "x", IntervalFactor: 3})
	d := dash([]spec.Panel{p})
	d.Timezone = "Asia/Kolkata"
	rng := datasource.TimeRange{From: t0.Add(10 * time.Minute), To: t0.Add(5 * time.Hour)}
	res, err := run(t, r, Request{Dashboard: d, PanelID: "p", Range: rng, MaxDataPoints: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if res.Queries[0].Step != time.Hour || res.Queries[1].Step != 90*time.Second || res.Step != 18*time.Second {
		t.Fatalf("steps = %v %v %v", res.Queries[0].Step, res.Queries[1].Step, res.Step)
	}
	byText := map[string]call{}
	for _, c := range prom.seen() {
		byText[c.Text] = c
	}
	if got, want := byText["up"].Range, (datasource.TimeRange{From: t0.Add(-30 * time.Minute), To: t0.Add(4*time.Hour + 30*time.Minute)}); got != want {
		t.Errorf("aligned range = %v, want %v", got, want)
	}
	if byText["up"].TimeZone != "Asia/Kolkata" {
		t.Errorf("time zone = %q", byText["up"].TimeZone)
	}
	_, err = run(t, r, Request{Dashboard: d, PanelID: "p", Range: rng, MaxDataPoints: 1000, Zone: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	if c := prom.seen()[2]; c.TimeZone != "" {
		t.Errorf("a UTC zone sent %q", c.TimeZone)
	}
}

func TestRunPanelRunsInstantPanelsWithTheMinInterval(t *testing.T) {
	t.Parallel()
	prom := &fakeDS{typ: "prometheus"}
	r := newRunner(t, nil, inst("prom", prom))
	p := panel("p", spec.Table, "prom", q("A", "up"))
	p.Interval = "2m"
	res, err := run(t, r, Request{Dashboard: dash([]spec.Panel{p}), PanelID: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != KindInstant || res.Step != 0 || res.Queries[0].Kind != KindInstant {
		t.Fatalf("result = %+v", res)
	}
	if c := prom.seen()[0]; !c.Instant || c.Min != 2*time.Minute || c.Range != hour {
		t.Fatalf("call = %+v", c)
	}
}

func TestRunPanelAsksForLogLinesOnALogsPanel(t *testing.T) {
	t.Parallel()
	source := &fakeDS{typ: "clickhouse"}
	r := newRunner(t, nil, inst("ch", source))
	table := q("B", "SELECT 2")
	table.Format = "table"
	p := panel("p", spec.Logs, "ch", q("A", "SELECT 1"), table)
	if _, err := run(t, r, Request{Dashboard: dash([]spec.Panel{p}), PanelID: "p"}); err != nil {
		t.Fatal(err)
	}
	formats := map[string]string{}
	for _, c := range source.seen() {
		formats[c.Text] = c.Format
	}
	if formats["SELECT 1"] != "logs" || formats["SELECT 2"] != "table" {
		t.Errorf("formats = %v", formats)
	}
}

func TestRunPanelReadsTheMinStepFromAnIntervalVariable(t *testing.T) {
	t.Parallel()
	prom := &fakeDS{typ: "prometheus"}
	r := newRunner(t, nil, inst("prom", prom))
	iv := spec.Variable{Name: "iv", Type: spec.IntervalVariable, Auto: true, AutoSteps: 10, Options: spec.PlainOptions("5m", "10m")}
	text := spec.Variable{Name: "tb", Type: spec.TextboxVariable}
	p := panel("p", spec.Timeseries, "prom", spec.Query{Ref: "A", Query: "up", Interval: "${iv}"})
	cases := []struct {
		vars []spec.Variable
		sel  map[string]Selection
		step time.Duration
		err  string
	}{
		{[]spec.Variable{iv}, map[string]Selection{"iv": {Values: []string{"10m"}}}, 10 * time.Minute, ""},
		{[]spec.Variable{iv}, map[string]Selection{"iv": {Values: []string{spec.SelectAuto}}}, 10 * time.Minute, ""},
		{[]spec.Variable{iv}, map[string]Selection{"iv": {Values: []string{"7m"}}}, 0, `invalid request: variable "iv" has a value that is not one of its options`},
		{[]spec.Variable{{Name: "iv", Type: spec.TextboxVariable}}, map[string]Selection{"iv": {Values: []string{"x"}}}, 0, `invalid request: min step "iv" is not an interval variable`},
		{[]spec.Variable{text}, map[string]Selection{"tb": {Values: []string{"x"}}}, 0, `invalid request: min step "iv" is not an interval variable`},
	}
	for _, c := range cases {
		res, err := run(t, r, Request{Dashboard: dash([]spec.Panel{p}, c.vars...), PanelID: "p", Selections: c.sel})
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Errorf("%v: err = %v, want %s", c.sel, err, c.err)
			}
			continue
		}
		if err != nil || res.Queries[0].Step != c.step {
			t.Errorf("%v: step = %+v, %v; want %v", c.sel, res, err, c.step)
		}
	}
	bad := panel("p", spec.Timeseries, "prom", spec.Query{Ref: "A", Query: "up", Interval: "soon"})
	if _, err := run(t, r, Request{Dashboard: dash([]spec.Panel{bad}), PanelID: "p"}); err == nil || !strings.HasPrefix(err.Error(), "invalid request: min step: ") {
		t.Errorf("bad interval: err = %v", err)
	}
}

func TestRunPanelRefusesBadRequests(t *testing.T) {
	t.Parallel()
	r := newRunner(t, nil, inst("prom", &fakeDS{typ: "prometheus"}))
	v := spec.Variable{Name: "c", Type: spec.ConstantVariable, Value: "x"}
	panels := []spec.Panel{
		panel("p", spec.Timeseries, "prom", q("A", "up")),
		panel("r", spec.Timeseries, "", spec.Query{Source: &spec.DashboardSource{Panel: "p"}}),
		panel("u", spec.Timeseries, "nope", q("A", "up")),
		panel("ds", spec.Timeseries, "${ds}", q("A", "up")),
	}
	cases := []struct {
		req  Request
		want string
		is   error
	}{
		{Request{Dashboard: nil, PanelID: "p"}, `panel not found: "p"`, ErrPanelNotFound},
		{Request{Dashboard: dash(panels, v), PanelID: "zz"}, `panel not found: "zz"`, ErrPanelNotFound},
		{Request{Dashboard: dash(panels, v), PanelID: "r"}, `invalid request: panel "r" reuses another panel's results; run that panel`, ErrInvalidRequest},
		{Request{Dashboard: dash(panels, v), PanelID: "p", Range: datasource.TimeRange{From: t0, To: t0}, Selections: map[string]Selection{"c": {Values: []string{"x"}}}}, "invalid request: time range from must be before to", ErrInvalidRequest},
		{Request{Dashboard: dash(panels, v), PanelID: "p", Selections: map[string]Selection{"zz": {}}}, `unknown variable: "zz"`, ErrUnknownVariable},
		{Request{Dashboard: dash(panels, v), PanelID: "p"}, `invalid request: no selection for variable "c"`, ErrInvalidRequest},
		{Request{Dashboard: dash(panels), PanelID: "u"}, `unknown datasource: "nope": datasource not visible`, ErrUnknownDatasource},
		{Request{Dashboard: dash(panels), PanelID: "ds"}, `unknown variable: "ds"`, ErrUnknownVariable},
	}
	for _, c := range cases {
		_, err := run(t, r, c.req)
		if err == nil || err.Error() != c.want || !errors.Is(err, c.is) {
			t.Errorf("%s: err = %v, want %s", c.req.PanelID, err, c.want)
		}
	}
	var qe *QueryError
	if _, err := run(t, r, Request{Dashboard: dash(panels), PanelID: "u"}); !errors.As(err, &qe) || qe.Ref != "A" || qe.Index != 0 {
		t.Errorf("a query failure is a QueryError naming the ref: %#v", err)
	}
	if _, err := r.RunPanel(context.Background(), Request{Dashboard: dash(panels), PanelID: "p", Range: hour}); !errors.Is(err, datasource.ErrNoAccess) {
		t.Errorf("no access in the context: err = %v", err)
	}
}

type recordedMetrics struct {
	queries []string
	hits    []bool
}

func (m *recordedMetrics) ProxyQuery(typ, outcome string, _ time.Duration) {
	m.queries = append(m.queries, typ+":"+outcome)
}
func (m *recordedMetrics) ProxyCache(hit bool) { m.hits = append(m.hits, hit) }

func TestRunPanelRecordsOutcomesAndTurnsAPanicIntoAnInternalError(t *testing.T) {
	t.Parallel()
	failing := &fakeDS{typ: "loki", frames: func(datasource.Query, datasource.TimeRange) ([]datasource.Frame, error) {
		return nil, datasource.Errorf(datasource.ErrTimeout, "slow")
	}}
	panicking := &fakeDS{typ: "loki", frames: func(datasource.Query, datasource.TimeRange) ([]datasource.Frame, error) { panic("boom") }}
	reg := newRegistry(t, inst("bad", failing), inst("boom", panicking))
	if err := reg.AddBuiltIn(inst("audit", &fakeDS{typ: "audit"})); err != nil {
		t.Fatal(err)
	}
	m := &recordedMetrics{}
	r := NewRunner(reg, quiet(), WithSlots(NewSlots(nil, nil)), WithMetrics(m))
	r.RecordCacheLookup(true)
	ctx := datasource.WithAccess(context.Background(), datasource.Access{System: true})
	for uid, want := range map[string]string{"bad": "query timed out: slow", "boom": "internal error", "audit": ""} {
		_, err := r.RunPanel(ctx, Request{Dashboard: dash([]spec.Panel{panel("p", spec.Table, uid, q("A", "x"))}), PanelID: "p", Range: hour})
		if (err == nil && want != "") || (err != nil && err.Error() != want) {
			t.Errorf("%s: err = %v, want %q", uid, err, want)
		}
	}
	if !reflect.DeepEqual(m.queries, []string{"loki:query_timeout"}) || !reflect.DeepEqual(m.hits, []bool{true}) {
		t.Errorf("metrics = %+v", m)
	}
}

func TestExpressionsEvaluateOverTheirInputs(t *testing.T) {
	t.Parallel()
	prom := &fakeDS{typ: "prometheus", frames: func(q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
		if q.Text == "fail" {
			return nil, datasource.Errorf(datasource.ErrInvalidQuery, "bad")
		}
		return []datasource.Frame{series(nil, r.From, 2.0)}, nil
	}}
	r := newRunner(t, nil, inst("prom", prom))
	p := panel("p", spec.Table, "prom",
		spec.Query{Ref: "A", Query: "up", Hide: true},
		mathQ("B", "$A * 3"),
		mathQ("C", "$Z + 1"),
		mathQ("D", "$F + 1"),
		spec.Query{Ref: "F", Query: "fail", Hide: true},
		mathQ("G", "$H"),
		mathQ("H", "$G"),
		spec.Query{Ref: "I", Expression: &spec.Expression{Type: spec.ExpressionReduce, Input: "B", Reducer: "last"}},
	)
	_, res, errs, err := r.runQueries(viewer(), Request{Dashboard: dash([]spec.Panel{p}), PanelID: "p", Range: hour, MaxDataPoints: 60, Selections: map[string]Selection{}}, newVarState(), true)
	if err != nil {
		t.Fatal(err)
	}
	wantErrs := map[int]string{2: `expression failed: input "Z" is not a query of this panel`, 3: `expression failed: input "F" failed`, 4: "invalid query: bad", 5: "expression failed: it depends on itself", 6: "expression failed: it depends on itself"}
	for j, e := range errs {
		if got := ""; e != nil {
			got = e.Error()
			if got != wantErrs[j] {
				t.Errorf("errs[%d] = %q, want %q", j, got, wantErrs[j])
			}
		} else if wantErrs[j] != "" {
			t.Errorf("errs[%d] = nil, want %q", j, wantErrs[j])
		}
	}
	if len(res.Queries) != 2 || res.Queries[0].Ref != "B" || res.Queries[0].Kind != KindInstant || res.Queries[1].Ref != "I" {
		t.Fatalf("queries = %+v", res.Queries)
	}
	if got := res.Queries[0].Frames[0].Fields[1].Values; !reflect.DeepEqual(got, []any{6.0}) {
		t.Errorf("B = %v", got)
	}
	ranged := panel("p", spec.Timeseries, "prom", spec.Query{Ref: "A", Query: "up", Hide: true}, mathQ("B", "$A + 1"))
	out, err := run(t, r, Request{Dashboard: dash([]spec.Panel{ranged}), PanelID: "p"})
	if err != nil || out.Queries[0].Kind != KindRange || out.Queries[0].Step != time.Minute {
		t.Fatalf("range expression = %+v, %v", out, err)
	}
}

func TestAdmitCanRefuseAQueryOrAbortThePanel(t *testing.T) {
	t.Parallel()
	r := newRunner(t, nil, inst("prom", &fakeDS{typ: "prometheus"}))
	p := panel("p", spec.Stat, "prom", q("A", "up"), mathQ("B", "$A"))
	refused := errors.New("refused")
	cases := []struct {
		admit func(int, QueryResult) error
		want  string
	}{
		{func(int, QueryResult) error { return &AbortError{Err: refused} }, "refused"},
		{func(i int, _ QueryResult) error {
			if i == 1 {
				return &AbortError{Err: refused}
			}
			return nil
		}, "refused"},
		{func(int, QueryResult) error { return refused }, "refused"},
		{func(i int, _ QueryResult) error {
			if i == 1 {
				return refused
			}
			return nil
		}, "refused"},
	}
	for i, c := range cases {
		_, err := run(t, r, Request{Dashboard: dash([]spec.Panel{p}), PanelID: "p", Admit: c.admit})
		if err == nil || err.Error() != c.want {
			t.Errorf("case %d: err = %v", i, err)
		}
		var qe *QueryError
		if isQuery := errors.As(err, &qe); isQuery != (i >= 2) {
			t.Errorf("case %d: QueryError %v", i, isQuery)
		}
	}
	if e := (&AbortError{Err: refused}); e.Error() != "refused" || !errors.Is(e, refused) {
		t.Error("AbortError does not wrap its error")
	}
}

func exemplarFrame(at time.Time, values ...any) datasource.Frame {
	times := make([]any, len(values))
	for i := range values {
		times[i] = at.Add(time.Duration(i) * time.Second)
	}
	return datasource.Frame{Fields: []datasource.Field{{Name: "Time", Type: datasource.FieldTime, Values: times}, {Name: "Value", Type: datasource.FieldNumber, Values: values}}}
}

func TestExemplarsAreThinnedToOnePerStepAndCapped(t *testing.T) {
	t.Parallel()
	nan := datasource.NonFinite(math.NaN())
	many := make([]any, 2500)
	for i := range many {
		many[i] = 1.0
	}
	big := exemplarFrame(t0, many...)
	for i := range big.Fields[0].Values {
		big.Fields[0].Values[i] = t0.Add(time.Duration(i) * time.Minute)
	}
	cases := map[string]struct {
		source func() ([]datasource.Frame, error)
		status string
		rows   int
	}{
		"thinned": {func() ([]datasource.Frame, error) {
			f := exemplarFrame(t0, 1.0, 5.0, nan, "x", nil)
			f.Fields[0].Values[2] = "not a time"
			return []datasource.Frame{f, {Fields: []datasource.Field{{Type: datasource.FieldTime}}}, exemplarFrame(t0, nan, 2.0)}, nil
		}, ExemplarsOK, 2},
		"failed":    {func() ([]datasource.Frame, error) { return nil, datasource.Errorf(datasource.ErrUnavailable, "down") }, ExemplarsUnavailable, 0},
		"truncated": {func() ([]datasource.Frame, error) { return []datasource.Frame{big}, nil }, ExemplarsTruncated, 0},
	}
	for name, c := range cases {
		r := newRunner(t, nil, inst("prom", exemplarDS{&fakeDS{typ: "prometheus"}, c.source}))
		p := panel("p", spec.Timeseries, "prom", spec.Query{Ref: "A", Query: "up", Exemplar: true})
		res, err := run(t, r, Request{Dashboard: dash([]spec.Panel{p}), PanelID: "p", Exemplars: true, MaxDataPoints: 11000, Range: datasource.TimeRange{From: t0, To: t0.Add(48 * time.Hour)}})
		if err != nil {
			t.Fatal(err)
		}
		got := res.Queries[0]
		if got.ExemplarStatus != c.status {
			t.Errorf("%s: status = %q", name, got.ExemplarStatus)
		}
		rows := 0
		for _, f := range got.Exemplars {
			rows += f.Rows()
		}
		if name == "truncated" {
			c.rows = maxExemplars
		}
		if rows != c.rows {
			t.Errorf("%s: %d rows: %+v", name, rows, got.Exemplars)
		}
	}
	plain := newRunner(t, nil, inst("prom", &fakeDS{typ: "prometheus"}))
	p := panel("p", spec.Timeseries, "prom", spec.Query{Ref: "A", Query: "up", Exemplar: true})
	res, _ := run(t, plain, Request{Dashboard: dash([]spec.Panel{p}), PanelID: "p", Exemplars: true})
	if res.Queries[0].ExemplarStatus != ExemplarsUnsupported {
		t.Errorf("no exemplar source: %q", res.Queries[0].ExemplarStatus)
	}
}

func TestCapExemplarsKeepsTheNewest(t *testing.T) {
	t.Parallel()
	a := exemplarFrame(t0, 1.0, 2.0, 3.0)
	b := exemplarFrame(t0.Add(time.Hour), 4.0)
	got, truncated := capExemplars([]datasource.Frame{a, b}, 2)
	if !truncated || len(got) != 2 || got[0].Rows() != 1 || got[0].Fields[1].Values[0] != 3.0 || got[1].Fields[1].Values[0] != 4.0 {
		t.Fatalf("capExemplars = %+v, %v", got, truncated)
	}
	got, truncated = capExemplars([]datasource.Frame{a, b}, 1)
	if !truncated || len(got) != 1 || got[0].Fields[1].Values[0] != 4.0 {
		t.Fatalf("a frame with no row left is dropped: %+v, %v", got, truncated)
	}
}

func TestStepAndFloorArithmetic(t *testing.T) {
	t.Parallel()
	steps := []struct {
		rng    datasource.TimeRange
		points int
		want   time.Duration
	}{
		{hour, 0, 4 * time.Second},
		{hour, 1, 6 * time.Minute},
		{hour, 100000, time.Second},
		{datasource.TimeRange{From: t0, To: t0}, 10, time.Second},
		{datasource.TimeRange{From: t0, To: t0.Add(1001 * time.Second)}, 1000, 2 * time.Second},
	}
	for _, s := range steps {
		if got := StepFor(s.rng, s.points); got != s.want {
			t.Errorf("StepFor(%v, %d) = %v, want %v", s.rng, s.points, got, s.want)
		}
	}
	if got := Floor(time.UnixMilli(-1500), time.Second); !got.Equal(time.UnixMilli(-2000)) {
		t.Errorf("Floor before the epoch = %v", got)
	}
	ny, _ := time.LoadLocation("America/New_York")
	at := time.Date(2024, 3, 10, 7, 30, 0, 0, time.UTC)
	if got := FloorIn(at, 24*time.Hour, ny); !got.Equal(time.Date(2024, 3, 10, 5, 0, 0, 0, time.UTC)) {
		t.Errorf("FloorIn across a DST change = %v", got)
	}
	if got := FloorIn(at, time.Hour, nil); !got.Equal(time.Date(2024, 3, 10, 7, 0, 0, 0, time.UTC)) {
		t.Errorf("FloorIn(nil) = %v", got)
	}
	if got := alignToStep(datasource.TimeRange{From: t0.Add(time.Minute), To: t0.Add(2 * time.Minute)}, time.Hour, time.UTC); got != (datasource.TimeRange{From: t0, To: t0.Add(time.Hour)}) {
		t.Errorf("alignToStep of a short range = %v", got)
	}
	if QueryStep(time.Second, 0, 0) != time.Second || QueryStep(time.Second, time.Minute, 2) != 2*time.Minute {
		t.Error("QueryStep")
	}
}

func TestPanelKindIsRangeWhenAVisibleQueryOrExpressionIsRange(t *testing.T) {
	t.Parallel()
	cases := []struct {
		p    spec.Panel
		want Kind
	}{
		{panel("p", spec.Timeseries, "x", q("A", "up")), KindRange},
		{panel("p", spec.Timeseries, "x", spec.Query{Ref: "A", Query: "up", Instant: true}), KindInstant},
		{panel("p", spec.Table, "x", q("A", "up")), KindInstant},
		{panel("p", spec.Timeseries, "x", spec.Query{Ref: "A", Query: "up", Hide: true}), KindInstant},
		{panel("p", spec.Timeseries, "x", spec.Query{Ref: "A", Query: "up", Hide: true}, mathQ("B", "$A")), KindRange},
	}
	for i, c := range cases {
		if got := PanelKind(&c.p); got != c.want {
			t.Errorf("case %d: PanelKind = %s, want %s", i, got, c.want)
		}
	}
}

func TestAcquireUpstreamBoundedAnswersBusyAfterTheWait(t *testing.T) {
	t.Parallel()
	slots := NewSlots(map[string]int{"prom": 1}, nil)
	r := NewRunner(newRegistry(t), quiet(), WithSlots(slots), WithUpstreamWait(time.Millisecond))
	if r.UpstreamWait() != time.Millisecond || r.Registry() == nil || (*Runner)(nil).Registry() != nil {
		t.Fatal("accessors")
	}
	release, err := r.AcquireUpstreamBounded(context.Background(), "prom")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.AcquireUpstreamBounded(context.Background(), "prom"); !errors.Is(err, ErrUpstreamBusy) {
		t.Errorf("err = %v, want busy", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.AcquireUpstreamBounded(ctx, "prom"); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want canceled", err)
	}
	release()
	if usage := slots.Usage(context.Background()); !reflect.DeepEqual(usage, []SlotUsage{{Datasource: "prom", Limit: 1}}) {
		t.Errorf("Usage = %+v", usage)
	}
}

func TestSlotsShareTheTotalAndWakeWaiters(t *testing.T) {
	t.Parallel()
	s := NewSlots(nil, func(total int) int { return total / 4 })
	s.SetTotal(context.Background(), "a", 4)
	release, err := s.Acquire(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, err := s.Acquire(ctx, "a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second acquire = %v", err)
	}
	got := make(chan error, 1)
	go func() {
		r, err := s.Acquire(context.Background(), "a")
		if err == nil {
			r()
		}
		got <- err
	}()
	s.SetTotal(context.Background(), "a", 8)
	if err := <-got; err != nil {
		t.Fatal(err)
	}
	release()
	s.SetTotal(context.Background(), "a", 0)
	if usage := s.Usage(context.Background()); !reflect.DeepEqual(usage, []SlotUsage{}) {
		t.Errorf("Usage = %+v", usage)
	}
	if s.limit(context.Background(), "b") != DefaultMaxConcurrentQueries/4 {
		t.Errorf("default limit = %d", s.limit(context.Background(), "b"))
	}
	full := NewSlots(nil, nil)
	for range maxUpstreamCalls {
		if _, err := full.Acquire(context.Background(), "x"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := full.Acquire(ctx, "y"); err == nil {
		t.Error("the process limit did not hold")
	}
}

func TestClassifyMapsEveryErrorKind(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err    error
		status int
		code   string
		msg    string
	}{
		{nil, 200, "", ""},
		{context.Canceled, 0, "canceled", "request canceled"},
		{ErrInvalidRequest, 400, "invalid_request", "invalid request"},
		{datasource.Errorf(datasource.ErrRangeInFuture, "later"), 422, "time_range_in_future", "invalid query: later"},
		{datasource.Errorf(datasource.ErrRangeTooLong, "long"), 422, "time_range_too_long", "query limit exceeded: long"},
		{datasource.Errorf(datasource.ErrInvalidQuery, "x"), 422, "query_invalid", "invalid query: x"},
		{datasource.Errorf(datasource.ErrForbiddenQuery, "x"), 422, "query_forbidden", "query not allowed: x"},
		{expr.ErrExpression, 422, "expression_error", "expression failed"},
		{datasource.Errorf(datasource.ErrLimitExceeded, "x"), 422, "limit_exceeded", "query limit exceeded: x"},
		{datasource.Errorf(datasource.ErrTimeout, "x"), 504, "query_timeout", "query timed out: x"},
		{context.DeadlineExceeded, 504, "query_timeout", "query timed out"},
		{datasource.Errorf(datasource.ErrUnavailable, "x"), 502, "datasource_unavailable", "datasource unavailable: x"},
		{datasource.Errorf(datasource.ErrNotFound, "x"), 404, "not_found", "not found: x"},
		{ErrPanelNotFound, 404, "panel_not_found", "panel not found"},
		{ErrUnknownDatasource, 422, "unknown_datasource", "unknown datasource"},
		{ErrUnknownVariable, 400, "invalid_request", "unknown variable"},
		{ErrUpstreamBusy, 429, "too_many_requests", upstreamBusyMessage},
		{ErrVariableEmpty, 422, "variable_empty", "variable has no values"},
		{errors.New("secret"), 500, "internal", "internal error"},
	}
	for _, c := range cases {
		status, code, msg := Classify(c.err)
		if status != c.status || code != c.code || msg != c.msg {
			t.Errorf("Classify(%v) = %d %s %q", c.err, status, code, msg)
		}
	}
}

func TestPanelRangeAppliesTimeFromAndTimeShift(t *testing.T) {
	t.Parallel()
	now := t0.Add(10 * time.Hour)
	opts := spec.TimeOptions{Location: time.UTC, NowDelay: time.Minute}
	cases := []struct {
		from, shift string
		want        datasource.TimeRange
	}{
		{"", "", hour},
		{"now-2h", "", datasource.TimeRange{From: now.Add(-2*time.Hour - time.Minute), To: now.Add(-time.Minute)}},
		{"", "1d", datasource.TimeRange{From: t0.Add(-24 * time.Hour), To: t0.Add(-23 * time.Hour)}},
		{"bad", "bad", hour},
	}
	for _, c := range cases {
		p := &spec.Panel{TimeFrom: c.from, TimeShift: c.shift}
		if got := PanelRange(p, hour, now, opts); got != c.want {
			t.Errorf("%q/%q: %v, want %v", c.from, c.shift, got, c.want)
		}
	}
}

func TestHigherRanksNumbersAboveNaNAndNaNAboveNonNumbers(t *testing.T) {
	t.Parallel()
	nan := math.NaN()
	cases := []struct {
		a, b any
		want bool
	}{
		{2.0, 1.0, true},
		{1.0, 2.0, false},
		{"x", 1.0, false},
		{nan, 1.0, false},
		{nan, "x", true},
		{1.0, nan, true},
		{1.0, "x", true},
	}
	for _, c := range cases {
		if got := higher(c.a, c.b); got != c.want {
			t.Errorf("higher(%v, %v) = %v", c.a, c.b, got)
		}
	}
}

func TestAnExpressionFailsWithItsInputsTimeoutOrItsOwnError(t *testing.T) {
	t.Parallel()
	prom := &fakeDS{typ: "prometheus", frames: func(q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
		if q.Text == "slow" {
			return nil, context.DeadlineExceeded
		}
		return []datasource.Frame{series(nil, r.From, 2.0)}, nil
	}}
	r := newRunner(t, nil, inst("prom", prom))
	p := panel("p", spec.Table, "prom",
		spec.Query{Ref: "A", Query: "up", Hide: true},
		spec.Query{Ref: "S", Query: "slow", Hide: true},
		mathQ("B", "$S * 2"),
		mathQ("C", "$A +"),
	)
	_, _, errs, err := r.runQueries(viewer(), Request{Dashboard: dash([]spec.Panel{p}), PanelID: "p", Range: hour, MaxDataPoints: 60, Selections: map[string]Selection{}}, newVarState(), true)
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(errs[2], context.DeadlineExceeded) || !errors.Is(errs[3], expr.ErrExpression) {
		t.Errorf("errs = %v", errs)
	}
}

func TestRunPanelSendsANamedZoneAndRefusesASelectedDatasourceOfTheWrongType(t *testing.T) {
	t.Parallel()
	prom := &fakeDS{typ: "prometheus"}
	r := NewRunner(newRegistry(t, inst("prom", prom), inst("loki", &fakeDS{typ: "loki"})), nil, WithSlots(NewSlots(nil, nil)))
	d := dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up"))})
	if _, err := run(t, r, Request{Dashboard: d, PanelID: "p", Zone: time.FixedZone("Here", 3600)}); err != nil {
		t.Fatal(err)
	}
	if got := prom.seen()[0].TimeZone; got != "Here" {
		t.Errorf("time zone = %q", got)
	}
	byVar := dash([]spec.Panel{panel("p", spec.Table, "${ds}", q("A", "up"))}, spec.Variable{Name: "ds", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus})
	_, err := run(t, r, Request{Dashboard: byVar, PanelID: "p", Selections: map[string]Selection{"ds": {Values: []string{"loki"}}}})
	if err == nil || err.Error() != `invalid request: variable "ds" has a value that is not one of its datasources` {
		t.Errorf("err = %v", err)
	}
}

func TestGroupByOnlyAppliesToItsOwnDatasource(t *testing.T) {
	t.Parallel()
	prom := &fakeDS{typ: "prometheus"}
	r := newRunner(t, nil, inst("prom", prom), inst("prom2", &fakeDS{typ: "prometheus"}))
	d := dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up"))},
		spec.Variable{Name: "gb", Type: spec.GroupByVariable, Datasource: "prom2"},
		spec.Variable{Name: "mine", Type: spec.GroupByVariable, Datasource: "prom"},
	)
	if _, err := run(t, r, Request{Dashboard: d, PanelID: "p", Selections: map[string]Selection{"gb": {Values: []string{"job"}}, "mine": {Values: []string{"env"}}}}); err != nil {
		t.Fatal(err)
	}
	if got := prom.seen()[0].GroupBy; !reflect.DeepEqual(got, []string{"env"}) {
		t.Errorf("group by = %v", got)
	}
}

func TestACanceledCallAndAnUnexpectedUpstreamFailure(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	failing := &fakeDS{typ: "prometheus", frames: func(datasource.Query, datasource.TimeRange) ([]datasource.Frame, error) {
		return nil, errors.New("boom")
	}}
	r := NewRunner(newRegistry(t, inst("prom", failing)), slog.New(slog.NewTextHandler(&logs, nil)), WithSlots(NewSlots(nil, nil)))
	d := dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up"))})
	if _, err := run(t, r, Request{Dashboard: d, PanelID: "p"}); err == nil || err.Error() != "boom" {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(logs.String(), `msg="datasource call failed" subject=`) || !strings.Contains(logs.String(), "error_code=internal") {
		t.Errorf("logs = %s", logs.String())
	}
	ctx, cancel := context.WithCancel(viewer())
	cancel()
	if _, err := r.RunPanel(ctx, Request{Dashboard: d, PanelID: "p", Range: hour, MaxDataPoints: 60}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: err = %v", err)
	}
}

func TestAnExemplarFetchCanceledWithItsCallerFailsTheQuery(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(viewer())
	r := newRunner(t, nil, inst("prom", exemplarDS{&fakeDS{typ: "prometheus"}, func() ([]datasource.Frame, error) {
		cancel()
		return nil, context.Canceled
	}}))
	p := panel("p", spec.Timeseries, "prom", spec.Query{Ref: "A", Query: "up", Exemplar: true})
	if _, err := r.RunPanel(ctx, Request{Dashboard: dash([]spec.Panel{p}), PanelID: "p", Range: hour, MaxDataPoints: 60, Exemplars: true}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestFloorInKeepsTheFirstOfARepeatedHour(t *testing.T) {
	t.Parallel()
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2024, 10, 27, 0, 20, 0, 0, time.UTC)
	if got, want := FloorIn(at, time.Hour, london), time.Date(2024, 10, 27, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("FloorIn = %v, want %v", got, want)
	}
}

func TestTwoWorkspacesNeverShareAnAppDatasourceSlot(t *testing.T) {
	t.Parallel()
	mine := workspace.With(context.Background(), workspace.Default())
	theirs := workspace.With(context.Background(), workspace.Workspace{ID: uuid.New()})
	s := NewSlots(nil, nil)
	s.SetTotal(mine, "app", 1)
	s.SetTotal(theirs, "app", 1)
	release, err := s.Acquire(mine, "app")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	short, cancel := context.WithTimeout(mine, 10*time.Millisecond)
	defer cancel()
	if _, err := s.Acquire(short, "app"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a second call in the same workspace = %v, want to wait", err)
	}
	other, err := s.Acquire(theirs, "app")
	if err != nil {
		t.Fatalf("a call in another workspace waited for the first one's slot: %v", err)
	}
	other()
	if usage := s.Usage(theirs); !reflect.DeepEqual(usage, []SlotUsage{{Datasource: "app", Limit: 1}}) {
		t.Errorf("the other workspace's usage = %+v", usage)
	}
	if usage := s.Usage(mine); !reflect.DeepEqual(usage, []SlotUsage{{Datasource: "app", InUse: 1, Limit: 1}}) {
		t.Errorf("the first workspace's usage = %+v", usage)
	}
	if usage := s.UsageOfEveryWorkspace(); !reflect.DeepEqual(usage, []SlotUsage{{Datasource: "app", InUse: 1, Limit: 2}}) {
		t.Errorf("usage of every workspace = %+v", usage)
	}
}

func TestAServerOwnedDatasourceHasOneTotalForEveryWorkspace(t *testing.T) {
	t.Parallel()
	mine := workspace.With(context.Background(), workspace.Default())
	theirs := workspace.With(context.Background(), workspace.Workspace{ID: uuid.New()})
	s := NewSlots(map[string]int{"prom": 1}, nil)
	release, err := s.Acquire(mine, "prom")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	short, cancel := context.WithTimeout(theirs, 10*time.Millisecond)
	defer cancel()
	if _, err := s.Acquire(short, "prom"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a call in another workspace = %v, want to wait for the shared total", err)
	}
	for _, ctx := range []context.Context{mine, theirs} {
		if usage := s.Usage(ctx); !reflect.DeepEqual(usage, []SlotUsage{{Datasource: "prom", InUse: 1, Limit: 1}}) {
			t.Errorf("usage = %+v", usage)
		}
	}
	if usage := s.UsageOfEveryWorkspace(); !reflect.DeepEqual(usage, []SlotUsage{{Datasource: "prom", InUse: 1, Limit: 1}}) {
		t.Errorf("usage of every workspace = %+v", usage)
	}
	s.SetOwnedTotal("z", 2)
	if s.limit(mine, "z") != 2 || s.limit(theirs, "z") != 2 {
		t.Error("a limit the server owns did not reach every workspace")
	}
}

func TestTwoWorkspacesTogetherCannotExceedTheProcessLimit(t *testing.T) {
	t.Parallel()
	mine := workspace.With(context.Background(), workspace.Default())
	theirs := workspace.With(context.Background(), workspace.Workspace{ID: uuid.New()})
	s := NewSlots(nil, nil)
	for i := range maxUpstreamCalls {
		ctx := mine
		if i%2 == 1 {
			ctx = theirs
		}
		if _, err := s.Acquire(ctx, "x"); err != nil {
			t.Fatal(err)
		}
	}
	for _, ctx := range []context.Context{mine, theirs} {
		short, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
		if _, err := s.Acquire(short, "y"); err == nil {
			t.Error("a workspace went past the process limit the other already filled")
		}
		cancel()
	}
}
