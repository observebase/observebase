package grafana

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func unknownOptions(n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(`"o%03d":1`, i)
	}
	return "{" + strings.Join(items, ",") + "}"
}

func TestPanelsAreBuiltPlacedOrPlaceheld(t *testing.T) {
	t.Parallel()
	pos := `"gridPos":{"x":0,"y":0,"w":6,"h":4}`
	optionPaths := make([]string, 100)
	for i := range optionPaths {
		optionPaths[i] = fmt.Sprintf("options.o%03d", i)
	}
	runImports(t, []importCase{
		{name: "a library panel without its definition", raw: dashboardWith(t, `{"panels":[{"id":1,`+pos+`,"libraryPanel":{"uid":"u1"}},{"id":2,"gridPos":{"x":6,"y":0,"w":6,"h":4},"libraryPanel":{"uid":"u2","name":"Shared"}}]}`),
			lines: []string{
				"panels[0] placeholder placeholder: Library panels are not supported, and the definition of library panel u1 was not included in the JSON. Export the dashboard for sharing externally to bring it in as a normal panel.",
				"panels[1] placeholder placeholder: Library panels are not supported, and the definition of library panel Shared was not included in the JSON. Export the dashboard for sharing externally to bring it in as a normal panel.",
			}},
		{name: "a library panel defined in the export is inlined", raw: dashboardWith(t, `{"__elements":{"u1":{"model":{"id":9,"type":"stat","title":"Lib","targets":[{"refId":"A","expr":"up"}]}}},
			"panels":[{"id":1,`+pos+`,"libraryPanel":{"uid":"u1"}},{"type":"row","id":2,"gridPos":{"x":0,"y":4,"w":24,"h":1},"title":"R","collapsed":true,"panels":[{"id":3,"title":"Own","gridPos":{"x":0,"y":5,"w":6,"h":4},"libraryPanel":{"uid":"u1"}}]}]}`),
			lines: []string{"panels[0] stat imported", "panels[1].panels[0] stat imported"},
			at:    map[string]string{"/panels/0/title": `"Lib"`, "/panels/1/panels/0/title": `"Own"`}},
		{name: "panels too wide for the grid are moved", raw: dashboardWith(t, `{"panels":[{"id":1,"type":"stat","gridPos":{"x":20,"y":0,"w":10,"h":4},"targets":[{"refId":"A","expr":"up"}]},{"id":2,"type":"mystery","gridPos":{"x":20,"y":4,"w":10,"h":4}}]}`),
			lines: []string{"panels[0] stat partial: Moved or resized to fit the grid. [gridPos]", "panels[1] placeholder placeholder: Grafana panel type mystery is not supported yet. | Moved or resized to fit the grid. [gridPos]"}},
		{name: "a panel without a type says so", raw: dashboardWith(t, `{"panels":[{"id":1,`+pos+`,"title":"T"}]}`),
			lines: []string{"panels[0] placeholder placeholder: This Grafana panel has no type."}},
		{name: "a placeholder lists at most a hundred queries", raw: panelWith(t, `{"type":"mystery","targets":`+repeatJSON(`{"refId":"A","expr":"up"}`, 103)+`}`),
			lines: []string{"panels[0] placeholder placeholder: Grafana panel type mystery is not supported yet. | 3 more queries were not imported. [targets]"}},
		{name: "past a hundred reported options the rest are counted", raw: panelWith(t, `{"options":`+unknownOptions(102)+`}`),
			lines: []string{"panels[0] stat partial: Some Grafana options of this panel are not supported yet. | 2 more options were not imported. [" + strings.Join(optionPaths, " ") + "]"}},
		{name: "long titles and descriptions are cut and untitled panels named", raw: dashboardWith(t, `{"panels":[{"type":"stat",`+pos+`,"title":"`+strings.Repeat("t", 201)+`","description":"`+strings.Repeat("d", 2001)+`","targets":[{"refId":"A","expr":"up"}]},{"type":"stat","gridPos":{"x":6,"y":0,"w":6,"h":4},"targets":[{"refId":"A","expr":"up"}]}]}`),
			lines: []string{"panels[0] stat partial: The title was cut to 200 characters. | The description was cut to 2000 characters. [title description]", "panels[1] stat imported"},
			at:    map[string]string{"/panels/1/title": `"Panel pn2"`, "/panels/1/titleHidden": "true"}},
		{name: "panel time zones", raw: dashboardWith(t, `{"panels":[
			{"id":1,"type":"timeseries",`+pos+`,"targets":[{"refId":"A","expr":"up"}],"options":{"timezone":["UTC","utc"]}},
			{"id":2,"type":"timeseries","gridPos":{"x":6,"y":0,"w":6,"h":4},"targets":[{"refId":"A","expr":"up"}],"options":{"timezone":["utc","Europe/Paris"]}},
			{"id":3,"type":"timeseries","gridPos":{"x":12,"y":0,"w":6,"h":4},"targets":[{"refId":"A","expr":"up"}],"options":{"timezone":[1]}},
			{"id":4,"type":"timeseries","gridPos":{"x":18,"y":0,"w":6,"h":4},"targets":[{"refId":"A","expr":"up"}],"options":{"timezone":{"zone":"utc"}}}]}`),
			lines: []string{
				"panels[0] timeseries imported",
				"panels[1] timeseries partial: A panel draws its times in one time zone, and Grafana's list of zones must hold a single supported one. [options.timezone]",
				"panels[2] timeseries partial: A panel draws its times in one time zone, and Grafana's list of zones must hold a single supported one. [options.timezone]",
				"panels[3] timeseries partial: A panel draws its times in one time zone, and Grafana's list of zones must hold a single supported one. [options.timezone]",
			},
			at: map[string]string{"/panels/0/timezone": `"utc"`}},
		{name: "text panels", raw: dashboardWith(t, `{"templating":{"list":[{"name":"v","type":"custom","query":"a"}]},"panels":[
			{"id":1,"type":"text",`+pos+`,"repeat":"v","options":{"mode":"code","content":"`+strings.Repeat("c", 20001)+`","code":{"language":"rust","showLineNumbers":true}}},
			{"id":2,"type":"text","gridPos":{"x":6,"y":0,"w":6,"h":4},"mode":"markdown","content":"# hi","options":{"code":{"language":"go"}}}]}`),
			lines: []string{"panels[0] text partial: This language is shown as plain text. | The text was cut to 20000 characters. | Repeating text panels is not supported yet. [options.code.language options.content repeat]", "panels[1] text imported"},
			at:    map[string]string{"/panels/0/code": `{"lineNumbers":true}`, "/panels/1/content": `"# hi"`, "/panels/1/code": "<missing>"}},
	})
}

func TestPanelsWithoutAnythingToImportArePlaceheldWithTheReason(t *testing.T) {
	t.Parallel()
	graphite := `"datasource":{"type":"graphite","uid":"g"}`
	runImports(t, []importCase{
		{name: "a panel on an unsupported datasource without queries", raw: panelWith(t, `{`+graphite+`,"targets":[]}`),
			lines: []string{"panels[0] placeholder placeholder: Graphite is not supported yet."}},
		{name: "an unknown panel type on an unsupported datasource", raw: panelWith(t, `{"type":"mystery",`+graphite+`,"targets":[{"refId":"A","target":"x"}]}`),
			lines: []string{"panels[0] placeholder placeholder: Graphite is not supported yet."}},
		{name: "a debug panel on an unsupported datasource", raw: panelWith(t, `{"type":"debug",`+graphite+`,"targets":[{"refId":"A","target":"x"}]}`),
			lines: []string{"panels[0] placeholder placeholder: Graphite is not supported yet."}},
		{name: "an alert list in the legacy shape", raw: panelWith(t, `{"type":"alertlist","options":{"show":"current"}}`),
			notes: []string{`alert rules: Alert rules, contact points and silences are not imported, so the Grafana alerts behind "P" are lost. Keep alerting on Prometheus rules and Alertmanager. []`},
			lines: []string{"panels[0] placeholder placeholder: Alert rules are not part of Observebase."}},
		{name: "a library panel missing from the export's elements", raw: dashboardWith(t, `{"__elements":{"u1":{"model":{"type":"stat"}}},"panels":[{"id":1,"gridPos":{"x":0,"y":0,"w":6,"h":4},"libraryPanel":{"uid":"u9"}}]}`),
			lines: []string{"panels[0] placeholder placeholder: Library panels are not supported, and the definition of library panel u9 was not included in the JSON. Export the dashboard for sharing externally to bring it in as a normal panel."}},
		{name: "library panels in legacy rows", raw: []byte(`{"title":"D","__elements":{"u1":{"model":{"type":"stat","title":"Lib","datasource":{"type":"prometheus","uid":"p"},"targets":[{"refId":"A","expr":"up"}]}}},` +
			`"rows":[{"title":"R","panels":[1,{"id":1,"span":6,"libraryPanel":{"uid":"u1"}},{"id":2,"span":6,"type":"text","options":{"content":"x"},"libraryPanel":{"uid":"u1"}}]}]}`),
			notes: []string{"panels: These entries are not panels or rows, or are rows inside a collapsed row, and are not kept. [rows[0].panels[0]]"},
			lines: []string{"rows[0].panels[1] stat imported", "rows[0].panels[2] text imported"},
			at:    map[string]string{"/panels/0/title": `"Lib"`, "/panels/1/content": `"x"`}},
	})
}

func TestPanelTimeZonesThatSayNothingAreLeftOut(t *testing.T) {
	t.Parallel()
	for zones, want := range map[string]string{`[]`: "<missing>", `["default"]`: "<missing>", `null`: "<missing>", `"utc"`: `"utc"`} {
		r := convertOK(t, panelWith(t, `{"type":"timeseries","options":{"timezone":`+zones+`}}`))
		if got := specValue(t, r, "/panels/0/timezone"); got != want || r.Report.Panels[0].Status != statusImported {
			t.Errorf("timezone %s = %s %s, want %s", zones, got, r.Report.Panels[0].Status, want)
		}
	}
}

func TestOptionsPastTheReportedHundredAreCounted(t *testing.T) {
	t.Parallel()
	r := convertOK(t, panelWith(t, `{"options":`+unknownOptions(101)+`}`))
	if got := r.Report.Panels[0].Reasons; !slices.Equal(got, []string{"Some Grafana options of this panel are not supported yet.", "1 more option was not imported."}) {
		t.Errorf("one past the cap = %q", got)
	}
	keys := make([]string, 51)
	for i := range keys {
		keys[i] = fmt.Sprintf(`"k%02d":{"text":"t"}`, i)
	}
	keys[0] = `"k00":{"text":"t","color":"nope!"}`
	weird := strings.TrimSuffix(strings.Repeat(`{"type":"weird"},`, maxPanelPaths), ",")
	r = convertOK(t, fieldPanel(t, "stat", `{"mappings":[`+weird+`,{"type":"value","options":{`+strings.Join(keys, ",")+`}}]}`, ""))
	p := r.Report.Panels[0]
	if !slices.Equal(p.Reasons, []string{"This value mapping is not supported yet.", "1 more option was not imported."}) || len(p.Paths) != maxPanelPaths {
		t.Errorf("a path reported twice past the cap = %q, %d paths", p.Reasons, len(p.Paths))
	}
}

func TestNewsFeedsAreFetchedOverHTTPSOnly(t *testing.T) {
	t.Parallel()
	news := func(feed string) []byte { return panelWith(t, `{"type":"news","options":{"feedUrl":`+feed+`}}`) }
	bad := []string{"panels[0] news partial: This feed URL cannot be used. [options.feedUrl]"}
	runImports(t, []importCase{
		{name: "a blank feed is Grafana's blog", raw: panelWith(t, `{"type":"news","repeat":"x","options":{"feedUrl":"  "}}`),
			lines: []string{"panels[0] news partial: Repeating news panels is not supported yet. [repeat]"},
			at:    map[string]string{"/panels/0/display": `{"feedUrl":"https://grafana.com/blog/news.xml"}`}},
		{name: "an http feed is upgraded", raw: news(`"http://a.example/feed"`),
			lines: []string{"panels[0] news partial: Feeds are fetched over https only. [options.feedUrl]"},
			at:    map[string]string{"/panels/0/display": `{"feedUrl":"https://a.example/feed"}`}},
		{name: "a feed that is not text", raw: news(`5`), lines: bad, at: map[string]string{"/panels/0/display": "<missing>"}},
		{name: "a feed that is too long", raw: news(`"https://a.example/` + strings.Repeat("f", 2000) + `"`), lines: bad},
		{name: "a feed with a space", raw: news(`"https://a.example/a b"`), lines: bad},
		{name: "a feed on another scheme", raw: news(`"ftp://x"`), lines: bad},
	})
}

func TestPanelTitlesDropHiddenCharactersAndControlsBecomeSpaces(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{
		{name: "a tab, a joiner and a blank braille pattern", raw: panelWith(t, `{"title":"a\tb\u200dc\u2800d"}`),
			at: map[string]string{"/panels/0/title": "\"a b\u200dcd\""}},
		{name: "a data point count past the float range is reported", raw: []byte(`{"title":"D","panels":[{"id":1,"type":"stat","title":"P","gridPos":{"x":0,"y":0,"w":6,"h":4},"maxDataPoints":1e400,"datasource":{"type":"prometheus","uid":"p"},"targets":[{"refId":"A","expr":"up"}]}]}`),
			lines: []string{"panels[0] stat partial: Only 10 to 11000 data points are supported. [maxDataPoints]"},
			at:    map[string]string{"/panels/0/maxDataPoints": "<missing>"}},
	})
}

func TestDashboardListsKeepTenTagsAndALimitedSearch(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{{name: "a long search, bad and surplus tags, a zero limit and a repeat", raw: panelWith(t, `{"type":"dashlist","repeat":"x","options":{"query":"`+strings.Repeat("q", 201)+`","tags":["!!!",`+numbered(11, `"t%d"`)+`],"maxItems":0}}`),
		lines: []string{"panels[0] dashlist partial: The search text was cut to 200 characters. | This tag cannot be matched by an Observebase tag. | A dashboard list holds at most 10 tags. | Only 1 to 100 dashboards can be listed. | Repeating dashboard lists is not supported yet. [options.query options.tags[0] options.tags[11] options.maxItems repeat]"},
		at:    map[string]string{"/panels/0/display": `{"query":"` + strings.Repeat("q", 200) + `","tags":[` + numbered(10, `"t%d"`) + `]}`}}})
}

func TestAnOptionWithoutEffectOnlyOnAnotherPanelTypeIsReported(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{
		{name: "a dashboard list option on a stat", raw: optionsPanel(t, "stat", `{"showSearch":true}`, ""),
			lines: []string{"panels[0] stat partial: Some Grafana options of this panel are not supported yet. [options.showSearch]"}},
		{name: "the same option on a dashboard list", raw: optionsPanel(t, "dashlist", `{"showSearch":true}`, ""),
			lines: []string{"panels[0] dashlist imported"}},
	})
}

func TestRepeatCopiesInsideRowsAreLeftOut(t *testing.T) {
	t.Parallel()
	original := `{"id":4,"type":"stat","title":"S","repeat":"v","gridPos":{"x":0,"y":1,"w":6,"h":4},"datasource":{"type":"prometheus","uid":"p"},"targets":[{"refId":"A","expr":"up"}]}`
	copied := `{"id":5,"type":"stat","title":"C","repeatPanelId":4,"gridPos":{"x":6,"y":2,"w":6,"h":4},"datasource":{"type":"prometheus","uid":"p"},"targets":[{"refId":"A","expr":"up"}]}`
	runImports(t, []importCase{{name: "a copied panel in a row and a copied row", raw: dashboardWith(t, `{"templating":{"list":[{"name":"v","type":"custom","query":"a,b","multi":true}]},"panels":[
		{"type":"row","id":1,"title":"R","repeat":"v","collapsed":true,"gridPos":{"x":0,"y":0,"w":24,"h":1},"panels":[`+original+`,`+copied+`]},
		{"type":"row","id":2,"title":"R","repeatRowId":1,"collapsed":true,"gridPos":{"x":0,"y":1,"w":24,"h":1},"panels":[`+basePanel+`]}]}`),
		notes: []string{"repeated panels: Grafana saved copies of repeated panels and rows; Observebase repeats them from their variable, so only the original is imported. [panels[0].panels[1] panels[1] panels[1].panels[0]]"},
		lines: []string{"panels[0].panels[0] stat imported"},
		at:    map[string]string{"/panels/1": "<missing>", "/panels/0/panels/1": "<missing>"}}})
}

func TestADashboardTallerThanTheGridIsPlacedWithShorterPanels(t *testing.T) {
	t.Parallel()
	r := convertOK(t, dashboardWith(t, `{"panels":[`+numbered(102, `{"id":%d,"type":"text","title":"T","gridPos":{"x":0,"y":0,"w":24,"h":100},"options":{"content":"x"}}`)+`]}`))
	for pointer, want := range map[string]string{"/panels/0/gridPos": `{"h":25,"w":24,"x":0,"y":0}`, "/panels/101/gridPos": `{"h":25,"w":24,"x":0,"y":2525}`} {
		if got := specValue(t, r, pointer); got != want {
			t.Errorf("%s = %s, want %s", pointer, got, want)
		}
	}
}
