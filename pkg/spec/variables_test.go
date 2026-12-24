package spec_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

func option(text, value string) spec.VariableOption {
	return spec.VariableOption{Text: text, Value: value}
}

func TestAVariableRegexKeepsTheMatchesOrTheirGroups(t *testing.T) {
	t.Parallel()
	values := []string{"web-1", "api-2", "web-1", "web", "web-10x"}
	cases := []struct {
		regex string
		in    []string
		want  []spec.VariableOption
	}{
		{"web-.*", values, spec.PlainOptions("web-1", "web-10x")},
		{"/web/", values, spec.PlainOptions("web-1", "web", "web-10x")},
		{"/WEB-([0-9]+)/i", values, spec.PlainOptions("1", "10")},
		{"/web(-[0-9])?$/", values, spec.PlainOptions("-1")},
		{"/([0-9])/g", []string{"a1b2", "c3"}, spec.PlainOptions("1", "2", "3")},
		{"/(?P<text>[a-z]+)-(?P<value>[0-9]+)/", values, []spec.VariableOption{option("web", "1"), option("api", "2"), option("web", "10")}},
		{"/(?P<value>[0-9]+)/", values, spec.PlainOptions("1", "2", "10")},
		{"/(?P<text>[a-z]+)(?P<value>[0-9]*)$/m", []string{"pod", "pod7"}, []spec.VariableOption{option("pod", "pod"), option("pod", "7")}},
	}
	for _, c := range cases {
		re, err := spec.CompileVariableRegex(c.regex)
		if err != nil {
			t.Fatalf("CompileVariableRegex(%q) = %v", c.regex, err)
		}
		if got := spec.ApplyVariableRegex(re, c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s = %+v", c.regex, got)
		}
	}
	re, _ := spec.CompileVariableRegex("/a/gsmiiy")
	if !re.Global || re.String() != "(?smi)a" {
		t.Errorf("flags = %q global %v", re.String(), re.Global)
	}
}

func TestAnInvalidVariableRegexIsReported(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"/web":  `"/web" is not a valid regular expression: a /pattern/flags needs a closing slash`,
		"/a/x":  `"/a/x" is not a valid regular expression: unsupported flag 'x'`,
		"(":     "\"(\" is not a valid regular expression: error parsing regexp: missing closing ): `^($`",
		"/a(?/": "\"/a(?/\" is not a valid regular expression: error parsing regexp: invalid or unsupported Perl syntax: `(?`",
	}
	for regex, want := range cases {
		if _, err := spec.CompileVariableRegex(regex); err == nil || err.Error() != want {
			t.Errorf("CompileVariableRegex(%q) = %v", regex, err)
		}
	}
}

func TestStaticOptionsJoinTheQueriedOnes(t *testing.T) {
	t.Parallel()
	queried := spec.PlainOptions("b", "a")
	static := []spec.StaticOption{{Text: "All pods", Value: "*"}, {Text: "a", Value: "a"}}
	cases := []struct {
		v    spec.Variable
		want []spec.VariableOption
	}{
		{spec.Variable{}, queried},
		{spec.Variable{StaticOptions: static}, []spec.VariableOption{option("All pods", "*"), option("a", "a"), option("b", "b")}},
		{spec.Variable{StaticOptions: static, StaticOrder: "after"}, []spec.VariableOption{option("b", "b"), option("a", "a"), option("All pods", "*")}},
		{spec.Variable{StaticOptions: static, StaticOrder: "sorted", Sort: "alphaDesc"}, []spec.VariableOption{option("b", "b"), option("a", "a"), option("All pods", "*")}},
	}
	for _, c := range cases {
		if got := spec.WithStaticOptions(c.v, queried); !reflect.DeepEqual(got, c.want) {
			t.Errorf("WithStaticOptions(%+v) = %+v", c.v, got)
		}
	}
}

func TestOptionsSortByTheirText(t *testing.T) {
	t.Parallel()
	huge := strings.Repeat("9", 400)
	cases := []struct {
		order        string
		values, want []string
	}{
		{"alpha", []string{"b", "B", "\U0001F601", "ｚ", "\U0001F600", "a"}, []string{"B", "a", "b", "\U0001F600", "\U0001F601", "ｚ"}},
		{"alpha", []string{"\uFFFD", "\U0001F600", "\uD7FB", "\U00010000"}, []string{"\uD7FB", "\U00010000", "\U0001F600", "\uFFFD"}},
		{"alphaDesc", []string{"a", "c", "b"}, []string{"c", "b", "a"}},
		{"natural", []string{"a", "a1"}, []string{"a", "a1"}},
		{"natural", []string{"b", "10", "a", "9"}, []string{"9", "10", "a", "b"}},
		{"num", []string{"none", "other"}, []string{"none", "other"}},
		{"num", []string{"x10", "none", "x9", huge, "2"}, []string{"none", "2", "x9", "x10", huge}},
		{"numDesc", []string{"x10", "none", "x9"}, []string{"x10", "x9", "none"}},
		{"", []string{"b", "a"}, []string{"b", "a"}},
	}
	for _, c := range cases {
		got := spec.OptionTexts(spec.SortVariableOptions(spec.PlainOptions(c.values...), c.order))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %q = %q", c.order, c.values, got)
		}
	}
	if got := spec.OptionValues([]spec.VariableOption{option("Prod", "prod")}); !reflect.DeepEqual(got, []string{"prod"}) {
		t.Errorf("OptionValues = %q", got)
	}
}

func TestOptionsSelectionsAndRuleValuesHaveTwoJSONForms(t *testing.T) {
	t.Parallel()
	roundTrip := []struct {
		json string
		into any
		want any
	}{
		{`"prod"`, &spec.VariableOption{}, &spec.VariableOption{Text: "prod", Value: "prod"}},
		{`{"text":"Production","value":"prod"}`, &spec.VariableOption{}, &spec.VariableOption{Text: "Production", Value: "prod"}},
		{`"a"`, &spec.Selection{}, &spec.Selection{Values: []string{"a"}}},
		{`["a","b"]`, &spec.Selection{}, &spec.Selection{Values: []string{"a", "b"}, List: true}},
		{`[]`, &spec.Selection{}, &spec.Selection{Values: []string{}, List: true}},
		{`[{"key":"pod","operator":"=","value":"a"}]`, &spec.Selection{}, &spec.Selection{Filters: []spec.AdhocFilter{{Key: "pod", Operator: "=", Value: "a"}}}},
		{`"high"`, &spec.RuleValue{}, &spec.RuleValue{Text: "high"}},
		{`2.5`, &spec.RuleValue{}, &spec.RuleValue{Number: 2.5, IsNumber: true}},
	}
	for _, c := range roundTrip {
		if err := json.Unmarshal([]byte(c.json), c.into); err != nil || !reflect.DeepEqual(c.into, c.want) {
			t.Errorf("Unmarshal(%s) = %+v, %v", c.json, c.into, err)
			continue
		}
		if out, err := json.Marshal(c.into); err != nil || string(out) != c.json {
			t.Errorf("Marshal(%+v) = %s, %v", c.into, out, err)
		}
	}
	if out, _ := json.Marshal(spec.Selection{}); string(out) != `""` {
		t.Errorf("empty selection = %s", out)
	}
	failures := []struct {
		json string
		into any
		want string
	}{
		{`{"text":"a","value":"b","x":1}`, &spec.VariableOption{}, "spec: an option must be a string or an object with text and value"},
		{`5`, &spec.Selection{}, "spec: selection must be a string, an array of strings or an array of filters"},
		{`true`, &spec.RuleValue{}, "spec: rule value must be a string or a number"},
	}
	for _, c := range failures {
		if err := json.Unmarshal([]byte(c.json), c.into); err == nil || err.Error() != c.want {
			t.Errorf("Unmarshal(%s) = %v", c.json, err)
		}
	}
}
