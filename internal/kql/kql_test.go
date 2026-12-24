package kql

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func render(n *Node) string {
	parts := []string{string(n.Kind), fmt.Sprintf("%d:%d", n.Start, n.End)}
	if n.Field != "" {
		parts = append(parts, n.Field)
	}
	if n.Op != "" {
		parts = append(parts, n.Op)
	}
	switch n.Kind {
	case Match, Range, Free:
		parts = append(parts, strconv.Quote(n.Value))
	}
	if n.Quoted {
		parts = append(parts, "quoted")
	}
	if n.Wildcard {
		parts = append(parts, "wildcard")
	}
	for _, c := range n.Children {
		parts = append(parts, render(c))
	}
	return "(" + strings.Join(parts, " ") + ")"
}

func TestParseMatchesTheSharedCases(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Text, AST, Error string
		Start, End       int
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		root, diags := Parse(c.Text)
		if c.Error != "" {
			want := []Diagnostic{{Severity: SeverityError, Message: c.Error, Start: c.Start, End: c.End}}
			if root != nil || !reflect.DeepEqual(diags, want) {
				t.Errorf("Parse(%q) = %v, %+v; want %+v", c.Text, root, diags, want)
			}
			continue
		}
		if len(diags) != 0 || root == nil {
			t.Errorf("Parse(%q) failed: %+v", c.Text, diags)
			continue
		}
		if got := render(root); got != c.AST {
			t.Errorf("Parse(%q) =\n%s\nwant\n%s", c.Text, got, c.AST)
		}
	}
}

func TestParseRefusesQueriesPastTheComplexityLimits(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"deep":              strings.Repeat("(", maxDepth+1) + "a" + strings.Repeat(")", maxDepth+1),
		"wide":              strings.TrimSuffix(strings.Repeat("a or ", maxNodes+1), " or "),
		"wide list":         "f:(" + strings.TrimSuffix(strings.Repeat("a or ", maxListNodes+1), " or ") + ")",
		"deep not":          strings.Repeat("not ", maxDepth+1) + "a",
		"wide match":        strings.TrimSuffix(strings.Repeat("f:a or ", maxNodes+1), " or "),
		"deep value":        "f:" + strings.Repeat("(", maxDepth+1) + "a" + strings.Repeat(")", maxDepth+1),
		"wide after a list": "f:(x) or " + strings.TrimSuffix(strings.Repeat("a or ", maxNodes+1), " or "),
	}
	for name, text := range cases {
		if _, diags := Parse(text); len(diags) != 1 || diags[0].Message != tooComplex {
			t.Errorf("%s: diags = %+v, want %q", name, diags, tooComplex)
		}
	}
	accepted := map[string]string{
		"a value list past maxNodes":   "f:(" + strings.TrimSuffix(strings.Repeat("a or ", maxNodes+1), " or ") + ")",
		"exactly maxDepth":             strings.Repeat("(", maxDepth) + "a" + strings.Repeat(")", maxDepth),
		"sibling groups":               strings.Repeat("(a) ", maxDepth+1),
		"exactly maxNodes":             strings.TrimSuffix(strings.Repeat("a or ", maxNodes-1), " or "),
		"exactly maxListNodes in list": "f:(" + strings.TrimSuffix(strings.Repeat("a or ", maxListNodes-1), " or ") + ")",
	}
	for name, text := range accepted {
		if root, diags := Parse(text); root == nil || diags != nil {
			t.Errorf("%s: diags = %+v", name, diags)
		}
	}
}

func TestParseReportsNestedQueriesAsAValueAndInsideAList(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]Diagnostic{
		"{a}":       {SeverityError, "nested queries are not supported", 0, 3},
		"a:({b} c)": {SeverityError, "nested queries are not supported", 3, 6},
		"a:(b))":    {SeverityError, `unexpected ")"`, 5, 6},
	} {
		if _, diags := Parse(text); !reflect.DeepEqual(diags, []Diagnostic{want}) {
			t.Errorf("Parse(%q) = %+v, want %+v", text, diags, want)
		}
	}
	if root, diags := Parse("   "); root != nil || diags != nil {
		t.Errorf("Parse of blanks = %v, %v", root, diags)
	}
}

func TestParseEndsAWordAtAParenthesisAndAStringAtItsLastByte(t *testing.T) {
	t.Parallel()
	if root, diags := Parse("a(b)"); diags != nil || render(root) != `(and 0:4 (free 0:1 "a") (group 1:4 (free 2:3 "b")))` {
		t.Errorf("Parse(a(b)) = %v, %+v", root, diags)
	}
	want := []Diagnostic{{SeverityError, "unterminated string", 2, 5}}
	if root, diags := Parse(`a:"x\`); root != nil || !reflect.DeepEqual(diags, want) {
		t.Errorf("a trailing backslash: %v, %+v", root, diags)
	}
}

func TestCompileBuildsTheQueryDSL(t *testing.T) {
	t.Parallel()
	fields := Fields{"message": Text, "host": Keyword, "latency": Number, "log.level": Keyword}
	cases := map[string]string{
		`message:"disk full"`: `{"match_phrase":{"message":"disk full"}}`,
		`host:"web"`:          `{"match":{"host":"web"}}`,
		`host:web-*`:          `{"wildcard":{"host":{"case_insensitive":true,"value":"web-*"}}}`,
		`host:a\?b*`:          `{"wildcard":{"host":{"case_insensitive":true,"value":"a\\?b*"}}}`,
		`host:a\\b*`:          `{"wildcard":{"host":{"case_insensitive":true,"value":"a\\\\b*"}}}`,
		`latency >= 250`:      `{"range":{"latency":{"gte":"250"}}}`,
		`host:*`:              `{"exists":{"field":"host"}}`,
		`log.*:err*`:          `{"query_string":{"analyze_wildcard":true,"fields":["log.*"],"lenient":true,"query":"err*"}}`,
		`log.*:"x y"`:         `{"multi_match":{"fields":["log.*"],"lenient":true,"query":"x y","type":"phrase"}}`,
		`a\-b*`:               `{"query_string":{"analyze_wildcard":true,"lenient":true,"query":"a\\-b*"}}`,
		`timeout`:             `{"multi_match":{"lenient":true,"query":"timeout","type":"best_fields"}}`,
		`(host:a or not host:b) latency < 5`: `{"bool":{"filter":[{"bool":{"minimum_should_match":1,"should":[{"match":{"host":"a"}},` +
			`{"bool":{"must_not":[{"match":{"host":"b"}}]}}]}},{"range":{"latency":{"lt":"5"}}}]}}`,
	}
	for text, want := range cases {
		got, err := Compile(text, fields)
		if err != nil || len(got.Diagnostics) != 0 {
			t.Errorf("Compile(%q) = %+v, %v", text, got, err)
			continue
		}
		if b, _ := json.Marshal(got.Query); string(b) != want {
			t.Errorf("Compile(%q) =\n%s\nwant\n%s", text, b, want)
		}
	}
}

func TestCompileReturnsTheFirstParseErrorOrNothingForBlankText(t *testing.T) {
	t.Parallel()
	got, err := Compile("a and", nil)
	want := Compiled{Diagnostics: []Diagnostic{{SeverityError, `expected a value after "and"`, 2, 5}}}
	if err == nil || err.Error() != `expected a value after "and"` || !reflect.DeepEqual(got, want) {
		t.Fatalf("Compile = %+v, %v", got, err)
	}
	if got, err := Compile(" ", nil); err != nil || !reflect.DeepEqual(got, Compiled{}) {
		t.Fatalf("Compile(blank) = %+v, %v", got, err)
	}
}

func TestCompileWarnsOfUnknownFieldsWithASuggestion(t *testing.T) {
	t.Parallel()
	fields := Fields{"service.name": Keyword, "service.name.keyword": Keyword, "Level": Keyword, "a.host": Keyword, "b.host": Keyword, "log.lvl": Keyword}
	got, err := Compile(`(name:x or nme:z) and level:e and host:h and log.*:e and svc.*:e and nme:w and level>1 and log.lvl:1`, fields)
	if err != nil {
		t.Fatal(err)
	}
	wantUnknown := []UnknownField{
		{Name: "name", Suggestion: "service.name"},
		{Name: "nme", Required: true},
		{Name: "level", Suggestion: "Level", Required: true},
		{Name: "host", Required: true},
		{Name: "svc.*", Required: true},
	}
	if !reflect.DeepEqual(got.UnknownFields, wantUnknown) {
		t.Errorf("UnknownFields = %+v, want %+v", got.UnknownFields, wantUnknown)
	}
	wantDiags := []Diagnostic{
		{SeverityWarning, `unknown field "name"; did you mean "service.name"?`, 1, 5},
		{SeverityWarning, `unknown field "nme"`, 11, 14},
		{SeverityWarning, `unknown field "level"; did you mean "Level"?`, 22, 27},
		{SeverityWarning, `unknown field "host"`, 34, 38},
		{SeverityWarning, `unknown field "svc.*"`, 57, 62},
	}
	if !reflect.DeepEqual(got.Diagnostics, wantDiags) {
		t.Errorf("Diagnostics = %+v, want %+v", got.Diagnostics, wantDiags)
	}
}

func TestCompileMarksAnOptionalUnknownFieldRequiredWhenItRecurs(t *testing.T) {
	t.Parallel()
	got, err := Compile("(zz:1 or host:1) and zz:3 and host:2", Fields{"host": Keyword})
	if want := []UnknownField{{Name: "zz", Required: true}}; err != nil || !reflect.DeepEqual(got.UnknownFields, want) {
		t.Errorf("UnknownFields = %+v, %v; want %+v", got.UnknownFields, err, want)
	}
}

func TestCompileKnowingAsksTheCallerAndNilFieldsSkipTheCheck(t *testing.T) {
	t.Parallel()
	got, _ := CompileKnowing("a:1 b:2", Fields{}, func(f string) bool { return f == "a" })
	if want := []UnknownField{{Name: "b", Required: true}}; !reflect.DeepEqual(got.UnknownFields, want) {
		t.Errorf("UnknownFields = %+v, want %+v", got.UnknownFields, want)
	}
	if got, _ := Compile("a:1", nil); got.UnknownFields != nil || got.Diagnostics != nil {
		t.Errorf("nil fields reported %+v", got)
	}
}

func TestGlobMatch(t *testing.T) {
	t.Parallel()
	cases := []struct {
		pattern, name string
		want          bool
	}{
		{"log.*", "log.level", true},
		{"log.*", "logs.level", false},
		{"*.level", "log.level", true},
		{"a*b*c", "axxbyyc", true},
		{"a*b*c", "axxbyy", false},
		{"a*b*c", "axxcyy", false},
		{"a*b*b", "axb", false},
		{"a*c", "abcbd", false},
		{"log.level", "log.level", true},
	}
	for _, c := range cases {
		if got := globMatch(c.pattern, c.name); got != c.want {
			t.Errorf("globMatch(%q, %q) = %v", c.pattern, c.name, got)
		}
	}
}

func TestClassifyReadsTheFormPrefix(t *testing.T) {
	t.Parallel()
	type result struct {
		form   Form
		body   string
		offset int
	}
	cases := map[string]result{
		"  a:b ":           {FormKQL, "a:b", 2},
		"\n{\"query\":{}}": {FormDSL, `{"query":{}}`, 1},
		" LUCENE:  a:b":    {FormLucene, "a:b", 10},
		"kql:x":            {FormKQL, "x", 4},
		"luc":              {FormKQL, "luc", 0},
		"lucene:":          {FormLucene, "", 7},
	}
	for text, want := range cases {
		form, body, offset := Classify(text, FormKQL)
		if got := (result{form, body, offset}); got != want {
			t.Errorf("Classify(%q) = %+v, want %+v", text, got, want)
		}
	}
}
