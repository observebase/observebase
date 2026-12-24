package tools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/pkg/spec"
)

const layoutBase = `{"specVersion":"0","title":"B","time":{"from":"now-1h","to":"now"},"panels":[` +
	`{"id":"s1","type":"text","title":"S1","content":"x","gridPos":{"x":0,"y":0,"w":6,"h":4}},` +
	`{"id":"R","type":"row","title":"Rows","gridPos":{"x":0,"y":4,"w":24,"h":1},"panels":[` +
	`{"id":"r1","type":"text","title":"R1","content":"x","gridPos":{"x":0,"y":5,"w":12,"h":8}}]}]}`

func layoutText(d *spec.Dashboard) string {
	var out []string
	for _, e := range d.AllPanels() {
		out = append(out, fmt.Sprintf("%s@%s %d,%d,%d,%d", e.Panel.ID, sectionOf(e), e.Panel.GridPos.X, e.Panel.GridPos.Y, e.Panel.GridPos.W, e.Panel.GridPos.H))
	}
	return strings.Join(out, " ")
}

func messageOf(res Result) string {
	body, _ := res.Content.(errorBody)
	return body.Message
}

func textPanel(id string, extra string) json.RawMessage {
	return json.RawMessage(`{"id":"` + id + `","type":"text","title":"` + id + `","content":"x"` + extra + `}`)
}

func TestABuildPatchIsPlacedByTheServer(t *testing.T) {
	t.Parallel()
	row := func(id, title string) *rowRef { return &rowRef{ID: id, Title: title} }
	in := func(id string) *string { return &id }
	for _, tc := range []struct {
		name   string
		patch  spec.PanelPatch
		row    *rowRef
		layout string
		moved  string
		err    string
	}{
		{name: "two upserts are refused with both ids", patch: spec.PanelPatch{Upsert: []json.RawMessage{textPanel("a", ""), textPanel("b", "")}},
			err: "one panel per save: this save adds or changes 2 panels (a, b); save them one at a time"},
		{name: "a row that is a panel is refused", patch: spec.PanelPatch{Upsert: []json.RawMessage{textPanel("n", "")}}, row: row("s1", ""),
			err: `panel "s1" is not a row`},
		{name: "a new row panel needs its first panel", patch: spec.PanelPatch{Upsert: []json.RawMessage{json.RawMessage(`{"id":"N","type":"row"}`)}},
			err: rowNeedsPanel},
		{name: "a resent row cannot move into a row", patch: spec.PanelPatch{Upsert: []json.RawMessage{json.RawMessage(`{"id":"R","type":"row","title":"Rows"}`)}}, row: row("Q", ""),
			err: rowsStayInPlace},
		{name: "a new panel joins the open line", patch: spec.PanelPatch{Upsert: []json.RawMessage{textPanel("n", "")}},
			layout: "s1@ 0,0,6,4 R@ 0,4,24,1 r1@R 0,5,12,8 n@ 6,0,6,4"},
		{name: "a new panel in a new row goes below everything", patch: spec.PanelPatch{Upsert: []json.RawMessage{textPanel("n", "")}}, row: row("N", "New"),
			layout: "s1@ 0,0,6,4 R@ 0,4,24,1 r1@R 0,5,12,8 N@ 0,13,24,1 n@N 0,14,24,2"},
		{name: "a new panel in an existing row", patch: spec.PanelPatch{Upsert: []json.RawMessage{textPanel("n", "")}}, row: row("R", ""),
			layout: "s1@ 0,0,6,4 R@ 0,4,24,1 r1@R 0,5,12,8 n@R 12,5,12,8"},
		{name: "a new panel's preferred spot from layout is kept",
			patch:  spec.PanelPatch{Upsert: []json.RawMessage{textPanel("n", `,"gridPos":{"w":6,"h":4}`)}, Layout: []spec.PanelPlacement{{ID: "n", GridPos: json.RawMessage(`{"x":18,"y":0}`)}}},
			layout: "s1@ 0,0,6,4 R@ 0,4,24,1 r1@R 0,5,12,8 n@ 18,0,6,4"},
		{name: "a new panel's row is named once", patch: spec.PanelPatch{Upsert: []json.RawMessage{textPanel("n", "")}, Layout: []spec.PanelPlacement{{ID: "n", Row: in("R")}}},
			err: newPanelRowOnce},
		{name: "a panel named twice in layout is refused", patch: spec.PanelPatch{Layout: []spec.PanelPlacement{{ID: "s1"}, {ID: "s1"}}},
			err: `panel "s1" appears more than once in layout`},
		{name: "an unknown layout id is refused", patch: spec.PanelPatch{Layout: []spec.PanelPlacement{{ID: "zz"}}},
			err: `no panel with id "zz" to place`},
		{name: "a row in layout is refused", patch: spec.PanelPatch{Layout: []spec.PanelPlacement{{ID: "R"}}},
			err: rowsStayInPlace},
		{name: "a layout row that is a panel is refused", patch: spec.PanelPatch{Layout: []spec.PanelPlacement{{ID: "r1", Row: in("s1")}}},
			err: `panel "s1" is not a row`},
		{name: "a layout row that does not exist is refused", patch: spec.PanelPatch{Layout: []spec.PanelPlacement{{ID: "r1", Row: in("Z")}}},
			err: `no row with id "Z" to place the panel in; name a new row in row`},
		{name: "a panel moves out of its row to the top level", patch: spec.PanelPatch{Layout: []spec.PanelPlacement{{ID: "r1", Row: in("")}}},
			layout: "s1@ 0,0,6,4 R@ 0,8,24,1 r1@ 6,0,12,8", moved: "r1"},
		{name: "a panel moves into a new row named by row", patch: spec.PanelPatch{Layout: []spec.PanelPlacement{{ID: "s1", Row: in("N")}}}, row: row("N", "New"),
			layout: "R@ 0,4,24,1 r1@R 0,5,12,8 N@ 0,13,24,1 s1@N 0,14,6,4", moved: "s1"},
		{name: "a panel keeps its spot when resized in layout", patch: spec.PanelPatch{Layout: []spec.PanelPlacement{{ID: "s1", GridPos: json.RawMessage(`{"w":8,"h":4}`)}}},
			layout: "s1@ 0,0,8,4 R@ 0,4,24,1 r1@R 0,5,12,8", moved: "s1"},
		{name: "a resent panel with a new size is placed again", patch: spec.PanelPatch{Upsert: []json.RawMessage{textPanel("s1", `,"gridPos":{"w":10,"h":4}`)}},
			layout: "s1@ 0,0,10,4 R@ 0,4,24,1 r1@R 0,5,12,8", moved: "s1"},
		{name: "a resent panel moves to the row named by row", patch: spec.PanelPatch{Upsert: []json.RawMessage{textPanel("s1", "")}}, row: row("R", "Rows"),
			layout: "R@ 0,4,24,1 r1@R 0,5,12,8 s1@R 12,5,6,4", moved: "s1"},
		{name: "a resent panel with its own size keeps its place", patch: spec.PanelPatch{Upsert: []json.RawMessage{textPanel("s1", `,"description":"d"`)}},
			layout: "s1@ 0,0,6,4 R@ 0,4,24,1 r1@R 0,5,12,8"},
		{name: "a resent row keeps its place", patch: spec.PanelPatch{Upsert: []json.RawMessage{json.RawMessage(`{"id":"R","type":"row","title":"Renamed","gridPos":{"x":0,"y":4,"w":24,"h":1}}`)}},
			layout: "s1@ 0,0,6,4 R@ 0,4,24,1 r1@R 0,5,12,8"},
		{name: "a delete alone changes only what it names", patch: spec.PanelPatch{Delete: []string{"s1"}},
			layout: "R@ 0,4,24,1 r1@R 0,5,12,8"},
		{name: "an empty patch is refused by the patch check", err: "!"},
		{name: "an upsert without an id is left to the patch check", patch: spec.PanelPatch{Upsert: []json.RawMessage{json.RawMessage(`{"type":"text"}`)}},
			err: "!"},
	} {
		base := dashboardOf(t, layoutBase)
		merged, moved, res, err := mergePatch(base, tc.patch, tc.row)
		switch {
		case err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.err == "!":
			if merged != nil || !res.IsError {
				t.Errorf("%s: %+v, want a refusal", tc.name, res)
			}
		case tc.err != "":
			if merged != nil || messageOf(res) != tc.err {
				t.Errorf("%s: %q, want %q", tc.name, messageOf(res), tc.err)
			}
		case merged == nil:
			t.Errorf("%s: refused %+v", tc.name, res)
		case layoutText(merged) != tc.layout || strings.Join(moved, ",") != tc.moved:
			t.Errorf("%s:\n got %s moved %v\nwant %s moved %s", tc.name, layoutText(merged), moved, tc.layout, tc.moved)
		}
	}
}

func TestAFullBuildSaveKeepsStoredPositionsAndCollectsOneNewPanel(t *testing.T) {
	t.Parallel()
	const body = `{"specVersion":"0","title":"B","time":{"from":"now-1h","to":"now"},"panels":[%s]}`
	for _, tc := range []struct {
		name, panels, kept, added, row, err string
	}{
		{name: "known panels keep their stored grid", panels: `{"id":"s1","type":"text","gridPos":{"x":9,"y":9,"w":1,"h":1}},{"id":"R","type":"row","panels":[{"id":"r1","type":"text"}]}`,
			kept: `s1:{"x":0,"y":0,"w":6,"h":4} R:{"x":0,"y":4,"w":24,"h":1} r1:{"x":0,"y":5,"w":12,"h":8}`},
		{name: "a new loose panel is collected", panels: `{"id":"s1","type":"text"},{"id":"n","type":"text"}`,
			kept: `s1:{"x":0,"y":0,"w":6,"h":4}`, added: "n"},
		{name: "a new panel in a known row is collected with its row", panels: `{"id":"R","type":"row","title":"Rows","panels":[{"id":"r1","type":"text"},{"id":"n","type":"text"}]}`,
			kept: `R:{"x":0,"y":4,"w":24,"h":1} r1:{"x":0,"y":5,"w":12,"h":8}`, added: "n", row: "R Rows"},
		{name: "a new row with its first panel is collected", panels: `{"id":"N","type":"row","title":"New","panels":[{"id":"n","type":"text"}]}`,
			added: "n", row: "N New"},
		{name: "a new row with two panels is refused", panels: `{"id":"N","type":"row","panels":[{"id":"n","type":"text"},{"id":"m","type":"text"}]}`,
			err: newRowNeedsItsPanel},
		{name: "a new row holding a known panel is refused", panels: `{"id":"N","type":"row","panels":[{"id":"s1","type":"text"}]}`,
			err: newRowNeedsItsPanel},
		{name: "two new panels are refused", panels: `{"id":"a","type":"text"},{"id":"b","type":"text"}`,
			err: "one panel per save: this save adds or changes 2 panels (a, b); save them one at a time"},
		{name: "a row whose panels are not a list stays as sent", panels: `{"id":"R","type":"row","panels":7}`,
			kept: `R:{"x":0,"y":4,"w":24,"h":1}`},
	} {
		raw, added, row, res, ok := keepBuildPositions(dashboardOf(t, layoutBase), json.RawMessage(fmt.Sprintf(body, tc.panels)))
		if tc.err != "" {
			if ok || messageOf(res) != tc.err {
				t.Errorf("%s: %v %q", tc.name, ok, messageOf(res))
			}
			continue
		}
		var doc struct {
			Panels []struct {
				ID      string          `json:"id"`
				GridPos json.RawMessage `json:"gridPos"`
				Panels  json.RawMessage `json:"panels"`
			} `json:"panels"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil || !ok {
			t.Fatalf("%s: %v %s", tc.name, err, raw)
		}
		var kept []string
		for _, p := range doc.Panels {
			kept = append(kept, p.ID+":"+string(p.GridPos))
			var children []struct {
				ID      string          `json:"id"`
				GridPos json.RawMessage `json:"gridPos"`
			}
			_ = json.Unmarshal(p.Panels, &children)
			for _, c := range children {
				kept = append(kept, c.ID+":"+string(c.GridPos))
			}
		}
		gotAdded, gotRow := "", ""
		if added != nil {
			gotAdded = added.head.ID
		}
		if row != nil {
			gotRow = row.ID + " " + row.Title
		}
		if strings.Join(kept, " ") != tc.kept || gotAdded != tc.added || gotRow != tc.row {
			t.Errorf("%s: kept %q added %q row %q", tc.name, strings.Join(kept, " "), gotAdded, gotRow)
		}
	}
	if raw, added, _, _, ok := keepBuildPositions(dashboardOf(t, layoutBase), json.RawMessage(`[1]`)); !ok || added != nil || string(raw) != `[1]` {
		t.Errorf("a body that is not an object is passed on unchanged: %s", raw)
	}
}

func TestTheFirstPanelOfANewDashboardIsPlacedAtTheTop(t *testing.T) {
	t.Parallel()
	row := &rowRef{ID: "N", Title: "New"}
	for _, tc := range []struct {
		name, raw string
		row       *rowRef
		want, err string
	}{
		{name: "a body that is not JSON is passed on", raw: `nope`, want: `nope`},
		{name: "two panels are passed on", raw: `{"panels":[{"id":"a"},{"id":"b"}]}`, want: `{"panels":[{"id":"a"},{"id":"b"}]}`},
		{name: "two panels with a row are refused", raw: `{"panels":[{"id":"a"},{"id":"b"}]}`, row: row, err: rowNeedsFirstPanel},
		{name: "a panel that is not an object is passed on", raw: `{"panels":[7]}`, want: `{"panels":[7]}`},
		{name: "a row panel with a row is refused", raw: `{"panels":[{"id":"R","type":"row"}]}`, row: row, err: rowNeedsPanel},
		{name: "a row with two children is passed on", raw: `{"panels":[{"id":"R","type":"row","panels":[{"id":"a"},{"id":"b"}]}]}`,
			want: `{"panels":[{"id":"R","type":"row","panels":[{"id":"a"},{"id":"b"}]}]}`},
		{name: "a row holding a row is passed on", raw: `{"panels":[{"id":"R","type":"row","panels":[{"id":"Q","type":"row"}]}]}`,
			want: `{"panels":[{"id":"R","type":"row","panels":[{"id":"Q","type":"row"}]}]}`},
		{name: "a row with one child places the child in it", raw: `{"panels":[{"id":"R","type":"row","title":"Top","panels":[{"id":"a","type":"stat"}]}]}`,
			want: `{"panels":[{"gridPos":{"x":0,"y":0,"w":24,"h":1},"id":"R","panels":[{"gridPos":{"x":0,"y":1,"w":6,"h":4},"id":"a","type":"stat"}],"title":"Top","type":"row"}]}`},
		{name: "a lone panel is placed at the top", raw: `{"panels":[{"id":"a","type":"timeseries","gridPos":{"x":5,"y":5}}]}`,
			want: `{"panels":[{"gridPos":{"x":0,"y":0,"w":12,"h":8},"id":"a","type":"timeseries"}]}`},
		{name: "a lone panel goes into the named row", raw: `{"panels":[{"id":"a","type":"stat"}]}`, row: row,
			want: `{"panels":[{"gridPos":{"x":0,"y":0,"w":24,"h":1},"id":"N","panels":[{"gridPos":{"x":0,"y":1,"w":6,"h":4},"id":"a","type":"stat"}],"title":"New","type":"row"}]}`},
	} {
		raw, res, err := placeFirstPanel(json.RawMessage(tc.raw), tc.row)
		switch {
		case err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.err != "" && (raw != nil || messageOf(res) != tc.err):
			t.Errorf("%s: %s %q", tc.name, raw, messageOf(res))
		case tc.err == "" && string(raw) != tc.want:
			t.Errorf("%s:\n got %s\nwant %s", tc.name, raw, tc.want)
		}
	}
}

func TestABuildSaveIsDescribedByWhatItChanged(t *testing.T) {
	t.Parallel()
	const stat = `{"id":"%s","type":"stat","title":"%s","datasource":"p","queries":[{"query":"%s"}],"gridPos":{"x":0,"y":0,"w":6,"h":4}}`
	const reuse = `{"id":"c","type":"stat","title":"C","queries":[{"source":{"panel":"a"}}],"gridPos":{"x":6,"y":0,"w":6,"h":4}}`
	doc := func(a, b string) *spec.Dashboard {
		return dashboardOf(t, `{"specVersion":"0","title":"B","time":{"from":"now-1h","to":"now"},"panels":[`+
			fmt.Sprintf(stat, "a", "A", a)+","+reuse+`,{"id":"R","type":"row","panels":[`+fmt.Sprintf(stat, "b", "B", b)+`]}]}`)
	}
	before := doc("up", "up")
	edited := changesOf(before, doc("down", "down"))
	if edited.count != 2 || edited.edited != 2 || edited.focus() != "a" || strings.Join(edited.reverified, ",") != "c" {
		t.Errorf("edited %+v", edited)
	}
	if res, ok := onePanelPerSave(edited); ok || messageOf(res) != "one panel per save: this save adds or changes 2 panels (a, b); save them one at a time" || res.Refusal != RefusalOnePanel {
		t.Errorf("onePanelPerSave = %+v", res)
	}
	rowOnly := panelChanges{shown: []panelOut{{ID: "R", Type: spec.Row}, {ID: "x", Type: spec.Stat}}}
	if rowOnly.focus() != "x" || (panelChanges{moved: []string{"m", "n"}}).focus() != "n" {
		t.Error("focus skips rows and prefers the last moved panel")
	}
	if got := versionShape(before); got != "3 panels in 1 row" || versionShape(dashboardOf(t, `{"panels":[{"id":"a","type":"text"}]}`)) != "1 panel" {
		t.Errorf("versionShape = %q", got)
	}
	if finishStep("Saved panel 2", edited, 3, "3 panels") != "Saved panel 2, then saved version 3 (3 panels)" || finishStep("x", panelChanges{}, 3, "1 panel") != "Saved version 3 (1 panel)" {
		t.Error("finishStep")
	}
	for _, tc := range []struct {
		progress     dashboards.BuildProgress
		changes      panelChanges
		before, gaps int
		step, msg    string
	}{
		{dashboards.BuildProgress{Panels: 3, PlannedPanels: 4}, panelChanges{edited: 1}, 6, 0,
			"Changed 1 panel in the build (3 in all) (planned 6 -> 4)", fmt.Sprintf(loweredPlanFormat, 6, 4)},
		{dashboards.BuildProgress{Panels: 2, PlannedPanels: 2}, panelChanges{added: &addedPanel{Title: "Errors", Row: "Top"}}, 0, 2,
			"Saved panel 2 of 2: Errors (row Top)", allPanelsBuiltMessage + " The layout has 2 gaps, listed in layout.gaps; you can close one by resending a panel beside it with a larger w or h."},
		{dashboards.BuildProgress{Panels: 2}, panelChanges{moved: []string{"a"}}, 0, 0,
			"Moved 1 panel in the build (2 in all)", "The build holds 2 panels. Add the next one with update_panels, one panel per save, and set finish: true on your last save, or answer with one short sentence and no tool call."},
		{dashboards.BuildProgress{Panels: 1, PlannedPanels: 3}, panelChanges{}, 0, 0,
			"Saved the build (1 panel)", "Panel 1 of 3 saved to the build. Next: add one panel with update_panels, alone in upsert, with row naming its row, and check its queries in the same call. Set finish: true on your last save."},
	} {
		step, msg := buildMessage(tc.progress, tc.changes, tc.before, tc.gaps)
		if step != tc.step || msg != tc.msg {
			t.Errorf("buildMessage(%+v) = %q, %q", tc.progress, step, msg)
		}
	}
	if ids := panelIDsFor(buildSave{raw: []byte(`{"panels":[{"id":"a","panels":[{"id":"b"}]},7]}`)}); fmt.Sprint(ids) != "map[/panels/0:a /panels/0/panels/0:b]" {
		t.Errorf("panelIDsFor = %v", ids)
	}
	if ids := panelIDsFor(buildSave{panelIDs: map[string]string{"/panels/0": "z"}}); ids["/panels/0"] != "z" {
		t.Errorf("panelIDsFor keeps the parsed ids: %v", ids)
	}
	if preferredSpot(json.RawMessage(`{"x":1.5,"y":0}`)) != nil || preferredSpot(json.RawMessage(`[`)) != nil || *preferredSpot(json.RawMessage(`{"x":2,"y":3}`)) != (spec.GridPos{X: 2, Y: 3}) {
		t.Error("preferredSpot takes only whole positions on the grid")
	}
}

func TestALayoutOverItsBudgetDropsRowsThenGapsThenPanels(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 400)
	l := &layoutOut{Rows: []string{long, long}, Gaps: []string{long, long}, Row: &rowLayoutOut{ID: "R", Panels: []string{long, long, long, long, long}}}
	l.fit()
	if !l.Truncated || len(l.Rows) != 0 || len(l.Gaps) != 0 || len(l.Row.Panels) != 3 || layoutSize(l) > maxLayoutBytes {
		t.Errorf("fit = rows %d gaps %d panels %d size %d", len(l.Rows), len(l.Gaps), len(l.Row.Panels), layoutSize(l))
	}
	huge := &layoutOut{Open: strings.Repeat("y", 2*maxLayoutBytes)}
	huge.fit()
	if !huge.Truncated {
		t.Error("a layout that cannot shrink is marked truncated")
	}
	d := dashboardOf(t, layoutBase)
	out := layoutOf(d, "r1", []gap{{Row: "R", Pos: spec.GridPos{X: 12, Y: 5, W: 12, H: 8}}})
	if strings.Join(out.Rows, "|") != `(top level) 1|R "Rows" 1` || out.Row.ID != "R" || out.Open != "R x12 y5 w12 h8" || strings.Join(out.Gaps, "|") != "R x12 y5 w12 h8" {
		t.Errorf("layoutOf = %+v %+v", out, out.Row)
	}
}
