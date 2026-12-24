package spec_test

import (
	"bytes"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

func withTitle(title string) []byte {
	return specDoc(`"description":"`+title+`"`, stat("p", 0, 0, 3, 1))
}

func TestParseRefusesWhatIsNotWellFormedJSON(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		doc  []byte
		want []string
	}{
		{"too large", bytes.Repeat([]byte(" "), spec.MaxBytes+1), []string{" too_large: document is 1048577 bytes; the limit is 1048576 bytes"}},
		{"not UTF-8", []byte("{\"title\":\"\xff\"}"), []string{" malformed_json: document is not valid UTF-8"}},
		{"a lone low surrogate", []byte(`{"title":"\udc00"}`), []string{" malformed_json: document has an unpaired UTF-16 surrogate escape at byte offset 10"}},
		{"a high surrogate before text", []byte(`{"title":"\ud800x"}`), []string{" malformed_json: document has an unpaired UTF-16 surrogate escape at byte offset 10"}},
		{"a high surrogate before a letter", []byte(`{"title":"\ud800A"}`), []string{" malformed_json: document has an unpaired UTF-16 surrogate escape at byte offset 10"}},
		{"a high surrogate ending the document", []byte(`{"title":"\ud800`), []string{" malformed_json: document has an unpaired UTF-16 surrogate escape at byte offset 10"}},
		{"a bad escape", []byte(`{"title":"\uZZZZ"}`), []string{" malformed_json: invalid JSON near byte offset 16: invalid escape sequence `\\uZZZZ` in string"}},
		{"deep nesting", []byte(strings.Repeat("[", 101) + strings.Repeat("]", 101)), []string{" malformed_json: invalid JSON near byte offset 101: nesting is deeper than 100 levels"}},
		{"deep objects", []byte(strings.Repeat(`{"a":`, 101) + "1" + strings.Repeat("}", 101)), []string{" malformed_json: invalid JSON near byte offset 501: nesting is deeper than 100 levels"}},
		{"trailing data", []byte(`{} {}`), []string{" malformed_json: unexpected data after the top-level JSON value at byte offset 2"}},
		{"truncated", []byte(`{"a":`), []string{" malformed_json: invalid JSON near byte offset 5: unexpected EOF"}},
		{"duplicate keys", []byte(`{"title":"a","title":"b","x":{"a/b":1,"a/b":2}}`), []string{
			`/title duplicate_key: member "title" appears more than once in the same object; keep a single value`,
			`/x/a~1b duplicate_key: member "a/b" appears more than once in the same object; keep a single value`,
		}},
		{"duplicate keys in an array item", []byte(`{"y":[{},{"k":1,"k":2}]}`), []string{
			`/y/1/k duplicate_key: member "k" appears more than once in the same object; keep a single value`,
		}},
		{"a NUL in a value", withTitle(`a\u0000b`), []string{"/description schema: value must not contain the NUL character"}},
	}
	for _, c := range cases {
		if got := parseIssues(t, c.doc); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: issues =\n%s\nwant\n%s", c.name, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
	}
	for _, ok := range []string{`😀`, `\\u0000 \\udc00`, `é`, `\ud800\udc00\udbff\udfff`} {
		if _, err := spec.Parse(withTitle(ok)); err != nil {
			t.Errorf("Parse(%s) = %v", ok, err)
		}
	}
	full := withTitle("x")
	if _, err := spec.Parse(append(full, bytes.Repeat([]byte(" "), spec.MaxBytes-len(full))...)); err != nil {
		t.Errorf("Parse of exactly MaxBytes = %v", err)
	}
}

func TestNULIssuesNameEachStringAndPropertyHoldingNUL(t *testing.T) {
	t.Parallel()
	got := issueLines(spec.NULIssues([]byte(`{"b":["ok","\u0000"],"a\u0000":"x"}`)))
	want := []string{
		"/a\x00 schema: property name must not contain the NUL character",
		"/b/1 schema: value must not contain the NUL character",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("NULIssues = %q", got)
	}
	if got := spec.NULIssues([]byte(`{`)); got != nil {
		t.Errorf("NULIssues of invalid JSON = %v", got)
	}
	many := spec.NULIssues([]byte(`[` + strings.TrimSuffix(strings.Repeat(`"\u0000",`, 60), ",") + `]`))
	if len(many) != 50 || many[49].Path != "/49" {
		t.Errorf("NULIssues kept %d, last %v", len(many), many[len(many)-1])
	}
	keys := spec.NULIssues([]byte(`{` + strings.TrimSuffix(strings.Repeat(`"\u0000":1,`, 1), ",") + `,"a":{"\u0000":"\u0000"}}`))
	if len(keys) != 3 {
		t.Errorf("NULIssues of names = %v", keys)
	}
	var values, names []string
	for i := range 60 {
		values = append(values, fmt.Sprintf(`"k%02d":"\u0000"`, i))
		names = append(names, fmt.Sprintf(`"\u0000%02d":1`, i))
	}
	for kind, doc := range map[string]string{"values": "{" + strings.Join(values, ",") + "}", "names": "{" + strings.Join(names, ",") + "}"} {
		if got := spec.NULIssues([]byte(doc)); len(got) != 50 {
			t.Errorf("NULIssues of 60 %s in one object kept %d", kind, len(got))
		}
	}
}

func TestSchemaIssuesNameThePropertyAtFault(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		doc  []byte
		want []string
	}{
		{"a panel without its type", specDoc("", `{"id":"p","title":"x","gridPos":{"x":0,"y":0,"w":30,"h":1},"zzz":1}`), []string{
			"/panels/0 schema: missing property 'type'",
			"/panels/0/gridPos/w schema: maximum: got 30, want 24",
			"/panels/0 schema: additional properties 'zzz' not allowed",
		}},
		{"variables without a name or type", specDoc(`"variables":[{},{"name":"a"}]`, stat("p", 0, 0, 3, 1)), []string{
			"/variables/0 schema: missing properties 'name', 'type'",
			"/variables/1 schema: missing property 'type'",
		}},
		{"no panels", specDoc(""), []string{"/panels schema: minItems: got 0, want 1"}},
		{"an unknown override unit and an extra member", specDoc("", panel("p", "stat", 0, 0, 3, 1, promQuery+`,"aa":1,"overrides":[{"match":{"series":"x"},"unit":"bogus"}]`)), []string{
			`/panels/0/overrides/0/unit unknown_unit: unknown unit "bogus"; use a Grafana unit id such as "reqps", "s", "bytes" or "percent", or a custom "suffix:<text>" or "prefix:<text>"`,
			"/panels/0 schema: additional properties 'aa' not allowed",
		}},
		{"a query with two kinds", specDoc("", panel("p", "stat", 0, 0, 3, 1, `"datasource":"prom","queries":[{"query":"up","expression":{"type":"math","math":"$A"}},{}]`)), []string{
			"/panels/0/queries/0 schema: a query must have exactly one of query, expression, source",
			"/panels/0/queries/1 schema: a query must have exactly one of query, expression, source",
		}},
		{"queries on a text panel", specDoc("", panel("p", "text", 0, 0, 3, 1, `"content":"hi","queries":[{"query":"up"}]`)), []string{
			"/panels/0 schema: additional properties 'queries' not allowed",
		}},
		{"numbers that do not fit", specDoc("", `{"id":"p","type":"stat","title":"x","gridPos":{"x":0,"y":1e2,"w":3,"h":1},`+promQuery+`,"min":1e400,"thresholds":[{"color":"ok"},{"value":1e400,"color":"ok"}]}`), []string{
			"/panels/0/gridPos/y schema: number 1e2 must be written as a plain integer without a fraction or exponent",
			"/panels/0/min schema: number 1e400 is out of range",
			"/panels/0/thresholds/1/value schema: number 1e400 is out of range",
		}},
		{"numbers the schema library cannot compute", specDoc("", panel("p", "timeseries", 0, 0, 3, 1, promQuery+`,"linearThreshold":1e1000001,"min":-1E-1001,"max":1e99999999999999999999`)), []string{
			"/panels/0/linearThreshold schema: number 1e1000001 is out of range",
			"/panels/0/min schema: number -1E-1001 is out of range",
			"/panels/0/max schema: number 1e99999999999999999999 is out of range",
		}},
		{"an unknown variable type", specDoc(`"variables":[{"name":"a","type":"bogus"}]`, stat("p", 0, 0, 3, 1)), []string{
			`/variables/0 schema: "type" must be "query" or "custom" or "constant" or "interval" or "textbox" or "datasource" or "adhoc" or "groupby"`,
		}},
		{"a variable without a type, with an extra member and a wrong value", specDoc(`"variables":[{"name":"a","zz":1,"query":5}]`, stat("p", 0, 0, 3, 1)), []string{
			"/variables/0 schema: missing property 'type'",
			"/variables/0 schema: additional properties 'zz' not allowed",
			"/variables/0/query schema: got number, want string",
		}},
		{"a query of no kind with a wrong value", specDoc("", panel("p", "stat", 0, 0, 3, 1, `"datasource":"prom","queries":[{"legend":5}]`)), []string{
			"/panels/0/queries/0 schema: missing property 'query'",
			"/panels/0/queries/0/legend schema: got number, want string",
			"/panels/0/queries/0 schema: missing properties 'ref', 'expression'",
			"/panels/0/queries/0 schema: additional properties 'legend' not allowed",
			"/panels/0/queries/0 schema: missing property 'source'",
		}},
	}
	for _, c := range cases {
		if got := parseIssues(t, c.doc); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: issues =\n%s\nwant\n%s", c.name, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
	}
}

func TestSchemaIssuesComeInTheSameOrderEveryTime(t *testing.T) {
	t.Parallel()
	doc := []byte(`{"specVersion":"0","title":5,"tags":7,"description":8,"time":{"from":"now-1h","to":"now"},"panels":[` + stat("p", 0, 0, 3, 1) + `]}`)
	want := []string{
		"/description schema: got number, want string",
		"/tags schema: got number, want array",
		"/title schema: got number, want string",
	}
	for range 50 {
		if got := parseIssues(t, doc); !reflect.DeepEqual(got, want) {
			t.Fatalf("issues =\n%s", strings.Join(got, "\n"))
		}
	}
}

func TestTooManyIssuesAreCutAndTooManyPanelsAreCounted(t *testing.T) {
	t.Parallel()
	panels := make([]string, 60)
	for i := range panels {
		panels[i] = stat("p", 0, i, 1, 1)
	}
	got := parseIssues(t, specDoc("", panels...))
	if len(got) != 50 || got[0] != `/panels/1/id duplicate_panel_id: panel id "p" is already used by /panels/0` ||
		got[49] != " too_many_issues: 10 more issues were omitted; fix the reported ones and validate again" {
		t.Errorf("issues = %d, first %q, last %q", len(got), got[0], got[len(got)-1])
	}
	got = parseIssues(t, specDoc("", panels[:51]...))
	if len(got) != 50 || got[49] != `/panels/50/id duplicate_panel_id: panel id "p" is already used by /panels/0` {
		t.Errorf("exactly 50 issues = %d, last %q", len(got), got[len(got)-1])
	}
	kids := make([]string, 200)
	for i := range kids {
		kids[i] = stat("c"+strconv.Itoa(i), 0, i+1, 1, 1)
	}
	doc := specDoc("", `{"id":"r","type":"row","title":"R","collapsed":true,"gridPos":{"x":0,"y":0,"w":24,"h":1},"panels":[`+strings.Join(kids, ",")+`]}`)
	if got := parseIssues(t, doc); !reflect.DeepEqual(got, []string{"/panels too_many_panels: the dashboard has 201 panels including row children; the limit is 200"}) {
		t.Errorf("issues = %q", got)
	}
}

func TestAValidationErrorReadsAsItsFirstIssue(t *testing.T) {
	t.Parallel()
	cases := map[string]*spec.ValidationError{
		"spec: 0 issue(s)":          {},
		"spec: 1 issue(s): too big": {Issues: []spec.Issue{{Message: "too big"}}},
		"spec: 2 issue(s): /a: bad": {Issues: []spec.Issue{{Path: "/a", Message: "bad"}, {}}},
	}
	for want, err := range cases {
		if err.Error() != want {
			t.Errorf("Error() = %q, want %q", err.Error(), want)
		}
	}
}

func TestPanelHelpers(t *testing.T) {
	t.Parallel()
	d, err := spec.Parse(specDoc("",
		panel("p", "stat", 0, 0, 6, 4, `"datasource":"prom","queries":[{"query":"up"},{"query":"up","datasource":"other"}]`),
		`{"id":"r","type":"row","title":"R","gridPos":{"x":0,"y":4,"w":24,"h":1},"panels":[`+panel("t", "text", 0, 5, 6, 4, `"content":"hi"`)+`]}`))
	if err != nil {
		t.Fatal(err)
	}
	p := &d.Panels[0]
	if p.QueryDatasource(0) != "prom" || p.QueryDatasource(1) != "other" || p.QueryRef(1) != "B" || d.PanelCount() != 3 {
		t.Errorf("datasources %q %q, ref %q, count %d", p.QueryDatasource(0), p.QueryDatasource(1), p.QueryRef(1), d.PanelCount())
	}
	if _, ok := d.FindDataPanel("t"); ok {
		t.Error("FindDataPanel found a text panel")
	}
	if e, ok := d.FindDataPanel("p"); !ok || e.Pointer != "/panels/0" {
		t.Errorf("FindDataPanel(p) = %+v, %v", e, ok)
	}
	if _, ok := d.SourceOf("missing"); ok {
		t.Error("SourceOf found a missing panel")
	}
	for typ, want := range map[spec.PanelType]bool{spec.Stat: true, spec.Text: true, spec.DashList: true, spec.News: true, spec.Row: false} {
		if typ.IsEditable() != want {
			t.Errorf("%s.IsEditable() = %v", typ, !want)
		}
	}
	if spec.DefaultQueryRef(25) != "Z" {
		t.Errorf("DefaultQueryRef(25) = %q", spec.DefaultQueryRef(25))
	}
	defer func() {
		if r := recover(); r != "spec: query index outside 0..25" {
			t.Errorf("recover() = %v", r)
		}
	}()
	spec.DefaultQueryRef(26)
}

func TestExtraMembersAreNamedInTheSameOrderEveryTime(t *testing.T) {
	t.Parallel()
	doc := specDoc("",
		panel("p", "stat", 0, 0, 3, 1, promQuery+`,"cc":1,"aa":1,"bb":1`),
		panel("q", "stat", 3, 0, 3, 1, promQuery+`,"zz":1,"yy":1`),
	)
	want := []string{
		"/panels/0 schema: additional properties 'aa', 'bb', 'cc' not allowed",
		"/panels/1 schema: additional properties 'yy', 'zz' not allowed",
	}
	for range 100 {
		if got := parseIssues(t, doc); !reflect.DeepEqual(got, want) {
			t.Fatalf("issues =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}
