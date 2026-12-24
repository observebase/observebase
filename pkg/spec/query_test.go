package spec_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

func names(macros []spec.Macro) []string {
	out := make([]string, len(macros))
	for i, m := range macros {
		out[i] = m.Name
	}
	return out
}

func TestEachDatasourceTypeHasItsOwnMacros(t *testing.T) {
	t.Parallel()
	want := []string{"__interval", "__interval_ms", "__range", "__range_s", "__range_ms", "__rate_interval", "__from", "__to",
		"__dashboard", "__user.login", "__user.email", "__user.name", "__user.id"}
	if got := names(spec.Macros(spec.Prometheus)); !slices.Equal(got, want) {
		t.Errorf("prometheus macros = %v", got)
	}
	ch := spec.Macros(spec.ClickHouse)
	if got := names(ch); slices.Contains(got, "__range") || slices.Contains(got, "__rate_interval") || !slices.Contains(got, "__conditionalAll") || len(got) != 25 {
		t.Errorf("clickhouse macros = %v", got)
	}
	if spec.Macros("graphite") != nil {
		t.Error("an unknown type has macros")
	}
	m, ok := spec.LookupMacro("__timeFilter")
	if !ok || m != (spec.Macro{Name: "__timeFilter", Args: spec.OneColumn}) || !m.Function() {
		t.Errorf("LookupMacro(__timeFilter) = %+v, %v", m, ok)
	}
	if m, ok := spec.LookupMacro("__user.id"); !ok || m.Function() || !m.Global || !m.PerUser {
		t.Errorf("LookupMacro(__user.id) = %+v", m)
	}
	if _, ok := spec.LookupMacro("__nope"); ok {
		t.Error("LookupMacro found __nope")
	}
}

func TestMacroFormatsAreCheckedByKind(t *testing.T) {
	t.Parallel()
	lookup := func(name string) spec.Macro { m, _ := spec.LookupMacro(name); return m }
	cases := []struct {
		macro, format, want string
	}{
		{"__dashboard", "csv", ""},
		{"__dashboard", "date", `unknown format "date" for $__dashboard; use one of csv, doublequote, pipe, raw, regex, singlequote, sqlstring`},
		{"__from", "date:YYYY-MM-DD", ""},
		{"__from", "date:QQ", `invalid date format "date:QQ" for $__from`},
		{"__interval", "csv", "macro $__interval does not take a format"},
	}
	for _, c := range cases {
		err := lookup(c.macro).CheckFormat(c.format)
		if (err == nil && c.want != "") || (err != nil && err.Error() != c.want) {
			t.Errorf("%s:%s = %v", c.macro, c.format, err)
		}
	}
}

func TestLogQLReturnsLinesOnlyForALogSelector(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		`{app="cart"} |= "error"`:                true,
		"  # a comment\n\t{app=\"cart\"}":        true,
		`sum(count_over_time({app="cart"}[5m]))`: false,
		"# only a comment":                       false,
		"":                                       false,
	}
	for q, want := range cases {
		if got := spec.LogQLReturnsLines(q); got != want {
			t.Errorf("LogQLReturnsLines(%q) = %v", q, got)
		}
	}
}

func TestScanQueryFindsVariablesAndMacros(t *testing.T) {
	t.Parallel()
	v := func(name, format string, start, end int) spec.Reference {
		return spec.Reference{Kind: spec.VariableRef, Name: name, Format: format, Start: start, End: end}
	}
	m := func(name, format string, start, end int) spec.Reference {
		return spec.Reference{Kind: spec.MacroRef, Name: name, Format: format, Start: start, End: end}
	}
	call := func(name, args string, start, end int) spec.Reference {
		return spec.Reference{Kind: spec.MacroRef, Name: name, Args: args, HasArgs: true, Start: start, End: end}
	}
	cases := []struct {
		query string
		want  []spec.Reference
	}{
		{"rate(x[$__rate_interval]) $job ${env:csv} $1 ${2} $ $$", []spec.Reference{m("__rate_interval", "", 7, 23), v("job", "", 26, 30), v("env", "csv", 31, 41)}},
		{"${__from:date:iso} ${__user.login:raw} $__user.login", []spec.Reference{m("__from", "date:iso", 0, 18), m("__user.login", "raw", 19, 38), m("__user", "", 39, 46)}},
		{"WHERE $__timeFilter(ts) AND $__dt(d, t)", []spec.Reference{call("__timeFilter", "ts", 6, 23), call("__dt", "d, t", 28, 39)}},
		{"$__timeFilter(')' /* ) */ -- )\n) $__unknown(x", []spec.Reference{call("__timeFilter", "')' /* ) */ -- )\n", 0, 32), m("__unknown", "", 33, 43)}},
		{"$__interval()", []spec.Reference{call("__interval", "", 0, 13)}},
		{"${env:zz}", []spec.Reference{v("env", "zz", 0, 9)}},
	}
	for _, c := range cases {
		got, err := spec.ScanQuery(c.query)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("ScanQuery(%q) =\n%+v, %v\nwant\n%+v", c.query, got, err, c.want)
		}
	}
}

func TestScanQuerySpendsExactlyItsWholeBudget(t *testing.T) {
	t.Parallel()
	args := strings.Repeat("a", 1<<22-2)
	refs, err := spec.ScanQuery("$__timeFilter(" + args + ")")
	if err != nil || len(refs) != 1 || refs[0].Args != args {
		t.Errorf("ScanQuery = %d references, %v", len(refs), err)
	}
}

func TestScanQueryReportsWhereAReferenceIsBroken(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"up $__timeFilter(ts":            `unclosed "(" at offset 16`,
		"up ${env":                       `unterminated "${" at offset 3`,
		"${env:CSV}":                     `invalid reference "${env:CSV}" at offset 0`,
		"${__from:date:QQ}":              `invalid reference "${__from:date:QQ}" at offset 0`,
		"${a-b}":                         `invalid reference "${a-b}" at offset 0`,
		"$__conditionalAll(x, ${y, $z)":  `in the arguments of $__conditionalAll: unterminated "${" at offset 21`,
		strings.Repeat("$__nope(", 1500): `too many unclosed "(" in macro arguments; stopped at offset 3239`,
	}
	for q, want := range cases {
		_, err := spec.ScanQuery(q)
		var se *spec.ScanError
		if !errors.As(err, &se) || err.Error() != want {
			t.Errorf("ScanQuery(%.40q) = %v, want %s", q, err, want)
		}
	}
}

func TestConditionalAllRecordsItsNestedReferencesAndGuard(t *testing.T) {
	t.Parallel()
	got, err := spec.ScanQuery("WHERE $__conditionalAll(pod IN (${pod:singlequote}), $pod)")
	want := []spec.Reference{{
		Kind: spec.MacroRef, Name: "__conditionalAll", Args: "pod IN (${pod:singlequote}), $pod", HasArgs: true, Start: 6, End: 58, Guard: "pod",
		Nested: []spec.Reference{
			{Kind: spec.VariableRef, Name: "pod", Format: "singlequote", Start: 32, End: 50},
			{Kind: spec.VariableRef, Name: "pod", Start: 53, End: 57},
		},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ScanQuery = %+v, %v", got, err)
	}
	if flat := spec.FlattenReferences(got); len(flat) != 3 || flat[2].Start != 53 {
		t.Errorf("FlattenReferences = %+v", flat)
	}
	nested, err := spec.ScanQuery("$__conditionalAll($__conditionalAll(a, $x), $y)")
	if err != nil || len(nested) != 1 || nested[0].Guard != "" || len(nested[0].Nested) != 2 || nested[0].Nested[0].Nested == nil || len(nested[0].Nested[0].Nested) != 0 {
		t.Errorf("nested ScanQuery = %+v, %v", nested, err)
	}
}

func TestMacroArgumentsAreParsedByTheMacroShape(t *testing.T) {
	t.Parallel()
	ref := func(q string) (spec.Macro, spec.Reference) {
		refs, err := spec.ScanQuery(q)
		if err != nil || len(refs) == 0 {
			t.Fatalf("ScanQuery(%q) = %v, %v", q, refs, err)
		}
		m, _ := spec.LookupMacro(refs[0].Name)
		return m, refs[0]
	}
	cases := []struct {
		query string
		want  spec.MacroArguments
	}{
		{"$__timeFilter( t.ts )", spec.MacroArguments{Values: []string{"t.ts"}}},
		{"$__dt(d, t)", spec.MacroArguments{Values: []string{"d", "t"}}},
		{"$__interval", spec.MacroArguments{}},
		{"x $__conditionalAll( pod = 'a', $pod)", spec.MacroArguments{Values: []string{"pod = 'a'", "pod"}, ConditionStart: 21}},
		{"$__conditionalAll(pod = 'a', pod = 'b', $pod)", spec.MacroArguments{Values: []string{"pod = 'a'", "pod"}, ConditionStart: 18, Otherwise: "pod = 'b'", OtherwiseStart: 29}},
		{"$__conditionalAll(pod = '$__conditionalAll', $pod)", spec.MacroArguments{Values: []string{"pod = '$__conditionalAll'", "pod"}, ConditionStart: 18}},
	}
	for _, c := range cases {
		m, r := ref(c.query)
		got, err := m.ParseArguments(r)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseArguments(%q) = %+v, %v", c.query, got, err)
		}
	}
	conditionHint := "macro $__conditionalAll needs a condition and a variable, for example $__conditionalAll(pod IN (${pod:singlequote}), $pod), or a condition, an otherwise condition and a variable"
	failures := map[string]string{
		"$__timeFilter()":                                             "macro $__timeFilter needs arguments, for example $__timeFilter(column)",
		"$__timeFilter(a b)":                                          "macro $__timeFilter argument must be a column name such as column or table.column",
		"$__dt(d)":                                                    "macro $__dt needs two column names, for example $__dt(date_column, time_column)",
		"$__interval()":                                               "macro $__interval does not take arguments; remove the parentheses",
		"$__conditionalAll($pod)":                                     conditionHint,
		"$__conditionalAll(a, b, c, $pod)":                            conditionHint,
		"$__conditionalAll(, b, $pod)":                                conditionHint,
		"$__conditionalAll(a, pod)":                                   "the last argument of $__conditionalAll must be one variable reference such as $pod",
		"$__conditionalAll(a, ${pod:csv})":                            "the last argument of $__conditionalAll must be one variable reference such as $pod",
		"$__conditionalAll(a, b = $pod, $pod)":                        "the otherwise condition of $__conditionalAll must not use its own variable $pod, which is the one that selected All or nothing",
		"$__conditionalAll($__conditionalAll(a, $x), $y)":             "$__conditionalAll cannot be nested",
		"$__conditionalAll(a, $__conditionalAll(b, $x), $y)":          "$__conditionalAll cannot be nested",
		"$__conditionalAll(x = 'a' AND $__conditionalAll(b, $y), $z)": "$__conditionalAll cannot be nested",
	}
	for q, want := range failures {
		m, r := ref(q)
		if _, err := m.ParseArguments(r); err == nil || err.Error() != want {
			t.Errorf("ParseArguments(%q) = %v, want %s", q, err, want)
		}
	}
	m, _ := spec.LookupMacro("__conditionalAll")
	inner := spec.Reference{Kind: spec.MacroRef, Name: "__conditionalAll", HasArgs: true, Args: "$__conditionalAll(a, $x) AND b, $y"}
	if _, err := m.ParseArguments(inner); err == nil || err.Error() != "$__conditionalAll cannot be nested" {
		t.Errorf("ParseArguments of an unscanned nesting = %v", err)
	}
}

func TestSplitMacroArgsSplitsOnlyAtTopLevelCommas(t *testing.T) {
	t.Parallel()
	got := spec.SplitMacroArgs(" a , f(b, c), 'x,y', \"p,q\", ${v:csv}, [1,2], {k,v}, /* c,d */ e -- f,g\n, h, ${open")
	want := []string{"a", "f(b, c)", "'x,y'", `"p,q"`, "${v:csv}", "[1,2]", "{k,v}", "/* c,d */ e -- f,g", "h", "${open"}
	if !slices.Equal(got, want) {
		t.Errorf("SplitMacroArgs = %q", got)
	}
	cases := map[string][]string{
		`'it\'s, ok', ` + "`b\\`" + `, /* /* , */ , */ z, # x, y`: {`'it\'s, ok'`, "`b\\`", "/* /* , */ , */ z", "# x, y"},
		"'open, d":  {"'open, d"},
		"/* a, b":   {"/* a, b"},
		"#x, // y,": {"#x", "// y,"},
		"a#":        {"a#"},
		"/* a *":    {"/* a *"},
	}
	for args, want := range cases {
		if got := spec.SplitMacroArgs(args); !slices.Equal(got, want) {
			t.Errorf("SplitMacroArgs(%q) = %q", args, got)
		}
	}
}

func TestVariableFormatIssueNamesTheFormats(t *testing.T) {
	t.Parallel()
	cases := []struct {
		ref   spec.Reference
		adhoc bool
		want  *spec.Issue
	}{
		{spec.Reference{Name: "env", Format: "csv"}, false, nil},
		{spec.Reference{Name: "env"}, true, nil},
		{spec.Reference{Name: "f", Format: "csv"}, true, &spec.Issue{Code: spec.CodeInvalidReference, Message: `adhoc variable "f" takes no format`}},
		{spec.Reference{Name: "env", Format: "json"}, false, &spec.Issue{Code: spec.CodeInvalidReference, Message: `unknown format "json" in reference to variable "env"; use one of csv, doublequote, pipe, raw, regex, singlequote, sqlstring`}},
	}
	for _, c := range cases {
		if got := spec.VariableFormatIssue(c.ref, c.adhoc); !reflect.DeepEqual(got, c.want) {
			t.Errorf("VariableFormatIssue(%+v) = %+v", c.ref, got)
		}
	}
}

func TestColumnLabelAndGroupByNames(t *testing.T) {
	t.Parallel()
	for name, want := range map[string][3]bool{
		"ts":                     {true, true, true},
		"t.ts":                   {true, false, false},
		"_x9":                    {true, true, true},
		"9x":                     {false, false, false},
		"a-b":                    {false, false, false},
		strings.Repeat("k", 201): {true, true, false},
		strings.Repeat("k", 200): {true, true, true},
	} {
		got := [3]bool{spec.IsColumnArg(name), spec.IsLabelName(name), spec.IsGroupByKey(name)}
		if got != want {
			t.Errorf("%.20s = %v, want %v", name, got, want)
		}
	}
}

func TestMathRefsListsEachReferenceOnceInOrder(t *testing.T) {
	t.Parallel()
	got := spec.MathRefs("$A + ${a0} * $z9 + $A$Bb_ + ${C")
	if want := []string{"A", "a0", "z9", "Bb_"}; !slices.Equal(got, want) {
		t.Errorf("MathRefs = %q, want %q", got, want)
	}
}

func TestAnExpressionReadsItsMathReferencesOrItsOneInput(t *testing.T) {
	t.Parallel()
	cases := []struct {
		e    spec.Expression
		want []string
	}{
		{spec.Expression{Type: spec.ExpressionMath, Math: "$A + $B", Input: "C"}, []string{"A", "B"}},
		{spec.Expression{Type: spec.ExpressionReduce, Input: "A"}, []string{"A"}},
		{spec.Expression{Type: spec.ExpressionReduce}, nil},
	}
	for _, c := range cases {
		if got := c.e.Inputs(); !slices.Equal(got, c.want) {
			t.Errorf("Inputs(%+v) = %q, want %q", c.e, got, c.want)
		}
	}
}
