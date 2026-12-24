package grafana

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

func repeatJSON(item string, n int) string {
	return "[" + strings.TrimSuffix(strings.Repeat(item+",", n), ",") + "]"
}

func TestDashboardSettingsAreConvertedOrNoted(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 201)
	runImports(t, []importCase{
		{name: "an empty title is replaced and a long one is cut", raw: dashboardWith(t, `{"title":" ","description":"`+strings.Repeat("d", 2001)+`"}`),
			notes: []string{"description: The description was cut to 2000 characters. [description]"},
			at:    map[string]string{"/title": `"Imported dashboard"`, "/description": fmt.Sprintf("%q", strings.Repeat("d", 2000))}},
		{name: "a long title is cut", raw: dashboardWith(t, `{"title":"`+long+`"}`),
			notes: []string{"title: The title was cut to 200 characters. [title]"},
			at:    map[string]string{"/title": fmt.Sprintf("%q", long[:200])}},
		{name: "tags are lowercased and bad ones dropped", raw: dashboardWith(t, `{"tags":["My Tag",1,"my-tag","-x"]}`),
			notes: []string{"tags: Some tags are empty, repeated, start with a symbol or are past the first 20, and are not kept. [tags[1] tags[2] tags[3]]"},
			at:    map[string]string{"/tags": `["my-tag"]`}},
		{name: "tags past twenty are dropped", raw: dashboardWith(t, `{"tags":`+tagList(21)+`}`),
			notes: []string{"tags: Some tags are empty, repeated, start with a symbol or are past the first 20, and are not kept. [tags[20]]"}},
		{name: "epoch times become RFC 3339", raw: dashboardWith(t, `{"time":{"from":"0","to":"now"}}`),
			at: map[string]string{"/time": `{"from":"1970-01-01T00:00:00Z","to":"now"}`}},
		{name: "an unsupported time range falls back", raw: dashboardWith(t, `{"time":{"from":"yesterday","to":"now"}}`),
			notes: []string{"time: The default time range is not supported, so the last 6 hours is used. [time]"},
			at:    map[string]string{"/time": `{"from":"now-6h","to":"now"}`}},
		{name: "an epoch past the limit is not a time", raw: dashboardWith(t, `{"time":{"from":"999999999999999","to":"now"}}`),
			notes: []string{"time: The default time range is not supported, so the last 6 hours is used. [time]"}},
		{name: "a refresh is kept", raw: dashboardWith(t, `{"refresh":"30s","liveNow":true}`),
			at: map[string]string{"/refresh": `"30s"`, "/liveNow": "true"}},
		{name: "an unsupported refresh string is noted", raw: dashboardWith(t, `{"refresh":"1y"}`),
			notes: []string{"refresh: The auto-refresh interval is not supported and is not kept. [refresh]"}},
		{name: "a numeric refresh is noted", raw: dashboardWith(t, `{"refresh":5}`),
			notes: []string{"refresh: The auto-refresh interval is not supported and is not kept. [refresh]"}},
		{name: "a false refresh is ignored", raw: dashboardWith(t, `{"refresh":false}`)},
		{name: "time picker choices are kept and bad ones dropped", raw: dashboardWith(t, `{"timepicker":{"hidden":true,"nowDelay":"1m","refresh_intervals":["5s","5s","0s"],
			"quick_ranges":[{"display":"`+long+`","from":"now-1h","to":"now"},{"display":"","from":"now","to":"now"},1],"type":"timepicker","enable":true,"collapse":true}}`),
			notes: []string{
				"time picker: Some auto-refresh choices are shorter than a second, not a whole number of seconds, minutes, hours or days, or are past the first 20, and are not kept. [timepicker.refresh_intervals[2]]",
				"time picker: A quick range name was cut to 100 characters. [timepicker.quick_ranges[0].display]",
				"time picker: Some quick ranges have no name, a time that is not supported, or are past the first 30, and are not kept. [timepicker.quick_ranges[1] timepicker.quick_ranges[2]]",
				"time picker: Some Grafana time picker options are not supported yet. [timepicker.collapse]",
			},
			at: map[string]string{"/timePicker": fmt.Sprintf(`{"hidden":true,"quickRanges":[{"display":%q,"from":"now-1h","to":"now"}],"refreshIntervals":["5s"]}`, long[:100]), "/nowDelay": `"1m"`}},
		{name: "refresh choices past twenty are dropped", raw: dashboardWith(t, `{"timepicker":{"refresh_intervals":`+intervalList(21)+`}}`),
			notes: []string{"time picker: Some auto-refresh choices are shorter than a second, not a whole number of seconds, minutes, hours or days, or are past the first 20, and are not kept. [timepicker.refresh_intervals[20]]"}},
		{name: "quick ranges past thirty are dropped", raw: dashboardWith(t, `{"timepicker":{"quick_ranges":`+repeatJSON(`{"display":"r","from":"now-1h","to":"now"}`, 31)+`}}`),
			notes: []string{"time picker: Some quick ranges have no name, a time that is not supported, or are past the first 30, and are not kept. [timepicker.quick_ranges[30]]"}},
		{name: "an unsupported now delay is noted", raw: dashboardWith(t, `{"timepicker":{"nowDelay":"1d"}}`),
			notes: []string{"now delay: The delay applied to now is not supported and is not kept. [timepicker.nowDelay]"}},
		{name: "time zones, week start and fiscal year are kept", raw: dashboardWith(t, `{"timezone":"utc","weekStart":"monday","fiscalYearStartMonth":3}`),
			at: map[string]string{"/timezone": `"utc"`, "/weekStart": `"monday"`, "/fiscalYearStartMonth": "3"}},
		{name: "unsupported time zone, week start and fiscal year are noted", raw: dashboardWith(t, `{"timezone":"Mars/Base","weekStart":"tuesday","fiscalYearStartMonth":12}`),
			notes: []string{
				"timezone: The time zone is not supported and is not kept. [timezone]",
				"week start: The first day of the week is not supported and is not kept. [weekStart]",
				"fiscal year: The month the fiscal year starts in is not supported and is not kept. [fiscalYearStartMonth]",
			}},
		{name: "graph tooltip modes map to cursor sync", raw: dashboardWith(t, `{"graphTooltip":2}`),
			at: map[string]string{"/cursorSync": `"tooltip"`}},
		{name: "the legacy shared crosshair maps to cursor sync", raw: dashboardWith(t, `{"sharedCrosshair":true}`),
			at: map[string]string{"/cursorSync": `"crosshair"`}},
		{name: "an unknown graph tooltip is noted", raw: dashboardWith(t, `{"graphTooltip":7}`),
			notes: []string{"shared crosshair: The shared crosshair setting is not supported and is not kept. [graphTooltip]"}},
		{name: "unknown keys, read-only dashboards and custom annotations are noted", raw: dashboardWith(t, `{"editable":false,"gnetId":5,"style":"dark","panelTheme":"x","annotations":{"list":[{"builtIn":1},{"name":"deploys"}]}}`),
			notes: []string{
				"annotations: Annotation queries are not imported; Observebase annotations are added with the CLI, the HTTP API or an MCP client. [annotations.list[1]]",
				"dashboard options: Read-only dashboards are not part of Observebase. [editable]",
				"dashboard options: Some Grafana dashboard options are not supported yet. [panelTheme]",
			}},
		{name: "rows without a title are named and long ones cut, and stale row panels are noted", raw: dashboardWith(t, `{"panels":[
			{"type":"row","id":1,"title":"","gridPos":{"x":0,"y":0,"w":24,"h":1},"panels":[]},
			{"type":"row","id":2,"title":"`+long+`","gridPos":{"x":0,"y":1,"w":24,"h":1},"panels":[`+basePanel+`]},
			{"type":"text","id":3,"title":"T","gridPos":{"x":0,"y":2,"w":6,"h":3},"options":{"content":"hi","mode":"markdown"}},
			{"id":4,"title":"no type","gridPos":{"x":0,"y":5,"w":6,"h":3}}]}`),
			notes: []string{
				"rows: A row title was cut to 200 characters. [panels[1].title]",
				"rows: Rows without a title are named Row. [panels[0]]",
				"rows: These rows are not collapsed but still list panels inside them; Grafana ignores those, and so does the import. [panels[1].panels]",
			},
			at: map[string]string{"/panels/0/title": `"Row"`, "/panels/1/title": fmt.Sprintf("%q", long[:200])}},
	})
}

func tagList(n int) string {
	tags := make([]string, n)
	for i := range tags {
		tags[i] = fmt.Sprintf("%q", fmt.Sprintf("t%d", i))
	}
	return "[" + strings.Join(tags, ",") + "]"
}

func intervalList(n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(`"%ds"`, i+1)
	}
	return "[" + strings.Join(items, ",") + "]"
}

func TestDashboardLinksAreConvertedOrNoted(t *testing.T) {
	t.Parallel()
	tooltip := strings.Repeat("t", 201)
	runImports(t, []importCase{
		{name: "address and tag links are kept with their extras", raw: dashboardWith(t, `{"links":[
			{"type":"link","url":" https://a.example ","targetBlank":true,"icon":"doc","tooltip":"`+tooltip+`","placement":"inControlsMenu"},
			{"type":"dashboards","tags":["Team A","team-a"],"asDropdown":true,"keepTime":true,"includeVars":true}]}`),
			notes: []string{
				"dashboard links: Link icons and link placement in the controls menu are not part of Observebase. [links[0].icon]",
				"dashboard links: Link icons and link placement in the controls menu are not part of Observebase. [links[0].placement]",
				"dashboard links: The tooltip was cut to 200 characters. [links[0].tooltip]",
			},
			at: map[string]string{
				"/links/0": fmt.Sprintf(`{"newTab":true,"title":"https://a.example","tooltip":%q,"url":"https://a.example"}`, tooltip[:200]),
				"/links/1": `{"asDropdown":true,"includeVars":true,"keepTime":true,"tags":["team-a"],"title":"Dashboards","type":"dashboards"}`,
			}},
		{name: "unsupported, invalid and badly tagged links are dropped", raw: dashboardWith(t, `{"links":[1,{"type":"panel"},
			{"type":"link","url":"javascript:alert(1)"},{"type":"link","url":""},
			{"type":"dashboards","tags":["-bad"]},{"type":"dashboards","tags":`+tagList(21)+`}]}`),
			notes: []string{
				"dashboard links: Only links to an address and links to other dashboards by tag are supported; this link is not kept. [links[0] links[1]]",
				"dashboard links: These links to dashboards use more than 20 tags or a tag that starts with a symbol, which dashboards cannot carry here, so they are not kept. [links[4] links[5]]",
				"dashboard links: Some links have no address, a very long address, an address that does not start with http, https or mailto, or are past the first 20, and are not kept. [links[2] links[3]]",
			}},
		{name: "links past twenty are dropped", raw: dashboardWith(t, `{"links":`+repeatJSON(`{"type":"link","url":"https://a.example"}`, 21)+`}`),
			notes: []string{"dashboard links: Some links have no address, a very long address, an address that does not start with http, https or mailto, or are past the first 20, and are not kept. [links[20]]"}},
	})
}

func converterFor(t *testing.T, raw []byte) *converter {
	t.Helper()
	src, err := load(raw)
	if err != nil {
		t.Fatal(err)
	}
	reg := newRegistry(src)
	if err := reg.resolve(Options{Datasources: testDatasources}); err != nil {
		t.Fatal(err)
	}
	c := &converter{src: src, reg: reg, droppedVars: map[string]bool{}, noRepeat: map[string]bool{}, repeatNoted: map[string]bool{}, dsFallback: map[string]bool{}, adhocSources: map[string]*sourceDS{}}
	c.convertHead()
	c.convertVariables()
	c.convertPanels()
	return c
}

func TestSettleRepairsWhatDoesNotValidate(t *testing.T) {
	t.Parallel()
	raw := dashboardWith(t, `{"templating":{"list":[{"name":"a","type":"custom","query":"x,y"},{"name":"b","type":"custom","query":"z"}]},"links":[{"type":"link","url":"https://a"}],
		"panels":[`+basePanel+`,{"type":"row","id":2,"title":"R","collapsed":true,"gridPos":{"x":0,"y":4,"w":24,"h":1},"panels":[`+basePanel+`]}]}`)
	cases := []struct {
		name   string
		breaks func(c *converter)
		notes  []string
		check  func(d *spec.Dashboard) string
		want   string
	}{
		{"an unsupported time range is reset", func(c *converter) { c.head.Time.From = "later" },
			[]string{"time: The default time range is not supported, so the last 6 hours is used. [time]"},
			func(d *spec.Dashboard) string { return d.Time.From }, "now-6h"},
		{"a link that does not validate is dropped", func(c *converter) { c.head.Links[0].URL = "javascript:x" },
			[]string{"dashboard links: Observebase could not validate a link, so it is not kept. [links]"},
			func(d *spec.Dashboard) string { return fmt.Sprint(len(d.Links)) }, "0"},
		{"a default that does not validate is cleared and a variable that does not is dropped", func(c *converter) {
			c.vars[0].v.Default = &spec.Selection{Values: []string{"nope"}}
			c.vars[1].v.Options = nil
		}, []string{
			"variable b: Observebase could not validate this variable: missing property 'options'. [templating.list[1]]",
			`variable a: Observebase could not validate the default selection: default "nope" of variable "a" is not one of its options. [templating.list[0].current]`,
		}, func(d *spec.Dashboard) string { return fmt.Sprint(len(d.Variables), d.Variables[0].Default) }, "1 <nil>"},
		{"a panel and a row child that do not validate become placeholders", func(c *converter) {
			c.built[0].panel.Title = strings.Repeat("t", 201)
			c.built[1].children[0].panel.Repeat = "nope"
		}, nil, func(d *spec.Dashboard) string {
			return string(d.Panels[0].Type) + " " + string(d.Panels[1].Panels[0].Type)
		}, "placeholder placeholder"},
		{"a row repeated by a variable that does not validate stops repeating", func(c *converter) {
			c.vars[0].v.Name = "a-b"
			c.built[1].repeat = "a-b"
		}, []string{
			"variable a-b: Observebase could not validate this variable: 'a-b' does not match pattern '^[A-Za-z][A-Za-z0-9_]{0,39}$'. [templating.list[0]]",
			"row R: Its repeat variable $a-b could not be imported, so the row is not repeated. [panels[1].repeat]",
		}, func(d *spec.Dashboard) string { return fmt.Sprint(len(d.Variables), d.Panels[1].Repeat == "") }, "1 true"},
		{"a variable dropped for its name keeps no note about its default", func(c *converter) {
			c.vars[1].v.Name = "a"
			c.vars[1].v.Default = &spec.Selection{Values: []string{"nope"}}
		}, []string{
			`variable a: Observebase could not validate this variable: variable name "a" is already used by /variables/0. [templating.list[1]]`,
		}, func(d *spec.Dashboard) string { return fmt.Sprint(len(d.Variables)) }, "1"},
		{"a panel on an undeclared datasource variable becomes a placeholder even when its query cannot be read", func(c *converter) {
			c.vars[1].v.Options = nil
			c.built[0].panel.Datasource = "${zz}"
			c.built[0].panel.Queries[0].Query = "${"
		}, []string{
			"variable b: Observebase could not validate this variable: missing property 'options'. [templating.list[1]]",
		}, func(d *spec.Dashboard) string { return string(d.Panels[0].Type) }, "placeholder"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			conv := converterFor(t, raw)
			c.breaks(conv)
			d, err := conv.settle()
			if err != nil {
				t.Fatal(err)
			}
			if got := noteLines(&Result{Report: Report{Notes: conv.notes}}); !slices.Equal(got, c.notes) {
				t.Errorf("notes = %q, want %q", got, c.notes)
			}
			if got := c.check(d); got != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
	failures := []struct {
		name   string
		breaks func(c *converter)
		want   string
	}{
		{"a dashboard title", func(c *converter) { c.head.Title = "" }, "/title"},
		{"a row title", func(c *converter) { c.built[1].panel.Title = strings.Repeat("t", 201) }, "/panels/1/title: maxLength: got 201, want 200"},
		{"a placeholder title", func(c *converter) {
			*c.built[0] = *placeholderPanel(c.built[0].node, "x")
			c.built[0].panel.Title = strings.Repeat("t", 201)
		}, "/panels/0/title: maxLength: got 201, want 200"},
		{"too many panels", func(c *converter) {
			for range 200 {
				c.built = append(c.built, c.built[0])
			}
		}, "/panels: maxItems: got 202, want 200"},
	}
	for _, f := range failures {
		t.Run("an issue that cannot be repaired fails the conversion: "+f.name, func(t *testing.T) {
			t.Parallel()
			conv := converterFor(t, raw)
			f.breaks(conv)
			if _, err := conv.settle(); err == nil || !strings.HasPrefix(err.Error(), "the dashboard could not be converted: ") || !strings.Contains(err.Error(), f.want) {
				t.Errorf("err = %v, want it to name %s", err, f.want)
			}
		})
	}
}

func TestPanelsUsingDroppedVariablesAreNoted(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{
		{name: "a dropped datasource variable pins its datasource", raw: dashboardWith(t, `{"templating":{"list":[{"name":"ds","type":"custom","query":"a"},{"name":"ds","type":"datasource","query":"prometheus"}]},
			"panels":[{"id":1,"type":"stat","title":"P","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":{"uid":"${ds}"},"targets":[{"refId":"A","expr":"up"}]}]}`),
			notes: []string{"variable ds: Another variable already uses this name. [templating.list[1].name]", "variable ds: Datasource variable $ds could not be imported, so what used it runs on prom. []"},
			at:    map[string]string{"/panels/0/datasource": `"prom"`}},
		{name: "a row repeated by a dropped variable", raw: dashboardWith(t, `{"templating":{"list":[{"name":"c","type":"constant","query":""}]},"panels":[
			{"type":"row","id":1,"title":"R","repeat":"c","gridPos":{"x":0,"y":0,"w":24,"h":1}},`+basePanel+`]}`),
			notes: []string{"variable c: It has no value. [templating.list[0].query]", "row R: Its repeat variable $c could not be imported, so the row is not repeated. [panels[0].repeat]"}},
		{name: "a panel using a dropped variable", raw: dashboardWith(t, `{"templating":{"list":[{"name":"c","type":"constant","query":""}]},"panels":[
			{"id":1,"type":"stat","title":"P","repeat":"c","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":{"type":"prometheus","uid":"p"},"targets":[{"refId":"A","expr":"up{a=\"$c\"}"}]}]}`),
			notes: []string{"variable c: It has no value. [templating.list[0].query]"},
			lines: []string{"panels[0] placeholder placeholder: It uses variable c, which could not be imported."}},
	})
}
