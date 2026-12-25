package alertrules

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/signals"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

type fakeSignals struct {
	access datasource.Access
	values map[string]float64
	cut    bool
	err    error
	now    time.Time
}

func (f *fakeSignals) CheckSeries(ctx context.Context, uid, _ string) error {
	f.access, _ = datasource.AccessFrom(ctx)
	if uid != "prom" {
		return errors.New("registry is down")
	}
	return nil
}

func (f *fakeSignals) Series(context.Context, signals.SeriesRequest) (signals.SeriesAnswer, error) {
	out := signals.SeriesAnswer{Truncated: f.cut, ByService: map[string][]signals.Point{"stale": {{At: f.now.Add(-time.Hour), Value: 99}}}}
	for service, value := range f.values {
		out.ByService[service] = []signals.Point{{At: f.now, Value: value}}
	}
	return out, f.err
}

type env struct {
	t     *testing.T
	d     *dbtest.Database
	reads *fakeSignals
	rules *Service
	as    auth.Principal
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.New(t)
	row, err := d.Queries().CreateServiceAccount(t.Context(), dbsqlc.CreateServiceAccountParams{Name: "deployer", Role: string(auth.RoleEditor)})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, d: d, reads: &fakeSignals{now: time.Now().UTC().Add(time.Minute)}}
	e.rules = New(Deps{DB: d.DB, Alerts: alerts.New(d.DB, folders.NewAccess(d.DB)), Signals: e.reads, Logger: slog.New(slog.DiscardHandler), Now: func() time.Time { return e.reads.now }})
	e.as = auth.Principal{Kind: auth.KindServiceAccount, ID: row.ID.String(), Name: "deployer", Role: auth.RoleEditor}
	return e
}

func errorsAbove5(changes ...func(*Input)) Input {
	in := Input{
		Name: new("Errors"), Kind: KindServiceSignal, Source: json.RawMessage(`{"datasource_uid":"prom","signal":"error_rate"}`),
		Comparison: new(ComparisonAbove), Threshold: new(5.0), Severity: new("Critical"),
	}
	for _, change := range changes {
		change(&in)
	}
	return in
}

func (e *env) make(changes ...func(*Input)) Rule {
	e.t.Helper()
	made, err := e.rules.Create(e.t.Context(), e.as, errorsAbove5(changes...))
	if err != nil {
		e.t.Fatal(err)
	}
	return made
}

func (e *env) check(after time.Duration, values map[string]float64) Rule {
	e.t.Helper()
	e.reads.now, e.reads.values = e.reads.now.Add(after), values
	if err := e.rules.CheckDue(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
	rules, err := e.rules.List(e.t.Context())
	if err != nil || len(rules) != 1 {
		e.t.Fatalf("rules = %v, %v", rules, err)
	}
	return rules[0]
}

func (e *env) alerts() []string {
	e.t.Helper()
	page, err := e.rules.alerts.List(e.t.Context(), alerts.Query{Limit: 50})
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, a := range page.Alerts {
		out = append(out, strings.Join([]string{a.Source.Kind, a.Source.Name, a.Title, a.Service, a.Severity, a.State, a.Summary}, "|"))
	}
	slices.Sort(out)
	return out
}

func (e *env) wantAlerts(want ...string) {
	e.t.Helper()
	if got := e.alerts(); !slices.Equal(got, want) {
		e.t.Fatalf("alerts = %q, want %q", got, want)
	}
}

const (
	checkoutFiring   = "alert_rule|Errors|Errors|checkout|critical|firing|Error rate is 7%. The rule fires when it is above 5%."
	checkoutResolved = "alert_rule|Errors|Errors|checkout|critical|resolved|Error rate is 7%. The rule fires when it is above 5%."
)

func TestARuleOpensAndResolvesOneAlertForEachService(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	made := e.make(func(in *Input) { in.HoldSeconds = new(60) })
	if made.State != StateActive || made.Interval != time.Minute || made.CreatedBy.Name != "deployer" || made.Severity != "critical" {
		t.Errorf("new rule = %+v", made)
	}
	if e.reads.access.By.Role != auth.RoleViewer || e.reads.access.Audience != datasource.AudienceEveryone {
		t.Errorf("the rule reads as %+v, want what everyone can read", e.reads.access)
	}

	if got := e.check(0, map[string]float64{"checkout": 7, "cart": 1}); got.Status != StatusPending || len(got.Series) != 1 {
		t.Fatalf("first check = %+v", got)
	}
	e.wantAlerts()
	if got := e.check(time.Minute, map[string]float64{"checkout": 7, "cart": 9}); got.Status != StatusFiring || len(got.Series) != 2 {
		t.Fatalf("second check = %+v", got)
	}
	e.wantAlerts(checkoutFiring)
	e.check(time.Minute, map[string]float64{"checkout": 7})
	e.wantAlerts(checkoutFiring)
	if got := e.check(time.Minute-time.Millisecond, map[string]float64{"checkout": 1}); got.Status != StatusOK {
		t.Fatalf("last check = %+v", got)
	}
	if got := e.alerts(); len(got) != 1 || !strings.Contains(got[0], "|resolved|Error rate is 1%.") {
		t.Errorf("alerts = %q", got)
	}
}

func TestAFailedReadKeepsTheAlertsAndSaysWhy(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.make()
	e.check(0, map[string]float64{"checkout": 7})
	e.reads.err = errors.New("prometheus is down")
	if got := e.check(time.Minute, nil); got.Status != StatusError || got.Problem != ProblemReadFailed {
		t.Errorf("rule = %+v", got)
	}
	e.wantAlerts(checkoutFiring)
	e.reads.err, e.reads.cut = nil, true
	if got := e.check(time.Minute, map[string]float64{"cart": 1}); got.Status != StatusError || got.Problem != ProblemTooManySeries {
		t.Errorf("rule on a cut answer = %+v", got)
	}
	e.wantAlerts(checkoutFiring)
	e.reads.cut = false
	many := map[string]float64{}
	for i := range MaxSeries + 1 {
		many[strings.Repeat("s", i+1)] = 9
	}
	if got := e.check(time.Minute, many); got.Status != StatusError || got.Problem != ProblemTooManySeries || len(got.Series) != 1 {
		t.Errorf("rule on too many series = %+v", got)
	}
	e.wantAlerts(checkoutFiring)
	e.reads.err = signals.ErrNoData
	if got := e.check(time.Minute, nil); got.Status != StatusNoData || got.Problem != "" {
		t.Errorf("rule = %+v", got)
	}
	e.wantAlerts(checkoutResolved)
}

func TestARuleThatDoesNotHoldTogetherIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	source := func(raw string) func(*Input) { return func(in *Input) { in.Source = json.RawMessage(raw) } }
	for name, change := range map[string]func(*Input){
		"no name":          func(in *Input) { in.Name = nil },
		"blank name":       func(in *Input) { in.Name = new(" ") },
		"two-line name":    func(in *Input) { in.Name = new("two\nlines") },
		"kind":             func(in *Input) { in.Kind = "query" },
		"comparison":       func(in *Input) { in.Comparison = new("equal") },
		"below everything": func(in *Input) { in.Comparison = new(ComparisonBelow) },
		"threshold":        func(in *Input) { in.Threshold = new(1e13) },
		"hold":             func(in *Input) { in.HoldSeconds = new(-1) },
		"interval":         func(in *Input) { in.IntervalSeconds = new(59) },
		"long interval":    func(in *Input) { in.IntervalSeconds = new(99999999999) },
		"state":            func(in *Input) { in.State = new("off") },
		"severity":         func(in *Input) { in.Severity = new(strings.Repeat("x", 41)) },
		"signal":           source(`{"datasource_uid":"prom","signal":"cpu"}`),
		"no datasource":    source(`{"signal":"error_rate"}`),
		"service":          source(`{"datasource_uid":"prom","signal":"error_rate","service":"a\"b"}`),
		"query text":       source(`{"datasource_uid":"prom","signal":"error_rate","query":"up"}`),
	} {
		var refused *InvalidInputError
		if _, err := e.rules.Create(t.Context(), e.as, errorsAbove5(change)); !errors.As(err, &refused) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
	if _, err := e.rules.Create(t.Context(), e.as, errorsAbove5(source(`{"datasource_uid":"gone","signal":"error_rate"}`))); err == nil {
		t.Error("a rule on a datasource that could not be looked up was saved")
	}
}

func TestAMissingSeriesResolvesOnlyWhenHighValuesAreWatchedFor(t *testing.T) {
	t.Parallel()
	now := time.Now()
	firing := []Series{{Labels: map[string]string{"service": "a"}, State: StatusFiring, Since: now.Add(-time.Hour)}}
	pending := []Series{{Labels: map[string]string{"service": "a"}, State: StatusPending, Since: now}}
	for _, c := range []struct {
		comparison     string
		before         []Series
		kept, resolved int
	}{
		{ComparisonAbove, firing, 0, 1},
		{ComparisonBelow, firing, 1, 0},
		{ComparisonBelow, pending, 0, 0},
	} {
		kept, resolved := advance(c.before, Condition{Comparison: c.comparison}, nil, now)
		if len(kept) != c.kept || len(resolved) != c.resolved {
			t.Errorf("%s: kept %v, resolved %v", c.comparison, kept, resolved)
		}
	}
}
