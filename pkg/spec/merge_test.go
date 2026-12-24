package spec_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

const envVariable = `{"name":"env","type":"custom","options":["prod","staging"]}`

func withVariables(t *testing.T, vars string, panels ...string) *spec.Dashboard {
	t.Helper()
	d, err := spec.Parse([]byte(`{"specVersion":"0","title":"Base","time":{"from":"now-1h","to":"now"},"variables":[` + vars + `],"panels":[` + strings.Join(panels, ",") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func row(id string, y int, kids ...string) string {
	return `{"id":"` + id + `","type":"row","title":"Row","gridPos":{"x":0,"y":` + strconv.Itoa(y) + `,"w":24,"h":1},"panels":[` + strings.Join(kids, ",") + `]}`
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var tree any
	if err := json.Unmarshal(data, &tree); err != nil {
		t.Fatal(err)
	}
	sorted, err := json.Marshal(tree)
	if err != nil {
		t.Fatal(err)
	}
	return sorted
}

func mergeBase(t *testing.T) *spec.Dashboard {
	t.Helper()
	return withVariables(t, envVariable, stat("p_a", 0, 0, 12, 4), stat("p_b", 12, 0, 12, 4), row("r_1", 4, stat("p_c", 0, 5, 12, 4)))
}

func retitle(panel, title string) string {
	return strings.Replace(panel, `"title":"`+strings.ToUpper(panelID(panel))+`"`, `"title":"`+title+`"`, 1)
}

func panelID(panel string) string {
	_, rest, _ := strings.Cut(panel, `"id":"`)
	id, _, _ := strings.Cut(rest, `"`)
	return id
}

func TestMerge3TakesEachSidesOwnChanges(t *testing.T) {
	t.Parallel()
	ours := withVariables(t, `{"name":"region","type":"constant","value":"eu"},`+envVariable,
		retitle(stat("p_a", 0, 0, 12, 4), "Ours"), stat("p_b", 12, 0, 12, 4), row("r_1", 4, stat("p_c", 0, 5, 12, 4)))
	theirs := withVariables(t, envVariable,
		stat("p_a", 0, 0, 12, 4), retitle(stat("p_b", 12, 0, 12, 4), "Theirs"), row("r_1", 4, stat("p_c", 12, 5, 12, 4), stat("p_d", 0, 5, 12, 4)))
	m, err := spec.Merge3(mergeBase(t), ours, theirs)
	if err != nil || len(m.Conflicts) != 0 {
		t.Fatalf("Merge3 = %+v, %v", m, err)
	}
	want := withVariables(t, envVariable+`,{"name":"region","type":"constant","value":"eu"}`,
		retitle(stat("p_a", 0, 0, 12, 4), "Ours"), retitle(stat("p_b", 12, 0, 12, 4), "Theirs"), row("r_1", 4, stat("p_c", 12, 5, 12, 4), stat("p_d", 0, 5, 12, 4)))
	if !reflect.DeepEqual(m.Dashboard, want) {
		t.Errorf("merged %s, want %s", shape(m.Dashboard), shape(want))
	}
	if changes := spec.Diff(want, m.Dashboard); len(changes) != 0 {
		t.Errorf("Diff = %+v", changes)
	}
}

func TestMerge3ReportsConflictsInPanelVariableSettingOrder(t *testing.T) {
	t.Parallel()
	ours := withVariables(t, `{"name":"env","type":"custom","options":["prod"]}`,
		retitle(stat("p_a", 0, 0, 12, 4), "Ours"), row("r_1", 4, stat("p_c", 0, 5, 6, 4)))
	ours.Title = "Ours"
	theirs := withVariables(t, `{"name":"env","type":"custom","options":["dev"]}`,
		retitle(stat("p_a", 0, 0, 12, 4), "Theirs"), retitle(stat("p_b", 12, 0, 12, 4), "Theirs"), row("r_1", 4, stat("p_c", 0, 5, 8, 4)))
	theirs.Title = "Theirs"
	m, err := spec.Merge3(mergeBase(t), ours, theirs)
	want := []spec.Conflict{
		{Kind: spec.UnitPanel, ID: "p_a", Reason: spec.ReasonBothChanged, Message: `panel "p_a" was changed on both sides`},
		{Kind: spec.UnitPanel, ID: "p_c", Reason: spec.ReasonBothChanged, Message: `panel "p_c" was moved to different places on both sides`},
		{Kind: spec.UnitPanel, ID: "p_b", Reason: spec.ReasonChangedAndRemoved, Message: `panel "p_b" was removed on one side and changed on the other`},
		{Kind: spec.UnitVariable, ID: "env", Reason: spec.ReasonBothChanged, Message: `variable "env" was changed on both sides`},
		{Kind: spec.UnitSetting, ID: "title", Reason: spec.ReasonBothChanged, Message: `setting "title" was changed on both sides`},
	}
	if err != nil || m.Dashboard != nil || !reflect.DeepEqual(m.Conflicts, want) {
		t.Errorf("Merge3 = %+v, %v", m, err)
	}

	m, err = spec.Merge3(mergeBase(t), ours, theirs,
		spec.Choice{Kind: spec.UnitPanel, ID: "p_a", Take: spec.SideTheirs},
		spec.Choice{Kind: spec.UnitPanel, ID: "p_b", Take: spec.SideOurs},
		spec.Choice{Kind: spec.UnitPanel, ID: "p_c", Take: spec.SideTheirs},
		spec.Choice{Kind: spec.UnitVariable, ID: "env", Take: spec.SideOurs},
		spec.Choice{Kind: spec.UnitSetting, ID: "title", Take: spec.SideTheirs},
	)
	if err != nil || len(m.Conflicts) != 0 {
		t.Fatalf("Merge3 with choices = %+v, %v", m, err)
	}
	if got := shape(m.Dashboard); got != "p_a(0,0,12,4) r_1(0,4,24,1)[p_c(0,5,8,4)]" || m.Dashboard.Title != "Theirs" || m.Dashboard.Panels[0].Title != "Theirs" {
		t.Errorf("merged %s %q", got, m.Dashboard.Title)
	}
}

func TestMerge3RefusesAChoiceItCannotApply(t *testing.T) {
	t.Parallel()
	base := mergeBase(t)
	_, err := spec.Merge3(base, base, base, spec.Choice{Kind: spec.UnitPanel, ID: "p_a", Take: "both"})
	if err == nil || err.Error() != `spec: choice for panel "p_a" takes unknown side "both"` {
		t.Errorf("unknown side = %v", err)
	}
	_, err = spec.Merge3(base, base, base, spec.Choice{Kind: spec.UnitVariable, ID: "nope", Take: spec.SideOurs})
	if !errors.Is(err, spec.ErrUnknownChoice) || err.Error() != `spec: choice names no panel, variable or setting: variable "nope"` {
		t.Errorf("unknown unit = %v", err)
	}
	_, err = spec.Merge3(base, base, base, spec.Choice{Kind: "folder", ID: "x", Take: spec.SideOurs})
	if !errors.Is(err, spec.ErrUnknownChoice) {
		t.Errorf("unknown kind = %v", err)
	}
}

func TestMerge3DropsAPanelWhoseRowTheOtherSideRemoved(t *testing.T) {
	t.Parallel()
	ours := withVariables(t, envVariable, stat("p_a", 0, 0, 12, 4), stat("p_b", 12, 0, 12, 4), row("r_1", 4, stat("p_c", 0, 5, 12, 4), stat("p_e", 12, 5, 12, 4)))
	theirs := withVariables(t, envVariable, stat("p_a", 0, 0, 12, 4), stat("p_b", 12, 0, 12, 4))
	m, err := spec.Merge3(mergeBase(t), ours, theirs)
	want := []spec.Conflict{{Kind: spec.UnitPanel, ID: "p_e", Reason: spec.ReasonChangedAndRemoved, Message: `panel "p_e" is in row "r_1", which was removed`}}
	if err != nil || !reflect.DeepEqual(m.Conflicts, want) {
		t.Errorf("Merge3 = %+v, %v", m, err)
	}
}

func TestMerge3ReportsAMergeThatNoLongerValidatesAsConflicts(t *testing.T) {
	t.Parallel()
	query := func(panel, q string) string { return strings.Replace(panel, `"query":"up"`, `"query":"`+q+`"`, 1) }
	ours := withVariables(t, envVariable+`,{"name":"pod","type":"query","datasource":"prom","query":"label_values(up{env=\"$env\"}, pod)"}`,
		query(stat("p_a", 0, 0, 12, 4), "up{env=\\\"$env\\\"}"), stat("p_b", 12, 0, 12, 4), row("r_1", 4, stat("p_c", 0, 5, 12, 4)), stat("p_x", 0, 10, 12, 4))
	theirs := withVariables(t, "", stat("p_a", 0, 0, 12, 4), stat("p_b", 12, 0, 12, 4), row("r_1", 4, stat("p_c", 0, 5, 12, 4)), stat("p_y", 6, 10, 12, 4))
	m, err := spec.Merge3(mergeBase(t), ours, theirs)
	want := []spec.Conflict{
		{Kind: spec.UnitPanel, ID: "p_a", Reason: spec.ReasonInvalid, Message: `panel "p_a": query references undeclared variable "env"; declare it in variables or remove the reference`},
		{Kind: spec.UnitPanel, ID: "p_y", Reason: spec.ReasonInvalid, Message: `panel "p_y": panel "p_y" at x6 y10 w12 h4 overlaps panel "p_x" at x0 y10 w12 h4; move or resize "p_y" so they share no grid cell`},
		{Kind: spec.UnitVariable, ID: "pod", Reason: spec.ReasonInvalid, Message: `variable "pod": query references undeclared variable "env"; declare it in variables or remove the reference`},
	}
	if err != nil || m.Dashboard != nil || !reflect.DeepEqual(m.Conflicts, want) {
		t.Errorf("Merge3 =\n%+v, %v\nwant\n%+v", m.Conflicts, err, want)
	}
}

func TestChangesListsEachUnitThatDiffers(t *testing.T) {
	t.Parallel()
	to := withVariables(t, `{"name":"region","type":"constant","value":"eu"},`+envVariable+`,{"name":"zone","type":"constant","value":"a"}`,
		retitle(stat("p_a", 0, 0, 12, 4), "Changed"), row("r_1", 4, stat("p_c", 12, 5, 12, 4)), stat("p_d", 0, 10, 6, 4))
	to.Title = "Renamed"
	from := withVariables(t, envVariable+`,{"name":"region","type":"constant","value":"eu"}`, stat("p_a", 0, 0, 12, 4), stat("p_b", 12, 0, 12, 4), row("r_1", 4, stat("p_c", 0, 5, 12, 4)))
	want := []spec.UnitChange{
		{Kind: spec.UnitPanel, ID: "p_a", Change: spec.ChangeChanged},
		{Kind: spec.UnitPanel, ID: "p_c", Change: spec.ChangeMoved},
		{Kind: spec.UnitPanel, ID: "p_d", Change: spec.ChangeAdded},
		{Kind: spec.UnitPanel, ID: "p_b", Change: spec.ChangeRemoved},
		{Kind: spec.UnitVariable, ID: "region", Change: spec.ChangeMoved},
		{Kind: spec.UnitVariable, ID: "env", Change: spec.ChangeMoved},
		{Kind: spec.UnitVariable, ID: "zone", Change: spec.ChangeAdded},
		{Kind: spec.UnitSetting, ID: "title", Change: spec.ChangeChanged},
	}
	if got := spec.Changes(from, to); !reflect.DeepEqual(got, want) {
		t.Errorf("Changes =\n%+v\nwant\n%+v", got, want)
	}
	if got := spec.Changes(from, from); !reflect.DeepEqual(got, []spec.UnitChange{}) {
		t.Errorf("Changes of the same dashboard = %+v", got)
	}
}

type change struct{ op, path, from, to string }

func changes(cs []spec.Change) []change {
	out := make([]change, len(cs))
	for i, c := range cs {
		out[i] = change{string(c.Op), c.Path, string(c.From), string(c.To)}
	}
	return out
}

func TestDiffMatchesArrayItemsByTheirKeys(t *testing.T) {
	t.Parallel()
	sortBy := func(panel, field string) string {
		return strings.Replace(panel, `"queries"`, `"transform":[{"type":"sortBy","field":"`+field+`"}],"queries"`, 1)
	}
	from := dashboard(t, sortBy(stat("p_a", 0, 0, 12, 4), "x"), stat("p_b", 12, 0, 12, 4), row("r_1", 4, stat("p_c", 0, 5, 12, 4)))
	to := withVariables(t, `{"name":"env","type":"constant","value":"prod"}`,
		row("r_1", 4, strings.Replace(stat("p_c", 0, 5, 12, 4), `[{"query":"up"}]`, `[{"query":"up"},{"ref":"B","query":"down"}]`, 1)),
		strings.Replace(retitle(sortBy(stat("p_a", 0, 0, 12, 4), "y"), "A/~"), `"queries"`, `"overrides":[{"match":{"field":"x"},"unit":"s"}],"queries"`, 1),
		stat("p_d", 12, 0, 6, 4))
	got := changes(spec.Diff(from, to))
	want := []change{
		{"remove", "/panels/p_b", string(mustJSON(t, from.Panels[1])), ""},
		{"add", "/panels/r_1/panels/p_c/queries/B", "", `{"query":"down","ref":"B"}`},
		{"add", "/panels/p_a/overrides/field:x", "", `{"match":{"field":"x"},"unit":"s"}`},
		{"replace", "/panels/p_a/title", `"P_A"`, `"A/~"`},
		{"replace", "/panels/p_a/transform/0/field", `"x"`, `"y"`},
		{"add", "/panels/p_d", "", string(mustJSON(t, to.Panels[2]))},
		{"reorder", "/panels", `["p_a","r_1"]`, `["r_1","p_a"]`},
		{"add", "/variables/env", "", `{"name":"env","type":"constant","value":"prod"}`},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff =\n%+v\nwant\n%+v", got, want)
	}
	back := changes(spec.Diff(to, from))
	if last := back[len(back)-1]; last != (change{"remove", "/variables/env", `{"name":"env","type":"constant","value":"prod"}`, ""}) {
		t.Errorf("reverse Diff ends with %+v", last)
	}
}

func TestDiffReplacesArraysItCannotMatchByKey(t *testing.T) {
	t.Parallel()
	valueMatch := `"overrides":[{"match":{"value":{"reducer":"max","op":"gt","value":1}},"hidden":true}],"queries"`
	from := dashboard(t, stat("p_a", 0, 0, 12, 4))
	to := dashboard(t, strings.Replace(stat("p_a", 0, 0, 12, 4), `"queries"`, valueMatch, 1))
	to.Description = "now described"
	got := changes(spec.Diff(from, to))
	want := []change{
		{"add", "/description", "", `"now described"`},
		{"add", "/panels/p_a/overrides", "", `[{"hidden":true,"match":{"value":{"op":"gt","reducer":"max","value":1}}}]`},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff = %+v", got)
	}
	back := changes(spec.Diff(to, from))
	if len(back) != 2 || back[0].op != "remove" || back[1] != (change{"remove", "/panels/p_a/overrides", want[1].to, ""}) {
		t.Errorf("reverse Diff = %+v", back)
	}
}

func TestDiffKeysQueriesPastTheLettersOnlyByTheirRef(t *testing.T) {
	t.Parallel()
	queries := func(last string) []spec.Query {
		qs := make([]spec.Query, 27)
		for i := range qs {
			qs[i].Query = "up"
		}
		qs[25].Query, qs[26] = last, spec.Query{Ref: "q26", Query: last}
		return qs
	}
	from, to := dashboard(t, stat("p_a", 0, 0, 12, 4)), dashboard(t, stat("p_a", 0, 0, 12, 4))
	from.Panels[0].Queries, to.Panels[0].Queries = queries("up"), queries("down")
	want := []change{
		{"replace", "/panels/p_a/queries/Z/query", `"up"`, `"down"`},
		{"replace", "/panels/p_a/queries/q26/query", `"up"`, `"down"`},
	}
	if got := changes(spec.Diff(from, to)); !reflect.DeepEqual(got, want) {
		t.Errorf("Diff = %+v", got)
	}
}

func TestDiffReplacesAnArrayWhoseItemsHaveNoUsableKey(t *testing.T) {
	t.Parallel()
	unreferenced := func(last string) []spec.Query {
		qs := make([]spec.Query, 27)
		for i := range qs {
			qs[i].Query = "up"
		}
		qs[26].Query = last
		return qs
	}
	from, to := dashboard(t, stat("p_a", 0, 0, 12, 4)), dashboard(t, stat("p_a", 0, 0, 12, 4))
	from.Panels[0].Queries, to.Panels[0].Queries = unreferenced("up"), unreferenced("down")
	if got := changes(spec.Diff(from, to)); len(got) != 1 || got[0].op != "replace" || got[0].path != "/panels/p_a/queries" {
		t.Errorf("Diff of 27 queries without refs = %+v", got)
	}

	from, to = dashboard(t, stat("p_a", 0, 0, 12, 4)), dashboard(t, stat("p_a", 0, 0, 12, 4))
	to.Panels[0].Overrides = []spec.Override{{Match: spec.Match{Field: "x", FieldType: "number"}}}
	if got := changes(spec.Diff(from, to)); len(got) != 1 || got[0].op != "add" || got[0].path != "/panels/p_a/overrides" {
		t.Errorf("Diff of an override matching two ways = %+v", got)
	}

	from, to = dashboard(t, stat("p_a", 0, 0, 12, 4)), dashboard(t, stat("p_a", 0, 0, 12, 4))
	from.Panels = append(from.Panels, from.Panels[0])
	if got := changes(spec.Diff(from, to)); len(got) != 1 || got[0].op != "replace" || got[0].path != "/panels" {
		t.Errorf("Diff of a dashboard with a repeated panel id = %+v", got)
	}
}

func TestDiffPanicsOnADashboardJSONCannotEncode(t *testing.T) {
	t.Parallel()
	d := dashboard(t, stat("p_a", 0, 0, 12, 4))
	nan := math.NaN()
	d.Panels[0].Min = &nan
	defer func() {
		if p, ok := recover().(string); !ok || !strings.HasPrefix(p, "spec: marshal dashboard: ") {
			t.Errorf("Diff panicked with %v", p)
		}
	}()
	spec.Diff(d, d)
}

func TestMerge3OfDashboardsWithoutVariablesAddsNone(t *testing.T) {
	t.Parallel()
	base := dashboard(t, stat("p_a", 0, 0, 12, 4))
	ours := dashboard(t, retitle(stat("p_a", 0, 0, 12, 4), "Ours"))
	m, err := spec.Merge3(base, ours, base)
	if err != nil || len(m.Conflicts) != 0 || !reflect.DeepEqual(m.Dashboard, ours) {
		t.Errorf("Merge3 = %+v, %v", m, err)
	}
}

func TestMerge3NamesTheRowChildThatNoLongerValidates(t *testing.T) {
	t.Parallel()
	ours := withVariables(t, envVariable, stat("p_a", 0, 0, 12, 4), stat("p_b", 12, 0, 12, 4), row("r_1", 4, stat("p_c", 0, 5, 12, 4), stat("p_e", 12, 5, 12, 4)))
	theirs := withVariables(t, envVariable, stat("p_a", 0, 0, 12, 4), stat("p_b", 12, 0, 12, 4), row("r_1", 4, stat("p_c", 0, 5, 12, 4), stat("p_f", 12, 5, 12, 4)))
	m, err := spec.Merge3(mergeBase(t), ours, theirs)
	want := []spec.Conflict{{Kind: spec.UnitPanel, ID: "p_f", Reason: spec.ReasonInvalid,
		Message: `panel "p_f": panel "p_f" at x12 y5 w12 h4 overlaps panel "p_e" at x12 y5 w12 h4; move or resize "p_f" so they share no grid cell`}}
	if err != nil || m.Dashboard != nil || !reflect.DeepEqual(m.Conflicts, want) {
		t.Errorf("Merge3 = %+v, %v", m.Conflicts, err)
	}
}

func TestMerge3ReportsTheLimitsAMergedDashboardBreaksAsSettingConflicts(t *testing.T) {
	t.Parallel()
	side := func(prefix string) *spec.Dashboard {
		vars := []string{envVariable}
		panels := []string{stat("p_a", 0, 0, 12, 4), stat("p_b", 12, 0, 12, 4), row("r_1", 4, stat("p_c", 0, 5, 12, 4))}
		for i := range 110 {
			panels = append(panels, stat(fmt.Sprintf("%s%03d", prefix, i), 0, 10+i, 1, 1))
		}
		for i := range 11 {
			vars = append(vars, fmt.Sprintf(`{"name":"%s%02d","type":"constant","value":"x"}`, prefix, i))
		}
		return withVariables(t, strings.Join(vars, ","), panels...)
	}
	m, err := spec.Merge3(mergeBase(t), side("o"), side("t"))
	slices.SortFunc(m.Conflicts, func(a, b spec.Conflict) int { return strings.Compare(a.ID, b.ID) })
	want := []spec.Conflict{
		{Kind: spec.UnitSetting, ID: "panels", Reason: spec.ReasonInvalid, Message: `setting "panels": maxItems: got 223, want 200`},
		{Kind: spec.UnitSetting, ID: "variables", Reason: spec.ReasonInvalid, Message: `setting "variables": maxItems: got 23, want 20`},
	}
	if err != nil || m.Dashboard != nil || !reflect.DeepEqual(m.Conflicts, want) {
		t.Errorf("Merge3 =\n%+v, %v\nwant\n%+v", m.Conflicts, err, want)
	}
}
