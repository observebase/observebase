package grafana

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

func fieldPanel(t *testing.T, typ, defaults, overrides string) []byte {
	t.Helper()
	if overrides == "" {
		overrides = "[]"
	}
	return panelWith(t, fmt.Sprintf(`{"type":%q,"fieldConfig":{"defaults":%s,"overrides":%s}}`, typ, defaults, overrides))
}

func override(props string) string {
	return `[{"matcher":{"id":"byName","options":"x"},"properties":` + props + `}]`
}

func TestPropGatesDecideWhichPanelsDrawAProperty(t *testing.T) {
	t.Parallel()
	const skipped, notDrawn, converted = "skipped", "not drawn", "converted"
	cases := []struct {
		id   string
		typ  spec.PanelType
		want string
	}{
		{"fieldMinMax", spec.Gauge, converted},
		{"fieldMinMax", spec.Stat, skipped},
		{"actions", spec.Text, skipped},
		{"actions", spec.Table, converted},
		{"filterable", spec.Stat, notDrawn},
		{"custom.width", spec.Stat, skipped},
		{"custom.transform", spec.Timeseries, converted},
		{"custom.transform", spec.Stat, skipped},
		{"custom.pointShape", spec.Timeseries, skipped},
		{"custom.pointShape", spec.XYChart, converted},
		{"custom.lineWidth", spec.XYChart, converted},
		{"custom.lineWidth", spec.BarChart, converted},
		{"custom.stacking", spec.Histogram, converted},
		{"custom.hideFrom", spec.StateTimeline, converted},
		{"color", spec.Heatmap, notDrawn},
		{"custom.thresholdsStyle", spec.Stat, skipped},
		{"custom.neutral", spec.Gauge, converted},
		{"custom.neutral", spec.Stat, skipped},
		{"custom.axisLabel", spec.StateTimeline, notDrawn},
		{"custom.axisLabel", spec.Stat, skipped},
		{"unit", spec.Stat, converted},
		{"not.a.prop", spec.Stat, skipped},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s on %s", c.id, c.typ), func(t *testing.T) {
			t.Parallel()
			handler, ok := (&panelBuild{typ: c.typ}).propHandler(c.id)
			got := skipped
			switch {
			case ok && reflect.ValueOf(handler).Pointer() == reflect.ValueOf(propNotDrawn).Pointer():
				got = notDrawn
			case ok:
				got = converted
			}
			if got != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestFieldPropertiesAreConvertedOrReported(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("n", 201)
	steps := `{"mode":"absolute","steps":[{"color":"transparent","value":null},{"color":"red","value":1},{"color":"blue","value":1},{"color":"nope!","value":2},` +
		strings.TrimPrefix(repeatSteps(3, 12), "[")
	runImports(t, []importCase{
		{name: "units, decimals and min above max", raw: fieldPanel(t, "stat", `{"unit":"suffix:","decimals":12.5,"min":5,"max":"1"}`, ""),
			lines: []string{"panels[0] stat partial: Unit suffix: is not supported yet. | Decimals are kept as a whole number between 0 and 10. | The minimum is not below the maximum, so neither is kept. [fieldConfig.defaults.unit fieldConfig.defaults.decimals fieldConfig.defaults.max]"},
			at:    map[string]string{"/panels/0/decimals": "10", "/panels/0/min": "<missing>"}},
		{name: "display names and no-value text", raw: fieldPanel(t, "stat", `{"displayName":"${__cell_0} `+long+`","displayNameFromDS":"x","noValue":0}`, ""),
			lines: []string{"panels[0] stat partial: The display name token ${__cell_0} is not supported yet. | The display name was cut to 200 characters. [fieldConfig.defaults.displayName]"},
			at:    map[string]string{"/panels/0/noValue": `"0"`}},
		{name: "long no-value text", raw: fieldPanel(t, "stat", `{"noValue":"`+long+`"}`, ""),
			lines: []string{"panels[0] stat partial: The no-value text was cut to 100 characters. [fieldConfig.defaults.noValue]"}},
		{name: "thresholds that repeat, have bad colors or are too many", raw: fieldPanel(t, "stat", `{"thresholds":`+steps+`}}`, ""),
			lines: []string{"panels[0] stat partial: Thresholds that repeat a value are not kept. | The threshold color \"nope!\" is not supported yet. | A panel holds at most 10 thresholds. [fieldConfig.defaults.thresholds.steps[2] fieldConfig.defaults.thresholds.steps[3] fieldConfig.defaults.thresholds.steps[13] fieldConfig.defaults.thresholds.steps[14] fieldConfig.defaults.thresholds.steps[15]]"}},
		{name: "unknown and undrawn color modes", raw: fieldPanel(t, "stat", `{"color":{"mode":"weird"}}`, override(`[{"id":"color","value":{"mode":"palette-classic-by-name"}},{"id":"color","value":{"mode":"fixed","fixedColor":"???"}}]`)),
			lines: []string{"panels[0] stat partial: The color mode weird is not supported yet. | The color mode palette-classic-by-name is not drawn on stat panels. | This fixed color is not supported yet. [fieldConfig.defaults.color fieldConfig.overrides[0].properties[0] fieldConfig.overrides[0].properties[1]]"}},
		{name: "series color modes on time series", raw: fieldPanel(t, "timeseries", `{"color":{"mode":"continuous-GrYlRd","seriesBy":"min"}}`, override(`[{"id":"color","value":{"mode":"thresholds","seriesBy":"last"}},{"id":"color","value":{"mode":"palette-classic"}},{"id":"color","value":{"mode":"shades","fixedColor":"red"}}]`)),
			at: map[string]string{"/panels/0/colorMode": `"scheme"`, "/panels/0/colorBy": `"min"`, "/panels/0/overrides/0": `{"color":"#F2495C","colorBy":"last","colorMode":"shades","match":{"series":"x"}}`}},
		{name: "a histogram colored by one threshold uses its color", raw: fieldPanel(t, "histogram", `{"color":{"mode":"thresholds"},"thresholds":{"steps":[{"color":"green","value":null}]}}`, ""),
			at: map[string]string{"/panels/0/color": `"#73BF69"`}},
		{name: "unsupported series styles", raw: fieldPanel(t, "timeseries", `{"custom":{"drawStyle":"area","lineStyle":{"fill":"zigzag"},"lineColor":"nope!","lineInterpolation":"curvy","showPoints":"sometimes","transform":"flip","fillBelowTo":"`+long+`","thresholdsStyle":{"mode":"glow"},"axisLabel":"`+long+`","axisWidth":500,"axisPlacement":"top","scaleDistribution":{"type":"log","log":3}}}`, ""),
			lines: []string{"panels[0] timeseries partial: The draw style area is not supported yet. | The line style zigzag is not supported yet. | The line interpolation curvy is not supported yet. | The point display sometimes is not supported yet. | This line color is not supported yet. | Value axes at the top or bottom and ordinal value scales are not part of Observebase. | The axis label was cut to 100 characters. | Only log base 2 and 10 are supported. | The axis width was cut to 400 pixels. | The value transform flip is not supported yet. | The series to fill down to has a name longer than 200 characters. | The threshold style glow is not supported yet. [fieldConfig.defaults.custom.drawStyle fieldConfig.defaults.custom.lineStyle.fill fieldConfig.defaults.custom.lineInterpolation fieldConfig.defaults.custom.showPoints fieldConfig.defaults.custom.lineColor fieldConfig.defaults.custom.axisPlacement fieldConfig.defaults.custom.axisLabel fieldConfig.defaults.custom.scaleDistribution.log fieldConfig.defaults.custom.axisWidth fieldConfig.defaults.custom.transform fieldConfig.defaults.custom.fillBelowTo fieldConfig.defaults.custom.thresholdsStyle.mode]"}},
		{name: "bad dash patterns, symlog thresholds and auto point sizes", raw: fieldPanel(t, "timeseries", `{"custom":{"lineStyle":{"fill":"dash","dash":[0,5]},"showPoints":"auto","pointSize":4,"scaleDistribution":{"type":"symlog","linearThreshold":0},"stacking":{"mode":"normal","group":"`+long+`"}}}`, ""),
			lines: []string{"panels[0] timeseries partial: A dash pattern is drawn as one dash length and one gap length, each from 1 to 100 pixels. | A point size of 4 on automatic points is not kept, because the Spec cannot tell it from no size. | The stacking group name is kept up to 50 characters. | The linear threshold must be above zero. [fieldConfig.defaults.custom.lineStyle.dash fieldConfig.defaults.custom.pointSize fieldConfig.defaults.custom.stacking.group fieldConfig.defaults.custom.scaleDistribution.linearThreshold]"}},
		{name: "overrides write defaults explicitly", raw: fieldPanel(t, "timeseries", `{"custom":{"lineStyle":{"fill":"dash","dash":[4,4]},"insertNulls":1000,"drawStyle":"bars","barAlignment":0.5}}`, override(`[
			{"id":"custom.lineInterpolation","value":"linear"},{"id":"custom.showPoints","value":"auto"},
			{"id":"custom.spanNulls","value":0},{"id":"custom.scaleDistribution","value":{"type":"linear"}},{"id":"custom.lineStyle","value":{"fill":"dash","dash":[10,10]}},
			{"id":"custom.insertNulls","value":false},{"id":"custom.barAlignment","value":0},{"id":"custom.stacking","value":{"mode":"none","group":"B"}}]`)),
			lines: []string{"panels[0] timeseries partial: Bars align before, on or after their sample. | An override cannot turn off the nulls a panel inserts. [fieldConfig.defaults.custom.barAlignment fieldConfig.overrides[0].properties[5]]"},
			at:    map[string]string{"/panels/0/overrides/0": `{"barAlignment":"center","lineDash":[10,10],"lineInterpolation":"linear","lineStyle":"dashed","match":{"series":"x"},"points":"auto","scale":"linear","spanNulls":false,"stack":"none"}`}},
		{name: "xy point shapes", raw: fieldPanel(t, "xychart", `{"custom":{"pointShape":"star"}}`, override(`[{"id":"custom.pointShape","value":"circle"}]`)),
			lines: []string{"panels[0] xychart partial: The point shape star is not supported yet. [fieldConfig.defaults.custom.pointShape]"}},
		{name: "an override log base of ten is explicit", raw: fieldPanel(t, "timeseries", `{}`, override(`[{"id":"custom.scaleDistribution","value":{"type":"log","log":10}}]`)),
			at: map[string]string{"/panels/0/overrides/0": `{"logBase":10,"match":{"series":"x"},"scale":"log"}`}},
		{name: "a transparent fill on bars is drawn opaque", raw: fieldPanel(t, "barchart", `{"custom":{"fillOpacity":0}}`, ""),
			lines: []string{"panels[0] barchart partial: A fully transparent fill is drawn opaque. [fieldConfig.defaults.custom.fillOpacity]"}},
		{name: "histogram stacking in an override", raw: fieldPanel(t, "histogram", `{}`, override(`[{"id":"custom.stacking","value":{"mode":"normal"}}]`)),
			lines: []string{"panels[0] histogram partial: Stacking applies to the whole histogram, not to one series. [fieldConfig.overrides[0].properties[0]]"}},
		{name: "hiding from the legend on a stat", raw: fieldPanel(t, "stat", `{"custom":{"hideFrom":{"legend":true,"tooltip":true,"viz":false}}}`, ""),
			lines: []string{"panels[0] stat partial: Hiding series from the legend works on time series, trend, bar chart, histogram, pie chart and XY chart panels only. | Hiding series from the tooltip works on time series, trend, bar chart, histogram, pie chart, XY chart, state timeline and status history panels only. [fieldConfig.defaults.custom.hideFrom.legend fieldConfig.defaults.custom.hideFrom.tooltip]"}},
		{name: "links on a text panel and one-click links", raw: panelWith(t, `{"type":"text","options":{"content":"x"},"links":[{"title":"a","url":"https://a"}]}`),
			lines: []string{"panels[0] text partial: Links on text panels are not supported yet. [links]"}},
		{name: "values of the wrong kind are reported or left out", raw: fieldPanel(t, "timeseries", `{"unit":5,"decimals":"x","noValue":"","thresholds":{"steps":[1,{"color":"green","value":null},{"color":"red","value":null}]},
			"custom":{"lineStyle":"dash","pointSize":"x","stacking":"normal","fillBelowTo":5,"thresholdsStyle":"line","scaleDistribution":"log","axisWidth":0,"hideFrom":true,"hidden":"FALSE","barMaxWidth":"x","pointSymbol":"star","showValues":"yes"}}`,
			override(`[{"id":"custom.hidden","value":"false"},{"id":"custom.hidden","value":"maybe"},{"id":"color","value":{"mode":"fixed","fixedColor":"red"}},{"id":"custom.lineStyle","value":{"fill":"dash","dash":[1]}},{"id":"custom.pointSymbol","value":"img/icons/marker/square.svg"},{"id":"custom.showValues","value":true}]`)),
			lines: []string{"panels[0] timeseries partial: The point symbol star is not supported yet. | Some overrides use matchers or properties that are not supported yet. | A dash pattern is drawn as one dash length and one gap length, each from 1 to 100 pixels. | Some Grafana options of this panel are not supported yet. | Logarithmic axes are not supported yet. " +
				"[fieldConfig.defaults.custom.pointSymbol fieldConfig.overrides[0].properties[0] fieldConfig.overrides[0].properties[1] fieldConfig.overrides[0].properties[3] fieldConfig.defaults.custom.hidden fieldConfig.defaults.custom.hideFrom fieldConfig.defaults.custom.lineStyle fieldConfig.defaults.custom.scaleDistribution fieldConfig.defaults.custom.stacking fieldConfig.defaults.custom.thresholdsStyle]"},
			at: map[string]string{"/panels/0/overrides": `[{"color":"#F2495C","lineStyle":"dashed","match":{"series":"x"},"pointShape":"square","showValues":true}]`, "/panels/0/unit": "<missing>", "/panels/0/noValue": "<missing>"}},
		{name: "xy widths that are not numbers are left out", raw: fieldPanel(t, "xychart", `{"custom":{"lineWidth":"x","pointStrokeWidth":"x"}}`, ""),
			lines: []string{"panels[0] xychart imported"}},
		{name: "a min and max flag that is not a boolean is left out", raw: fieldPanel(t, "gauge", `{"fieldMinMax":"yes"}`, ""),
			lines: []string{"panels[0] gauge imported"}},
		{name: "thresholds without values sort first and the repeat is dropped", raw: fieldPanel(t, "stat", `{"thresholds":{"steps":[1,{"color":"blue","value":3},{"color":"green","value":null},{"color":"red","value":null}]}}`, ""),
			lines: []string{"panels[0] stat partial: Thresholds that repeat a value are not kept. [fieldConfig.defaults.thresholds.steps[3]]"},
			at:    map[string]string{"/panels/0/thresholds": `[{"color":"ok"},{"color":"info","value":3}]`}},
		{name: "an override's fixed color resets a panel color", raw: fieldPanel(t, "timeseries", `{"color":{"mode":"fixed","fixedColor":"red"}}`, override(`[{"id":"color","value":{"mode":"fixed","fixedColor":"blue"}},{"id":"custom.hideFrom.viz","value":"false"},{"id":"custom.hideFrom.viz","value":"maybe"}]`)),
			lines: []string{"panels[0] timeseries imported"},
			at:    map[string]string{"/panels/0/overrides": `[{"color":"#5794F2","colorMode":"fixed","hidden":false,"match":{"series":"x"}}]`}},
		{name: "a histogram colored by an override's one threshold", raw: fieldPanel(t, "histogram", `{"custom":{"stacking":"normal"}}`, override(`[1,{"id":"thresholds","value":{"steps":[{"color":"red","value":null}]}},{"id":"color","value":{"mode":"thresholds"}}]`)),
			lines: []string{"panels[0] histogram partial: Some overrides use matchers or properties that are not supported yet. | Some Grafana options of this panel are not supported yet. [fieldConfig.overrides[0].properties[0] fieldConfig.defaults.custom.stacking]"},
			at:    map[string]string{"/panels/0/overrides": `[{"color":"#F2495C","match":{"series":"x"}}]`}},
		{name: "a histogram stacking mode Grafana does not have is reported", raw: fieldPanel(t, "histogram", `{"custom":{"stacking":{"mode":"weird"}}}`, ""),
			lines: []string{"panels[0] histogram partial: This stacking mode is not supported yet. [fieldConfig.defaults.custom.stacking.mode]"}},
		{name: "a time series stacking mode Grafana does not have is reported", raw: fieldPanel(t, "timeseries", `{"custom":{"stacking":{"mode":5}}}`, ""),
			lines: []string{"panels[0] timeseries partial: This stacking mode is not supported yet. [fieldConfig.defaults.custom.stacking.mode]"}},
		{name: "one-click links on a time series", raw: fieldPanel(t, "timeseries", `{"links":[{"title":"a","url":"https://a","oneClick":true}]}`, ""),
			lines: []string{"panels[0] timeseries partial: One click links are drawn on stat, gauge, bar gauge and table panels only. [fieldConfig.defaults.links[0].oneClick]"}},
	})
}

func repeatSteps(from, n int) string {
	steps := make([]string, n)
	for i := range steps {
		steps[i] = fmt.Sprintf(`{"color":"green","value":%d}`, from+i)
	}
	return "[" + strings.Join(steps, ",") + "]"
}

func TestLinksAndValueMappingsKeepWhatTheSpecCanHold(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("n", 201)
	keys := make([]string, 51)
	for i := range keys {
		keys[i] = fmt.Sprintf(`"k%02d":{"text":"t"}`, i)
	}
	links := make([]string, 21)
	for i := range links {
		links[i] = fmt.Sprintf(`{"title":"l%d","url":"https://a/%d"}`, i, i)
	}
	runImports(t, []importCase{
		{name: "mappings of every kind", raw: fieldPanel(t, "stat", `{"mappings":[1,{"type":"weird"},{"type":2,"from":"1","to":"5","text":"low"},{"type":3},
			{"type":"value","options":{"a":{"text":"A","color":"nope!"},"`+long+`":{"text":"x"},"b":{}}},
			{"type":1,"value":5,"text":"five"},{"type":1,"value":"","text":"x"},{"type":1,"value":"v"},
			{"type":"range","options":{"from":"x","to":5}},{"type":"range","options":{"from":1,"to":5}},
			{"type":"regex","options":{"pattern":""}},{"type":"regex","options":{"pattern":"a.*"}},
			{"type":"special","options":{"match":"weird"}},{"type":"special","options":{"match":"null"}}]}`, ""),
			lines: []string{"panels[0] stat partial: This value mapping is not supported yet. | Mapped values must be between 1 and 200 characters. | A value mapping without text or color is not kept. | This range mapping is not supported yet. | A range mapping without text or color is not kept. | This regular expression mapping is not supported yet. | A mapping without text or color is not kept. | This special value mapping is not supported yet. " +
				"[fieldConfig.defaults.mappings[1] fieldConfig.defaults.mappings[3] fieldConfig.defaults.mappings[4] fieldConfig.defaults.mappings[6] fieldConfig.defaults.mappings[7] fieldConfig.defaults.mappings[8] fieldConfig.defaults.mappings[9] fieldConfig.defaults.mappings[10] fieldConfig.defaults.mappings[11] fieldConfig.defaults.mappings[12] fieldConfig.defaults.mappings[13]]"},
			at: map[string]string{"/panels/0/mappings": `[{"range":[1,5],"text":"low"},{"text":"A","value":"a"},{"text":"five","value":"5"}]`}},
		{name: "past fifty mappings the rest are not kept", raw: fieldPanel(t, "stat", `{"mappings":[{"type":"value","options":{`+strings.Join(keys, ",")+`}}]}`, ""),
			lines: []string{"panels[0] stat partial: A panel holds at most 50 value mappings. [fieldConfig.defaults.mappings[0]]"}},
		{name: "links that are not kept", raw: panelWith(t, `{"links":[1,{"url":"java\tscript:alert(1)"},{"type":"dashboard"},{"type":"dashboard","dashboard":"`+long+`"},{"type":"absolute","url":"https://a"},{"url":"https://a/`+strings.Repeat("x", 2001)+`"},{"url":"https://a"},{"url":"https://a"}]}`),
			lines: []string{"panels[0] stat partial: This link is not supported yet. | A link whose address does not start with http, https or mailto is not kept. | A link to a dashboard without its title is not kept. | A link to a dashboard whose title is longer than 200 characters is not kept. | Only plain links and links to a dashboard are supported; other link types are not kept. | A link address longer than 2000 characters is not kept. [links[0] links[1] links[2] links[3] links[4] links[5]]"},
			at:    map[string]string{"/panels/0/links": `[{"title":"https://a","url":"https://a"}]`}},
		{name: "past twenty links the rest are not kept", raw: panelWith(t, `{"links":[`+strings.Join(links, ",")+`]}`),
			lines: []string{"panels[0] stat partial: A panel holds at most 20 links. [links[20]]"}},
	})
}

func TestTableColumnsAndOptionsAreConvertedOrReported(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("n", 201)
	runImports(t, []importCase{
		{name: "column properties", raw: fieldPanel(t, "table", `{"custom":{"width":0,"minWidth":5,"align":"justify","tooltip":"x"},"description":"`+strings.Repeat("d", 2001)+`"}`,
			override(`[{"id":"custom.width","value":3000},{"id":"custom.align","value":"auto"},{"id":"description","value":" "},{"id":"custom.tooltip","value":{"field":"f","placement":"middle"}},{"id":"custom.tooltip","value":{"placement":"top"}}]`)),
			lines: []string{"panels[0] table partial: The field description was cut to 2000 characters. | The minimum column width was kept between 20 and 2000 pixels. | The column alignment justify is not supported yet. | The column width was kept between 20 and 2000 pixels. | The tooltip placement middle is not supported yet. | Some Grafana options of this panel are not supported yet. " +
				"[fieldConfig.defaults.description fieldConfig.defaults.custom.minWidth fieldConfig.defaults.custom.align fieldConfig.overrides[0].properties[0] fieldConfig.overrides[0].properties[3] fieldConfig.defaults.custom.tooltip]"},
			at: map[string]string{"/panels/0/overrides": `[{"align":"auto","match":{"field":"x"},"width":2000}]`, "/panels/0/fieldDescription": `"` + strings.Repeat("d", 2000) + `"`}},
		{name: "options that cannot be kept", raw: panelWith(t, `{"type":"table","options":{"cellHeight":"xl","frozenColumns":{"left":-1},"sortBy":[{"displayName":"`+long+`"}],"footer":{"show":true,"reducer":["max"],"fields":["a","a","`+long+`",""]}},"fieldConfig":{"defaults":{"custom":{"footer":{"reducers":["sum"]}}},"overrides":[]}}`),
			lines: []string{"panels[0] table partial: The row height xl is not supported yet. | The number of frozen columns must be a whole number. | The sort column is missing or its name is too long to be kept. | The footer set in the field defaults was kept instead of this older setting. | Some footer columns are too many or too long to be kept. [options.cellHeight options.frozenColumns.left options.sortBy options.footer.reducer options.footer.fields]"},
			at:    map[string]string{"/panels/0/display": `{"footer":["sum"],"footerFields":["a"]}`}},
		{name: "options that are cut", raw: panelWith(t, `{"type":"table","options":{"frozenColumns":{"left":20},"sortBy":[{"displayName":"a","desc":true},{"displayName":"b"}]}}`),
			lines: []string{"panels[0] table partial: At most 10 columns can be frozen. | Only the first sort column is kept. [options.frozenColumns.left options.sortBy]"},
			at:    map[string]string{"/panels/0/display": `{"frozenColumns":10,"sortBy":"a","sortDesc":true}`}},
		{name: "cell options that are not an object", raw: fieldPanel(t, "table", `{"custom":{"cellOptions":5}}`, ""),
			lines: []string{"panels[0] table partial: Some Grafana options of this panel are not supported yet. [fieldConfig.defaults.custom.cellOptions]"},
			at:    map[string]string{"/panels/0/cell": "<missing>"}},
		{name: "wrapping set inside the cell options", raw: fieldPanel(t, "table", `{"custom":{"cellOptions":{"type":"auto","wrapText":true}}}`, ""),
			lines: []string{"panels[0] table imported"},
			at:    map[string]string{"/panels/0/cell": `{"type":"auto","wrap":true}`}},
		{name: "wrapping set beside the cell options", raw: fieldPanel(t, "table", `{"custom":{"wrapText":true,"cellOptions":{"type":"color-text"}}}`,
			override(`[{"id":"custom.wrapText","value":true},{"id":"custom.cellOptions","value":{"type":"color-background"}}]`)),
			lines: []string{"panels[0] table imported"},
			at:    map[string]string{"/panels/0/cell": `{"type":"text","wrap":true}`, "/panels/0/overrides": `[{"cell":{"type":"background","wrap":true},"match":{"field":"x"}}]`}},
		{name: "a long image alt and options of another cell type", raw: fieldPanel(t, "table", `{"custom":{"cellOptions":{"type":"image","alt":"`+long+`","applyToRow":true}}}`, ""),
			lines: []string{"panels[0] table partial: The image alt was cut to 200 characters. [fieldConfig.defaults.custom.cellOptions]"},
			at:    map[string]string{"/panels/0/cell": `{"imageAlt":"` + long[:200] + `","type":"image"}`}},
		{name: "a legacy display mode beside a cell type", raw: fieldPanel(t, "table", `{"custom":{"cellOptions":{"type":"color-background"},"displayMode":"gradient-gauge"}}`, ""),
			lines: []string{"panels[0] table imported"},
			at:    map[string]string{"/panels/0/cell": `{"type":"background"}`}},
		{name: "an unknown legacy display mode", raw: fieldPanel(t, "table", `{"custom":{"displayMode":"weird"}}`, ""),
			lines: []string{"panels[0] table partial: The cell type weird is not supported yet. [fieldConfig.defaults.custom.displayMode]"}},
	})
}

func TestColorsWithAlphaDropItAndOutOfRangeChannelsAreReported(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{
		{name: "an eight-digit hex color and an rgb channel past 255", raw: fieldPanel(t, "timeseries", `{"color":{"mode":"fixed","fixedColor":"#11223344"}}`, override(`[{"id":"color","value":{"mode":"fixed","fixedColor":"rgb(300,0,0)"}}]`)),
			lines: []string{"panels[0] timeseries partial: This fixed color is not supported yet. [fieldConfig.overrides[0].properties[0]]"},
			at:    map[string]string{"/panels/0/color": `"#112233"`, "/panels/0/overrides": "<missing>"}},
		{name: "a mapping icon nested in a list", raw: fieldPanel(t, "stat", `{"mappings":[{"type":"weird","options":[{"icon":"star"}]}]}`, ""),
			lines: []string{"panels[0] stat imported: Value mapping icons are not part of Observebase. [fieldConfig.defaults.mappings[0]]"}},
	})
}
