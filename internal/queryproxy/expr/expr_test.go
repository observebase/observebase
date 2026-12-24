package expr

import (
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/pkg/spec"
)

var t0 = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

func at(minutes int) time.Time { return t0.Add(time.Duration(minutes) * time.Minute) }

func timed(labels map[string]string, minutes []int, values ...any) datasource.Frame {
	times := make([]any, len(minutes))
	for i, m := range minutes {
		times[i] = at(m)
	}
	return datasource.Frame{Name: "s", Labels: labels, Fields: []datasource.Field{
		{Name: "time", Type: datasource.FieldTime, Values: times},
		{Name: "label", Type: datasource.FieldString, Values: make([]any, len(values))},
		{Name: "v", Type: datasource.FieldNumber, Values: values},
	}}
}

func scalar(v any) datasource.Frame {
	return datasource.Frame{Fields: []datasource.Field{{Name: "v", Type: datasource.FieldNumber, Values: []any{v}}}}
}

func valuesOf(frames []datasource.Frame) [][]any {
	out := make([][]any, len(frames))
	for i, f := range frames {
		out[i] = f.Fields[len(f.Fields)-1].Values
	}
	return out
}

var window = datasource.TimeRange{From: at(0), To: at(4)}

func eval(t *testing.T, e spec.Expression, inputs map[string][]datasource.Frame, limits datasource.Limits) ([]datasource.Frame, error) {
	t.Helper()
	return Eval(e, inputs, window, limits)
}

func TestMathEvaluatesScalarArithmeticWithPrecedence(t *testing.T) {
	t.Parallel()
	inputs := map[string][]datasource.Frame{"A": {scalar(nil)}, "B": {scalar(4.0)}}
	inf := datasource.NonFinite(math.Inf(1))
	cases := map[string]any{
		"1 + 2 * 3":               7.0,
		"(1 + 2) * 3":             9.0,
		"-2 ** 2":                 -4.0,
		"2 ** -1":                 0.5,
		"+5 - 10 % 3":             4.0,
		"1e3 + .5 + 2E-1":         1000.7,
		"1 < 2 && 2 >= 3":         0.0,
		"0 || 2 > 1":              1.0,
		"1 == 1":                  1.0,
		"1 != 1":                  0.0,
		"1 <= 1":                  1.0,
		"!0":                      1.0,
		"!3":                      0.0,
		"1 / 0":                   inf,
		"abs(-3) + ceil(1.2)":     5.0,
		"floor(1.8) + round(2.5)": 4.0,
		"log(1) + exp(0)":         1.0,
		"sqrt(${B})":              2.0,
		"is_null($A)":             1.0,
		"is_nan($A)":              1.0,
		"is_number(1 / 0)":        0.0,
		"is_inf(1 / 0)":           1.0,
		"$A > 1":                  nil,
		"!$A":                     nil,
		"$A + 1":                  nil,
	}
	for text, want := range cases {
		got, err := eval(t, spec.Expression{Type: spec.ExpressionMath, Math: text}, inputs, datasource.Limits{})
		if err != nil {
			t.Errorf("%s: %v", text, err)
			continue
		}
		if v := valuesOf(got); len(v) != 1 || len(v[0]) != 1 || !reflect.DeepEqual(v[0][0], want) {
			if f, ok := v[0][0].(float64); !ok || math.Abs(f-want.(float64)) > 1e-9 {
				t.Errorf("%s = %#v, want %#v", text, v, want)
			}
		}
	}
}

func TestMathRefusesMalformedText(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"1 +":       "the expression ends too early",
		"foo(1)":    `unknown function "foo"`,
		"abs 1":     `function "abs" needs parentheses`,
		"abs(1":     `function "abs" takes one argument and needs a closing parenthesis`,
		"(1":        "missing closing parenthesis",
		"1 2":       `unexpected "2"`,
		"1e":        `unexpected "e"`,
		")":         `unexpected ")"`,
		"$":         "a $ must be followed by a query ref at position 0",
		"1 + ${A":   "a $ must be followed by a query ref at position 4",
		"1 # 2":     `unexpected character "#" at position 2`,
		"1.2.3":     `"1.2.3" is not a number`,
		"(1 2)":     "missing closing parenthesis",
		"-":         "the expression ends too early",
		"2 ** )":    `unexpected ")"`,
		"abs(1 +)":  `unexpected ")"`,
		"(1 +)":     `unexpected ")"`,
		"1 + (2 +)": `unexpected ")"`,
	}
	for text, want := range cases {
		_, err := eval(t, spec.Expression{Type: spec.ExpressionMath, Math: text}, nil, datasource.Limits{})
		if err == nil || err.Error() != "expression failed: math: "+want || !errors.Is(err, ErrExpression) {
			t.Errorf("%s: err = %v, want math: %s", text, err, want)
		}
	}
}

func TestMathJoinsSeriesByRelatedLabelsAndAlignsTimes(t *testing.T) {
	t.Parallel()
	a := map[string]string{"job": "a"}
	b := map[string]string{"job": "b"}
	ab := map[string]string{"job": "a", "pod": "1"}
	inputs := map[string][]datasource.Frame{
		"A": {timed(a, []int{0, 1, 2}, 1.0, 2.0, 3.0), timed(b, []int{0}, 10.0)},
		"B": {timed(ab, []int{1, 2, 3}, 100.0, 200.0, 300.0)},
		"C": {scalar(2.0)},
	}
	got, err := eval(t, spec.Expression{Type: spec.ExpressionMath, Math: "$A + $B"}, inputs, datasource.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	want := []datasource.Frame{{Labels: ab, Fields: []datasource.Field{
		{Name: "Time", Type: datasource.FieldTime, Values: []any{at(1), at(2)}},
		{Name: "Value", Type: datasource.FieldNumber, Values: []any{102.0, 203.0}},
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("$A + $B = %+v, want %+v", got, want)
	}
	for text, want := range map[string][][]any{
		"$C - $B": {{-98.0, -198.0, -298.0}},
		"$B / $C": {{50.0, 100.0, 150.0}},
		"$C * $C": {{4.0}},
		"-$A":     {{-1.0, -2.0, -3.0}, {-10.0}},
	} {
		got, err := eval(t, spec.Expression{Type: spec.ExpressionMath, Math: text}, inputs, datasource.Limits{})
		if err != nil || !reflect.DeepEqual(valuesOf(got), want) {
			t.Errorf("%s = %v, %v; want %v", text, valuesOf(got), err, want)
		}
	}
}

func TestMathStopsAtTheSeriesAndPointLimitsWhileJoining(t *testing.T) {
	t.Parallel()
	inputs := map[string][]datasource.Frame{
		"A": {timed(nil, []int{0, 1}, 1.0, 2.0), timed(nil, []int{0, 1}, 1.0, 2.0)},
		"B": {scalar(1.0)},
	}
	cases := []struct {
		limits datasource.Limits
		want   string
	}{
		{datasource.Limits{MaxSeries: 1}, "query limit exceeded: series limit exceeded: expression produced more than 1 series"},
		{datasource.Limits{MaxPoints: 3}, "query limit exceeded: points limit exceeded: expression produced more than 3 points"},
	}
	for _, text := range []string{"$A + $B", "-($A + $B)", "abs($A + $B)", "($A + $B) * 2", "2 * ($A + $B)", "-$A"} {
		for _, c := range cases {
			_, err := eval(t, spec.Expression{Type: spec.ExpressionMath, Math: text}, inputs, c.limits)
			if err == nil || err.Error() != c.want || !errors.Is(err, datasource.ErrLimitExceeded) {
				t.Errorf("%s with %+v: err = %v, want %s", text, c.limits, err, c.want)
			}
		}
	}
}

func TestReduceAppliesTheModeThenTheReducer(t *testing.T) {
	t.Parallel()
	seven := 7.0
	inputs := map[string][]datasource.Frame{
		"A": {timed(map[string]string{"k": "v"}, []int{0, 1, 2, 3}, 4.0, nil, 1.0, datasource.NonFinite(math.Inf(1)))},
		"B": {timed(nil, []int{0, 1, 2, 3}, 4.0, 1.0, 3.0, 2.0)},
		"E": {timed(nil, nil)},
		"O": {timed(nil, []int{0, 1, 2}, 3.0, 1.0, 2.0)},
	}
	cases := []struct {
		e    spec.Expression
		want any
	}{
		{spec.Expression{Input: "A", Reducer: "mean"}, nil},
		{spec.Expression{Input: "A", Reducer: "sum", Mode: "dropNonNumbers"}, 5.0},
		{spec.Expression{Input: "A", Reducer: "count", Mode: "dropNonNumbers"}, 2.0},
		{spec.Expression{Input: "A", Reducer: "max", Mode: spec.ModeReplaceNonNumbers, ReplaceWith: &seven}, 7.0},
		{spec.Expression{Input: "B", Reducer: "mean", Mode: "strict"}, 2.5},
		{spec.Expression{Input: "B", Reducer: "min"}, 1.0},
		{spec.Expression{Input: "B", Reducer: "last"}, 2.0},
		{spec.Expression{Input: "B", Reducer: "median"}, 2.5},
		{spec.Expression{Input: "A", Reducer: "median", Mode: spec.ModeReplaceNonNumbers, ReplaceWith: &seven}, 5.5},
		{spec.Expression{Input: "O", Reducer: "median"}, 2.0},
		{spec.Expression{Input: "B", Reducer: "mode"}, nil},
		{spec.Expression{Input: "E", Reducer: "mean"}, nil},
		{spec.Expression{Input: "E", Reducer: "sum"}, 0.0},
	}
	for _, c := range cases {
		c.e.Type = spec.ExpressionReduce
		got, err := eval(t, c.e, inputs, datasource.Limits{})
		if err != nil || len(got) != 1 || len(got[0].Fields) != 1 || !reflect.DeepEqual(got[0].Fields[0].Values, []any{c.want}) {
			t.Errorf("%+v = %+v, %v; want %v", c.e, got, err, c.want)
		}
	}
	got, _ := eval(t, spec.Expression{Type: spec.ExpressionReduce, Input: "A", Reducer: "last", Mode: "dropNonNumbers"}, inputs, datasource.Limits{})
	if want := []datasource.Frame{{Name: "s", Labels: map[string]string{"k": "v"}, Fields: []datasource.Field{{Name: "Value", Type: datasource.FieldNumber, Values: []any{1.0}}}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("reduce keeps name and labels: %+v", got)
	}
}

func TestResampleBucketsByWindowAndFillsGaps(t *testing.T) {
	t.Parallel()
	inputs := map[string][]datasource.Frame{
		"A": {timed(nil, []int{-1, 0, 0, 2, 2, 5}, 9.0, 1.0, 3.0, 2.0, nil, 9.0)},
	}
	cases := map[[2]string][]any{
		{"", ""}:            {2.0, nil, 2.0, nil, nil},
		{"min", "pad"}:      {1.0, 1.0, 2.0, 2.0, 2.0},
		{"max", "backfill"}: {3.0, 2.0, 2.0, nil, nil},
		{"sum", ""}:         {4.0, nil, 2.0, nil, nil},
		{"last", ""}:        {3.0, nil, 2.0, nil, nil},
	}
	for mode, want := range cases {
		e := spec.Expression{Type: spec.ExpressionResample, Input: "A", Window: "1m", Downsampler: mode[0], Upsampler: mode[1]}
		got, err := eval(t, e, inputs, datasource.Limits{})
		if err != nil || !reflect.DeepEqual(valuesOf(got), [][]any{want}) {
			t.Errorf("%v = %v, %v; want %v", mode, valuesOf(got), err, want)
		}
		if err == nil && !reflect.DeepEqual(got[0].Fields[0].Values, []any{at(0), at(1), at(2), at(3), at(4)}) {
			t.Errorf("%v times = %v", mode, got[0].Fields[0].Values)
		}
	}
	odd, err := Eval(spec.Expression{Type: spec.ExpressionResample, Input: "A", Window: "2m"}, inputs,
		datasource.TimeRange{From: at(0), To: at(5)}, datasource.Limits{})
	if err != nil || !reflect.DeepEqual(valuesOf(odd), [][]any{{2.0, 2.0, 9.0}}) {
		t.Errorf("2m resample = %v, %v", valuesOf(odd), err)
	}
}

func TestThresholdComparesEachValue(t *testing.T) {
	t.Parallel()
	inputs := map[string][]datasource.Frame{"A": {timed(nil, []int{0, 1, 2, 3, 4}, 1.0, 2.0, 3.0, 4.0, nil)}}
	cases := map[string]struct {
		params []float64
		want   []any
	}{
		"gt":                   {[]float64{2}, []any{0.0, 0.0, 1.0, 1.0, nil}},
		"lt":                   {[]float64{2}, []any{1.0, 0.0, 0.0, 0.0, nil}},
		"withinRange":          {[]float64{3, 1}, []any{0.0, 1.0, 0.0, 0.0, nil}},
		"outsideRange":         {[]float64{2, 3}, []any{1.0, 0.0, 0.0, 1.0, nil}},
		"withinRangeIncluded":  {[]float64{2, 3}, []any{0.0, 1.0, 1.0, 0.0, nil}},
		"outsideRangeIncluded": {[]float64{2, 3}, []any{1.0, 1.0, 1.0, 1.0, nil}},
	}
	for evaluator, c := range cases {
		e := spec.Expression{Type: spec.ExpressionThreshold, Input: "A", Evaluator: evaluator, Params: c.params}
		got, err := eval(t, e, inputs, datasource.Limits{})
		if err != nil || !reflect.DeepEqual(valuesOf(got), [][]any{c.want}) {
			t.Errorf("%s = %v, %v; want %v", evaluator, valuesOf(got), err, c.want)
		}
	}
}

func TestEvalRefusesBadExpressionsAndInputs(t *testing.T) {
	t.Parallel()
	inputs := map[string][]datasource.Frame{
		"A":     {timed(nil, []int{0, 1}, 1.0, 2.0)},
		"N":     {scalar(1.0)},
		"Text":  {scalar("x")},
		"Short": {{Fields: []datasource.Field{{Name: "t", Type: datasource.FieldTime, Values: []any{at(0)}}, {Type: datasource.FieldNumber, Values: []any{1.0, 2.0}}}}},
		"BadT":  {{Fields: []datasource.Field{{Name: "t", Type: datasource.FieldTime, Values: []any{"x"}}, {Type: datasource.FieldNumber, Values: []any{1.0}}}}},
		"Table": {{Fields: []datasource.Field{{Type: datasource.FieldNumber, Values: []any{1.0, 2.0}}}}},
	}
	cases := []struct {
		e    spec.Expression
		want string
	}{
		{spec.Expression{Type: "sql"}, `expression failed: unknown expression type "sql"`},
		{spec.Expression{Type: spec.ExpressionReduce, Input: "Z"}, `expression failed: input "Z" is not available`},
		{spec.Expression{Type: spec.ExpressionMath, Math: "$Z + 1"}, `expression failed: input "Z" is not available`},
		{spec.Expression{Type: spec.ExpressionMath, Math: "$Text + 1"}, `expression failed: input "Text": a number field holds a string value`},
		{spec.Expression{Type: spec.ExpressionReduce, Input: "Short"}, `expression failed: input "Short": time field "t" has 1 values for 2 numbers`},
		{spec.Expression{Type: spec.ExpressionReduce, Input: "BadT"}, `expression failed: input "BadT": time field "t" holds a string value`},
		{spec.Expression{Type: spec.ExpressionReduce, Input: "Table"}, `expression failed: input "Table" is a table, not a time series or a number`},
		{spec.Expression{Type: spec.ExpressionReduce, Input: "A", Mode: "clamp"}, `expression failed: reduce: unknown mode "clamp"`},
		{spec.Expression{Type: spec.ExpressionReduce, Input: "A", Mode: spec.ModeReplaceNonNumbers}, "expression failed: reduce: mode replaceNonNumbers needs replaceWith"},
		{spec.Expression{Type: spec.ExpressionResample, Input: "A", Window: "soon"}, `expression failed: resample: "soon" is not a valid interval`},
		{spec.Expression{Type: spec.ExpressionResample, Input: "N", Window: "1m"}, "expression failed: resample: input must be a time series, not a single number"},
		{spec.Expression{Type: spec.ExpressionResample, Input: "A", Window: "1s"}, "query limit exceeded: points limit exceeded: resampling every 1s would produce more than 100 points"},
		{spec.Expression{Type: spec.ExpressionThreshold, Input: "A", Evaluator: "gt"}, "expression failed: threshold: gt takes 1 parameters"},
		{spec.Expression{Type: spec.ExpressionThreshold, Input: "A", Evaluator: "near", Params: []float64{1, 2}}, `expression failed: threshold: unknown evaluator "near"`},
	}
	for _, c := range cases {
		_, err := eval(t, c.e, inputs, datasource.Limits{MaxPoints: 100})
		if err == nil || err.Error() != c.want {
			t.Errorf("%+v: err = %v, want %s", c.e, err, c.want)
		}
	}
	_, err := Eval(spec.Expression{Type: spec.ExpressionResample, Input: "A", Window: "1m"}, inputs, datasource.TimeRange{}, datasource.Limits{})
	if err == nil || err.Error() != "expression failed: resample: the time range is not usable" {
		t.Errorf("zero range: err = %v", err)
	}
}
