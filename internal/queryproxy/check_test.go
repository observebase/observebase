package queryproxy

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/auditsource"
	"github.com/observebase/observebase/pkg/spec"
)

func checkRunner(t *testing.T) (*Runner, *fakeDS) {
	t.Helper()
	prom := &fakeDS{typ: "prometheus",
		values: func(q datasource.Query) ([]string, error) {
			if q.Text == "fail" {
				return nil, datasource.Errorf(datasource.ErrUnavailable, "down")
			}
			return []string{"x", "y"}, nil
		},
		frames: func(q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
			switch {
			case strings.Contains(q.Text, "bad"):
				return nil, datasource.Errorf(datasource.ErrInvalidQuery, "bad")
			case strings.Contains(q.Text, "empty"):
				return []datasource.Frame{series(nil, r.From, nil)}, nil
			}
			return []datasource.Frame{series(nil, r.From, 1.0)}, nil
		},
	}
	return newRunner(t, nil, inst("prom", prom), inst("loki", &fakeDS{typ: "loki"}), inst("ch", &fakeDS{typ: "clickhouse"})), prom
}

func checkDashboard() *spec.Dashboard {
	repeated := panel("j", spec.Table, "prom", q("A", "up{r=\"$rep\"}"))
	repeated.Repeat = "rep"
	long := panel("h", spec.Table, "prom", q("A", "up"))
	long.TimeFrom = "now-500d"
	return dash([]spec.Panel{
		panel("a", spec.Timeseries, "prom", q("A", "up{x=\"$fails\"}"), q("B", "$__timeFilter(ts)"), q("C", "up{a=\"$adok\"}")),
		panel("b", spec.Table, "gone", q("A", "x"), q("B", "y")),
		panel("c", spec.Table, "prom", spec.Query{Ref: "A", Query: "x", Datasource: "gone"}),
		panel("d", spec.Timeseries, "prom", q("A", "empty")),
		panel("e", spec.AlertList, "prom", q("A", "empty")),
		panel("f", spec.Timeseries, "prom", q("A", "bad")),
		panel("g", spec.Timeseries, "", spec.Query{Source: &spec.DashboardSource{Panel: "f"}}),
		long,
		panel("i", spec.Table, "prom", spec.Query{Ref: "A", Query: "up", Hide: true}, mathQ("B", "$Z")),
		{ID: "row", Type: spec.Row, Panels: []spec.Panel{repeated}},
	},
		spec.Variable{Name: "ds", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Default: &spec.Selection{Values: []string{"loki"}}},
		spec.Variable{Name: "ds2", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Default: &spec.Selection{Values: []string{"gone"}}},
		spec.Variable{Name: "ds3", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Regex: "/^x/", Default: &spec.Selection{Values: []string{"prom"}}},
		spec.Variable{Name: "ad", Type: spec.AdhocVariable, Datasource: "gone"},
		spec.Variable{Name: "gb", Type: spec.GroupByVariable, Datasource: "loki"},
		spec.Variable{Name: "gb2", Type: spec.GroupByVariable, Datasource: "gone"},
		spec.Variable{Name: "qv", Type: spec.QueryVariable, Datasource: "gone", Query: "x"},
		spec.Variable{Name: "fails", Type: spec.QueryVariable, Datasource: "prom", Query: "fail"},
		spec.Variable{Name: "adok", Type: spec.AdhocVariable, Datasource: "prom"},
		spec.Variable{Name: "rep", Type: spec.CustomVariable, Multi: true, IncludeAll: true, Options: spec.PlainOptions("x", "y"), Default: &spec.Selection{Values: []string{spec.SelectAll}}},
	)
}

var checkNow = t0.Add(time.Hour)

func TestCheckSpecReportsEveryProblemAtItsPath(t *testing.T) {
	t.Parallel()
	r, prom := checkRunner(t)
	got, err := r.CheckSpec(viewer(), checkDashboard(), checkNow, datasource.QueryUser{})
	if err != nil {
		t.Fatal(err)
	}
	want := []spec.Issue{
		{Path: "/panels/0/queries/0/query", Code: CodeVariableUnresolved, Message: `variable "fails" could not be resolved`},
		{Path: "/panels/0/queries/1/query", Code: spec.CodeUnknownMacro, Message: "macro $__timeFilter is not available for prometheus queries"},
		{Path: "/panels/0/queries/2/query", Code: spec.CodeInvalidReference, Message: `adhoc variable "adok" applies to every query on its datasource and cannot be referenced`},
		{Path: "/panels/1/datasource", Code: CodeUnknownDatasource, Message: `datasource "gone" is not configured`},
		{Path: "/panels/2/queries/0/datasource", Code: CodeUnknownDatasource, Message: `datasource "gone" is not configured`},
		{Path: "/panels/3/queries", Code: CodeQueryEmpty, Message: emptyPanelMessage},
		{Path: "/panels/5/queries/0/query", Code: CodeQueryInvalid, Message: "invalid query: bad"},
		{Path: "/panels/6/queries/0/source/panel", Code: CodeQueryInvalid, Message: "the panel it reuses (f) failed: invalid query: bad"},
		{Path: "/panels/7/timeFrom", Code: CodeTimeRangeInvalid, Message: "the time range must be at most 400 days"},
		{Path: "/panels/8/queries/1/expression", Code: CodeExpressionFailed, Message: `expression failed: input "Z" is not a query of this panel`},
		{Path: "/variables/0/default", Code: spec.CodeInvalidDefault, Message: `default "loki" of variable "ds" is not a prometheus datasource`},
		{Path: "/variables/1/default", Code: CodeUnknownDatasource, Message: `datasource "gone" is not configured`},
		{Path: "/variables/2/default", Code: spec.CodeInvalidDefault, Message: `default "prom" of variable "ds3" does not match its regex`},
		{Path: "/variables/3/datasource", Code: CodeUnknownDatasource, Message: `datasource "gone" is not configured`},
		{Path: "/variables/4/datasource", Code: spec.CodeInvalidReference, Message: `group by variable "gb" needs a prometheus datasource`},
		{Path: "/variables/5/datasource", Code: CodeUnknownDatasource, Message: `datasource "gone" is not configured`},
		{Path: "/variables/6/datasource", Code: CodeUnknownDatasource, Message: `datasource "gone" is not configured`},
		{Path: "/variables/7", Code: CodeVariableFailed, Message: "datasource unavailable: down"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CheckSpec =\n%s\nwant\n%s", issueLines(got), issueLines(want))
	}
	var repeated []datasource.Variable
	for _, c := range prom.seen() {
		if c.Text == "up{r=\"$rep\"}" {
			repeated = c.Variables
		}
	}
	if !reflect.DeepEqual(repeated, []datasource.Variable{{Name: "rep", Values: []string{"x"}}}) {
		t.Errorf("a repeated panel is checked with its first value: %+v", repeated)
	}
}

func issueLines(issues []spec.Issue) string {
	var b strings.Builder
	for _, i := range issues {
		b.WriteString(i.Path + " " + string(i.Code) + " " + i.Message + "\n")
	}
	return b.String()
}

func TestCheckChangedKeepsOnlyTheChangedItems(t *testing.T) {
	t.Parallel()
	r, _ := checkRunner(t)
	got, err := r.CheckChanged(viewer(), checkDashboard(), checkNow, datasource.QueryUser{}, []string{"g"}, []string{"gb"})
	if err != nil {
		t.Fatal(err)
	}
	want := []spec.Issue{
		{Path: "/panels/5/queries/0/query", Code: CodeQueryInvalid, Message: "invalid query: bad"},
		{Path: "/panels/6/queries/0/source/panel", Code: CodeQueryInvalid, Message: "the panel it reuses (f) failed: invalid query: bad"},
		{Path: "/variables/4/datasource", Code: spec.CodeInvalidReference, Message: `group by variable "gb" needs a prometheus datasource`},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CheckChanged =\n%s\nwant\n%s", issueLines(got), issueLines(want))
	}
	if got, err := r.CheckPanels(viewer(), checkDashboard(), checkNow, datasource.QueryUser{}, []string{"zz"}); got != nil || err != nil {
		t.Errorf("no matching panel = %v, %v", got, err)
	}
	if got, err := r.CheckPanels(viewer(), checkDashboard(), checkNow, datasource.QueryUser{}, []string{"e"}); got != nil || err != nil {
		t.Errorf("a clean panel = %v, %v", got, err)
	}
}

func TestCheckDatasourcesReportsOnlyReferences(t *testing.T) {
	t.Parallel()
	r, prom := checkRunner(t)
	got, err := r.CheckDatasources(viewer(), checkDashboard())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 11 || got[0].Path != "/panels/0/queries/1/query" || len(prom.seen()) != 0 {
		t.Errorf("CheckDatasources =\n%s", issueLines(got))
	}
	if _, err := r.CheckDatasources(context.Background(), checkDashboard()); !errors.Is(err, datasource.ErrNoAccess) {
		t.Errorf("no access: %v", err)
	}
}

func TestCheckSpecReportsTheDashboardTimeAndStopsWhenCanceled(t *testing.T) {
	t.Parallel()
	r, _ := checkRunner(t)
	d := dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up"))})
	d.Timezone = "Mars/Olympus"
	got, err := r.CheckSpec(viewer(), d, checkNow, datasource.QueryUser{})
	if err != nil || len(got) != 1 || got[0].Path != "/timezone" || got[0].Code != spec.CodeUnknownTimezone {
		t.Errorf("bad zone = %+v, %v", got, err)
	}
	d.Timezone = ""
	d.Time = spec.TimeRange{From: "now", To: "now-1h"}
	got, err = r.CheckSpec(viewer(), d, checkNow, datasource.QueryUser{})
	if err != nil || !reflect.DeepEqual(got, []spec.Issue{{Path: "/time", Code: CodeTimeRangeInvalid, Message: "time.from must be before time.to"}}) {
		t.Errorf("bad time = %+v, %v", got, err)
	}
	d.Time = spec.TimeRange{From: "now-800d", To: "now"}
	if got, err := r.CheckSpec(viewer(), d, checkNow, datasource.QueryUser{}); got != nil || err != nil {
		t.Errorf("a long dashboard range is clipped: %+v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(viewer())
	cancel()
	if _, err := r.CheckSpec(ctx, d, checkNow, datasource.QueryUser{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled = %v", err)
	}
	if _, err := r.CheckSpec(context.Background(), d, checkNow, datasource.QueryUser{}); !errors.Is(err, datasource.ErrNoAccess) {
		t.Errorf("no access = %v", err)
	}
}

func TestCheckSpecReportsAGuardOnlyAllListOnTheVariable(t *testing.T) {
	t.Parallel()
	r, _ := checkRunner(t)
	vars := []spec.Variable{
		{Name: "g", Type: spec.QueryVariable, Datasource: "prom", Query: "fail", IncludeAll: true, Default: &spec.Selection{Values: []string{spec.SelectAll}}, Multi: true},
		{Name: "l", Type: spec.QueryVariable, Datasource: "prom", Query: "fail", IncludeAll: true, AllValue: ".*", Default: &spec.Selection{Values: []string{spec.SelectAll}}, Multi: true},
	}
	d := dash([]spec.Panel{
		panel("p", spec.Table, "ch", q("A", "select 1 where $__conditionalAll(x = 1, $g)")),
		panel("r", spec.Table, "prom", q("A", "up{l=~\"$l\"}")),
		panel("e", spec.Timeseries, "prom", q("A", "empty"), spec.Query{Ref: "B", Query: "up", Hide: true}),
	}, vars...)
	got, err := r.CheckSpec(viewer(), d, checkNow, datasource.QueryUser{})
	want := []spec.Issue{
		{Path: "/panels/1/queries/0/query", Code: CodeVariableUnresolved, Message: `variable "l" could not be resolved`},
		{Path: "/panels/2/queries", Code: CodeQueryEmpty, Message: emptyPanelMessage},
		{Path: "/variables/0", Code: CodeVariableFailed, Message: "datasource unavailable: down"},
		{Path: "/variables/1", Code: CodeVariableFailed, Message: "datasource unavailable: down"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("CheckSpec =\n%s%v\nwant\n%s", issueLines(got), err, issueLines(want))
	}
}

func TestCheckPanelDeadlineGrowsWithWaves(t *testing.T) {
	t.Parallel()
	if got := checkPanelDeadline(make([]bool, 9)); got != 45*time.Second {
		t.Errorf("9 queries = %v", got)
	}
	if got := checkPanelDeadline([]bool{true}); got != checkPanelBudget {
		t.Errorf("all skipped = %v", got)
	}
	if !readsOnlyTheAuditTrail(&spec.Panel{Datasource: auditsource.UID, Queries: []spec.Query{{Datasource: auditsource.UID}, {}}}) {
		t.Error("an audit panel reads only the audit trail")
	}
	if readsOnlyTheAuditTrail(&spec.Panel{Datasource: auditsource.UID, Queries: []spec.Query{{Datasource: "prom"}}}) {
		t.Error("a query on another datasource reads more than the audit trail")
	}
}

func TestCheckSpecStopsWhenTheCallerCancelsDuringAPhase(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"variables", "panels"} {
		ctx, cancel := context.WithCancel(viewer())
		prom := &fakeDS{typ: "prometheus",
			values: func(datasource.Query) ([]string, error) {
				if phase == "variables" {
					cancel()
				}
				return []string{"x"}, nil
			},
			frames: func(_ datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
				cancel()
				return []datasource.Frame{series(nil, r.From, 1.0)}, nil
			},
		}
		r := newRunner(t, nil, inst("prom", prom))
		d := dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up"))}, spec.Variable{Name: "v", Type: spec.QueryVariable, Datasource: "prom", Query: "names"})
		if _, err := r.CheckSpec(ctx, d, checkNow, datasource.QueryUser{}); !errors.Is(err, context.Canceled) {
			t.Errorf("canceled during %s: err = %v", phase, err)
		}
	}
}

func TestCheckSpecFollowsVariablesPanelSourcesAndRepeats(t *testing.T) {
	t.Parallel()
	prom := &fakeDS{typ: "prometheus",
		values: func(q datasource.Query) ([]string, error) {
			switch q.Text {
			case "fail":
				return nil, datasource.Errorf(datasource.ErrUnavailable, "down")
			case "blank":
				return []string{"", ""}, nil
			}
			return []string{"x", "y"}, nil
		},
		frames: func(q datasource.Query, r datasource.TimeRange) ([]datasource.Frame, error) {
			if q.Text == "empty" {
				return []datasource.Frame{series(nil, r.From, nil)}, nil
			}
			return []datasource.Frame{series(nil, r.From, 1.0)}, nil
		},
	}
	r := newRunner(t, nil, inst("prom", prom), inst("prom2", &fakeDS{typ: "prometheus"}), inst("ch", &fakeDS{typ: "clickhouse"}))
	fails := spec.Variable{Name: "fails", Type: spec.QueryVariable, Datasource: "prom", Query: "fail"}
	dsGone := spec.Variable{Name: "dsgone", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Default: &spec.Selection{Values: []string{"gone"}}}
	guardAll := func(query string) spec.Variable {
		return spec.Variable{Name: "g", Type: spec.QueryVariable, Datasource: "prom", Query: query, IncludeAll: true, Multi: true, Default: &spec.Selection{Values: []string{spec.SelectAll}}}
	}
	repeated := func(p spec.Panel, name string) spec.Panel {
		p.Repeat = name
		return p
	}
	capped := panel("p", spec.Table, "prom", q("A", "up"))
	capped.MaxDataPoints = 10
	future := panel("f", spec.Table, "prom", q("A", "up"))
	future.TimeFrom = "now+1h"
	stepped := panel("p", spec.Timeseries, "prom", q("A", "up"))
	stepped.Interval = "${iv}"
	unresolved := func(path, name string) spec.Issue {
		return spec.Issue{Path: path, Code: CodeVariableUnresolved, Message: `variable "` + name + `" could not be resolved`}
	}
	down := spec.Issue{Path: "/variables/0", Code: CodeVariableFailed, Message: "datasource unavailable: down"}
	gone := spec.Issue{Path: "/variables/0/default", Code: CodeUnknownDatasource, Message: `datasource "gone" is not configured`}
	cases := []struct {
		name string
		d    *spec.Dashboard
		want []spec.Issue
	}{
		{"datasource variables with a valid, absent or variable default pass", dash([]spec.Panel{panel("p", spec.Table, "${dsok}", q("A", "up"))},
			spec.Variable{Name: "dsok", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Default: &spec.Selection{Values: []string{"prom"}}},
			spec.Variable{Name: "dsnone", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus},
			spec.Variable{Name: "dsre", Type: spec.DatasourceVariable, DatasourceType: spec.Prometheus, Regex: "/$dsok/", Default: &spec.Selection{Values: []string{"prom"}}},
			spec.Variable{Name: "ad", Type: spec.AdhocVariable, Datasource: "${dsok}"},
			spec.Variable{Name: "gb", Type: spec.GroupByVariable, Datasource: "${dsok}"},
		), nil},
		{"a query and the expression over it on a failed datasource variable are unresolved", dash([]spec.Panel{panel("p", spec.Table, "${dsgone}", q("A", "up"), mathQ("B", "$A"))}, dsGone),
			[]spec.Issue{unresolved("/panels/0/queries/0/query", "dsgone"), gone}},
		{"a variable reading a failed variable is unresolved", dash(nil, fails, spec.Variable{Name: "dep", Type: spec.QueryVariable, Datasource: "prom", Query: `up{x="$fails"}`}),
			[]spec.Issue{down, unresolved("/variables/1", "fails")}},
		{"a query that cannot be scanned is still run", dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up ${env"))}, fails), []spec.Issue{down}},
		{"a panel's maxDataPoints is kept", dash([]spec.Panel{capped}), nil},
		{"a panel range that ends before it starts is refused", dash([]spec.Panel{future}),
			[]spec.Issue{{Path: "/panels/0/queries/0/query", Code: CodeInvalidRequest, Message: "invalid request: time range from must be before to"}}},
		{"a panel reusing a clean panel passes", dash([]spec.Panel{panel("a", spec.Table, "prom", q("A", "up")), panel("b", spec.Table, "", spec.Query{Source: &spec.DashboardSource{Panel: "a"}})}), nil},
		{"a skipped visible query keeps a panel from being reported empty", dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", `up{x="$fails"}`), q("B", "empty"))}, fails),
			[]spec.Issue{unresolved("/panels/0/queries/0/query", "fails"), down}},
		{"a repeat over listed values checks the first", dash([]spec.Panel{repeated(panel("p", spec.Table, "prom", q("A", `up{r="$rep"}`)), "rep")},
			spec.Variable{Name: "rep", Type: spec.CustomVariable, Multi: true, Options: spec.PlainOptions("x", "y"), Default: &spec.Selection{Values: []string{"y", "x"}}}), nil},
		{"a repeat over a guard whose list fails runs unrepeated", dash([]spec.Panel{repeated(panel("p", spec.Table, "ch", q("A", "select 1 where $__conditionalAll(x = 1, $g)")), "g")}, guardAll("fail")),
			[]spec.Issue{down}},
		{"a repeat over a guard whose list is blank runs unrepeated", dash([]spec.Panel{repeated(panel("p", spec.Table, "ch", q("A", "select 1 where $__conditionalAll(x = 1, $g)")), "g")}, guardAll("blank")),
			[]spec.Issue{{Path: "/variables/0", Code: CodeVariableEmpty, Message: `variable has no values: "g"`}}},
		{"a min step from a failed interval variable is refused", dash([]spec.Panel{stepped},
			spec.Variable{Name: "iv", Type: spec.IntervalVariable, Options: spec.PlainOptions("1m"), Default: &spec.Selection{Values: []string{"7m"}}}),
			[]spec.Issue{{Path: "/panels/0/queries/0/query", Code: CodeInvalidRequest, Message: `invalid request: no selection for variable "iv"`},
				{Path: "/variables/0", Code: CodeVariableFailed, Message: `invalid request: variable "iv" has a value that is not one of its options`}}},
		{"an adhoc variable with an invalid base filter fails the panels on its datasource", dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up"))},
			spec.Variable{Name: "ad", Type: spec.AdhocVariable, Datasource: "prom", BaseFilters: []spec.AdhocFilter{{Key: "bad key", Operator: "=", Value: "x"}}}),
			[]spec.Issue{{Path: "/panels/0/queries/0/query", Code: CodeInvalidRequest, Message: `invalid request: variable "ad" has a filter with an invalid key`},
				{Path: "/variables/0", Code: CodeVariableFailed, Message: `invalid request: variable "ad" has a filter with an invalid key`}}},
		{"a group by on a datasource variable that fails later is refused", dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up"))},
			spec.Variable{Name: "gb", Type: spec.GroupByVariable, Datasource: "${dsgone}", Default: &spec.Selection{Values: []string{"job"}}},
			dsGone),
			[]spec.Issue{{Path: "/panels/0/queries/0/query", Code: CodeInvalidRequest, Message: `invalid request: no datasource selected for variable "dsgone"`},
				{Path: "/variables/1/default", Code: CodeUnknownDatasource, Message: `datasource "gone" is not configured`}}},
		{"a guard's condition may read another variable", dash([]spec.Panel{panel("p", spec.Table, "ch", q("A", "select 1 where $__conditionalAll(x = '$c', $g)"))},
			spec.Variable{Name: "c", Type: spec.CustomVariable, Options: spec.PlainOptions("x")}, guardAll("names")), nil},
		{"a panel on an undeclared datasource variable is refused", dash([]spec.Panel{panel("p", spec.Table, "${nope}", q("A", "up"))}),
			[]spec.Issue{{Path: "/panels/0/queries/0/query", Code: CodeInvalidRequest, Message: `unknown variable: "nope"`}}},
		{"filters and group by on a datasource variable that fails later are refused", dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up"))},
			spec.Variable{Name: "ad", Type: spec.AdhocVariable, Datasource: "${dsgone}", BaseFilters: []spec.AdhocFilter{{Key: "job", Operator: "=", Value: "x"}}},
			spec.Variable{Name: "gb", Type: spec.GroupByVariable, Datasource: "${dsgone}", Default: &spec.Selection{Values: []string{"job"}}},
			dsGone),
			[]spec.Issue{{Path: "/panels/0/queries/0/query", Code: CodeInvalidRequest, Message: `invalid request: no datasource selected for variable "dsgone"`},
				{Path: "/variables/2/default", Code: CodeUnknownDatasource, Message: `datasource "gone" is not configured`}}},
	}
	for _, c := range cases {
		got, err := r.CheckSpec(viewer(), c.d, checkNow, datasource.QueryUser{})
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n%s%v\nwant\n%s", c.name, issueLines(got), err, issueLines(c.want))
		}
	}
	var checked []datasource.Variable
	for _, c := range prom.seen() {
		if c.Text == `up{r="$rep"}` {
			checked = c.Variables
		}
	}
	if !reflect.DeepEqual(checked, []datasource.Variable{{Name: "rep", Values: []string{"y"}}}) {
		t.Errorf("a repeat over listed values was checked with %+v", checked)
	}
}

func TestCheckChangedKeepsABadDashboardTime(t *testing.T) {
	t.Parallel()
	r, _ := checkRunner(t)
	d := dash([]spec.Panel{panel("p", spec.Table, "prom", q("A", "up"))})
	d.Time = spec.TimeRange{From: "now", To: "now-1h"}
	got, err := r.CheckPanels(viewer(), d, checkNow, datasource.QueryUser{}, []string{"p"})
	if err != nil || !reflect.DeepEqual(got, []spec.Issue{{Path: "/time", Code: CodeTimeRangeInvalid, Message: "time.from must be before time.to"}}) {
		t.Errorf("CheckPanels = %+v, %v", got, err)
	}
}
