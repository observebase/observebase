package grafana

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/observebase/observebase/pkg/spec"
)

const (
	genericPartialReason = "Some Grafana options of this panel are not supported yet."
	legendTableReason    = "Legend tables are not supported; the legend is a plain list."
)

var grafanaDefaults = map[string]any{
	"fieldConfig.defaults.custom.lineWidth":              1,
	"fieldConfig.defaults.custom.fillOpacity":            0,
	"fieldConfig.defaults.custom.gradientMode":           "none",
	"fieldConfig.defaults.custom.showPoints":             "auto",
	"fieldConfig.defaults.custom.pointSize":              5,
	"fieldConfig.defaults.custom.spanNulls":              false,
	"fieldConfig.defaults.custom.insertNulls":            false,
	"fieldConfig.defaults.custom.lineInterpolation":      "linear",
	"fieldConfig.defaults.custom.barAlignment":           0,
	"fieldConfig.defaults.custom.axisPlacement":          "auto",
	"fieldConfig.defaults.custom.axisLabel":              "",
	"fieldConfig.defaults.custom.axisCenteredZero":       false,
	"fieldConfig.defaults.custom.axisColorMode":          "text",
	"fieldConfig.defaults.custom.axisBorderShow":         false,
	"fieldConfig.defaults.custom.scaleDistribution.type": "linear",
	"fieldConfig.defaults.custom.hideFrom.legend":        false,
	"fieldConfig.defaults.custom.hideFrom.tooltip":       false,
	"fieldConfig.defaults.custom.hideFrom.viz":           false,
	"fieldConfig.defaults.custom.stacking.mode":          "none",
	"fieldConfig.defaults.custom.stacking.group":         "A",
	"fieldConfig.defaults.custom.thresholdsStyle.mode":   "off",
	"fieldConfig.defaults.custom.drawStyle":              "line",
	"fieldConfig.defaults.custom.lineStyle.fill":         "solid",
	"fieldConfig.defaults.custom.align":                  "auto",
	"fieldConfig.defaults.custom.cellOptions.type":       "auto",
	"fieldConfig.defaults.custom.inspect":                false,
	"fieldConfig.defaults.custom.filterable":             false,
	"fieldConfig.defaults.fieldMinMax":                   false,
	"options.tooltip.mode":                               "single",
	"options.tooltip.sort":                               "none",
	"options.tooltip.hideZeros":                          false,
	"options.legend.showLegend":                          true,
	"options.legend.displayMode":                         "list",
	"options.legend.placement":                           "bottom",
	"options.legend.calcs":                               []any{},
	"options.reduceOptions.values":                       false,
	"options.reduceOptions.fields":                       "",
	"options.reduceOptions.calcs":                        []any{"lastNotNull"},
	"options.text":                                       map[string]any{},
	"options.justifyMode":                                "auto",
	"options.wideLayout":                                 true,
	"options.showPercentChange":                          false,
	"options.percentChangeColorMode":                     "standard",
	"options.sizing":                                     "auto",
	"options.maxVizHeight":                               300,
	"options.namePlacement":                              "auto",
	"options.valueMode":                                  "color",
	"options.showUnfilled":                               true,
	"options.cellHeight":                                 "sm",
	"options.showHeader":                                 true,
	"options.footer.show":                                false,
	"options.footer.reducer":                             []any{"sum"},
	"options.footer.countRows":                           false,
	"options.footer.fields":                              "",
	"options.colorMode":                                  "value",
	"options.graphMode":                                  "area",
	"options.textMode":                                   "auto",
	"options.orientation":                                "auto",
	"options.showThresholdLabels":                        false,
	"options.showThresholdMarkers":                       true,
	"options.showTime":                                   false,
	"options.wrapLogMessage":                             false,
	"options.enableInfiniteScrolling":                    false,
	"options.sortOrder":                                  "Descending",
	"options.mergeValues":                                true,
	"options.showValue":                                  "auto",
	"options.rowHeight":                                  0.9,
	"options.alignValue":                                 "left",
	"options.pieType":                                    "pie",
	"options.displayLabels":                              []any{},
	"options.code.language":                              "plaintext",
	"options.code.showLineNumbers":                       false,
	"options.code.showMiniMap":                           false,
	"fieldConfig.defaults.custom.barWidthFactor":         0.6,
	"fieldConfig.defaults.custom.showValues":             false,
	"renderer":                                           "flot",
	"fillGradient":                                       0,
	"linewidth":                                          1,
	"hiddenSeries":                                       false,
	"dashLength":                                         10,
	"spaceLength":                                        10,
	"points":                                             false,
	"stack":                                              false,
	"percentage":                                         false,
	"nullPointMode":                                      "null",
	"steppedLine":                                        false,
	"tooltip.value_type":                                 "individual",
	"tooltip.sort":                                       0,
	"xaxis.show":                                         true,
	"xaxis.mode":                                         "time",
	"yaxis.align":                                        false,
	"options.alertThreshold":                             true,
}

var typeDefaults = map[spec.PanelType]map[string]any{
	spec.Heatmap: {
		"options.selectionMode":                             "x",
		"options.calculation.yBuckets.scale.log":            grafanaHeatmapLogBase,
		"fieldConfig.defaults.custom.scaleDistribution.log": grafanaHeatmapLogBase,
	},
	spec.Text: {
		"options.mode": "markdown",
	},
	spec.DashList: {
		"options.showSearch":         false,
		"options.showRecentlyViewed": false,
	},
	spec.News: {
		"options.showImage": true,
	},
	spec.StatusHistory: {
		"options.colWidth": 0.9,
	},
	spec.XYChart: {
		"options.mapping":                        "auto",
		"fieldConfig.defaults.custom.pointShape": "circle",
	},
	spec.Candlestick: {
		"options.colors.flat": "gray",
	},
	spec.StateTimeline: {
		"showLegend": true,
	},
	spec.Geomap: {
		"options.tooltip.mode":                                  "details",
		"options.controls.mouseWheelZoom":                       true,
		"options.controls.showAttribution":                      true,
		"options.controls.showZoom":                             true,
		"options.controls.showDebug":                            false,
		"options.controls.showMeasure":                          false,
		"options.controls.showScale":                            false,
		"options.view.allLayers":                                true,
		"options.layers[].tooltip":                              true,
		"options.layers[].config.showLegend":                    true,
		"options.layers[].config.style.opacity":                 0.4,
		"options.layers[].config.style.color.fixed":             "dark-green",
		"options.layers[].config.show":                          "to",
		"options.layers[].config.sun":                           false,
		"options.layers[].config.nightColor":                    "#a7a6ba4D",
		"options.layers[].config.style.symbol.fixed":            "img/icons/marker/circle.svg",
		"options.layers[].config.style.symbol.mode":             "fixed",
		"options.layers[].config.style.rotation.fixed":          0,
		"options.layers[].config.style.rotation.min":            -360,
		"options.layers[].config.style.rotation.max":            360,
		"options.layers[].config.style.rotation.mode":           "mod",
		"options.layers[].config.style.text.fixed":              "",
		"options.layers[].config.style.text.mode":               "fixed",
		"options.layers[].config.style.textConfig.fontSize":     12,
		"options.layers[].config.style.textConfig.offsetX":      0,
		"options.layers[].config.style.textConfig.offsetY":      0,
		"options.layers[].config.style.textConfig.textAlign":    "center",
		"options.layers[].config.style.textConfig.textBaseline": "middle",
		"mouseWheelZoom":                                        false,
	},
	spec.Canvas: {
		"options.panZoom":     false,
		"options.infinitePan": false,
	},
	spec.AlertList: {
		"options.dashboardAlerts":    false,
		"options.groupMode":          "default",
		"options.showInstances":      false,
		"options.showInactiveAlerts": false,
		"options.statColorMode":      "none",
	},
}

var stateLegendIgnored = map[string]string{
	"options.legend.sortBy":   "the state legend lists states and has no values to sort",
	"options.legend.sortDesc": "the state legend lists states and has no values to sort",
	"options.legend.calcs":    "the state legend lists states and has no calculations",
}

const graphMigrationIgnores = "Grafana's time series migration does not read it"

const singlestatMigrationSkips = "Grafana's stat migration does not read it"

const worldmapMigrationSkips = "Grafana's geomap migration does not read it"

var worldmapIgnoredKeys = []string{
	"esMetric", "hideEmpty", "hideZero", "showLegend", "stickyLabels", "tableQueryOptions.labelField",
	"unitPlural", "unitSingle",
}

const discreteMigrationSkips = "Grafana's state timeline migration does not read it"

var discreteIgnoredKeys = []string{
	"backgroundColor", "crosshairColor", "display", "expandFromQueryS", "extendLastValue",
	"highlightOnMouseover", "legendSortBy", "lineColor", "metricNameColor", "rowHeight",
	"showLegendNames", "showLegendPercent", "showLegendValues", "showTimeAxis", "textSize",
	"textSizeTime", "timePrecision.name", "timePrecision.value", "timeTextColor", "use12HourClock",
	"useTimePrecision", "valueTextColor", "writeAllValues", "writeLastValue", "writeMetricNames",
}

var legacySinglestatIgnored = map[string]string{
	"colorPrefix":          singlestatMigrationSkips,
	"colorPostfix":         singlestatMigrationSkips,
	"prefix":               "Grafana's stat migration keeps the unit and drops the prefix",
	"postfix":              "Grafana's stat migration keeps the unit and drops the postfix",
	"prefixFontSize":       singlestatMigrationSkips,
	"postfixFontSize":      singlestatMigrationSkips,
	"valueFontSize":        singlestatMigrationSkips,
	"mappingTypes[].name":  singlestatMigrationSkips,
	"mappingTypes[].value": singlestatMigrationSkips,
	"sparkline.fillColor":  singlestatMigrationSkips,
	"sparkline.full":       singlestatMigrationSkips,
	"minSpan":              singlestatMigrationSkips,
	"nullPointMode":        "the stat reducers skip nulls in both modes, and a connected first value is imported as firstNotNull",
}

const annotationLanesSkipped = "Grafana 12.3 time series panels define no annotation lanes or clustering"

const alertThresholdsWithoutRules = "Grafana draws alert thresholds only for an alert rule linked to the panel, and Observebase has no alert rules"

var anyPanelScope = optionScope("panel:*")

func underKeys(prefix string, keys ...string) []string {
	paths := make([]string, len(keys))
	for i, key := range keys {
		paths[i] = prefix + key
	}
	return paths
}

func ignoredBecause(why string, groups ...[]string) map[string]string {
	rows := map[string]string{}
	for _, group := range groups {
		for _, path := range group {
			rows[path] = why
		}
	}
	return rows
}

func alsoIgnored(rows, more map[string]string) map[string]string {
	maps.Copy(rows, more)
	return rows
}

const noTablePanelOption = "Grafana's table panel has no option of this name"

var graphKeysOnTables = slices.Concat(
	[]string{
		"bars", "dashLength", "dashes", "fill", "fillGradient", "lines", "linewidth", "nullPointMode", "percentage",
		"pointradius", "points", "renderer", "spaceLength", "stack", "steppedLine",
	},
	underKeys("legend.", "avg", "current", "max", "min", "show", "total", "values"),
	underKeys("tooltip.", "shared", "sort", "value_type"),
	underKeys("xaxis.", "buckets", "mode", "name", "show", "values"),
	underKeys("yaxes[].", "decimals", "format", "label", "logBase", "max", "min", "show"),
)

var angularTableKeys = slices.Concat(
	[]string{"columns", "fontSize", "pageSize", "showHeader", "transform"},
	underKeys("columns[].", "text", "value"),
	underKeys("sort.", "col", "desc"),
	underKeys("styles[].", append([]string{"dateFormat", "link", "linkTargetBlank", "linkTooltip", "linkUrl"}, tableStyleHandled...)...),
)

var angularHeatmapKeys = slices.Concat(
	[]string{
		"dataFormat", "hideZeroBuckets", "highlightCards", "reverseYBuckets", "tooltipDecimals",
		"xBucketNumber", "xBucketSize", "yBucketBound", "yBucketNumber", "yBucketSize",
	},
	underKeys("cards.", "cardPadding", "cardRound"),
	underKeys("color.", "cardColor", "colorScale", "colorScheme", "exponent", "max", "min", "mode"),
	underKeys("legend.", "show"),
	underKeys("tooltip.", "show", "showHistogram"),
	underKeys("xAxis.", "show"),
	underKeys("yAxis.", "decimals", "format", "logBase", "max", "min", "show", "splitFactor"),
)

var ignoredOptions = map[optionScope]map[string]string{
	anyPanelScope: {
		"fieldConfig.defaults.unitScale": "Grafana 12 defines no unit scale and never reads one",
	},
	panelScope(spec.Stat): {
		"options.legend.showLegend":  "stat panels draw no legend",
		"options.legend.displayMode": "stat panels draw no legend",
		"options.legend.placement":   "stat panels draw no legend",
		"options.legend.calcs":       "stat panels draw no legend",
	},
	optionScope("panel:graph"): {
		"paceLength":             graphMigrationIgnores,
		"tooltip.msResolution":   graphMigrationIgnores,
		"hiddenSeries":           graphMigrationIgnores,
		"renderer":               graphMigrationIgnores,
		"options.alertThreshold": graphMigrationIgnores,
		"yaxis.align":            graphMigrationIgnores,
		"yaxis.alignLevel":       graphMigrationIgnores,
		"percentage":             "Grafana's time series migration reads it only with stacking",
	},
	panelScope("singlestat"):               legacySinglestatIgnored,
	panelScope("grafana-singlestat-panel"): legacySinglestatIgnored,
	panelScope(spec.Table): alsoIgnored(ignoredBecause("a migrated table never reads Angular options", angularTableKeys, graphKeysOnTables), map[string]string{
		"options.showSearch": noTablePanelOption,
		"options.filterable": noTablePanelOption,
	}),
	panelScope("table-old"):        ignoredBecause("an Angular table never reads graph options", graphKeysOnTables),
	panelScope(spec.Heatmap):       ignoredBecause("a migrated heatmap reads `options` only", angularHeatmapKeys),
	panelScope(spec.StateTimeline): stateLegendIgnored,
	panelScope(spec.StatusHistory): stateLegendIgnored,
	panelScope(discreteSource):     ignoredBecause(discreteMigrationSkips, discreteIgnoredKeys),
	panelScope(worldmapSource):     ignoredBecause(worldmapMigrationSkips, worldmapIgnoredKeys),
	panelScope(spec.Timeseries): {
		"options.annotations.multiLane":  annotationLanesSkipped,
		"options.annotations.clustering": annotationLanesSkipped,
		"options.alertThreshold":         alertThresholdsWithoutRules,
	},
	panelScope(spec.BarChart): {
		"options.text.titleSize":   "bar charts draw no title text",
		"options.text.percentSize": "bar charts draw no percent text",
	},
	panelScope(spec.PieChart): {
		"options.legend.sortBy": "the pie legend shows slice values, not calculations, so there is no calculation to sort by",
		"options.legend.calcs":  "the pie legend shows slice values, not calculations",
		"options.orientation":   "a pie has no orientation",
	},
}

var partialReasons = map[string]string{
	"fieldConfig.defaults.custom.scaleDistribution": "Logarithmic axes are not supported yet.",
	"fieldConfig.defaults.custom.transform":         "Value transforms are drawn on time series and trend panels only.",
	"fieldConfig.defaults.custom.fillBelowTo":       "Filling down to another series is drawn on time series and trend panels only.",
	"fieldConfig.overrides":                         "Some overrides use matchers or properties that are not supported yet.",
	"transformations":                               "Some transformations are not supported yet.",
	"options.legend.displayMode":                    legendTableReason,
	"options.legend.asTable":                        legendTableReason,
	"options.statColorMode":                         "The colors of the stat view are not supported yet.",
	"options.statValueMappings":                     "The colors of the stat view are not supported yet.",
}

type cosmeticOption struct {
	values []any
	types  []spec.PanelType
	why    string
}

var defaultDash = []any{10, 10}

var cosmeticOptions = map[string]cosmeticOption{
	"fieldConfig.defaults.fieldMinMax": {
		values: []any{true, false},
		why:    "only gauges and bar gauges share one range across fields, and every other panel ranges each field by its own values or by none",
	},
	"fieldConfig.defaults.custom.lineStyle.dash": {
		values: []any{defaultDash},
		why:    "10, 10 is the pattern Grafana draws for a dashed line, and the renderer draws every dashed line with one pattern",
	},
	"fieldConfig.defaults.custom.axisPlacement": {
		values: []any{"left"},
		why:    "the renderer draws every axis on the left unless the Spec says right or hidden",
	},
	"fieldConfig.defaults.custom.gradientMode": {
		why: "the renderer draws every fill flat by the no-gradients rule (decision 8)",
	},
	"fillGradient": {
		why: "the renderer draws every fill flat by the no-gradients rule (decision 8)",
	},
	"fieldConfig.defaults.custom.cellOptions.mode": {
		values: []any{"gradient", "basic"},
		why:    "table cells are drawn flat by the no-gradients rule (decision 8)",
	},
	"fieldConfig.defaults.custom.cellOptions.gradientMode": {
		why: "table cells are drawn flat by the no-gradients rule (decision 8)",
	},
	"options.displayMode": {
		values: []any{"gradient", "basic"},
		why:    "bar gauges are drawn flat by the no-gradients rule (decision 8)",
	},
	"sparkline.lineColor": {
		types: []spec.PanelType{spec.Stat, spec.Gauge},
		why:   "the renderer draws a stat sparkline in the series color",
	},
	"options.basemap.name": {
		why: "the name only labels the basemap in Grafana's layer list",
	},
	"options.basemap.type": {
		values: []any{"carto"},
		why:    "an absent basemap is imported as CARTO, which is the basemap Grafana draws by default",
	},
	"options.color.scale": {
		values: []any{"exponential"},
		why:    "exponential is Grafana's own default scale and an absent scale is imported as exponential, so writing it changes nothing",
	},
	"highlightCards": {
		why: "the heatmap draws no highlight around the hovered card, only its tooltip",
	},
	"options.inlineEditing": {
		why: "the canvas has no drag editor",
	},
	"options.showAdvancedTypes": {
		why: "the canvas has no drag editor, so its element picker is not shown",
	},
	"options.code.showMiniMap": {
		why: "the code view has no minimap",
	},
	"options.legend.showLegend": {
		values: []any{false},
		types:  []spec.PanelType{spec.BarGauge},
		why:    "a panel that converts no legend draws none, so hiding it changes nothing",
	},
	"options.legend.displayMode": {
		values: []any{"hidden"},
		types:  []spec.PanelType{spec.BarGauge},
		why:    "a panel that converts no legend draws none, so hiding it changes nothing",
	},
	"options.showSearch": {
		values: []any{true},
		types:  []spec.PanelType{spec.DashList},
		why:    "the dashboard list shows the dashboards that match its search text and tags",
	},
	"options.showStarred": {
		values: []any{false},
		types:  []spec.PanelType{spec.DashList},
		why:    "the dashboard list has no starred section",
	},
	"options.layers[].config.kind": {
		values: []any{"square"},
		types:  []spec.PanelType{spec.Geomap},
		why:    "photos are drawn as square frames",
	},
	"options.showImage": {
		values: []any{false},
		types:  []spec.PanelType{spec.News},
		why:    "the news panel draws no images",
	},
	"options.showHeadings": {
		why: "the dashboard list shows plain links without headings",
	},
	"options.showFolderNames": {
		why: "the dashboard list shows plain links without folder names",
	},
	"seriesOverrides[].zindex": {
		why: "series are drawn in query order",
	},
	"seriesOverrides[].fillGradient": {
		why: "the renderer draws every fill flat by the no-gradients rule (decision 8)",
	},
	"fieldConfig.overrides[].__systemRef": {
		why: "bookkeeping marker Grafana writes when a legend click hides a series; the hideFrom property beside it is the converted part",
	},
}

func isCosmetic(path string, value any) bool {
	return isCosmeticOn("", path, value)
}

func isCosmeticOn(typ spec.PanelType, path string, value any) bool {
	option, ok := cosmeticOptions[normalizePath(path)]
	if !ok {
		return false
	}
	if typ != "" && len(option.types) > 0 && !slices.Contains(option.types, typ) {
		return false
	}
	return len(option.values) == 0 || slices.ContainsFunc(option.values, func(v any) bool { return sameJSON(value, v) })
}

func normalizePath(path string) string {
	open := strings.IndexByte(path, '[')
	if open < 0 {
		return path
	}
	var out strings.Builder
	out.Grow(len(path))
	for open >= 0 {
		out.WriteString(path[:open])
		path = path[open:]
		digits := 1
		for digits < len(path) && path[digits] >= '0' && path[digits] <= '9' {
			digits++
		}
		if digits > 1 && digits < len(path) && path[digits] == ']' {
			out.WriteString("[]")
			path = path[digits+1:]
		} else {
			out.WriteByte('[')
			path = path[1:]
		}
		open = strings.IndexByte(path, '[')
	}
	out.WriteString(path)
	return out.String()
}

func partialReason(path string) string {
	normalized := normalizePath(path)
	for normalized != "" {
		if reason, ok := partialReasons[normalized]; ok {
			return reason
		}
		cut := strings.LastIndexAny(normalized, ".[")
		if cut < 0 {
			break
		}
		normalized = normalized[:cut]
	}
	return genericPartialReason
}

func isGrafanaDefault(typ spec.PanelType, path string, value any) bool {
	normalized := normalizePath(path)
	if def, ok := typeDefaults[typ][normalized]; ok {
		return sameJSON(value, def)
	}
	def, ok := grafanaDefaults[normalized]
	return ok && sameJSON(value, def)
}

func isIgnoredOption(scope optionScope, path string) bool {
	normalized := normalizePath(path)
	for _, s := range []optionScope{scope, scope.wildcard()} {
		if _, ok := ignoredOptions[s][normalized]; ok {
			return true
		}
	}
	return false
}

func sameJSON(a, b any) bool {
	return reflect.DeepEqual(canonicalJSON(a), canonicalJSON(b))
}

func canonicalJSON(v any) any {
	switch x := v.(type) {
	case json.Number:
		f, _ := x.Float64()
		return f
	case int:
		return float64(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = canonicalJSON(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = canonicalJSON(item)
		}
		return out
	}
	return v
}
