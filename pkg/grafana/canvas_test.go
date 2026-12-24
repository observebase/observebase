package grafana

import (
	"strings"
	"testing"
)

func canvasPanel(t *testing.T, elements ...string) []byte {
	t.Helper()
	return optionsPanel(t, "canvas", `{"root":{"type":"frame","elements":[`+strings.Join(elements, ",")+`]}}`, "")
}

func canvasEl(name, typ, extra string) string {
	return `{"name":"` + name + `","type":"` + typ + `","placement":{"left":0,"top":0,"width":60,"height":40}` + extra + `}`
}

func TestCanvasElementsAreConvertedOrReported(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{
		{name: "groups are flattened and unknown kinds left out", raw: canvasPanel(t, "1",
			`{"type":"frame","placement":{"left":0,"top":0,"width":120,"height":80},"elements":[`+canvasEl("in", "rectangle", "")+`]}`,
			`{"type":"frame","placement":{}}`, canvasEl("x", "video", ""), `{"type":"text","placement":{}}`),
			lines: []string{"panels[0] canvas partial: Grouped elements were flattened. | Positions inside a group were converted to percentages of the panel and may shift. | A canvas element needs a position and a size; it was left out. | Canvas element type video is not supported; it was left out. | Some Grafana options of this panel are not supported yet. [options.root.elements[1].type options.root.elements[1].elements[0].placement options.root.elements[2].type options.root.elements[2].elements options.root.elements[3] options.root.elements[4] options.root.elements[0]]"},
			at:    map[string]string{"/panels/0/display/elements": `[{"height":35.71,"id":"in","kind":"rectangle","left":0,"top":0,"width":16.67}]`}},
		{name: "past fifty elements", raw: canvasPanel(t, strings.Split(strings.Repeat(canvasEl("", "text", "")+"\n", 51), "\n")[:51]...),
			lines: []string{"panels[0] canvas partial: A canvas holds at most 50 elements. [options.root.elements[50]]"},
			at:    map[string]string{"/panels/0/display/elements/1/id": `"e__2"`}},
		{name: "icons, images, borders and fonts that cannot be kept", raw: canvasPanel(t,
			canvasEl("a", "icon", `,"config":{"path":{"mode":"field","field":""},"stroke":{"width":2.5}},"placement":{"left":0,"top":0,"width":10,"height":10,"rotation":400},"border":{"width":30,"radius":500}`),
			canvasEl("b", "icon", `,"config":{"path":{"mode":"mapping"},"size":200,"align":"justify"},"background":{"image":{"mode":"field","field":""}}`),
			canvasEl("c", "icon", `,"config":{"path":{"fixed":"https://i.example/a.png"},"color":{"field":"other"}},"background":{"color":{"fixed":"nope!"}}`),
			canvasEl("d", "icon", `,"config":{"path":{"mode":"field","field":"img"}}`),
			canvasEl("e", "icon", `,"config":{"path":{"fixed":"file:///a.svg"}}`),
			canvasEl("f", "metric-value", `,"config":{"text":{"field":"`+strings.Repeat("f", 201)+`"}}`)),
			lines: []string{"panels[0] canvas partial: Only border widths from 0 to 20 are supported. | Only corner radii from 0 to 100 are supported. | Only rotations from -360 to 360 degrees are supported. | This icon cannot be loaded; only the bundled icons and https images are supported. | Only icon outline widths from 0 to 20 are supported. | Only images at https addresses written out in full, or taken from a field, are supported. | Only font sizes from 8 to 72 are supported. | Only left, center and right alignment is supported. | The color \"nope!\" is not supported yet. | A color taken from a field other than the element's own is not supported. | A field name must be between 1 and 200 characters. [options.root.elements[0].border.width options.root.elements[0].border.radius options.root.elements[0].placement.rotation options.root.elements[0].config.path.field options.root.elements[0].config.stroke.width options.root.elements[1].background.image.field options.root.elements[1].config.size options.root.elements[1].config.align options.root.elements[1].config.path.mode options.root.elements[2].background.color.fixed options.root.elements[2].config.color.field options.root.elements[4].config.path.fixed options.root.elements[5].config.text.field]"},
			at:    map[string]string{"/panels/0/display/elements/2/image": `{"url":"https://i.example/a.png"}`, "/panels/0/display/elements/3/image": `{"field":"img"}`, "/panels/0/display/elements/1/fontSize": "72"}},
		{name: "connections", raw: canvasPanel(t,
			canvasEl("a", "rectangle", `,"connections":[{"targetName":"b","color":{"field":"v"},"path":"curved","lineStyle":{"style":"dashed"},"size":{"field":"w","min":0,"max":3},"direction":{"mode":"field"},"vertices":[{"x":0.5,"y":9},{"x":"a"}]},
				{"targetName":"a"},{"targetName":"b","size":{"fixed":40,"mode":"field"},"direction":{"fixed":"none"},"vertices":`+repeatJSON(`{"x":0.5,"y":0.5}`, 21)+`}]`),
			canvasEl("b", "ellipse", `,"constraint":{"horizontal":"right","vertical":"bottom"},"placement":{"right":0,"bottom":0,"width":60,"height":40}`)),
			lines: []string{"panels[0] canvas partial: Only connection widths from 1 to 10 are supported. | Data-driven canvas connections are not part of Observebase. | A bend in a connection needs a number for x and y; it was left out. | A bend outside the panel was moved to its edge. | A connection to an element that was left out, or to itself, is not kept. | A connection holds at most 20 bends. [options.root.elements[0].connections[0].size.min options.root.elements[0].connections[0].direction options.root.elements[0].connections[0].vertices[1] options.root.elements[0].connections[0].vertices options.root.elements[0].connections[1] options.root.elements[0].connections[2].size.fixed options.root.elements[0].connections[2].size.mode options.root.elements[0].connections[2].vertices[20]]"},
			at:    map[string]string{"/panels/0/display/connections/0": `{"color":"field","field":"v","from":"a","lineStyle":"dashed","maxWidth":3,"path":"curved","to":"b","vertices":[{"x":50,"y":100}],"widthField":"w"}`}},
	})
}

func TestCanvasElementLinksAndActionsKeepTenAndOneClickTarget(t *testing.T) {
	t.Parallel()
	links := strings.TrimSuffix(strings.Repeat(`{"title":"l","url":"https://a"},`, 11), ",")
	actions := strings.TrimSuffix(strings.Repeat(fetch("")+",", 11), ",")
	oneClickAction := `{"oneClick":true,"fetch":{"url":"https://a.example"}}`
	runImports(t, []importCase{{name: "bad and surplus links and actions, and two one-click targets", raw: canvasPanel(t,
		canvasEl("a", "rectangle", `,"links":[{"url":"javascript:x"},`+links+`],"actions":[`+actions+`]`),
		canvasEl("b", "rectangle", `,"links":[{"title":"l","url":"https://a","oneClick":true}],"actions":[`+oneClickAction+`]`),
		canvasEl("c", "rectangle", `,"actions":[`+oneClickAction+`]`)),
		lines: []string{"panels[0] canvas partial: A link whose address does not start with http, https or mailto is not kept. | A canvas element holds at most 10 links. | A canvas element holds at most 10 actions. | Only one link or action can open on a single click. [options.root.elements[0].links[0] options.root.elements[0].links[11] options.root.elements[0].actions[10] options.root.elements[1].actions]"},
		at: map[string]string{
			"/panels/0/display/elements/0/links/9":  `{"title":"l","url":"https://a"}`,
			"/panels/0/display/elements/0/links/10": "<missing>",
			"/panels/0/display/elements/1/oneClick": `"link"`,
			"/panels/0/display/elements/1/actions":  `[{"title":"Run","url":"https://a.example"}]`,
			"/panels/0/display/elements/2/oneClick": `"action"`,
		}}})
}

func TestCanvasFieldTextStretchedElementsAndConnectionsPastTheLimit(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{{name: "a field text, a left and right constraint and 101 connections", raw: canvasPanel(t,
		canvasEl("a", "text", `,"config":{"text":{"mode":"field","field":"v"}}`),
		`{"name":"b","type":"rectangle","constraint":{"horizontal":"leftright","vertical":"top"},"placement":{"left":10,"right":10,"top":0,"height":40}}`,
		canvasEl("c", "rectangle", `,"connections":`+repeatJSON(`{"targetName":"a"}`, 101))),
		lines: []string{"panels[0] canvas partial: A canvas holds at most 100 connections. [options.root.elements[2].connections[100]]"},
		at: map[string]string{
			"/panels/0/display/elements/0/kind":  `"metric"`,
			"/panels/0/display/elements/1/left":  "2.78",
			"/panels/0/display/elements/1/width": "94.44",
		}}})
}
