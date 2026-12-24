package grafana

import (
	"strings"
	"testing"
)

func TestLegacyPanelsAreMigratedOrReported(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 201)
	runImports(t, []importCase{
		{name: "graph axes, thresholds and extras", raw: panelWith(t, `{"type":"graph",
			"yaxes":[{"format":"suffix:","logBase":3,"label":"`+long+`","min":5,"max":1},{"format":"bytes","logBase":2,"show":false}],
			"thresholds":[{"op":"gt","value":1,"yaxis":"right","fill":true,"line":true,"colorMode":"custom","fillColor":"blue"},{"op":"lt","value":2},{"op":"gt","value":"x"}],
			"aliasColors":{"a":"nope!","b":""},"timeRegions":[{"from":"1"}],
			"seriesOverrides":[{"alias":"/re/","yaxis":2,"bars":true,"stack":"B","transform":"constant","nullPointMode":"null as zero","weird":1},
				{"alias":"s","lines":false,"points":true,"nullPointMode":"connected","steppedLine":true,"stack":"`+long+`","transform":"x"},
				{"alias":"`+long+long+`","yaxis":1},{"alias":"t","nullPointMode":"null","lines":true,"pointradius":"x"}]}`),
			lines: []string{"panels[0] timeseries partial: Unit suffix: is not supported yet. | The minimum is not below the maximum, so neither is kept. | Only log base 2 and 10 are supported. | The axis label was cut to 100 characters. | A threshold on the right axis is drawn on the left axis. | Thresholds below a value are not supported yet. | The color \"nope!\" is not supported yet. | The series override option weird is not supported yet. | The series override option stack is not supported yet. | The series override option transform is not supported yet. | The series name is too long to be matched. | The series override option pointradius is not supported yet. | Time regions are not supported yet. [yaxes[0].format yaxes[0].max yaxes[0].logBase yaxes[0].label thresholds[0].yaxis thresholds[1] aliasColors.a seriesOverrides[0].weird seriesOverrides[1].stack seriesOverrides[1].transform seriesOverrides[2] seriesOverrides[3].pointradius timeRegions]"},
			at:    map[string]string{"/panels/0/overrides": `[{"axis":"hidden","fill":100,"logBase":2,"match":{"seriesRegex":"/re/"},"nullAsZero":true,"scale":"log","stack":"normal","stackGroup":"B","style":"bars","unit":"bytes","valueTransform":"constant"},{"lineInterpolation":"stepAfter","match":{"series":"s"},"spanNulls":true,"style":"points"},{"match":{"series":"t"},"spanNulls":false,"style":"line"}]`}},
		{name: "a graph with a non-time x axis is a placeholder", raw: panelWith(t, `{"type":"graph","xaxis":{"mode":"series"}}`),
			lines: []string{"panels[0] placeholder placeholder: Graph panels in series or histogram mode are not supported yet."}},
		{name: "singlestat units, reducers and thresholds", raw: panelWith(t, `{"type":"singlestat","prefix":"$","postfix":"/s","valueName":"median","nullPointMode":"null as zero",
			"thresholds":"1,x","colors":["green","red","blue"],"tableColumn":"c","nullText":"n/a"}`),
			lines: []string{"panels[0] stat partial: A prefix and a postfix together are not supported yet. | The value median is not supported yet. | Reading a missing value as zero is not supported on a stat panel yet. | The thresholds are not numbers. | Picking one column of a table result is not supported yet. [postfix valueName nullPointMode thresholds tableColumn]"},
			at:    map[string]string{"/panels/0/unit": `"suffix:/s"`, "/panels/0/noValue": `"n/a"`}},
		{name: "a singlestat gauge with mappings", raw: panelWith(t, `{"type":"singlestat","postfix":"`+long+`","valueName":"first","nullPointMode":"connected",
			"gauge":{"show":true,"minValue":10,"maxValue":5,"thresholdMarkers":false,"thresholdLabels":true},"thresholds":"5","colors":["green","red","blue"],
			"mappingType":0,"valueMaps":[{"value":"1","text":"one"},2],"rangeMaps":[{"from":"null","to":"null","text":"none"},{"from":"1","to":"2","text":"low"}]}`),
			lines: []string{"panels[0] gauge partial: The prefix or postfix is too long to be kept. | The minimum is not below the maximum, so neither is kept. [postfix gauge.maxValue]"},
			at:    map[string]string{"/panels/0/display": `{"reduce":"firstNotNull","thresholdLabels":true,"thresholdMarkers":false}`, "/panels/0/mappings": `[{"text":"one","value":"1"},{"special":"null","text":"none"},{"range":[1,2],"text":"low"}]`}},
		{name: "too many singlestat mappings", raw: panelWith(t, `{"type":"singlestat","mappingType":1,"valueMaps":`+repeatJSON(`{"value":"1","text":"one"}`, 51)+`}`),
			lines: []string{"panels[0] stat partial: A panel holds at most 50 value mappings. [valueMaps]"}},
		{name: "old tables", raw: panelWith(t, `{"type":"table-old","transform":"timeseries_aggregations","columns":[{"text":"Avg"}],"sort":{"col":2},"showHeader":false,"fontSize":"100%",
			"styles":[{"pattern":"/.*/","unit":"bytes","decimals":2,"thresholds":["1"],"colors":["green","red"],"align":"left"},
				{"pattern":"Time","type":"date","dateFormat":"YYYY","colorMode":"cell","align":"justify","thresholds":["x"],"link":true,"linkUrl":"https://a"},
				{"pattern":"`+long+long+`","alias":"A"},{"pattern":"h","type":"hidden","alias":"Hidden","linkUrl":"https://a"}]}`),
			lines: []string{"panels[0] table partial: The thresholds are not numbers. | The column alignment justify is not supported yet. | Some Grafana options of this panel are not supported yet. | Date columns are shown as numbers. | Cell colors are drawn in the Observebase style. | The column pattern is too long to be matched. | This table transform is not supported yet. | Column selections are not supported yet. | A table sorted by column position is not supported yet. [styles[1].thresholds styles[1].align styles[1].dateFormat styles[1].link styles[1].linkUrl styles[1].type styles[1].colorMode styles[2].pattern transform columns sort]"},
			at:    map[string]string{"/panels/0/unit": `"bytes"`, "/panels/0/align": `"left"`, "/panels/0/overrides": `[{"displayName":"Hidden","hidden":true,"match":{"field":"h"}}]`}},
		{name: "legacy heatmaps", raw: panelWith(t, `{"type":"heatmap","dataFormat":"tsbuckets","yBucketBound":"upper","color":{"mode":"opacity","cardColor":"red","colorScale":"sqrt","exponent":0.5},
			"xAxis":{"show":false},"yAxis":{"splitFactor":2,"logBase":3,"show":false,"format":"short"},"legend":{"show":false},"reverseYBuckets":true,"tooltip":{"show":false,"showHistogram":true}}`),
			lines: []string{"panels[0] heatmap partial: The time axis of a heatmap cannot be hidden yet. | The bucket split factor is not supported yet. | Only log base 2 and 10 are supported. [xAxis.show yAxis.splitFactor yAxis.logBase]"}},
	})
}

func TestLegacyPanelEdgesAreMigratedOrReported(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{
		{name: "graph overrides that turn styles off", raw: panelWith(t, `{"type":"graph","dashes":true,"dashLength":0,"nullPointMode":"null as zero",
			"yaxes":[{"format":"short","logBase":2},{"format":"short","logBase":1}],
			"thresholds":[{"op":"gt","value":1,"line":true,"fill":false}],
			"seriesOverrides":[{"alias":"a","stack":5,"nullPointMode":"weird"},{"alias":"b","nullPointMode":"null","dashes":false,"points":false,"steppedLine":false,"yaxis":2},{"alias":"c","yaxis":3}]}`),
			lines: []string{"panels[0] timeseries partial: A dash pattern is drawn as one dash length and one gap length, each from 1 to 100 pixels. | The series override option nullPointMode is not supported yet. | The series override option stack is not supported yet. | The series override option yaxis is not supported yet. [dashLength seriesOverrides[0].nullPointMode seriesOverrides[0].stack seriesOverrides[2].yaxis]"},
			at: map[string]string{
				"/panels/0/overrides":       `[{"axis":"right","lineInterpolation":"linear","lineStyle":"solid","match":{"series":"b"},"nullAsZero":false,"points":"auto","scale":"linear","spanNulls":false,"unit":"short"}]`,
				"/panels/0/thresholdsStyle": `"line"`,
			}},
		{name: "a singlestat value mapping without a value", raw: panelWith(t, `{"type":"singlestat","mappingType":1,"valueMaps":[{"value":"","text":"x"}]}`),
			lines: []string{"panels[0] stat partial: Mapped values must be between 1 and 200 characters. [valueMaps[0]]"}},
		{name: "an old table sorted by its first column descending", raw: panelWith(t, `{"type":"table-old","sort":{"col":0,"desc":true}}`),
			lines: []string{"panels[0] table imported"}},
		{name: "a bucketed heatmap with rows bounded below", raw: panelWith(t, `{"type":"heatmap","dataFormat":"tsbuckets","yBucketBound":"lower"}`),
			lines: []string{"panels[0] heatmap imported"},
			at:    map[string]string{"/panels/0/display/rowsLayout": `"ge"`}},
		{name: "a calculated heatmap with bucket sizes that are not positive", raw: panelWith(t, `{"type":"heatmap","dataFormat":"timeseries","xBucketNumber":-1,"yBucketSize":"x"}`),
			lines: []string{"panels[0] heatmap partial: The bucket size or count must be a positive number. [xBucketNumber yBucketSize]"}},
	})
}

func TestDiscretePanelMapsBecomeStateTimelineMappings(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{
		{name: "value, range and color maps", raw: panelWith(t, `{"type":"natel-discrete-panel","valueMaps":[{"op":">","value":"1","text":"x"},{"op":"=","value":"","text":"e"},{"value":"1","text":"one"}],
			"rangeMaps":[{"from":"null","to":"null"},{"from":"a","to":"b","text":"t"},{"from":"1","to":"5","text":"low"}],
			"colorMaps":[{"text":"","color":"red"},{"text":"t","color":"nope!"},{"text":"one","color":"red"},{"text":"low","color":"blue"},{"text":"new","color":"green"},{"text":"new","color":"yellow"}]}`),
			lines: []string{"panels[0] state-timeline partial: Only value maps that match an equal value are supported. | Mapped values must be between 1 and 200 characters. | This range mapping is not supported yet. | The mapping color \"nope!\" is not supported yet. [valueMaps[0] valueMaps[1] rangeMaps[1] colorMaps[1]]"},
			at:    map[string]string{"/panels/0/mappings": `[{"color":"critical","text":"one","value":"1"},{"color":"info","range":[1,5],"text":"low"},{"color":"ok","value":"new"}]`}},
		{name: "more than fifty maps", raw: panelWith(t, `{"type":"natel-discrete-panel","colorMaps":[`+numbered(51, `{"text":"t%d","color":"red"}`)+`]}`),
			lines: []string{"panels[0] state-timeline partial: A panel holds at most 50 value mappings. [colorMaps]"},
			at:    map[string]string{"/panels/0/mappings/49": `{"color":"critical","value":"t49"}`, "/panels/0/mappings/50": "<missing>"}},
		{name: "a legacy pie chart", raw: panelWith(t, `{"type":"grafana-piechart-panel"}`),
			lines: []string{"panels[0] piechart imported"}},
	})
}

func TestLegacyRowsAndCollapsedRowsKeepOnlyPanels(t *testing.T) {
	t.Parallel()
	skipped := "panels: These entries are not panels or rows, or are rows inside a collapsed row, and are not kept. "
	runImports(t, []importCase{
		{name: "a collapsed row holding a value and a row", raw: dashboardWith(t, `{"panels":[{"type":"row","id":1,"title":"R","collapsed":true,"gridPos":{"x":0,"y":0,"w":24,"h":1},"panels":[5,{"type":"row","id":3},`+basePanel+`]}]}`),
			notes: []string{skipped + "[panels[0].panels[0] panels[0].panels[1]]"},
			lines: []string{"panels[0].panels[2] stat imported"}},
		{name: "legacy rows with a value, a pixel height and a repeat copy", raw: []byte(`{"title":"D","rows":[5,{"title":"R","showTitle":true,"panels":[{"id":1,"type":"stat","span":6,"height":"250px","datasource":{"type":"prometheus","uid":"p"},"targets":[{"refId":"A","expr":"up"}]}]},{"title":"R","repeatIteration":123,"panels":[{"id":2,"type":"stat"}]}]}`),
			notes: []string{skipped + "[rows[0]]", "repeated panels: Grafana saved copies of repeated panels and rows; Observebase repeats them from their variable, so only the original is imported. [rows[2]]"},
			lines: []string{"rows[1].panels[0] stat imported"},
			at:    map[string]string{"/panels/0/panels/0/gridPos": `{"h":7,"w":12,"x":0,"y":1}`}},
	})
}
