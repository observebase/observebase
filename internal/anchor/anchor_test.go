package anchor_test

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/anchor"
)

const at = `"from":"2026-11-20T23:56:00Z"`

func TestKindOfReadsTheKindOfAnyJSON(t *testing.T) {
	t.Parallel()
	if got := anchor.KindOf([]byte(`{"kind":"heat_cell","extra":1}`)); got != anchor.HeatCell {
		t.Errorf("KindOf = %q", got)
	}
	if got := anchor.KindOf([]byte(`row:a=b`)); got != "" {
		t.Errorf("KindOf of text = %q", got)
	}
}

func TestEachKindIsDescribedInWords(t *testing.T) {
	t.Parallel()
	cases := []struct{ json, want string }{
		{`{"kind":"time","pos":{"x":0.5,"y":0.5},` + at + `,"shown":"412 ms"}`, "the moment 2026-11-20 23:56 UTC (412 ms)"},
		{`{"kind":"range","pos":{"x":0,"y":1},"from":"2026-11-20T23:00:00Z","to":"2026-11-20T23:56:10+00:00","window":{"from":"now-6h","to":"now"}}`, "the range 2026-11-20 23:00 UTC to 2026-11-20 23:56:10 UTC, last 6 hours"},
		{`{"kind":"series","pos":{"x":0,"y":0},"series":{"job":"api","code":"500"},"window":{"from":"now-1w","to":"now"}}`, "the series code=500, job=api, last week"},
		{`{"kind":"point","pos":{"x":0,"y":0},"series":{"job":"api"},` + at + `,"window":{"from":"now-30s","to":"now-1s"}}`, "the point at 2026-11-20 23:56 UTC on the series job=api, now-30s to now-1s"},
		{`{"kind":"row","pos":{"x":0,"y":0},"row":{"service":"cart","trace":"0123456789abcdef0123","status":"Unset","note":""},"quote":"slow"}`, "the row cart, 01234567…, slow"},
		{`{"kind":"row","pos":{"x":0,"y":0},"row":{"note":""}}`, "the row"},
		{`{"kind":"column","pos":{"x":0,"y":0},"column":"p99"}`, "the column p99"},
		{`{"kind":"cell","pos":{"x":0,"y":0},"row":{"service":"cart"},"column":"p99"}`, "the cell p99 in the row cart"},
		{`{"kind":"cell","pos":{"x":0,"y":0},"row":{"status":"Unset"},"column":"p99"}`, "the cell p99"},
		{`{"kind":"bar","pos":{"x":0,"y":0},"category":"GET"}`, "the bar GET"},
		{`{"kind":"bar","pos":{"x":0,"y":0},"category":"GET","series":{"le":"0.5"}}`, "the bar GET of the series le=0.5"},
		{`{"kind":"segment","pos":{"x":0,"y":0},"category":"GET","series":{"code":"200"}}`, "the segment GET of the series code=200"},
		{`{"kind":"heat_cell","pos":{"x":0,"y":0},"category":"0.5",` + at + `}`, "the heat cell 0.5 at 2026-11-20 23:56 UTC"},
		{`{"kind":"slice","pos":{"x":0,"y":0},"category":"cart"}`, "the slice cart"},
		{`{"kind":"value","pos":{"x":0,"y":0}}`, "the value"},
		{`{"kind":"value","pos":{"x":0,"y":0},"series":{"name":"sum(rate(x[5m]))"}}`, "the value"},
		{`{"kind":"value","pos":{"x":0,"y":0},"series":{"name":"up"}}`, "the value of the series name=up"},
		{`{"kind":"log_line","pos":{"x":0,"y":0},"id":"l1"}`, "the log line"},
		{`{"kind":"log_line","pos":{"x":0,"y":0},"id":"l1","quote":"timeout",` + at + `,"series":{"app":"cart"}}`, `the log line "timeout" at 2026-11-20 23:56 UTC, in the series app=cart`},
		{`{"kind":"span","pos":{"x":0,"y":0},"id":"abc"}`, "the span abc"},
		{`{"kind":"span","pos":{"x":0,"y":0},"id":"abc","quote":"db query"}`, "the span abc, db query"},
		{`{"kind":"element","pos":{"x":0,"y":0},"id":"button-1"}`, "the element button-1"},
		{`{"kind":"text","pos":{"x":0,"y":0},"quote":"p99 latency"}`, `the text "p99 latency"`},
		{`{"kind":"title","pos":{"x":0,"y":0}}`, "the title"},
		{`{"kind":"variable","pos":{"x":0,"y":0},"id":"env"}`, "the variable env"},
		{`{"kind":"position","pos":{"x":0.25,"y":0.333}}`, "a spot at 25%, 33%"},
	}
	for _, c := range cases {
		a, err := anchor.Parse(c.json)
		if err != nil {
			t.Errorf("Parse(%s) = %v", c.json, err)
			continue
		}
		if got := a.Describe(); got != c.want {
			t.Errorf("Describe(%s) = %q, want %q", c.json, got, c.want)
		}
	}
}

func TestParseRefusesMalformedJSON(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		`{"kind":"time",` + at + `}`:                          "anchor: pos is required",
		`{"kind":"title","pos":{"x":0,"y":0},"colour":"red"}`: `anchor: json: unknown field "colour"`,
		`{"kind":"title","pos":{"x":0,"y":0}} {}`:             "anchor: invalid character '{' after top-level value",
		`{"kind":"title","pos":{"x":0,"y":0},"id":"x"}`:       "anchor: title does not take id",
		` {"kind":`: "anchor: unexpected end of JSON input",
	}
	for text, want := range cases {
		if _, err := anchor.Parse(text); err == nil || err.Error() != want {
			t.Errorf("Parse(%s) = %v, want %s", text, err, want)
		}
	}
	var a anchor.Anchor
	if err := a.UnmarshalJSON([]byte(`{"kind":"title","pos":{"x":0,"y":0}} {}`)); err == nil || err.Error() != "unexpected data after the anchor" {
		t.Errorf("UnmarshalJSON with trailing data = %v", err)
	}
}

func labels(n, size int) map[string]string {
	out := map[string]string{}
	for i := range n {
		out[strings.Repeat(string(rune('a'+i)), size)] = strings.Repeat("v", size)
	}
	return out
}

func TestValidateRefusesAnAnchorThatBreaksAFieldRule(t *testing.T) {
	t.Parallel()
	from := time.Date(2026, 11, 20, 23, 56, 0, 0, time.UTC)
	before := from.Add(-time.Minute)
	unencodable := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	long := strings.Repeat("x", 201)
	cases := []struct {
		a    anchor.Anchor
		want string
	}{
		{anchor.Anchor{Kind: "blob"}, `unknown kind "blob"`},
		{anchor.Anchor{Kind: anchor.Title, Pos: anchor.Pos{X: 1.5}}, "pos: x and y must be between 0 and 1"},
		{anchor.Anchor{Kind: anchor.Title, Pos: anchor.Pos{X: -0.1}}, "pos: x and y must be between 0 and 1"},
		{anchor.Anchor{Kind: anchor.Title, Pos: anchor.Pos{Y: math.NaN()}}, "pos: x and y must be between 0 and 1"},
		{anchor.Anchor{Kind: anchor.Time}, "time needs from"},
		{anchor.Anchor{Kind: anchor.Range, From: &from}, "range needs to"},
		{anchor.Anchor{Kind: anchor.Title, To: &from}, "title does not take to"},
		{anchor.Anchor{Kind: anchor.Range, From: &from, To: &before}, "range ends before it starts"},
		{anchor.Anchor{Kind: anchor.Column, Column: long}, "column is longer than 200 characters"},
		{anchor.Anchor{Kind: anchor.Text, Quote: strings.Repeat("q", 281)}, "quote is longer than 280 characters"},
		{anchor.Anchor{Kind: anchor.Text, Quote: "\xff"}, "quote must be valid UTF-8"},
		{anchor.Anchor{Kind: anchor.Title, Shown: "a\x00b"}, "shown must not contain control characters other than line breaks and tabs; remove them"},
		{anchor.Anchor{Kind: anchor.Series, Series: labels(17, 1)}, "series has more than 16 labels"},
		{anchor.Anchor{Kind: anchor.Series, Series: map[string]string{"": "x"}}, "series has an empty label name"},
		{anchor.Anchor{Kind: anchor.Row, Row: map[string]string{"k": long}}, "row label is longer than 200 characters"},
		{anchor.Anchor{Kind: anchor.Series, Series: map[string]string{"a\u202eb": "x"}}, "series label name must not contain bidirectional override characters (U+202A to U+202E, U+2066 to U+2069); remove them"},
		{anchor.Anchor{Kind: anchor.Row, Row: map[string]string{"k": "a\x01"}}, "row label value must not contain control characters other than line breaks and tabs; remove them"},
		{anchor.Anchor{Kind: anchor.Title, Window: &anchor.Window{From: "now-1h"}}, "window needs from and to"},
		{anchor.Anchor{Kind: anchor.Title, Window: &anchor.Window{From: long, To: "now"}}, "window is longer than 200 characters"},
		{anchor.Anchor{Kind: anchor.Title, Window: &anchor.Window{From: "\x02", To: "now"}}, "window from must not contain control characters other than line breaks and tabs; remove them"},
		{anchor.Anchor{Kind: anchor.Title, Window: &anchor.Window{From: "now-1h", To: "\x02"}}, "window to must not contain control characters other than line breaks and tabs; remove them"},
		{anchor.Anchor{Kind: anchor.Time, From: &unencodable}, "encode: json: error calling MarshalJSON for type *time.Time: year outside of range [0,9999]"},
		{anchor.Anchor{Kind: anchor.Series, Series: labels(16, 50)}, "1744 bytes once encoded, over the limit of 1536 bytes; send fewer or shorter labels"},
	}
	for _, c := range cases {
		if err := c.a.Validate(); err == nil || err.Error() != c.want {
			t.Errorf("Validate(%+v) = %v, want %s", c.a, err, c.want)
		}
	}
	full := labels(7, 100)
	full["h"] = strings.Repeat("v", 39)
	limit := strings.Repeat("x", 200)
	for name, a := range map[string]anchor.Anchor{
		"16 short labels":           {Kind: anchor.Series, Series: labels(16, 40)},
		"1536 bytes once encoded":   {Kind: anchor.Series, Series: full},
		"200 characters of column":  {Kind: anchor.Column, Column: limit},
		"200 characters of from":    {Kind: anchor.Title, Window: &anchor.Window{From: limit, To: "now"}},
		"200 characters of to":      {Kind: anchor.Title, Window: &anchor.Window{From: "now-1h", To: limit}},
		"200 characters of a name":  {Kind: anchor.Row, Row: map[string]string{limit: "v"}},
		"200 characters of a value": {Kind: anchor.Row, Row: map[string]string{"k": limit}},
	} {
		if err := a.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAVariableAnchorIsRefusedOnABlock(t *testing.T) {
	t.Parallel()
	want := `block_id with an anchor of kind "variable": a block has no variable; send the anchor without block_id, or block_id without an anchor`
	if err := (anchor.Anchor{Kind: anchor.Variable}).CheckOnBlock(); err == nil || err.Error() != want {
		t.Errorf("CheckOnBlock = %v", err)
	}
	if err := (anchor.Anchor{Kind: anchor.Text}).CheckOnBlock(); err != nil {
		t.Errorf("CheckOnBlock(text) = %v", err)
	}
}

func TestShortFormsParseToAnchorsAtTheCentre(t *testing.T) {
	t.Parallel()
	ts := func(s string) *time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return &v
	}
	centre := anchor.Pos{X: 0.5, Y: 0.5}
	cases := []struct {
		text string
		want anchor.Anchor
	}{
		{"row:service=cart,code=", anchor.Anchor{Kind: anchor.Row, Pos: centre, Row: map[string]string{"service": "cart", "code": ""}}},
		{"  series:job=api  ", anchor.Anchor{Kind: anchor.Series, Pos: centre, Series: map[string]string{"job": "api"}}},
		{"time:2026-11-20T23:56Z", anchor.Anchor{Kind: anchor.Time, Pos: centre, From: ts("2026-11-20T23:56:00Z")}},
		{"time:2026-11-20T23:56:10+05:30", anchor.Anchor{Kind: anchor.Time, Pos: centre, From: ts("2026-11-20T23:56:10+05:30")}},
		{"range:2026-11-20T23:00Z..2026-11-20T23:56Z", anchor.Anchor{Kind: anchor.Range, Pos: centre, From: ts("2026-11-20T23:00:00Z"), To: ts("2026-11-20T23:56:00Z")}},
		{"range:2026-11-20T23:00Z..00:10Z", anchor.Anchor{Kind: anchor.Range, Pos: centre, From: ts("2026-11-20T23:00:00Z"), To: ts("2026-11-21T00:10:00Z")}},
		{"range:23:00Z..2026-11-20T23:56Z", anchor.Anchor{Kind: anchor.Range, Pos: centre, From: ts("2026-11-20T23:00:00Z"), To: ts("2026-11-20T23:56:00Z")}},
		{"pos:0.25,1", anchor.Anchor{Kind: anchor.Position, Pos: anchor.Pos{X: 0.25, Y: 1}}},
	}
	for _, c := range cases {
		got, err := anchor.Parse(c.text)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("Parse(%q) = %+v, %v", c.text, got, err)
		}
	}
}

func TestShortFormsReportWhatIsWrong(t *testing.T) {
	t.Parallel()
	timeHint := " is not a time such as 2026-11-20T23:56Z or a time of day such as 23:56Z or 23:56:10Z"
	posHint := "anchor: pos: want <x>,<y>, each a fraction of the panel from 0 to 1"
	cases := map[string]string{
		"hello":                   `anchor: unrecognised anchor "hello"; use the anchor JSON object, row:<label>=<value>,..., time:<instant>, range:<instant>..<instant>, series:<label>=<value>,... or pos:<x>,<y>`,
		"cell:a":                  `anchor: unrecognised anchor "cell:a"; use the anchor JSON object, row:<label>=<value>,..., time:<instant>, range:<instant>..<instant>, series:<label>=<value>,... or pos:<x>,<y>`,
		"row:svc":                 `anchor: row: "svc" is not label=value`,
		"row:=x":                  `anchor: row: "=x" is not label=value`,
		"series:a=1,a=2":          `anchor: series: label "a" is given twice`,
		"time:yesterday":          `anchor: time: "yesterday"` + timeHint,
		"range:2026-11-20T23:00Z": "anchor: range: want <instant>..<instant>",
		"range:soon..23:00Z":      `anchor: range: "soon"` + timeHint,
		"range:23:00Z..later":     `anchor: range: "later"` + timeHint,
		"range:2026-11-20T23:56Z..2026-11-20T23:00Z": "anchor: range ends before it starts",
		"pos:0.5":   posHint,
		"pos:a,0.5": posHint,
		"pos:2,0":   "anchor: pos: x and y must be between 0 and 1",
	}
	for text, want := range cases {
		if _, err := anchor.Parse(text); err == nil || err.Error() != want {
			t.Errorf("Parse(%q) = %v, want %s", text, err, want)
		}
	}
}
