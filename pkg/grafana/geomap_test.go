package grafana

import (
	"fmt"
	"strings"
	"testing"
)

func geomapPanel(t *testing.T, options string) []byte {
	t.Helper()
	return optionsPanel(t, "geomap", options, "")
}

func layers(items ...string) string {
	return `{"layers":[` + strings.Join(items, ",") + `]}`
}

func TestGeomapBasemapsViewsAndLayersAreConvertedOrReported(t *testing.T) {
	t.Parallel()
	marker := `{"type":"markers","location":{"mode":"auto"}}`
	runImports(t, []importCase{
		{name: "an unknown basemap falls back to carto", raw: geomapPanel(t, `{"basemap":{"type":"mystery"},"view":{"id":"mars"}}`),
			lines: []string{"panels[0] geomap partial: This basemap is not supported yet, so the CARTO map is used. | This map view is not supported yet. [options.basemap options.view.id]"},
			at:    map[string]string{"/panels/0/display/basemap": `"carto"`}},
		{name: "xyz tiles upgrade http and check zoom limits", raw: geomapPanel(t, `{"basemap":{"type":"xyz","config":{"url":"http://t.example/{z}/{x}/{y}.png","attribution":"me","minZoom":9,"maxZoom":3}},"view":{"id":"fit"}}`),
			lines: []string{"panels[0] geomap partial: Tiles are loaded over https, so the http address was changed. | The lowest tile zoom is above the highest, so neither is used. [options.basemap.config.url options.basemap.config.minZoom options.basemap.config.maxZoom]"},
			at:    map[string]string{"/panels/0/display/basemapUrl": `"https://t.example/{z}/{x}/{y}.png"`, "/panels/0/display/basemapAttribution": `"me"`, "/panels/0/display/basemapMinZoom": "<missing>"}},
		{name: "a tile address without placeholders is refused", raw: geomapPanel(t, `{"basemap":{"type":"xyz","config":{"url":"https://t.example/tiles"}}}`),
			lines: []string{"panels[0] geomap partial: A tile address must be an https address written out in full with {z}, {x} and {y}. | This basemap is not supported yet, so the CARTO map is used. [options.basemap.config.url options.basemap]"}},
		{name: "esri servers", raw: geomapPanel(t, layers(`{"type":"esri-xyz","config":{"server":"moon"}}`, `{"type":"esri-xyz","config":{"server":"topo"}}`, `{"type":"esri-xyz","config":{"server":"custom","url":"https://e.example/{z}/{x}/{y}"}}`, `{"type":"xyz","config":{}}`, `{"type":"xyz","config":{"url":"ftp://x"}}`)),
			lines: []string{"panels[0] geomap partial: This Esri server is not supported yet. | A tile address must be an https address written out in full with {z}, {x} and {y}. [options.layers[0].config.server options.layers[4].config.url]"},
			at:    map[string]string{"/panels/0/display/layers": `[{"type":"esri"},{"server":"topo","type":"esri"},{"type":"xyz","url":"https://e.example/{z}/{x}/{y}"}]`}},
		{name: "a single plain marker layer is flattened", raw: geomapPanel(t, layers(`{"type":"markers","location":{"mode":"coords","latitude":"lat","longitude":"lon"},"config":{"showLegend":false,"style":{"opacity":null,"size":{"fixed":7}}}}`)),
			at: map[string]string{"/panels/0/display/location": `"coords"`, "/panels/0/display/latField": `"lat"`, "/panels/0/display/markerSize": "7", "/panels/0/display/layers": "<missing>"}},
		{name: "layers past ten and non-objects are skipped", raw: geomapPanel(t, layers(append([]string{"5"}, strings.Split(strings.Repeat(marker+"\n", 11), "\n")[:11]...)...)),
			lines: []string{"panels[0] geomap partial: Only the first 10 layers are drawn. | Some Grafana options of this panel are not supported yet. [options.layers[11] options.layers[0]]"}},
		{name: "marker layer details", raw: geomapPanel(t, layers(
			`{"type":"markers","filterData":{"id":"byRefId","options":"Z"},"location":{"mode":"lookup","lookup":"code","gazetteer":"public/gazetteer/airports.json"},
				"config":{"style":{"size":{"fixed":500},"color":{"fixed":"nope!"},"symbol":{"mode":"fixed","fixed":"img/icons/unicons/x.svg"},"text":{"mode":"fixed","fixed":"`+strings.Repeat("t", 201)+`"}}}}`,
			`{"type":"markers","location":{"mode":"lookup","lookup":"code","gazetteer":"/elsewhere/countries.json"},"config":{"style":{"symbol":{"mode":"field","field":"s"},"rotation":{"field":"r","mode":"clamped"}}}}`,
			`{"type":"markers","location":{"mode":"beam"}}`)),
			lines: []string{"panels[0] geomap partial: A layer can only be fed by one of the panel queries. | Airport lookup is not available. | Only marker sizes from 1 to 100 are supported. | The color \"nope!\" is not supported yet. | This marker symbol is not supported yet. | A marker label holds at most 200 characters. | Only the bundled country and state gazetteers are available. | This way of locating points is not supported yet. [options.layers[0].filterData options.layers[0].location.gazetteer options.layers[0].config.style.size.fixed options.layers[0].config.style.color.fixed options.layers[0].config.style.symbol.fixed options.layers[0].config.style.text.fixed options.layers[1].location.gazetteer options.layers[2].location.mode]"}},
		{name: "heatmap, route and photo layers", raw: geomapPanel(t, layers(
			`{"type":"heatmap","config":{"weight":{"fixed":"heavy"}}}`, `{"type":"heatmap","config":{"weight":{"fixed":3}}}`,
			`{"type":"route","config":{"arrow":7}}`, `{"type":"network","config":{"arrow":-1}}`,
			`{"type":"photos","config":{"kind":"circle","src":"img"}}`, `{"type":"photos","config":{"kind":"folio"}}`)),
			lines: []string{"panels[0] geomap partial: Only values from 0 to 1 are supported. | This arrow setting is not supported yet. | Photo frames are not part of Observebase. [options.layers[0].config.weight.fixed options.layers[2].config.arrow options.layers[5].config.kind]"},
			at:    map[string]string{"/panels/0/display/layers": `[{"type":"heatmap"},{"type":"heatmap"},{"type":"route"},{"arrow":"reverse","type":"network"},{"imageField":"img","shape":"circle","type":"photos"},{"type":"photos"}]`}},
		{name: "geojson sources and rules", raw: geomapPanel(t, layers(
			`{"type":"geojson","config":{"src":"https://g.example/a.geojson","rules":[{"property":"p","operation":"eq","value":true},{"property":"","operation":"eq","value":"x"},{"property":"p","operation":"gt","value":2}`+strings.Repeat(`,{"property":"p","operation":"eq","value":"x"}`, 20)+`]}}`,
			`{"type":"geojson","config":{"src":"file:///etc/passwd"}}`)),
			lines: []string{"panels[0] geomap partial: This GeoJSON rule is not supported yet. | Only the bundled country and state maps and https addresses are available. [options.layers[0].config.rules[0] options.layers[0].config.rules[1] options.layers[0].config.rules[22] options.layers[1].config.src]"},
			at:    map[string]string{"/panels/0/display/layers/0/url": `"https://g.example/a.geojson"`, "/panels/0/display/layers/0/rules/0": `{"operation":"gt","property":"p","value":2}`}},
	})
}

func TestWorldmapPanelsBecomeGeomaps(t *testing.T) {
	t.Parallel()
	worldmap := func(fields string) []byte {
		return panelWith(t, `{"type":"grafana-worldmap-panel",`+strings.TrimPrefix(fields, "{"))
	}
	runImports(t, []importCase{
		{name: "an unknown location source and region", raw: worldmap(`{"locationData":"json endpoint","mapCenter":"Europe","valueName":"avg"}`),
			lines: []string{"panels[0] geomap partial: This way of locating data is not supported yet. | Named map regions are shown fitted to the data. | Only the current value is shown. [locationData mapCenter valueName]"}},
		{name: "an unknown reducer on a lookup", raw: worldmap(`{"locationData":"countries","valueName":"median"}`),
			lines: []string{"panels[0] geomap partial: The value median is not supported yet. [valueName]"}},
		{name: "a lookup reduce past the transform limit", raw: worldmap(fmt.Sprintf(`{"locationData":"states","valueName":"max","transformations":[%s]}`, strings.TrimSuffix(strings.Repeat(`{"id":"merge"},`, 20), ","))),
			lines: []string{"panels[0] geomap partial: A panel holds at most 20 transformations. [valueName]"}},
		{name: "table queries of an unknown kind and bad thresholds", raw: worldmap(`{"locationData":"table","tableQueryOptions":{"queryType":"polygons"},"thresholds":"1,x","colors":["a","b","c"]}`),
			lines: []string{"panels[0] geomap partial: This table query type is not supported yet. | The thresholds are not numbers, so they are not kept. [tableQueryOptions.queryType thresholds]"}},
	})
}
