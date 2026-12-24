package spec_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

const statQuery = `"datasource":"prom","queries":[{"query":"up"}]`

func stat(id string, x, y, w, h int) string {
	return fmt.Sprintf(`{"id":%q,"type":"stat","title":%q,"gridPos":{"x":%d,"y":%d,"w":%d,"h":%d},%s}`, id, strings.ToUpper(id), x, y, w, h, statQuery)
}

func dashboard(t *testing.T, panels ...string) *spec.Dashboard {
	t.Helper()
	d, err := spec.Parse([]byte(`{"specVersion":"0","title":"Base","time":{"from":"now-1h","to":"now"},"panels":[` + strings.Join(panels, ",") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func patchBase(t *testing.T) *spec.Dashboard {
	t.Helper()
	return dashboard(t,
		stat("p_a", 0, 0, 12, 4),
		stat("p_b", 12, 0, 12, 4),
		`{"id":"r_1","type":"row","title":"One","gridPos":{"x":0,"y":4,"w":24,"h":1},"panels":[`+stat("p_c", 0, 5, 12, 4)+`]}`,
		`{"id":"r_2","type":"row","title":"Two","gridPos":{"x":0,"y":9,"w":24,"h":1}}`,
	)
}

func shape(d *spec.Dashboard) string {
	var parts []string
	for _, p := range d.Panels {
		part := fmt.Sprintf("%s(%d,%d,%d,%d)", p.ID, p.GridPos.X, p.GridPos.Y, p.GridPos.W, p.GridPos.H)
		if len(p.Panels) > 0 {
			var kids []string
			for _, c := range p.Panels {
				kids = append(kids, fmt.Sprintf("%s(%d,%d,%d,%d)", c.ID, c.GridPos.X, c.GridPos.Y, c.GridPos.W, c.GridPos.H))
			}
			part += "[" + strings.Join(kids, " ") + "]"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

func raws(items ...string) []json.RawMessage {
	out := make([]json.RawMessage, len(items))
	for i, s := range items {
		out[i] = json.RawMessage(s)
	}
	return out
}

func ptr[T any](v T) *T { return &v }

func patchIssues(t *testing.T, err error) []spec.Issue {
	t.Helper()
	var pe *spec.PatchError
	if !errors.As(err, &pe) {
		t.Fatalf("error %v is not a *spec.PatchError", err)
	}
	return pe.Issues
}

func schemaIssue(path, message string) spec.Issue {
	return spec.Issue{Path: path, Code: spec.CodeSchema, Message: message}
}

func TestAPatchThatChangesNothingIsRefused(t *testing.T) {
	t.Parallel()
	for _, p := range []spec.PanelPatch{{}, {Dashboard: &spec.DashboardFields{}}} {
		_, err := spec.ApplyPanelPatch(patchBase(t), p)
		want := "spec: 1 issue(s): the patch changes nothing; send at least one of upsert, delete, layout, variables or dashboard with a value"
		if err == nil || err.Error() != want {
			t.Errorf("ApplyPanelPatch(%+v) = %v", p, err)
		}
	}
}

func TestAPatchWithAMalformedShapeIsRefusedBeforeItIsApplied(t *testing.T) {
	t.Parallel()
	p := spec.PanelPatch{
		Upsert: raws(stat("p_n", 0, 20, 6, 4), `[1]`, stat("p_a", 0, 0, 12, 4), `{"title":"x"}`, `{"id":"p_x"`, stat("p_n", 6, 20, 6, 4)),
		Delete: []string{"p_a", "p_b", "p_b"},
		Layout: []spec.PanelPlacement{
			{ID: "p_b", GridPos: json.RawMessage(`{"x":0,"y":0,"w":30,"h":4}`)},
			{ID: "p_b"},
			{ID: "p_c", GridPos: json.RawMessage(`{"x":0.5,"y":0,"w":3,"h":4,"z":1}`)},
			{ID: "r_1", GridPos: json.RawMessage(`{"x":`)},
		},
	}
	_, err := spec.ApplyPanelPatch(patchBase(t), p)
	want := []spec.Issue{
		schemaIssue("/upsert/1", "a panel must be a JSON object"),
		schemaIssue("/upsert/3/id", "every upserted panel needs a non-empty string id"),
		{Path: "/upsert/4", Code: spec.CodeMalformedJSON, Message: "invalid JSON near byte offset 11: unexpected end of JSON input"},
		schemaIssue("/upsert/5", `panel "p_n" appears more than once in upsert`),
		schemaIssue("/delete/2", `panel "p_b" appears more than once in delete`),
		schemaIssue("/layout/1", `panel "p_b" appears more than once in layout`),
		schemaIssue("/delete/0", `panel "p_a" is both upserted and deleted`),
		schemaIssue("/layout/0/gridPos/w", "maximum: got 30, want 24"),
		schemaIssue("/layout/2/gridPos", "additional properties 'z' not allowed"),
		schemaIssue("/layout/2/gridPos/x", "got number, want integer"),
		{Path: "/layout/3/gridPos", Code: spec.CodeMalformedJSON, Message: "invalid JSON near byte offset 5: unexpected EOF"},
	}
	if got := patchIssues(t, err); !reflect.DeepEqual(got, want) {
		t.Errorf("issues =\n%+v\nwant\n%+v", got, want)
	}
}

func TestUpsertReplacesAPanelKeepingItsPlaceAndAppendsANewOne(t *testing.T) {
	t.Parallel()
	d, err := spec.ApplyPanelPatch(patchBase(t), spec.PanelPatch{Upsert: raws(
		`{"id":"p_c","type":"stat","title":"Changed",`+statQuery+`}`,
		stat("p_new", 0, 10, 6, 4),
		`{"id":"r_3","type":"row","title":"Three","gridPos":{"x":0,"y":14,"w":24,"h":1},"panels":[`+stat("p_kid", 0, 15, 6, 4)+`]}`,
	)})
	if err != nil {
		t.Fatal(err)
	}
	if got := shape(d); got != "p_a(0,0,12,4) p_b(12,0,12,4) r_1(0,4,24,1)[p_c(0,5,12,4)] r_2(0,9,24,1) p_new(0,10,6,4) r_3(0,14,24,1)[p_kid(0,15,6,4)]" {
		t.Errorf("layout = %s", got)
	}
	if d.Panels[2].Panels[0].Title != "Changed" {
		t.Errorf("p_c = %+v", d.Panels[2].Panels[0])
	}
	d, err = spec.ApplyPanelPatch(patchBase(t), spec.PanelPatch{Upsert: raws(`{"id":"r_2","type":"row","title":"Two","panels":[` + stat("p_kid", 0, 10, 6, 4) + `]}`)})
	if err != nil || shape(d) != "p_a(0,0,12,4) p_b(12,0,12,4) r_1(0,4,24,1)[p_c(0,5,12,4)] r_2(0,9,24,1)[p_kid(0,10,6,4)]" {
		t.Errorf("children for an empty row = %v, %v", err, d)
	}
}

func TestUpsertRefusesChildrenOnARowThatHasThemOrOnAPanel(t *testing.T) {
	t.Parallel()
	_, err := spec.ApplyPanelPatch(patchBase(t), spec.PanelPatch{Upsert: raws(
		`{"id":"r_1","type":"row","title":"One","panels":[]}`,
		`{"id":"p_a","type":"stat","title":"A",`+statQuery+`,"panels":[]}`,
	)})
	want := []spec.Issue{
		schemaIssue("/upsert/0/panels", `row "r_1" already has panels; upsert each child by its own id, or place new ones in the row with layout`),
		schemaIssue("/upsert/1/panels", `panel "p_a" is not a row and cannot carry panels`),
	}
	if got := patchIssues(t, err); !reflect.DeepEqual(got, want) {
		t.Errorf("issues = %+v", got)
	}
}

func TestDeleteRemovesPanelsAndARowOnlyWithAllItsChildren(t *testing.T) {
	t.Parallel()
	_, err := spec.ApplyPanelPatch(patchBase(t), spec.PanelPatch{Delete: []string{"r_1", "p_gone"}})
	want := []spec.Issue{
		schemaIssue("/delete/0", `row "r_1" holds panel "p_c"; delete every child of a row in the same call`),
		schemaIssue("/delete/1", `no panel with id "p_gone" to delete`),
	}
	if got := patchIssues(t, err); !reflect.DeepEqual(got, want) {
		t.Errorf("issues = %+v", got)
	}
	cases := map[string]string{
		"p_c,p_b":     "p_a(0,0,12,4) r_1(0,4,24,1) r_2(0,9,24,1)",
		"r_1,p_c,r_2": "p_a(0,0,12,4) p_b(12,0,12,4)",
	}
	for ids, want := range cases {
		d, err := spec.ApplyPanelPatch(patchBase(t), spec.PanelPatch{Delete: strings.Split(ids, ",")})
		if err != nil || shape(d) != want {
			t.Errorf("delete %s = %v, %v", ids, err, d)
		}
	}
	d, err := spec.ApplyPanelPatch(patchBase(t), spec.PanelPatch{Delete: []string{"p_c"}})
	emptied := dashboard(t, stat("p_a", 0, 0, 12, 4), stat("p_b", 12, 0, 12, 4),
		`{"id":"r_1","type":"row","title":"One","gridPos":{"x":0,"y":4,"w":24,"h":1}}`,
		`{"id":"r_2","type":"row","title":"Two","gridPos":{"x":0,"y":9,"w":24,"h":1}}`)
	if err != nil || !reflect.DeepEqual(d, emptied) {
		t.Errorf("deleting the last child = %v, %s", err, shape(d))
	}
}

func TestLayoutMovesPanelsBetweenRowsAndTheTopLevel(t *testing.T) {
	t.Parallel()
	cases := []struct {
		layout []spec.PanelPlacement
		want   string
	}{
		{[]spec.PanelPlacement{{ID: "p_b", GridPos: json.RawMessage(`{"x":12,"y":10,"w":12,"h":4}`), Row: ptr("r_2")}}, "p_a(0,0,12,4) r_1(0,4,24,1)[p_c(0,5,12,4)] r_2(0,9,24,1)[p_b(12,10,12,4)]"},
		{[]spec.PanelPlacement{{ID: "p_c", GridPos: json.RawMessage(`{"x":12,"y":5,"w":12,"h":4}`), Row: ptr("r_1")}}, "p_a(0,0,12,4) p_b(12,0,12,4) r_1(0,4,24,1)[p_c(12,5,12,4)] r_2(0,9,24,1)"},
		{[]spec.PanelPlacement{{ID: "p_c", GridPos: json.RawMessage(`{"x":0,"y":20,"w":6,"h":4}`), Row: ptr("")}}, "p_a(0,0,12,4) p_b(12,0,12,4) r_1(0,4,24,1) r_2(0,9,24,1) p_c(0,20,6,4)"},
		{[]spec.PanelPlacement{{ID: "p_a", Row: ptr("")}}, "p_a(0,0,12,4) p_b(12,0,12,4) r_1(0,4,24,1)[p_c(0,5,12,4)] r_2(0,9,24,1)"},
	}
	for _, c := range cases {
		d, err := spec.ApplyPanelPatch(patchBase(t), spec.PanelPatch{Layout: c.layout})
		if err != nil || shape(d) != c.want {
			t.Errorf("layout %+v = %v, %v", c.layout, err, d)
		}
	}
	_, err := spec.ApplyPanelPatch(patchBase(t), spec.PanelPatch{Layout: []spec.PanelPlacement{
		{ID: "p_gone"}, {ID: "p_a", Row: ptr("r_9")}, {ID: "p_b", Row: ptr("p_c")}, {ID: "r_2", Row: ptr("r_1")},
	}})
	want := []spec.Issue{
		schemaIssue("/layout/0", `no panel with id "p_gone" to place`),
		schemaIssue("/layout/1/row", `no row with id "r_9" to place the panel in`),
		schemaIssue("/layout/2/row", `panel "p_c" is not a row`),
		schemaIssue("/layout/3/row", "a row cannot be placed inside another row"),
	}
	if got := patchIssues(t, err); !reflect.DeepEqual(got, want) {
		t.Errorf("issues = %+v", got)
	}
}

func TestAnOverlapIsReportedAtThePatchedPanel(t *testing.T) {
	t.Parallel()
	_, err := spec.ApplyPanelPatch(patchBase(t), spec.PanelPatch{Layout: []spec.PanelPlacement{{ID: "p_a", GridPos: json.RawMessage(`{"x":6,"y":0,"w":12,"h":4}`)}}})
	var pe *spec.PatchError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v", err)
	}
	want := []spec.Issue{{Path: "/panels/0/gridPos", Code: spec.CodeGridOverlap,
		Message: `panel "p_a" at x6 y0 w12 h4 overlaps panel "p_b" at x12 y0 w12 h4; move or resize "p_a" so they share no grid cell`}}
	ids := map[string]string{"/panels/0": "p_a", "/panels/1": "p_b", "/panels/2": "r_1", "/panels/2/panels/0": "p_c", "/panels/3": "r_2"}
	if !reflect.DeepEqual(pe.Issues, want) || !reflect.DeepEqual(pe.PanelIDs, ids) {
		t.Errorf("PatchError = %+v", pe)
	}
	_, err = spec.Parse([]byte(`{"specVersion":"0","title":"T","time":{"from":"now-1h","to":"now"},"panels":[` + stat("p_a", 6, 0, 12, 4) + "," + stat("p_b", 12, 0, 12, 4) + `]}`))
	if got := issuesOf(t, err); got[0].Path != "/panels/1/gridPos" {
		t.Errorf("without a patch the later panel is blamed: %+v", got)
	}
}

func TestAPatchSetsVariablesAndDashboardFields(t *testing.T) {
	t.Parallel()
	d, err := spec.ApplyPanelPatch(patchBase(t), spec.PanelPatch{
		Variables: json.RawMessage(`[{"name":"env","type":"custom","options":["prod"]}]`),
		Dashboard: &spec.DashboardFields{
			Time:  json.RawMessage(`{"from":"now-6h","to":"now"}`),
			Title: json.RawMessage(`"Renamed"`),
			Tags:  json.RawMessage(`["shop"]`),
			Links: json.RawMessage(`[{"title":"Docs","url":"https://example.com"}]`),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Renamed" || d.Time != (spec.TimeRange{From: "now-6h", To: "now"}) || len(d.Tags) != 1 || len(d.Links) != 1 || d.Variables[0].Name != "env" {
		t.Errorf("dashboard = %+v", d)
	}
	_, err = spec.ApplyPanelPatch(patchBase(t), spec.PanelPatch{Variables: json.RawMessage(`[`), Dashboard: &spec.DashboardFields{Title: json.RawMessage(`"a"`)}})
	if got := patchIssues(t, err); len(got) != 1 || got[0].Path != "/variables" {
		t.Errorf("issues = %+v", got)
	}
	_, err = spec.ApplyPanelPatch(patchBase(t), spec.PanelPatch{Dashboard: &spec.DashboardFields{Title: json.RawMessage(`"a"`), Tags: json.RawMessage(`"\ud800"`)}})
	if got := patchIssues(t, err); len(got) != 1 || got[0].Path != "/dashboard/tags" || got[0].Code != spec.CodeMalformedJSON {
		t.Errorf("issues = %+v", got)
	}
}
