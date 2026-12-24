package spec_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

func panel(id, typ string, x, y, w, h int, members string) string {
	if members != "" {
		members = "," + members
	}
	return fmt.Sprintf(`{"id":%q,"type":%q,"title":%q,"gridPos":{"x":%d,"y":%d,"w":%d,"h":%d}%s}`, id, typ, id, x, y, w, h, members)
}

func specDoc(members string, panels ...string) []byte {
	if !strings.Contains(members, `"time"`) {
		members = strings.TrimPrefix(members+`,"time":{"from":"now-1h","to":"now"}`, ",")
	}
	return []byte(`{"specVersion":"0","title":"T",` + members + `,"panels":[` + strings.Join(panels, ",") + `]}`)
}

func timeRange(from, to string) string {
	return fmt.Sprintf(`"time":{"from":%q,"to":%q}`, from, to)
}

func issueLines(issues []spec.Issue) []string {
	out := make([]string, len(issues))
	for i, issue := range issues {
		out[i] = issue.Path + " " + string(issue.Code) + ": " + issue.Message
	}
	return out
}

func parseIssues(t *testing.T, doc []byte) []string {
	t.Helper()
	d, err := spec.Parse(doc)
	if err == nil {
		if d == nil {
			t.Fatal("Parse returned neither a dashboard nor an error")
		}
		return nil
	}
	return issueLines(issuesOf(t, err))
}

const (
	promQuery    = `"datasource":"prom","queries":[{"query":"up"}]`
	canvasAction = `{"title":"Go","url":"https://ops.example.com/x"}`
)

var semanticCases = []struct {
	name string
	doc  []byte
	want []string
}{
	{"days rounded to the day are ordered by their offset", specDoc(timeRange("now-2d/d", "now-1d/d"), stat("p", 0, 0, 3, 1)), nil},
	{"the same rounded day is one whole day", specDoc(timeRange("now-1d/d", "now-1d/d"), stat("p", 0, 0, 3, 1)), nil},
	{"months compare by count", specDoc(timeRange("now+1M", "now+2M"), stat("p", 0, 0, 3, 1)), nil},
	{"fiscal years compare by year", specDoc(timeRange("now-1y/fy", "now/fy"), stat("p", 0, 0, 3, 1)), nil},
	{"months not whole quarters compare by bounds", specDoc(timeRange("now-1M/fQ", "now/fQ"), stat("p", 0, 0, 3, 1)), nil},
	{"an absolute and a relative time are not compared", specDoc(timeRange("2026-01-02T00:00:00Z", "now"), stat("p", 0, 0, 3, 1)), nil},
	{"a later rounded day is out of order", specDoc(timeRange("now/d", "now-1d/d"), stat("p", 0, 0, 3, 1)), []string{
		`/time time_range_order: time.from "now/d" is not earlier than time.to "now-1d/d"; swap them or move from further back`,
	}},
	{"now to now is empty", specDoc(timeRange("now", "now"), stat("p", 0, 0, 3, 1)), []string{
		`/time time_range_order: time.from "now" is not earlier than time.to "now"; swap them or move from further back`,
	}},
	{"a month rounded against a year rounded by day", specDoc(timeRange("now/M", "now-1y/d"), stat("p", 0, 0, 3, 1)), []string{
		`/time time_range_order: time.from "now/M" is not earlier than time.to "now-1y/d"; swap them or move from further back`,
	}},
	{"the future is after now", specDoc(timeRange("now+1h", "now"), stat("p", 0, 0, 3, 1)), []string{
		`/time time_range_order: time.from "now+1h" is not earlier than time.to "now"; swap them or move from further back`,
	}},
	{"absolute times out of order", specDoc(timeRange("2026-01-02T00:00:00Z", "2026-01-01T00:00:00Z"), stat("p", 0, 0, 3, 1)), []string{
		`/time time_range_order: time.from "2026-01-02T00:00:00Z" is not earlier than time.to "2026-01-01T00:00:00Z"; swap them or move from further back`,
	}},
	{"offsets beyond the resolvable years", specDoc(timeRange("now-99999999M", "now-99999999999s"), stat("p", 0, 0, 3, 1)), []string{
		`/time/from schema: time.from "now-99999999M" is not a valid time; use a relative time such as "now-6h" or a real RFC 3339 timestamp`,
		`/time/to schema: time.to "now-99999999999s" is not a valid time; use a relative time such as "now-6h" or a real RFC 3339 timestamp`,
	}},
	{"a huge seconds offset and year zero", specDoc(timeRange("now-9999999999999s", "0000-01-01T00:00:00Z"), stat("p", 0, 0, 3, 1)), []string{
		`/time/from schema: time.from "now-9999999999999s" is not a valid time; use a relative time such as "now-6h" or a real RFC 3339 timestamp`,
		`/time/to schema: time.to "0000-01-01T00:00:00Z" is not a valid time; use a relative time such as "now-6h" or a real RFC 3339 timestamp`,
	}},
	{"a date that is not on the calendar", specDoc(timeRange("2026-02-30T00:00:00Z", "now"), stat("p", 0, 0, 3, 1)), []string{
		`/time/from schema: time.from "2026-02-30T00:00:00Z" is not a valid time; use a relative time such as "now-6h" or a real RFC 3339 timestamp`,
	}},
	{"offsets that are not whole rounding units compare by bounds", specDoc(timeRange("now-90m/h", "now-30m/h"), stat("p", 0, 0, 3, 1)), nil},
	{"a years offset at the resolvable bound", specDoc(timeRange("now-9998y", "now"), stat("p", 0, 0, 3, 1)), nil},
	{"a months offset at the resolvable bound", specDoc(timeRange("now-119976M", "now"), stat("p", 0, 0, 3, 1)), nil},
	{"a days offset of exactly the resolvable seconds", specDoc(timeRange("now-3659268d", "now"), stat("p", 0, 0, 3, 1)), nil},
	{"absolute times at the resolvable years", specDoc(timeRange("0001-01-01T00:00:01Z", "9999-12-31T23:59:59Z"), stat("p", 0, 0, 3, 1)), nil},
	{"a year before six months", specDoc(timeRange("now-1y", "now-6M"), stat("p", 0, 0, 3, 1)), nil},
	{"a rounded day reaches past an hour ago", specDoc(timeRange("now/d", "now-1h"), stat("p", 0, 0, 3, 1)), nil},
	{"an hour ago against a half hour rounded to the hour", specDoc(timeRange("now-1h", "now-30m/h"), stat("p", 0, 0, 3, 1)), nil},
	{"now against a month rounded to the year", specDoc(timeRange("now", "now-1M/y"), stat("p", 0, 0, 3, 1)), nil},
	{"a fiscal quarter against months rounded to the fiscal year", specDoc(timeRange("now/fQ", "now-3M/fy"), stat("p", 0, 0, 3, 1)), nil},
	{"the same rounded month is one whole month", specDoc(timeRange("now-1M/M", "now-1M/M"), stat("p", 0, 0, 3, 1)), nil},
	{"fiscal quarters compare by quarter", specDoc(timeRange("now-6M/fQ", "now-3M/fQ"), stat("p", 0, 0, 3, 1)), nil},
	{"offsets one past the resolvable seconds", specDoc(timeRange("now-99999999d", "now"), stat("p", 0, 0, 3, 1)), []string{
		`/time/from schema: time.from "now-99999999d" is not a valid time; use a relative time such as "now-6h" or a real RFC 3339 timestamp`,
	}},
	{"an hour ago to an hour ago is empty", specDoc(timeRange("now-1h", "now-1h"), stat("p", 0, 0, 3, 1)), []string{
		`/time time_range_order: time.from "now-1h" is not earlier than time.to "now-1h"; swap them or move from further back`,
	}},
	{"a month ago to a month ago is empty", specDoc(timeRange("now-1M", "now-1M"), stat("p", 0, 0, 3, 1)), []string{
		`/time time_range_order: time.from "now-1M" is not earlier than time.to "now-1M"; swap them or move from further back`,
	}},
	{"this month before last month", specDoc(timeRange("now/M", "now-1M/M"), stat("p", 0, 0, 3, 1)), []string{
		`/time time_range_order: time.from "now/M" is not earlier than time.to "now-1M/M"; swap them or move from further back`,
	}},
	{"last month before the month before", specDoc(timeRange("now-1M/M", "now-2M/M"), stat("p", 0, 0, 3, 1)), []string{
		`/time time_range_order: time.from "now-1M/M" is not earlier than time.to "now-2M/M"; swap them or move from further back`,
	}},
	{"last fiscal quarter before the one before", specDoc(timeRange("now-3M/fQ", "now-6M/fQ"), stat("p", 0, 0, 3, 1)), []string{
		`/time time_range_order: time.from "now-3M/fQ" is not earlier than time.to "now-6M/fQ"; swap them or move from further back`,
	}},
	{"geomap zoom may equal both bounds", specDoc("", panel("g", "geomap", 0, 0, 12, 8, promQuery+`,"display":{"zoom":5,"minZoom":5,"maxZoom":5}`)), nil},
	{"exactly the panel limit", specDoc("", `{"id":"r","type":"row","title":"R","collapsed":true,"gridPos":{"x":0,"y":0,"w":24,"h":1},"panels":[`+rowKids(spec.MaxPanels-1)+`]}`), nil},
	{"a panel past the right edge", specDoc("", stat("p", 20, 0, 6, 1)), []string{
		`/panels/0/gridPos grid_overflow: gridPos x 20 + w 6 = 26 exceeds the 24-column grid; reduce x or w`,
	}},
	{"equal thresholds are not ascending", specDoc("", panel("s", "stat", 0, 0, 6, 4, promQuery+`,"thresholds":[{"value":5,"color":"ok"},{"value":5,"color":"critical"}]`)), []string{
		`/panels/0/thresholds/1 thresholds_unordered: threshold value 5 must be greater than the previous value 5; list thresholds in strictly ascending order`,
	}},
	{"datasource variables are checked wherever a datasource is named", specDoc(`"variables":[{"name":"x","type":"custom","options":["a"]},`+
		`{"name":"ds","type":"datasource","datasourceType":"prometheus"},{"name":"f","type":"adhoc","datasource":"${nope}"},{"name":"g","type":"groupby","datasource":"${gone}"}]`,
		panel("p", "stat", 0, 0, 6, 4, `"datasource":"${ds}","queries":[{"query":"up"},{"ref":"B","datasource":"${ds}","query":"up"},{"ref":"C","datasource":"${missing}","query":"up"}]`)), []string{
		`/variables/2/datasource unknown_variable: datasource references undeclared variable "nope"; declare a datasource variable with that name or use a datasource uid`,
		`/variables/3/datasource unknown_variable: datasource references undeclared variable "gone"; declare a datasource variable with that name or use a datasource uid`,
		`/panels/0/queries/2/datasource unknown_variable: datasource references undeclared variable "missing"; declare a datasource variable with that name or use a datasource uid`,
	}},
	{"links are checked after trimming and on canvas elements", specDoc(`"links":[{"title":"Run","url":" javascript:x"}]`,
		panel("c", "canvas", 0, 0, 12, 8, promQuery+`,"display":{"elements":[{"id":"l","kind":"text","left":0,"top":0,"width":10,"height":10,"links":[{"title":"Run","url":"javascript:x"}]}]}`)), []string{
		`/links/0/url unsafe_link: a link may use http, https or mailto, or be a relative address; "javascript:" is not allowed`,
		`/panels/0/display/elements/0/links/0/url unsafe_link: a link may use http, https or mailto, or be a relative address; "javascript:" is not allowed`,
	}},
	{"a scheme split by a tab or a line break is still read", specDoc(`"links":[{"title":"Run","url":"java\tscript:x"},{"title":"Go","url":"java\nscript:x"}]`, stat("p", 0, 0, 3, 1)), []string{
		`/links/0/url unsafe_link: a link may use http, https or mailto, or be a relative address; "javascript:" is not allowed`,
		`/links/1/url unsafe_link: a link may use http, https or mailto, or be a relative address; "javascript:" is not allowed`,
	}},
	{"children of a collapsed row are laid out on their own", specDoc("",
		`{"id":"r","type":"row","title":"R","collapsed":true,"gridPos":{"x":0,"y":0,"w":24,"h":1},"panels":[`+stat("c1", 0, 1, 12, 4)+`,`+stat("c2", 6, 1, 12, 4)+`]}`,
		stat("p", 0, 1, 12, 4)), []string{
		`/panels/0/panels/1/gridPos grid_overlap: panel "c2" at x6 y1 w12 h4 overlaps panel "c1" at x0 y1 w12 h4; move or resize "c2" so they share no grid cell`,
	}},
	{"a panel overlapping two is reported once", specDoc("", stat("a", 0, 0, 6, 4), stat("b", 6, 0, 6, 4), stat("c", 3, 2, 6, 4)), []string{
		`/panels/2/gridPos grid_overlap: panel "c" at x3 y2 w6 h4 overlaps panel "a" at x0 y0 w6 h4; move or resize "c" so they share no grid cell`,
	}},
	{"geomap zoom lies between its bounds", specDoc("", panel("g", "geomap", 0, 0, 12, 8, promQuery+`,"display":{"zoom":12,"minZoom":2,"maxZoom":10}`)), []string{
		`/panels/0/display/zoom zoom_order: zoom 12 must lie between minZoom 2 and maxZoom 10`,
	}},
	{"canvas one-click needs what it opens", specDoc("", panel("c", "canvas", 0, 0, 12, 8, promQuery+`,"display":{"elements":[`+
		`{"id":"l","kind":"text","left":0,"top":0,"width":10,"height":10,"oneClick":"link"},`+
		`{"id":"a","kind":"button","left":20,"top":0,"width":10,"height":10,"oneClick":"action","actions":[{"title":"Go","url":"https://ops.example.com/x","oneClick":true}]}]}`)), []string{
		`/panels/0/display/elements/0/oneClick invalid_reference: canvas element "l" sets oneClick to link but has no links`,
		`/panels/0/display/elements/1/actions/0/oneClick invalid_reference: set oneClick on the canvas element, not on its action`,
	}},
	{"actions refuse credentials, unknown names and formats", specDoc(`"variables":[{"name":"env","type":"custom","options":["prod"]}]`,
		panel("s", "stat", 0, 0, 6, 4, promQuery+`,"actions":[{"title":"Go","url":"https://ops.example.com/${env:bogus}/${__data.fields.}/${__value.raw}/${__data.fields.host}",`+
			`"body":"${","variables":[{"key":"why","name":"Why"},{"key":"why","name":"Again"}],`+
			`"headers":[{"name":"Authorization","value":"x"},{"name":"X-Api-Token","value":"$why"}],"query":[{"name":"session_id","value":"$nope"}]}]`)), []string{
		`/panels/0/actions/0/variables/1/key invalid_reference: action variable "why" is declared twice`,
		`/panels/0/actions/0/url unknown_variable: unknown format "bogus" in reference to "env"; use one of ` + strings.Join(spec.VariableFormats(), ", "),
		`/panels/0/actions/0/url unknown_variable: action references undeclared variable "__data.fields."; declare it in variables or remove the reference`,
		`/panels/0/actions/0/body invalid_reference: unterminated "${" at offset 0`,
		`/panels/0/actions/0/headers/0/name action_header_not_allowed: credentials and transport headers are never stored in a dashboard; the server adds what it needs`,
		`/panels/0/actions/0/headers/1/name action_header_not_allowed: credentials and transport headers are never stored in a dashboard; the server adds what it needs`,
		`/panels/0/actions/0/query/0/name action_header_not_allowed: credentials and transport headers are never stored in a dashboard; the server adds what it needs`,
		`/panels/0/actions/0/query/0/value unknown_variable: action references undeclared variable "nope"; declare it in variables or remove the reference`,
	}},
	{"a panel reusing results has nothing of its own", specDoc("",
		stat("src", 0, 0, 6, 4),
		panel("t", "table", 6, 0, 6, 4, `"datasource":"prom","interval":"1m","timeFrom":"now-1h","timeShift":"1h","maxDataPoints":100,`+
			`"queries":[{"source":{"panel":"t"}},{"ref":"B","query":"up"}]`)), []string{
		`/panels/1/queries/0 invalid_reference: a panel that reuses another panel's results has exactly one query`,
		`/panels/1/datasource invalid_reference: a panel that reuses another panel's results has no datasource of its own`,
		`/panels/1/interval invalid_reference: a panel that reuses another panel's results has no interval of its own`,
		`/panels/1/timeFrom invalid_reference: a panel that reuses another panel's results has no timeFrom of its own`,
		`/panels/1/timeShift invalid_reference: a panel that reuses another panel's results has no timeShift of its own`,
		`/panels/1/maxDataPoints invalid_reference: a panel that reuses another panel's results has no maxDataPoints of its own`,
		`/panels/1/queries/0/source/panel invalid_reference: panel "t" cannot reuse its own results`,
	}},
	{"a source must be a single set of data panel results", specDoc(`"variables":[{"name":"env","type":"custom","options":["prod"]}]`,
		panel("txt", "text", 0, 0, 6, 4, `"content":"hi"`),
		panel("rep", "stat", 6, 0, 6, 4, promQuery+`,"repeat":"env"`),
		`{"id":"r","type":"row","title":"R","repeat":"env","gridPos":{"x":0,"y":4,"w":24,"h":1},"panels":[`+stat("kid", 0, 5, 6, 4)+`]}`,
		panel("a", "table", 0, 9, 6, 4, `"queries":[{"source":{"panel":"txt"}}]`),
		panel("b", "table", 6, 9, 6, 4, `"queries":[{"source":{"panel":"rep"}}]`),
		panel("c", "table", 12, 9, 6, 4, `"queries":[{"source":{"panel":"kid"}}]`),
		panel("d", "table", 18, 9, 6, 4, `"queries":[{"ref":"Z","source":{"panel":"kid"}}],"overrides":[{"match":{"query":"A"},"unit":"s"},{"match":{"query":"Z"},"unit":"s"}]`)), []string{
		`/panels/6/overrides/1/match/query unknown_query_ref: override matches query ref "Z", which the panel does not have`,
		`/panels/3/queries/0/source/panel invalid_reference: source panel "txt" is not a data panel of this dashboard`,
		`/panels/4/queries/0/source/panel invalid_reference: source panel "rep" repeats, so it has no single set of results to reuse`,
		`/panels/5/queries/0/source/panel invalid_reference: source panel "kid" repeats, so it has no single set of results to reuse`,
		`/panels/6/queries/0/source/panel invalid_reference: source panel "kid" repeats, so it has no single set of results to reuse`,
	}},
	{"variable queries and panel queries check their references", specDoc(`"variables":[`+
		`{"name":"i","type":"interval","options":["1m","5m"],"default":"10m"},`+
		`{"name":"f","type":"adhoc","datasource":"prom"},`+
		`{"name":"q","type":"query","datasource":"prom","query":"label_values(up{$f}, pod)"},`+
		`{"name":"r","type":"query","datasource":"prom","query":"label_values(up{x=\"$later\"}, pod)"},`+
		`{"name":"later","type":"custom","options":["a"]}]`,
		panel("p", "timeseries", 0, 0, 12, 4, `"datasource":"prom","queries":[{"query":"rate(up[${__interval:csv}])"},{"ref":"B","query":"up{x=\"${q\"}"},{"ref":"C","query":"$__nope"}]`)), []string{
		`/variables/0/default invalid_default: default "10m" of variable "i" is not one of its options`,
		`/variables/2/query invalid_reference: a variable query cannot use adhoc variable "f"`,
		`/variables/3/query variable_order: query references variable "later" declared at /variables/4; a variable query can only reference variables declared before it`,
		`/panels/0/queries/0/query invalid_reference: macro $__interval does not take a format`,
		`/panels/0/queries/1/query invalid_reference: invalid reference "${q\"}" at offset 6`,
		`/panels/0/queries/2/query unknown_macro: macro $__nope does not exist`,
	}},
	{"expressions check their shape and inputs", specDoc("",
		panel("p", "timeseries", 0, 0, 12, 4, `"datasource":"prom","queries":[{"query":"up"},`+
			`{"ref":"R","expression":{"type":"reduce","input":"A","reducer":"max","mode":"replaceNonNumbers"}},`+
			`{"ref":"S","expression":{"type":"reduce","input":"A","reducer":"max","replaceWith":0}},`+
			`{"ref":"M","expression":{"type":"math","math":"${A} + ${R + $9 + $"}},`+
			`{"ref":"N","expression":{"type":"math","math":"${Q} * 2"}}]`)), []string{
		`/panels/0/queries/1/expression schema: mode replaceNonNumbers needs replaceWith`,
		`/panels/0/queries/2/expression/replaceWith schema: replaceWith applies only with mode replaceNonNumbers; remove it or set that mode`,
		`/panels/0/queries/4/expression/math unknown_query_ref: expression references query ref "Q", which the panel does not have`,
	}},
}

func rowKids(n int) string {
	kids := make([]string, n)
	for i := range kids {
		kids[i] = stat(fmt.Sprintf("c%d", i), 0, 1+i, 3, 1)
	}
	return strings.Join(kids, ",")
}

func TestParseChecksWhatTheSchemaCannot(t *testing.T) {
	t.Parallel()
	for _, c := range semanticCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := parseIssues(t, c.doc); !reflect.DeepEqual(got, c.want) {
				t.Errorf("issues =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
		})
	}
}
