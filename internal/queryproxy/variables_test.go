package queryproxy

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/pkg/spec"
)

func varsRunner(t *testing.T, opts ...RunnerOption) (*Runner, *fakeDS) {
	t.Helper()
	prom := &fakeDS{typ: "prometheus", values: func(q datasource.Query) ([]string, error) {
		switch {
		case q.Text == "fail":
			return nil, datasource.Errorf(datasource.ErrUnavailable, "down")
		case q.Text == "none":
			return []string{}, nil
		case q.Text == "blank":
			return []string{"", ""}, nil
		case q.Text == "many":
			out := make([]string, 1100)
			for i := range out {
				out[i] = fmt.Sprintf("v%04d", i)
			}
			return out, nil
		case strings.HasPrefix(q.Text, "of "):
			return []string{q.Variables[0].Values[0] + "-1", q.Variables[0].Values[0] + "-2"}, nil
		}
		return []string{"b", "a", "c"}, nil
	}}
	return newRunner(t, opts,
		inst("prom", prom), inst("prom2", &fakeDS{typ: "prometheus"}), inst("loki", &fakeDS{typ: "loki"}),
		inst("ch", &fakeDS{typ: "clickhouse"}),
	), prom
}

func values(t *testing.T, r *Runner, d *spec.Dashboard, name string, earlier map[string]Selection) ([]string, bool, error) {
	t.Helper()
	options, truncated, err := r.VariableValues(viewer(), d, name, hour, earlier, datasource.QueryUser{})
	return spec.OptionValues(options), truncated, err
}

func TestVariableValuesListEachVariableType(t *testing.T) {
	t.Parallel()
	r, _ := varsRunner(t)
	vars := []spec.Variable{
		{Name: "custom", Type: spec.CustomVariable, Options: spec.PlainOptions("x", "y")},
		{Name: "const", Type: spec.ConstantVariable, Value: "k"},
		{Name: "text", Type: spec.TextboxVariable},
		{Name: "iv", Type: spec.IntervalVariable, Auto: true, Options: spec.PlainOptions("1m")},
		{Name: "iv2", Type: spec.IntervalVariable, Options: spec.PlainOptions("1m")},
		{Name: "ds", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus},
		{Name: "ds2", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Regex: "/2$/"},
		{Name: "q", Type: spec.QueryVariable, Datasource: "prom", Query: "names", Sort: "alpha"},
		{Name: "re", Type: spec.QueryVariable, Datasource: "prom", Query: "names", Regex: "/[ab]/"},
		{Name: "static", Type: spec.QueryVariable, Refresh: spec.RefreshNever, StaticOptions: []spec.StaticOption{{Text: "S", Value: "s"}}},
		{Name: "many", Type: spec.QueryVariable, Datasource: "prom", Query: "many"},
		{Name: "dsq", Type: spec.QueryVariable, Datasource: "${ds}", Query: "names"},
		{Name: "chained", Type: spec.QueryVariable, Datasource: "prom", Query: "of $custom"},
	}
	d := dash(nil, vars...)
	cases := map[string][]string{
		"custom": {"x", "y"}, "const": {"k"}, "text": {}, "iv": {spec.SelectAuto, "1m"}, "iv2": {"1m"},
		"ds": {"prom", "prom2"}, "ds2": {"prom2"}, "q": {"a", "b", "c"}, "re": {"b", "a"}, "static": {"s"},
		"dsq": {"b", "a", "c"}, "chained": {"x-1", "x-2"},
	}
	for name, want := range cases {
		got, truncated, err := values(t, r, d, name, nil)
		if err != nil || truncated || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, %v, %v; want %v", name, got, truncated, err, want)
		}
	}
	got, truncated, err := values(t, r, d, "many", nil)
	if err != nil || !truncated || len(got) != maxVariableResults {
		t.Errorf("many = %d values, %v, %v", len(got), truncated, err)
	}
	got, _, _ = values(t, r, d, "chained", map[string]Selection{"custom": {Values: []string{"y"}}})
	if !reflect.DeepEqual(got, []string{"y-1", "y-2"}) {
		t.Errorf("chained after y = %v", got)
	}
}

func TestVariableValuesRefuseWhatCannotBeListed(t *testing.T) {
	t.Parallel()
	r, _ := varsRunner(t)
	vars := []spec.Variable{
		{Name: "ad", Type: spec.AdhocVariable, Datasource: "prom"},
		{Name: "nods", Type: spec.QueryVariable, Query: "x"},
		{Name: "fail", Type: spec.QueryVariable, Datasource: "prom", Query: "fail"},
		{Name: "adref", Type: spec.QueryVariable, Datasource: "prom", Query: "x $ad"},
		{Name: "badre", Type: spec.QueryVariable, Datasource: "prom", Query: "x", Regex: "/(/"},
		{Name: "gone", Type: spec.QueryVariable, Datasource: "nope", Query: "x"},
		{Name: "custom", Type: spec.CustomVariable, Options: spec.PlainOptions("x")},
	}
	d := dash(nil, vars...)
	only := func(name string) *spec.Dashboard {
		for _, v := range vars {
			if v.Name == name {
				return dash(nil, vars[0], v)
			}
		}
		return d
	}
	cases := map[string]string{
		"ad":    `invalid request: adhoc variable "ad" has no value list`,
		"nods":  `invalid query: variable "nods" has no datasource`,
		"fail":  "datasource unavailable: down",
		"adref": `invalid query: a variable query cannot use adhoc variable "ad"`,
		"badre": `invalid request: variable "badre" has an invalid regex`,
		"gone":  `unknown datasource: "nope": datasource not visible`,
		"zz":    `unknown variable: "zz"`,
	}
	for name, want := range cases {
		_, _, err := values(t, r, only(name), name, nil)
		if err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %s", name, err, want)
		}
	}
	for earlier, want := range map[string]string{
		"zz":    `unknown variable: "zz"`,
		"badre": `invalid request: variable "badre" cannot be selected here`,
	} {
		_, _, err := values(t, r, only("badre"), "badre", map[string]Selection{earlier: {Values: []string{"x"}}})
		if err == nil || err.Error() != want {
			t.Errorf("earlier %s: err = %v, want %s", earlier, err, want)
		}
	}
	_, _, err := r.VariableValues(viewer(), only("fail"), "fail", datasource.TimeRange{}, nil, datasource.QueryUser{})
	if !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("zero range: err = %v", err)
	}
}

func TestQueryVariableValuesAreCachedPerQueryAndRange(t *testing.T) {
	t.Parallel()
	r, prom := varsRunner(t, WithValueCache())
	d := dash(nil,
		spec.Variable{Name: "q", Type: spec.QueryVariable, Datasource: "prom", Query: "names ${__user.login} $__dashboard"},
		spec.Variable{Name: "f", Type: spec.QueryVariable, Datasource: "prom", Query: "fail"},
	)
	for _, user := range []string{"a", "a", "b"} {
		options, _, err := r.VariableValues(viewer(), d, "q", hour, nil, datasource.QueryUser{Login: user})
		if err != nil || len(options) != 3 {
			t.Fatalf("VariableValues = %v, %v", options, err)
		}
	}
	if n := len(prom.seen()); n != 2 {
		t.Errorf("%d upstream calls, want one per user", n)
	}
	if _, _, err := r.VariableValues(viewer(), d, "f", hour, nil, datasource.QueryUser{}); err == nil {
		t.Error("a failing fetch was not reported")
	}
	chained := dash(nil,
		spec.Variable{Name: "c", Type: spec.CustomVariable, IncludeAll: true, Multi: true, Options: spec.PlainOptions("x", "y")},
		spec.Variable{Name: "of", Type: spec.QueryVariable, Datasource: "prom", Query: "of $c"},
	)
	before := len(prom.seen())
	for _, c := range []Selection{{Values: []string{"x"}}, {Values: []string{"y"}}, {All: true}, {Values: []string{"x"}}} {
		if _, _, err := r.VariableValues(viewer(), chained, "of", hour, map[string]Selection{"c": c}, datasource.QueryUser{}); err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	if n := len(prom.seen()) - before; n != 3 {
		t.Errorf("%d upstream calls, want one per selection of the earlier variable", n)
	}
}

func TestDefaultsPickEachVariablesDefault(t *testing.T) {
	t.Parallel()
	r, _ := varsRunner(t)
	vars := []spec.Variable{
		{Name: "const", Type: spec.ConstantVariable, Value: "k"},
		{Name: "text", Type: spec.TextboxVariable, Default: &spec.Selection{Values: []string{"hello"}}},
		{Name: "ad", Type: spec.AdhocVariable, Datasource: "prom", Default: &spec.Selection{Filters: []spec.AdhocFilter{{Key: "job", Operator: "=", Value: "api"}, {Key: "env", Operator: "!=", Value: "dev", Condition: datasource.AdhocOr}}}},
		{Name: "ad0", Type: spec.AdhocVariable, Datasource: "prom"},
		{Name: "gb", Type: spec.GroupByVariable, Datasource: "prom", Default: &spec.Selection{Values: []string{"job"}}},
		{Name: "gb0", Type: spec.GroupByVariable, Datasource: "prom"},
		{Name: "all", Type: spec.CustomVariable, IncludeAll: true, Options: spec.PlainOptions("x")},
		{Name: "allDefault", Type: spec.CustomVariable, IncludeAll: true, Multi: true, Options: spec.PlainOptions("x"), Default: &spec.Selection{Values: []string{spec.SelectAll}}},
		{Name: "listed", Type: spec.CustomVariable, Multi: true, Options: spec.PlainOptions("x", "y"), Default: &spec.Selection{Values: []string{"y", "x"}}},
		{Name: "first", Type: spec.QueryVariable, Datasource: "prom", Query: "names"},
		{Name: "iv", Type: spec.IntervalVariable, Options: spec.PlainOptions("5m"), Default: &spec.Selection{Values: []string{"5m"}}},
		{Name: "ivAuto", Type: spec.IntervalVariable, Auto: true},
		{Name: "ivFirst", Type: spec.IntervalVariable, Options: spec.PlainOptions("1m", "2m")},
		{Name: "ds", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Default: &spec.Selection{Values: []string{"prom2"}}},
		{Name: "dsFirst", Type: spec.DatasourceVariable, DatasourceType: spec.Loki},
	}
	got, err := r.Defaults(viewer(), dash(nil, vars...), hour, map[string]Selection{"ad0": {Values: []string{""}}}, datasource.QueryUser{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Selection{
		"const": {Values: []string{"k"}}, "text": {Values: []string{"hello"}},
		"ad":  {Values: []string{"job|=|api", "|env|!=|dev"}},
		"ad0": {}, "gb": {Values: []string{"job"}}, "gb0": {},
		"all": {All: true}, "allDefault": {All: true}, "listed": {Values: []string{"y", "x"}},
		"first": {Values: []string{"b"}}, "iv": {Values: []string{"5m"}}, "ivAuto": {Values: []string{spec.SelectAuto}},
		"ivFirst": {Values: []string{"1m"}}, "ds": {Values: []string{"prom2"}}, "dsFirst": {Values: []string{"loki"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Defaults =\n%+v\nwant\n%+v", got, want)
	}
	for _, v := range []spec.Variable{
		{Name: "missing", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Default: &spec.Selection{Values: []string{"loki"}}},
		{Name: "empty", Type: spec.QueryVariable, Datasource: "prom", Query: "none"},
		{Name: "noTempo", Type: spec.DatasourceVariable, DatasourceType: spec.Tempo},
	} {
		_, err := r.Defaults(viewer(), dash(nil, v), hour, nil, datasource.QueryUser{})
		if !errors.Is(err, ErrVariableEmpty) {
			t.Errorf("%s: err = %v, want variable empty", v.Name, err)
		}
	}
	sel, err := r.Selected(viewer(), dash(nil, vars...), "ds", hour, nil, datasource.QueryUser{})
	if err != nil || !reflect.DeepEqual(sel, Selection{Values: []string{"prom2"}}) {
		t.Errorf("Selected = %+v, %v", sel, err)
	}
	if _, err := r.Selected(viewer(), dash(nil, vars...), "zz", hour, nil, datasource.QueryUser{}); !errors.Is(err, ErrUnknownVariable) {
		t.Errorf("Selected(zz) = %v", err)
	}
	if _, err := r.Selected(viewer(), dash(nil, vars...), "const", hour, map[string]Selection{"const": {Values: []string{"no"}}}, datasource.QueryUser{}); err == nil {
		t.Error("Selected took a wrong constant")
	}
}

func TestSelectionsAreChecked(t *testing.T) {
	t.Parallel()
	r, _ := varsRunner(t)
	vars := []spec.Variable{
		{Name: "c", Type: spec.CustomVariable, Options: spec.PlainOptions("x", "y", "2")},
		{Name: "m", Type: spec.CustomVariable, Multi: true, AllowCustomValue: true, Options: spec.PlainOptions("x")},
		{Name: "k", Type: spec.ConstantVariable, Value: "k"},
		{Name: "t", Type: spec.TextboxVariable},
		{Name: "ad", Type: spec.AdhocVariable, Datasource: "prom"},
		{Name: "adch", Type: spec.AdhocVariable, Datasource: "ch"},
		{Name: "gb", Type: spec.GroupByVariable, Datasource: "prom"},
		{Name: "ds", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus},
		{Name: "dsre", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Regex: "/$c/"},
	}
	d := dash(nil, vars...)
	many := make([]string, maxSelectionValues+1)
	for i := range many {
		many[i] = "v"
	}
	filters := make([]string, maxAdhocFilters+1)
	for i := range filters {
		filters[i] = "a|=|b"
	}
	groups := make([]string, spec.MaxGroupByKeys+1)
	for i := range groups {
		groups[i] = "job"
	}
	cases := []struct {
		name string
		sel  Selection
		want string
	}{
		{"c", Selection{All: true}, `variable "c" does not allow All`},
		{"c", Selection{}, `variable "c" has no value selected`},
		{"c", Selection{Values: []string{"x", "y"}}, `variable "c" does not allow multiple values`},
		{"c", Selection{Values: []string{"z"}}, `variable "c" has a value that is not one of its options`},
		{"m", Selection{Values: many}, `variable "m" has more than 100 values`},
		{"m", Selection{Values: []string{"a\x01"}}, `variable "m" has a value with a control character`},
		{"m", Selection{Values: []string{strings.Repeat("a", maxSelectionValueBytes+1)}}, `variable "m" has a value longer than 1024 bytes`},
		{"k", Selection{Values: []string{"no"}}, `variable "k" is a constant and accepts only its own value`},
		{"t", Selection{Values: []string{"a", "b"}}, `variable "t" takes exactly one value`},
		{"t", Selection{Values: []string{"\x7f"}}, `variable "t" has a value with a control character`},
		{"ad", Selection{Values: filters}, `variable "ad" has more than 20 filters`},
		{"ad", Selection{Values: []string{"job=api"}}, `variable "ad" has a filter that is not key|operator|value`},
		{"ad", Selection{Values: []string{"job|~|api"}}, `variable "ad" has a filter with an operator other than =, !=, =~, !~, < or >`},
		{"ad", Selection{Values: []string{"bad key|=|api"}}, `variable "ad" has a filter with an invalid key`},
		{"ad", Selection{Values: []string{"job|=~|("}}, `variable "ad" has a filter with an invalid regular expression`},
		{"ad", Selection{Values: []string{"job|=|\x00"}}, `variable "ad" has a value with a control character`},
		{"adch", Selection{Values: []string{"bad key|=|x"}}, `variable "adch" has a filter with an invalid key`},
		{"gb", Selection{Values: groups}, `variable "gb" has more than 20 labels`},
		{"gb", Selection{Values: []string{"not a label"}}, `variable "gb" has a label that is not a valid label name`},
		{"ds", Selection{Values: []string{"loki"}}, `variable "ds" has a value that is not one of its datasources`},
		{"dsre", Selection{Values: []string{"prom"}}, `variable "dsre" has a value that is not one of its datasources`},
		{"m", Selection{All: true, Values: []string{"x"}}, `variable "m" does not allow All`},
	}
	for _, c := range cases {
		given := map[string]Selection{c.name: c.sel}
		if c.name == "dsre" {
			given["c"] = Selection{Values: []string{"y"}}
		}
		_, err := r.Defaults(viewer(), d, hour, given, datasource.QueryUser{})
		if err == nil || err.Error() != "invalid request: "+c.want {
			t.Errorf("%s %+v: err = %v, want %s", c.name, c.sel, err, c.want)
		}
	}
	all := dash(nil, spec.Variable{Name: "a", Type: spec.CustomVariable, IncludeAll: true, Options: spec.PlainOptions("x")})
	if _, err := r.Defaults(viewer(), all, hour, map[string]Selection{"a": {All: true, Values: []string{"x"}}}, datasource.QueryUser{}); err == nil || err.Error() != `invalid request: variable "a" cannot combine All with values` {
		t.Errorf("All with values: err = %v", err)
	}
	ok := map[string]Selection{
		"m": {Values: []string{"free", "x"}}, "ad": {Values: []string{"job|=~|a.*", "|env|<|3"}}, "adch": {Values: []string{"log.host|=|x"}},
		"gb": {Values: []string{"job"}}, "ds": {Values: []string{"prom2"}}, "c": {Values: []string{"2"}},
	}
	if _, err := r.Defaults(viewer(), d, hour, ok, datasource.QueryUser{}); err != nil {
		t.Errorf("valid selections: %v", err)
	}
}

func TestQueriesReceiveTheirVariablesFiltersAndGroupBy(t *testing.T) {
	t.Parallel()
	prom := &fakeDS{typ: "prometheus"}
	ch := &fakeDS{typ: "clickhouse"}
	r := newRunner(t, nil, inst("prom", prom), inst("ch", ch), inst("loki", &fakeDS{typ: "loki", values: func(datasource.Query) ([]string, error) {
		return []string{"l1", "l2"}, nil
	}}))
	vars := []spec.Variable{
		{Name: "svc", Type: spec.CustomVariable, IncludeAll: true, Multi: true, Options: spec.PlainOptions("a", "b")},
		{Name: "allv", Type: spec.CustomVariable, IncludeAll: true, AllValue: ".*", Options: spec.PlainOptions("a")},
		{Name: "lq", Type: spec.QueryVariable, Datasource: "loki", Query: "names", IncludeAll: true},
		{Name: "iv", Type: spec.IntervalVariable, Auto: true, AutoMin: "1m"},
		{Name: "ad", Type: spec.AdhocVariable, Datasource: "prom", BaseFilters: []spec.AdhocFilter{{Key: "team", Operator: "=", Value: "core", Condition: datasource.AdhocOr}}},
		{Name: "adother", Type: spec.AdhocVariable, Datasource: "prom2"},
		{Name: "adch", Type: spec.AdhocVariable, Datasource: "ch", ApplyToAll: true},
		{Name: "gb", Type: spec.GroupByVariable, Datasource: "prom"},
		{Name: "gb2", Type: spec.GroupByVariable, Datasource: "prom"},
	}
	sel := map[string]Selection{
		"svc": {All: true}, "allv": {All: true}, "lq": {All: true}, "iv": {Values: []string{spec.SelectAuto}},
		"ad": {Values: []string{"job|=|api"}}, "adother": {}, "adch": {Values: []string{"host|=|h1"}},
		"gb": {Values: []string{"job", "env"}}, "gb2": {Values: []string{"env", "pod"}},
	}
	d := dash([]spec.Panel{
		panel("p", spec.Table, "prom", q("A", "up{svc=~\"$svc\", a=\"$allv\", l=\"$lq\"} [$iv] $__conditionalAll(x, $svc)")),
		panel("c", spec.Table, "ch", q("A", "select 1")),
	}, vars...)
	if _, err := r.RunPanel(viewer(), Request{Dashboard: d, PanelID: "p", Range: hour, Selections: sel}); err != nil {
		t.Fatal(err)
	}
	got := prom.seen()[0]
	wantVars := []datasource.Variable{
		{Name: "svc", Values: []string{"a", "b"}, All: true},
		{Name: "allv", Values: []string{".*"}, All: true, AllValue: true},
		{Name: "lq", Values: []string{"l1", "l2"}, All: true},
		{Name: "iv", Values: []string{"2m"}},
	}
	if !reflect.DeepEqual(got.Variables, wantVars) {
		t.Errorf("variables =\n%+v\nwant\n%+v", got.Variables, wantVars)
	}
	wantFilters := datasource.AndAdhoc([]datasource.AdhocFilter{{Key: "team", Op: "=", Value: "core", Condition: datasource.AdhocOr}}, []datasource.AdhocFilter{{Key: "job", Op: "=", Value: "api"}})
	if !reflect.DeepEqual(got.Filters, wantFilters) {
		t.Errorf("filters = %+v, want %+v", got.Filters, wantFilters)
	}
	if !reflect.DeepEqual(got.GroupBy, []string{"job", "env", "pod"}) {
		t.Errorf("group by = %v", got.GroupBy)
	}
	if _, err := r.RunPanel(viewer(), Request{Dashboard: d, PanelID: "c", Range: hour, Selections: sel}); err != nil {
		t.Fatal(err)
	}
	if got := ch.seen()[0].Filters; !reflect.DeepEqual(got, datasource.AndAdhoc([]datasource.AdhocFilter{{Key: "host", Op: "=", Value: "h1"}})) {
		t.Errorf("clickhouse filters = %+v", got)
	}
}

func TestAnAllListPastItsCapsIsSentUnlisted(t *testing.T) {
	t.Parallel()
	r, prom := varsRunner(t)
	d := dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up{x=~\"$q\"}"))},
		spec.Variable{Name: "q", Type: spec.QueryVariable, Datasource: "prom", Query: "many", IncludeAll: true})
	if _, err := r.RunPanel(viewer(), Request{Dashboard: d, PanelID: "p", Range: hour, Selections: map[string]Selection{"q": {All: true}}}); err != nil {
		t.Fatal(err)
	}
	calls := prom.seen()
	if got := calls[len(calls)-1].Variables; !reflect.DeepEqual(got, []datasource.Variable{{Name: "q", All: true}}) {
		t.Errorf("variables = %+v", got)
	}
	empty := dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up{x=~\"$q\"}"))},
		spec.Variable{Name: "q", Type: spec.QueryVariable, Datasource: "prom", Query: "blank", IncludeAll: true})
	if _, err := r.RunPanel(viewer(), Request{Dashboard: empty, PanelID: "p", Range: hour, Selections: map[string]Selection{"q": {All: true}}}); !errors.Is(err, ErrVariableEmpty) {
		t.Errorf("an empty All list: err = %v", err)
	}
}

func TestDatasourceVariablesPickTheDatasource(t *testing.T) {
	t.Parallel()
	r, _ := varsRunner(t)
	vars := []spec.Variable{
		{Name: "ds", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus},
		{Name: "lk", Type: spec.DatasourceVariable, DatasourceType: spec.Loki},
	}
	d := dash([]spec.Panel{panel("p", spec.Table, "${ds}", q("A", "up")), panel("l", spec.Table, "${lk}", q("A", "up"))}, vars...)
	if _, err := r.RunPanel(viewer(), Request{Dashboard: d, PanelID: "p", Range: hour, Selections: map[string]Selection{"ds": {Values: []string{"prom2"}}, "lk": {Values: []string{"loki"}}}}); err != nil {
		t.Fatal(err)
	}
	uid, err := ResolveDatasourceUID(d, "${ds}", map[string]Selection{"ds": {All: true}})
	if uid != "" || err == nil || err.Error() != `invalid request: no datasource selected for variable "ds"` {
		t.Errorf("ResolveDatasourceUID = %q, %v", uid, err)
	}
	if uid, err := ResolveDatasourceUID(d, "prom", nil); uid != "prom" || err != nil {
		t.Errorf("a plain uid resolves to itself: %q, %v", uid, err)
	}
	if err := r.CheckPanelAccess(viewer(), d, "p", map[string]Selection{"ds": {Values: []string{"loki"}}}); err == nil || err.Error() != `invalid request: variable "ds" selects a datasource that is not prometheus` {
		t.Errorf("CheckPanelAccess = %v", err)
	}
}

func TestAutoIntervalClimbsTheLadder(t *testing.T) {
	t.Parallel()
	cases := []struct {
		span time.Duration
		v    spec.Variable
		want time.Duration
	}{
		{time.Hour, spec.Variable{}, 2 * time.Minute},
		{time.Minute, spec.Variable{}, 10 * time.Second},
		{time.Minute, spec.Variable{AutoMin: "1ms", AutoSteps: 60}, time.Second},
		{time.Minute, spec.Variable{AutoMin: "bad", AutoSteps: 6000}, 10 * time.Second},
		{100 * 365 * 24 * time.Hour, spec.Variable{AutoSteps: 1}, 100 * 365 * 24 * time.Hour},
	}
	for _, c := range cases {
		if got := autoInterval(datasource.TimeRange{From: t0, To: t0.Add(c.span)}, c.v); got != c.want {
			t.Errorf("autoInterval(%v, %+v) = %v, want %v", c.span, c.v, got, c.want)
		}
	}
}

func TestDashboardUsesUserAndRestrictedDatasources(t *testing.T) {
	t.Parallel()
	plain := dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up"))})
	byPanel := dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up{u=\"${__user.email}\"}"))})
	byVar := dash(nil, spec.Variable{Name: "v", Type: spec.QueryVariable, Query: "x ${__user.id}"})
	if DashboardUsesUser(nil) || DashboardUsesUser(plain) || !DashboardUsesUser(byPanel) || !DashboardUsesUser(byVar) {
		t.Error("DashboardUsesUser")
	}
	d := dash([]spec.Panel{
		{ID: "row", Type: spec.Row, Panels: []spec.Panel{panel("p", spec.Table, "secret", spec.Query{Ref: "A", Datasource: "prom"}, spec.Query{Ref: "B", Datasource: "${ds}"})}},
	},
		spec.Variable{Name: "q", Type: spec.QueryVariable, Datasource: "prom"},
		spec.Variable{Name: "ds", Type: spec.DatasourceVariable, Default: &spec.Selection{Values: []string{"d1"}}, Options: spec.PlainOptions("d2"), StaticOptions: []spec.StaticOption{{Value: "d3"}}, Value: "d4"},
	)
	if got := DatasourceRefs(d); !reflect.DeepEqual(got, []string{"prom", "d1", "d2", "d3", "d4", "secret"}) {
		t.Errorf("DatasourceRefs = %v", got)
	}
	if DatasourceRefs(nil) != nil {
		t.Error("DatasourceRefs(nil)")
	}
	if got := ResolvedRefs(d, map[string]Selection{"ds": {Values: []string{"d9", "prom"}}}); !reflect.DeepEqual(got, []string{"prom", "d1", "d2", "d3", "d4", "secret", "d9"}) {
		t.Errorf("ResolvedRefs = %v", got)
	}
	reg := newRegistry(t, inst("prom", &fakeDS{typ: "prometheus"}), datasource.Instance{UID: "secret", Datasource: &fakeDS{typ: "loki"}, Audience: datasource.AudienceAdmins})
	r := NewRunner(reg, quiet())
	if !r.UsesRestricted(t.Context(), d) || r.UsesRestricted(t.Context(), plain) {
		t.Error("UsesRestricted")
	}
	if uid, ok := FirstRestricted([]string{"prom", "secret"}, func(uid string) bool { return reg.AdminsOnly(t.Context(), uid) }); uid != "secret" || !ok {
		t.Errorf("FirstRestricted = %q, %v", uid, ok)
	}
}

func TestCheckAccessResolvesOnlyWhatTheCallerCanRead(t *testing.T) {
	t.Parallel()
	reg := newRegistry(t, inst("prom", &fakeDS{typ: "prometheus"}), datasource.Instance{UID: "secret", Datasource: &fakeDS{typ: "prometheus"}, Audience: datasource.AudienceAdmins})
	r := NewRunner(reg, quiet())
	d := dash([]spec.Panel{panel("p", spec.Table, "secret", q("A", "up"), mathQ("B", "$A"))},
		spec.Variable{Name: "ds", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus},
		spec.Variable{Name: "v", Type: spec.QueryVariable, Datasource: "${ds}"},
		spec.Variable{Name: "s", Type: spec.QueryVariable, Datasource: "secret"},
		spec.Variable{Name: "c", Type: spec.CustomVariable},
	)
	if err := r.CheckPanelAccess(viewer(), d, "p", nil); !errors.Is(err, datasource.ErrNotVisible) {
		t.Errorf("panel on a restricted datasource: %v", err)
	}
	if err := r.CheckPanelAccess(viewer(), d, "zz", nil); err != nil {
		t.Errorf("unknown panel: %v", err)
	}
	admin := datasource.WithAccess(viewer(), datasource.Access{By: auth.Principal{Role: auth.RoleAdmin}})
	if err := r.CheckPanelAccess(admin, d, "p", nil); err != nil {
		t.Errorf("admin: %v", err)
	}
	cases := map[string]error{"c": nil, "zz": nil, "v": nil, "s": datasource.ErrNotVisible}
	for name, want := range cases {
		if err := r.CheckVariableAccess(viewer(), d, name, nil); !errors.Is(err, want) {
			t.Errorf("CheckVariableAccess(%s) = %v, want %v", name, err, want)
		}
	}
	if err := r.CheckVariableAccess(viewer(), d, "v", map[string]Selection{"ds": {Values: []string{"secret"}}}); !errors.Is(err, datasource.ErrNotVisible) {
		t.Errorf("a picked restricted datasource: %v", err)
	}
}

func TestSelectionsAreCheckedAgainstWhatTheirVariablesRead(t *testing.T) {
	t.Parallel()
	r, prom := varsRunner(t)
	c := spec.Variable{Name: "c", Type: spec.CustomVariable, Options: spec.PlainOptions("x", "y")}
	cases := []struct {
		name  string
		vars  []spec.Variable
		given map[string]Selection
		want  string
	}{
		{"a default outside the options", []spec.Variable{{Name: "c", Type: spec.CustomVariable, Options: spec.PlainOptions("x"), Default: &spec.Selection{Values: []string{"z"}}}}, nil,
			`invalid request: variable "c" has a value that is not one of its options`},
		{"filters on an undeclared datasource variable", []spec.Variable{{Name: "ad", Type: spec.AdhocVariable, Datasource: "${nope}"}}, map[string]Selection{"ad": {Values: []string{"job|=|x"}}},
			`unknown variable: "nope"`},
		{"a datasource regex that does not compile", []spec.Variable{{Name: "ds", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Regex: "/(/"}}, map[string]Selection{"ds": {Values: []string{"prom"}}},
			`invalid request: variable "ds" has an invalid regex`},
		{"a datasource regex that cannot be scanned", []spec.Variable{{Name: "ds", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Regex: "${env"}}, map[string]Selection{"ds": {Values: []string{"prom"}}},
			`invalid query: unterminated "${" at offset 0`},
	}
	for _, tc := range cases {
		_, err := r.Defaults(viewer(), dash(nil, tc.vars...), hour, tc.given, datasource.QueryUser{})
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: err = %v, want %s", tc.name, err, tc.want)
		}
	}
	byRegex := dash([]spec.Panel{panel("p", spec.Table, "${ds}", q("A", "up"))}, c,
		spec.Variable{Name: "ds", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Regex: "/$c/"})
	_, err := r.RunPanel(viewer(), Request{Dashboard: byRegex, PanelID: "p", Range: hour, MaxDataPoints: 60, Selections: map[string]Selection{"c": {Values: []string{"z"}}, "ds": {Values: []string{"prom"}}}})
	if err == nil || err.Error() != `invalid request: variable "c" has a value that is not one of its options` {
		t.Errorf("a datasource regex reading a bad selection: err = %v", err)
	}
	if uid, err := ResolveDatasourceUID(nil, "${ds}", nil); uid != "" || !errors.Is(err, ErrUnknownVariable) {
		t.Errorf("ResolveDatasourceUID(nil) = %q, %v", uid, err)
	}
	listed := dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", `up{a=~"$q"}`), q("B", `up{b=~"$q"}`), q("C", "up $ad"))},
		spec.Variable{Name: "q", Type: spec.QueryVariable, Datasource: "prom", Query: "names", IncludeAll: true},
		spec.Variable{Name: "ad", Type: spec.AdhocVariable, Datasource: "prom"})
	before := len(prom.seen())
	_, err = r.RunPanel(viewer(), Request{Dashboard: listed, PanelID: "p", Range: hour, MaxDataPoints: 60, Selections: map[string]Selection{"q": {All: true}, "ad": {Values: []string{"job|=|api"}}}})
	if err != nil {
		t.Fatal(err)
	}
	calls := prom.seen()[before:]
	lists := 0
	for _, c := range calls {
		if c.Text == "names" {
			lists++
		}
		if c.Text == "up $ad" && !slices.ContainsFunc(c.Variables, func(v datasource.Variable) bool {
			return reflect.DeepEqual(v, datasource.Variable{Name: "ad", Adhoc: true, Filters: []datasource.AdhocFilter{{Key: "job", Op: "=", Value: "api"}}})
		}) {
			t.Errorf("an adhoc variable read by name = %+v", c.Variables)
		}
	}
	if lists != 1 {
		t.Errorf("the All list was read %d times in one panel", lists)
	}
}
