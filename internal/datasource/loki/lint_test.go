package loki_test

import (
	"reflect"
	"testing"

	"github.com/observebase/observebase/internal/datasource"
)

func TestLintFindsTheFirstProblemInALogQLQuery(t *testing.T) {
	t.Parallel()
	d := open(t, newFake(t))
	for query, want := range map[string][]datasource.Diagnostic{
		`{app="shop"} |= "a|b" |~ "x" != "y" | json | logfmt | level="error" | duration >= 2s | (a="b")`: {},
		"{app=\"shop\"} # | jsn\n| json":                     {},
		`{app="shop"} # trailing comment`:                    {},
		"{app=`a\\`} | json":                                 {},
		`sum by (level) (count_over_time({app="shop"}[5m]))`: {},
		`{app="shop"} | jsn`:                                 {{Severity: datasource.SeverityError, Message: `unknown pipeline stage "jsn"`, Start: 15, End: 18}},
		`{app="shop"} |`:                                     {{Severity: datasource.SeverityError, Message: `expected a parser, formatter or label filter after "|"`, Start: 13, End: 14}},
		`{app="shop"} | 9x`:                                  {{Severity: datasource.SeverityError, Message: `expected a parser, formatter or label filter after "|"`, Start: 13, End: 14}},
		`{app="shop"`:                                        {{Severity: datasource.SeverityError, Message: `unclosed "{"`, Start: 0, End: 1}},
		`{app="shop"}}`:                                      {{Severity: datasource.SeverityError, Message: `unexpected "}"`, Start: 12, End: 13}},
		`rate({a="b"}[5m)]`:                                  {{Severity: datasource.SeverityError, Message: `unexpected ")"`, Start: 15, End: 16}},
		`count_over_time(x[5m])`:                             {{Severity: datasource.SeverityError, Message: `a LogQL query needs a stream selector such as {service_name="checkout"}`, Start: 0, End: 22}},
		`{app="shop`:                                         {{Severity: datasource.SeverityError, Message: "unterminated string at offset 5"}},
	} {
		got, err := d.Lint(t.Context(), query)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v, %v, want %+v", query, got, err, want)
		}
	}
}

func TestLintWarnsAboutAProblemInsideAVariable(t *testing.T) {
	t.Parallel()
	d := open(t, newFake(t))
	for query, want := range map[string][]datasource.Diagnostic{
		`{app="shop"} | $stage`: {{Severity: datasource.SeverityWarning, Message: `could not lint around a variable: unknown pipeline stage "x"`, Start: 15, End: 21}},
		`{app="$app"} | jsn`:    {{Severity: datasource.SeverityError, Message: `unknown pipeline stage "jsn"`, Start: 15, End: 18}},
		`$selector | jsn`:       {{Severity: datasource.SeverityError, Message: `unknown pipeline stage "jsn"`, Start: 12, End: 15}},
		`{app="$app"}`:          {},
	} {
		got, err := d.Lint(t.Context(), query)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v, %v, want %+v", query, got, err, want)
		}
	}
}
