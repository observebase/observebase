package grafana

import (
	"fmt"
	"strings"
	"testing"
)

func transformPanel(t *testing.T, transforms ...string) []byte {
	t.Helper()
	return panelWith(t, `{"type":"table","targets":[{"refId":"A","expr":"up"},{"refId":"B","expr":"down"}],"transformations":[`+strings.Join(transforms, ",")+`]}`)
}

func nameFlags(n int) string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(`"f%02d":true`, i)
	}
	return "{" + strings.Join(items, ",") + "}"
}

func calc(options string) string {
	return `{"id":"calculateField","options":` + options + `}`
}

func TestTransformationsAreConvertedOrReported(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{
		{name: "unknown, disabled and too many transformations", raw: transformPanel(t, append([]string{`{"id":"mystery"}`, `{"id":"merge","disabled":true}`, `5`}, strings.Split(strings.Repeat(`{"id":"merge"},`, 21), ",")[:21]...)...),
			lines: []string{"panels[0] table partial: Some transformations are not supported yet. | A panel holds at most 20 transformations. [transformations[0] transformations[23]]"}},
		{name: "frame filters by ref id", raw: transformPanel(t,
			`{"id":"merge","filter":{"id":"byRefId","options":"/a|B/i"}}`, `{"id":"merge","filter":{"id":"byRefId","options":"A|Z"}}`,
			`{"id":"merge","filter":{"id":"byValue"}}`, `{"id":"merge","filter":{"id":"byRefId","options":"/(/"}}`, `{"id":"merge","topic":"annotations","filter":{"id":"byRefId","options":["B"]}}`),
			lines: []string{"panels[0] table partial: Some transformations are not supported yet. | Annotations are not part of Observebase. [transformations[1].filter transformations[2].filter transformations[3].filter transformations[4].topic]"},
			at:    map[string]string{"/panels/0/transform": `[{"queries":["A","B"],"type":"merge"},{"queries":["A"],"type":"merge"},{"type":"merge"},{"type":"merge"},{"queries":["B"],"type":"merge"}]`}},
		{name: "organize keeps at most fifty names", raw: transformPanel(t, `{"id":"organize","options":{"includeByName":`+nameFlags(101)+`,"renameByName":`+strings.ReplaceAll(nameFlags(101), "true", `"x"`)+`,"indexByName":{"b":"x","a":1}}}`),
			lines: []string{"panels[0] table partial: A transformation keeps at most 100 names. [transformations[0].options.includeByName transformations[0].options.renameByName]"}},
		{name: "field filters by matcher", raw: transformPanel(t,
			`{"id":"filterFieldsByName","options":{"include":{"names":["a"],"variable":"x"},"exclude":{"pattern":"b.*","other":1}}}`,
			`{"id":"filterFieldsByName","options":{"byVariable":true,"include":{"variable":"1x"}}}`,
			`{"id":"filterFields","options":{"include":{"id":"byNames","options":{"names":["a","b"]}},"exclude":{"id":"byRegexp","options":"`+strings.Repeat("r", 501)+`"}}}`,
			`{"id":"filterFields","options":{"include":{"id":"byType","options":"number"}}}`),
			lines: []string{"panels[0] table partial: Some transformations are not supported yet. [transformations[0].options.include.variable transformations[0].options.exclude.other transformations[1].options.byVariable transformations[2].options.exclude transformations[3].options.include]"}},
		{name: "reduce and join modes", raw: transformPanel(t,
			`{"id":"reduce","options":{"reducers":["mean","p99x"],"mode":"weird","fields":{"id":"byName","options":"a"}}}`,
			`{"id":"reduce","options":{"reducers":["nope"]}}`,
			`{"id":"reduce","options":{"reducers":["max"],"fields":{"id":"other"}}}`,
			`{"id":"joinByField","options":{"byField":"time","mode":"left"}}`),
			lines: []string{"panels[0] table partial: Some reducers are not supported yet. | Some transformations are not supported yet. [transformations[0].options.reducers transformations[0].options.mode transformations[1].options.reducers transformations[1] transformations[2].options.fields transformations[3].options.mode]"}},
		{name: "row calculations", raw: transformPanel(t,
			calc(`{"mode":"reduceRow","reduce":{"reducer":"mean","include":["a","a",1,"`+strings.Repeat("n", 201)+`"],"nullValueMode":"null"},"timeSeries":false}`),
			calc(`{"mode":"reduceRow","reduce":{"reducer":"nope"}}`),
			calc(`{"mode":"binary","binary":{"left":{"matcher":{"id":"byName","options":"a"}},"operator":"*","right":{"fixed":"2"}},"reduce":{"include":["x"]},"alias":"double"}`),
			calc(`{"mode":"binary","binary":{"left":"a","operator":"^^","right":"b"}}`),
			calc(`{"mode":"unary","unary":{"operator":"ln","fieldName":"a"}}`),
			calc(`{"mode":"unary","unary":{"operator":"nope"}}`),
			calc(`{"mode":"unary","unary":{"fieldName":"`+strings.Repeat("n", 201)+`"}}`),
			calc(`{"mode":"index","index":{"asPercentile":true,"other":1}}`),
			calc(`{"mode":"cumulativeFunctions","cumulative":{"reducer":"mean","field":"a"}}`),
			calc(`{"mode":"cumulativeFunctions","cumulative":{"reducer":"max"}}`),
			calc(`{"mode":"strange"}`)),
			lines: []string{"panels[0] table partial: A field name must be between 1 and 200 characters. | This transformation option is not part of Observebase. | Some transformations are not supported yet. | Only a row reduction takes a list of fields. [transformations[0].options.reduce.include transformations[0].options.reduce.nullValueMode transformations[0].options.timeSeries transformations[1].options.reduce transformations[2].options.reduce.include transformations[3].options.binary transformations[5].options.unary.operator transformations[6].options.unary.fieldName transformations[7].options.index.other transformations[9].options.cumulative.reducer transformations[10].options.mode]"},
			at:    map[string]string{"/panels/0/transform": `[{"alias":"Mean","include":["a"],"reduceRow":"mean","type":"calculateField"},{"alias":"double","expr":"a * 2","type":"calculateField"},{"alias":"ln(a)","type":"calculateField","unary":{"field":"a","fn":"ln"}},{"alias":"Row","index":{"percentile":true},"type":"calculateField"},{"alias":"Cumulative mean","cumulative":{"field":"a","fn":"mean"},"type":"calculateField"}]`}},
		{name: "window functions", raw: transformPanel(t,
			calc(`{"mode":"windowFunctions","window":{"reducer":"stdDev","windowAlignment":"centered","field":"a","windowSize":5,"windowSizeMode":"fixed"}}`),
			calc(`{"mode":"windowFunctions","window":{"windowSize":0.5}}`),
			calc(`{"mode":"windowFunctions","window":{"reducer":"max"}}`),
			calc(`{"mode":"windowFunctions","window":{"windowAlignment":"leading"}}`),
			calc(`{"mode":"windowFunctions","window":{"field":"`+strings.Repeat("n", 201)+`"}}`),
			calc(`{"mode":"windowFunctions","window":{"windowSizeMode":"rows"}}`),
			calc(`{"mode":"windowFunctions","window":{"windowSizeMode":"fixed"}}`),
			calc(`{"mode":"windowFunctions","window":{"windowSize":2.5,"windowSizeMode":"fixed"}}`)),
			lines: []string{"panels[0] table partial: This transformation option is not part of Observebase. | Some transformations are not supported yet. [transformations[2].options.window.reducer transformations[3].options.window.windowAlignment transformations[4].options.window.field transformations[5].options.window.windowSizeMode transformations[6].options.window.windowSizeMode transformations[7].options.window.windowSize]"},
			at:    map[string]string{"/panels/0/transform": `[{"alias":"Centered stdDev","type":"calculateField","window":{"align":"centered","field":"a","fn":"stdDev","size":5}},{"alias":"Trailing mean","type":"calculateField","window":{"share":0.5}}]`}},
	})
}

func tf(id, options string) string {
	return `{"id":"` + id + `","options":` + options + `}`
}

func TestFieldTransformationsAreConvertedOrReported(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("p", 201)
	runImports(t, []importCase{
		{name: "field type conversions", raw: transformPanel(t,
			tf("convertFieldType", `{"fields":{"x":1},"conversions":[{"targetField":"a","destinationType":"time","dateFormat":"YYYY-MM-DD"},{"targetField":"b","destinationType":"blob"},{"targetField":"c","destinationType":"time","dateFormat":"Qo"},{"targetField":"d","destinationType":"string","joinWith":"`+strings.Repeat("j", 11)+`"},{"targetField":"e","destinationType":"string","joinWith":",","extra":1}]}`),
			tf("convertFieldType", `{"conversions":[{"targetField":"","destinationType":"number"}]}`),
			tf("convertFieldType", `{"conversions":`+repeatJSON(`{"targetField":"a","destinationType":"number"}`, 51)+`}`)),
			lines: []string{"panels[0] table partial: Some transformations are not supported yet. | A transformation keeps at most 50 conversions. [transformations[0].options.fields transformations[0].options.conversions[1] transformations[0].options.conversions[2].dateFormat transformations[0].options.conversions[3].joinWith transformations[0].options.conversions[4].extra transformations[1].options.conversions[0] transformations[1] transformations[2].options.conversions[50]]"},
			at:    map[string]string{"/panels/0/transform/0": `{"conversions":[{"dateFormat":"YYYY-MM-DD","field":"a","to":"time"},{"field":"e","joinWith":",","to":"string"}],"type":"convertFieldType"}`}},
		{name: "string and time formats", raw: transformPanel(t,
			tf("formatString", `{"stringField":"a","outputFormat":"Substring","substringStart":-1,"substringEnd":0}`),
			tf("formatString", `{"stringField":"a","outputFormat":"Shout"}`),
			tf("formatString", `{"stringField":"`+long+`"}`),
			tf("formatTime", `{"timeField":"t","outputFormat":"YYYY","timezone":"Europe/Paris"}`),
			tf("formatTime", `{"timeField":"t","outputFormat":"YYYY","timezone":"utc"}`),
			tf("formatTime", `{"timeField":"t","outputFormat":"Qo"}`),
			tf("formatTime", `{"timeField":"`+long+`"}`),
			tf("renameByRegex", `{"regex":"`+long+`"}`),
			tf("renameByRegex", `{"regex":"a","renamePattern":"`+long+`"}`)),
			lines: []string{"panels[0] table partial: Some transformations are not supported yet. [transformations[0].options.substringStart transformations[1].options.outputFormat transformations[2] transformations[3].options.timezone transformations[5].options.outputFormat transformations[6] transformations[7] transformations[8].options.renamePattern]"},
			at:    map[string]string{"/panels/0/transform": `[{"field":"a","format":"substring","type":"formatString"},{"field":"t","format":"YYYY","type":"formatTime"},{"field":"t","format":"YYYY","type":"formatTime","utc":true}]`}},
		{name: "value filters", raw: transformPanel(t,
			tf("filterByValue", `{"type":"keep","match":"some","filters":[{"fieldName":"`+long+`"},{"fieldName":"a","config":{"id":"weird"}},{"fieldName":"a","config":{"id":"notSubstring","options":{"value":"x"}}},
				{"fieldName":"a","config":{"id":"greater","options":{"value":"x"}}},{"fieldName":"a","config":{"id":"equal","options":{"value":"x"}}},{"fieldName":"a","config":{"id":"range","options":{"from":"1","to":"z"}}},{"fieldName":"a","config":{"id":"isNull"}}]}`),
			tf("filterByValue", `{"filters":[{"fieldName":"a","config":{"id":"notSubstring","options":{"value":"a.b"}}}]}`),
			tf("filterByValue", `{"filters":`+repeatJSON(`{"fieldName":"a","config":{"id":"isNull"}}`, 21)+`}`),
			tf("filterByValue", `{"filters":[]}`)),
			lines: []string{"panels[0] table partial: Some transformations are not supported yet. | A filter for text a value lacks is supported only as the single filter of a transformation. | A transformation keeps at most 20 filters. [transformations[0].options.type transformations[0].options.match transformations[0].options.filters[0] transformations[0].options.filters[1].config.id transformations[0].options.filters[2].config.id transformations[0].options.filters[3].config.options transformations[0].options.filters[5].config.options transformations[2].options.filters[20] transformations[3]]"},
			at:    map[string]string{"/panels/0/transform/0": `{"filters":[{"field":"a","op":"eq","value":"x"},{"field":"a","op":"null"}],"type":"filterByValue"}`, "/panels/0/transform/1": `{"filters":[{"field":"a","op":"regex","value":"a\\.b"}],"keep":"exclude","type":"filterByValue"}`}},
		{name: "ref id filters", raw: transformPanel(t,
			tf("filterByRefId", `{"exclude":"/b/i"}`), tf("filterByRefId", `{"exclude":"/(/"}`), tf("filterByRefId", `{"include":"A|Z","exclude":"A"}`)),
			lines: []string{"panels[0] table partial: Some transformations are not supported yet. [transformations[1].options.exclude transformations[1] transformations[2].options.include transformations[2]]"},
			at:    map[string]string{"/panels/0/transform": `[{"include":["A"],"type":"filterByRefId"}]`}},
		{name: "extracted fields", raw: transformPanel(t,
			tf("extractFields", `{"source":"a","format":"xml"}`),
			tf("extractFields", `{"source":"`+long+`"}`),
			tf("extractFields", `{"source":"a","format":"delimiter","delimiter":"`+strings.Repeat(";", 11)+`","regExp":"`+long+`","jsonPaths":[{"path":"`+long+`"},{"path":"x","alias":"y","z":1}]}`),
			tf("extractFields", `{"source":"a","format":"json","jsonPaths":`+repeatJSON(`{"path":"x"}`, 51)+`}`)),
			lines: []string{"panels[0] table partial: Some transformations are not supported yet. | A transformation keeps at most 50 paths. [transformations[0].options.format transformations[1] transformations[2].options.jsonPaths[0] transformations[2].options.jsonPaths[1].z transformations[2].options.delimiter transformations[2].options.regExp transformations[3].options.jsonPaths[50]]"},
			at:    map[string]string{"/panels/0/transform/0": `{"field":"a","format":"delimiter","paths":[{"alias":"y","path":"x"}],"type":"extractFields"}`}},
	})
}

func TestATransformReadsOnlyAVariableTheDashboardKeeps(t *testing.T) {
	t.Parallel()
	raw := dashboardWith(t, `{"templating":{"list":[{"name":"fields","type":"custom","query":"a,b"},{"name":"n","type":"custom","query":"5"}]},
		"panels":[{"id":1,"type":"table","title":"P","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":{"type":"prometheus","uid":"p"},"targets":[{"refId":"A","expr":"up"}],"transformations":[
		{"id":"filterFieldsByName","options":{"byVariable":true,"include":{"variable":"$fields"}}},
		{"id":"filterFieldsByName","options":{"byVariable":true,"include":{"variable":"$nope"}}},
		{"id":"limit","options":{"limitField":"$n"}},
		{"id":"limit","options":{"limitField":"$nope"}}]}]}`)
	runImports(t, []importCase{{name: "declared and undeclared variables", raw: raw,
		lines: []string{"panels[0] table partial: Some transformations are not supported yet. [transformations[1].options.byVariable transformations[3].options.limitField]"},
		at:    map[string]string{"/panels/0/transform": `[{"type":"filterFieldsByName","variable":"fields"},{"count":"${n}","type":"limit"}]`}}})
}

func numbered(n int, format string) string {
	items := make([]string, n)
	for i := range items {
		items[i] = fmt.Sprintf(format, i)
	}
	return strings.Join(items, ",")
}

func TestReshapingAndGroupingTransformationsKeepWhatTheSpecHolds(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("n", 201)
	runImports(t, []importCase{
		{name: "reshaping", raw: transformPanel(t,
			`{"id":"joinByLabels","options":{"value":"v","join":[`+numbered(21, `"l%02d"`)+`]}}`,
			`{"id":"labelsToFields","options":{"mode":"weird"}}`,
			`{"id":"partitionByValues","options":{"fields":["a"],"naming":{"asLabels":false,"append":true}}}`,
			`{"id":"prepareTimeSeries","options":{"format":"weird"}}`,
			`{"id":"timeSeriesTable","options":{"A":{"timeField":"ts","stat":"nope"}}}`,
			`{"id":"rowsToFields","options":{"mappings":[{"fieldName":"`+long+`","handlerKey":"unit"},{"fieldName":"a","handlerKey":"nope"},`+numbered(21, `{"fieldName":"f%02d","handlerKey":"unit"}`)+`]}}`,
			`{"id":"configFromData","options":{"configRefId":"Z"}}`,
			`{"id":"configFromData","options":{"configRefId":"B","mappings":[{"fieldName":"a","handlerKey":"unit","reducerId":"nope"},{"fieldName":"b","handlerKey":"min","reducerId":"max"}],"applyTo":{"id":"weird"}}}`,
			`{"id":"concatenate","options":{"frameNameMode":"weird"}}`,
			`{"id":"concatenate","options":{"frameNameMode":"label","frameNameLabel":"lab"}}`,
			`{"id":"concatenate","options":{"frameNameMode":"label","frameNameLabel":"`+long+`"}}`),
			lines: []string{"panels[0] table partial: A transformation keeps at most 20 names. | Some transformations are not supported yet. | A transformation keeps at most 20 mappings. " +
				"[transformations[0].options.join transformations[1].options.mode transformations[3].options.format transformations[4].options.A.timeField transformations[4].options.A.stat transformations[5].options.mappings[0] transformations[5].options.mappings[1].handlerKey transformations[5].options.mappings[22] transformations[6].options.configRefId transformations[7].options.mappings[0].reducerId transformations[7].options.applyTo transformations[8].options.frameNameMode transformations[10].options.frameNameLabel]"},
			at: map[string]string{
				"/panels/0/transform/0/on/19": `"l19"`, "/panels/0/transform/0/on/20": "<missing>",
				"/panels/0/transform/2":             `{"fields":["a"],"naming":"append","type":"partitionByValues"}`,
				"/panels/0/transform/4/mappings/19": `{"field":"f19","to":"unit"}`, "/panels/0/transform/4/mappings/20": "<missing>",
				"/panels/0/transform/5": `{"configQuery":"B","mappings":[{"field":"a","to":"unit"},{"field":"b","reducer":"max","to":"min"}],"type":"configFromData"}`,
				"/panels/0/transform/6": `{"type":"concatenate"}`, "/panels/0/transform/7": `{"nameLabel":"lab","nameMode":"label","type":"concatenate"}`, "/panels/0/transform/8": `{"nameMode":"label","type":"concatenate"}`,
			}},
		{name: "grouping", raw: transformPanel(t,
			`{"id":"groupBy","options":{"fields":{"`+long+`":{"operation":"groupby"},`+numbered(21, `"g%02d":{"operation":"groupby"}`)+`,`+numbered(21, `"a%02d":{"operation":"aggregate","aggregations":["sum"]}`)+`}}}`,
			`{"id":"groupToNestedTable","options":{"showSubframeHeaders":false}}`,
			`{"id":"groupingToMatrix","options":{"columnField":5,"emptyValue":"weird"}}`,
			`{"id":"histogram","options":{"bucketCount":0,"bucketSize":-1,"bucketOffset":"x"}}`,
			`{"id":"regression","options":{"modelType":"weird"}}`,
			`{"id":"transpose","options":{"firstFieldName":"Field","restFieldsName":"Value"}}`,
			`{"id":"heatmap","options":{"xBuckets":5,"yBuckets":{"mode":"weird","scale":{"type":"weird"}}}}`),
			lines: []string{"panels[0] table partial: A transformation aggregates at most 20 fields. | A transformation groups by at most 20 fields. | Some transformations are not supported yet. " +
				"[transformations[0].options.fields.a20 transformations[0].options.fields.g20 transformations[0].options.fields." + long + " transformations[1].options.showSubframeHeaders transformations[2].options.columnField transformations[2].options.emptyValue transformations[3].options.bucketCount transformations[3].options.bucketSize transformations[3].options.bucketOffset transformations[4].options.modelType transformations[6].options.xBuckets transformations[6].options.yBuckets.mode transformations[6].options.yBuckets.scale.type]"},
			at: map[string]string{
				"/panels/0/transform/0/by/19": `"g19"`, "/panels/0/transform/0/by/20": "<missing>", "/panels/0/transform/0/aggregate/20": "<missing>",
				"/panels/0/transform/1": `{"type":"groupingToMatrix"}`, "/panels/0/transform/2": `{"type":"histogram"}`, "/panels/0/transform/3": `{"type":"transpose"}`, "/panels/0/transform/4": `{"type":"heatmap"}`,
			}},
	})
}

func TestSpatialTransformationsKeepOnlyTheBuiltInGazetteers(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("n", 201)
	runImports(t, []importCase{{name: "spatial and lookup", raw: transformPanel(t,
		`{"id":"spatial","options":{"action":"weird"}}`,
		`{"id":"spatial","options":{"action":"prepare","source":{"mode":"lookup","lookup":"`+long+`","gazetteer":"public/gazetteer/airports.geojson"}}}`,
		`{"id":"spatial","options":{"action":"prepare","source":{"mode":"weird"}}}`,
		`{"id":"spatial","options":{"action":"calculate","calculate":{"calc":"area","field":"`+long+`"}}}`,
		`{"id":"spatial","options":{"action":"modify","modify":{"op":"lineBuilder","target":{"mode":"lookup","lookup":"l","gazetteer":"other.json"}}}}`,
		`{"id":"fieldLookup","options":{"lookupField":"`+long+`","gazetteer":"x.json"}}`),
		lines: []string{"panels[0] table partial: Some transformations are not supported yet. | Airport lookup is not available. | Only the built-in countries and US states gazetteers are supported. " +
			"[transformations[0].options.action transformations[1].options.source.lookup transformations[1].options.source.gazetteer transformations[2].options.source.mode transformations[3].options.calculate.field transformations[4].options.modify.target.gazetteer transformations[5].options.lookupField transformations[5].options.gazetteer]"},
		at: map[string]string{"/panels/0/transform": `[{"type":"spatial"},{"action":"calculate","calc":"area","type":"spatial"}]`}}})
}

func TestFieldMatchersCalculationsAndSortsKeepWhatTheSpecHolds(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("n", 201)
	runImports(t, []importCase{{name: "matchers, operands, row fields, cumulative fields and sort keys", raw: transformPanel(t,
		`{"id":"filterFields","options":{"include":{"id":"byNames","options":["a","a","`+long+`"]},"exclude":5}}`,
		`{"id":"calculateField","options":{"mode":"binary","binary":{"left":{"matcher":{"id":"byType","options":"number"}},"operator":"+","right":2}}}`,
		`{"id":"calculateField","options":{"mode":"binary","binary":{"left":"a","operator":"*","right":2}}}`,
		`{"id":"calculateField","options":{"mode":"reduceRow","reduce":{"reducer":"sum","include":[`+numbered(51, `"f%d"`)+`]}}}`,
		`{"id":"calculateField","options":{"mode":"cumulativeFunctions","cumulative":{"field":"`+long+`"}}}`,
		`{"id":"sortBy","options":{"sort":[`+numbered(12, `{"field":"s%d"}`)+`]}}`,
		`{"id":"sortBy","options":{"sort":[{"field":"`+long+`"}]}}`,
		`{"id":"calculateField","options":{"mode":"reduceRow","reduce":{"reducer":"p95"}}}`,
		`{"id":"calculateField","options":{"mode":"reduceRow","reduce":{"reducer":"p9x"}}}`),
		lines: []string{"panels[0] table partial: Some transformations are not supported yet. | A row calculation reduces at most 50 fields. " +
			"[transformations[0].options.exclude transformations[1].options.binary transformations[3].options.reduce.include transformations[4].options.cumulative.field transformations[5].options.sort[11] transformations[6].options.sort[0] transformations[8].options.reduce]"},
		at: map[string]string{
			"/panels/0/transform/4":            `{"alias":"95th %","reduceRow":"p95","type":"calculateField"}`,
			"/panels/0/transform/5":            "<missing>",
			"/panels/0/transform/0":            `{"include":["a"],"type":"filterFieldsByName"}`,
			"/panels/0/transform/1":            `{"alias":"a * 2","expr":"a * 2","type":"calculateField"}`,
			"/panels/0/transform/2/include/49": `"f49"`,
			"/panels/0/transform/2/include/50": "<missing>",
			"/panels/0/transform/3/then/9":     `{"field":"s10"}`,
			"/panels/0/transform/3/then/10":    "<missing>",
		}}})
}

func TestValueFiltersFlipAnExcludingNegationAndKeepOpenRanges(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{{name: "a lone not-substring filter that excludes and a range without a start", raw: transformPanel(t,
		`{"id":"filterByValue","options":{"type":"exclude","match":"any","filters":[{"fieldName":"a","config":{"id":"notSubstring","options":{"value":"x"}}}]}}`,
		`{"id":"filterByValue","options":{"type":"include","match":"any","filters":[{"fieldName":"a","config":{"id":"range","options":{"from":"","to":5}}}]}}`),
		lines: []string{"panels[0] table imported"},
		at:    map[string]string{"/panels/0/transform": `[{"filters":[{"field":"a","op":"regex","value":"x"}],"type":"filterByValue"},{"filters":[{"field":"a","op":"range","to":5}],"type":"filterByValue"}]`}}})
}
