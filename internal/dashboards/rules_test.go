package dashboards

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

func statPanel(id, title, query string, x int) spec.Panel {
	return spec.Panel{ID: id, Type: "stat", Title: title, GridPos: spec.GridPos{X: x, W: 6, H: 4}, Datasource: "prom", Queries: []spec.Query{{Query: query}}}
}

func varsBoard(envQuery string, from string, panels ...spec.Panel) *spec.Dashboard {
	return &spec.Dashboard{SpecVersion: "0", Title: "Vars", Time: spec.TimeRange{From: from, To: "now"},
		Variables: []spec.Variable{
			{Name: "env", Type: spec.QueryVariable, Datasource: "prom", Query: envQuery},
			{Name: "pod", Type: spec.QueryVariable, Datasource: "prom", Query: `label_values(up{env="$env"}, pod)`},
		},
		Panels: panels,
	}
}

func issue(path string, code spec.IssueCode) spec.Issue {
	return spec.Issue{Path: path, Code: code, Message: string(code)}
}

func TestChangesFollowTheVariablesAQueryReaches(t *testing.T) {
	t.Parallel()
	p1, p2 := statPanel("p1", "Pods", `up{pod="$pod"}`, 0), statPanel("p2", "Rate", "rate", 6)
	prev := varsBoard("label_values(env)", "now-1h", p1, p2)
	same := varsBoard("label_values(env)", "now-1h", p1, p2)
	same.Title = "Renamed"
	changedEnv := varsBoard("label_values(region)", "now-1h", p1, p2)

	panels, variables := ChangedSince(prev, changedEnv)
	if !reflect.DeepEqual(panels, []string{"p1"}) || !reflect.DeepEqual(variables, []string{"env", "pod"}) {
		t.Errorf("changed = %v %v", panels, variables)
	}
	if panels, variables := ChangedSince(prev, same); panels != nil || variables != nil {
		t.Errorf("a renamed dashboard changed %v %v", panels, variables)
	}
	if panels, variables := ChangedSince(nil, prev); len(panels) != 2 || len(variables) != 2 {
		t.Errorf("everything is new without a parent: %v %v", panels, variables)
	}
	if got := CheckOf(prev, changedEnv, Unverified{Panels: []UnverifiedPanel{{PanelID: "p1"}}}); got != (QueryCheck{Checked: 1}) {
		t.Errorf("check = %+v", got)
	}

	issues := []spec.Issue{issue("/variables/1", queryproxy.CodeVariableFailed), issue("/panels/1/queries/0", queryproxy.CodeQueryEmpty), issue("/time", spec.CodeSchema)}
	listed := Unverified{Panels: []UnverifiedPanel{{PanelID: "p2"}}, Variables: []UnverifiedVariable{{Name: "pod"}}}
	carried, blocking := CarryUnverified(prev, listed, same, issues)
	if got := unverifiedOf(carried); !reflect.DeepEqual(got, []string{"p2 carried", "$pod carried"}) || len(blocking) != 1 || blocking[0].Path != "/time" {
		t.Errorf("carried %v blocking %v", got, blocking)
	}
	carried, blocking = CarryUnverified(prev, listed, changedEnv, issues)
	if got := unverifiedOf(carried); !reflect.DeepEqual(got, []string{"p2 carried"}) || len(blocking) != 2 || blocking[1].Path != "/variables/1" {
		t.Errorf("a changed variable blocks: %v %v", got, blocking)
	}

	stored := Unverified{
		Panels:    []UnverifiedPanel{{PanelID: "p2", Issues: []spec.Issue{issue("/panels/1/queries/0", queryproxy.CodeQueryEmpty), issue("/elsewhere", spec.CodeSchema)}}, {PanelID: "gone"}},
		Variables: []UnverifiedVariable{{Name: "pod", Issues: []spec.Issue{issue("/variables/1", queryproxy.CodeVariableFailed)}}, {Name: "env"}},
	}
	swapped := varsBoard("label_values(env)", "now-1h", p2, p1)
	swapped.Variables = append(swapped.Variables[1:], swapped.Variables[0])
	kept := CarryUnchanged(prev, stored, swapped, nil, []string{"env"})
	if len(kept.Panels) != 1 || kept.Panels[0].Issues[0].Path != "/panels/0/queries/0" || kept.Panels[0].Issues[1].Path != "/elsewhere" ||
		len(kept.Variables) != 1 || kept.Variables[0].Issues[0].Path != "/variables/0" || kept.Variables[0].Reason != ReasonCarried {
		t.Errorf("carried unchanged = %+v", kept)
	}
	if got := CarryUnchanged(nil, stored, swapped, nil, nil); !got.Empty() {
		t.Errorf("no parent carries nothing: %+v", got)
	}

	if v, ok := stored.Variable("pod"); !ok || v.Name != "pod" {
		t.Errorf("Variable(pod) = %v %v", v, ok)
	}
	if _, ok := stored.Variable("nope"); ok {
		t.Error("Variable(nope) found")
	}
	merged := stored.with(Unverified{Panels: []UnverifiedPanel{{PanelID: "p2", Issues: []spec.Issue{issue("/elsewhere", spec.CodeSchema), issue("/new", spec.CodeSchema)}}, {PanelID: "p9"}},
		Variables: []UnverifiedVariable{{Name: "pod", Issues: []spec.Issue{issue("/variables/1", queryproxy.CodeQueryTimeout)}}, {Name: "zone"}}})
	if len(merged.Panels) != 3 || len(merged.Panels[0].Issues) != 3 || len(merged.Variables) != 3 || len(merged.Variables[0].Issues) != 2 {
		t.Errorf("merged = %+v", merged)
	}
	for _, path := range []string{"/variables/x", "/variables/01", "/variables/-1", "/panels/0"} {
		if _, ok := variableIndex(path); ok {
			t.Errorf("variableIndex(%q) found a variable", path)
		}
	}
}

func TestAnUnchangedFailureIsAcceptedOnlyWhenTimeOrASlowVariableExplainsIt(t *testing.T) {
	t.Parallel()
	p1, p2, p3 := statPanel("p1", "Pods", `up{pod="$pod"}`, 0), statPanel("p2", "Rate", "rate", 6), statPanel("p3", "Sum", "sum", 12)
	prev := varsBoard("label_values(env)", "now-1h", p1, p2, p3)
	issues := []spec.Issue{
		issue("/variables/0", queryproxy.CodeQueryTimeout),
		issue("/variables/1", queryproxy.CodeVariableUnresolved),
		issue("/panels/0/queries/0", queryproxy.CodeVariableUnresolved),
		issue("/panels/1/queries/0", queryproxy.CodeQueryEmpty),
		issue("/panels/2/queries/0", queryproxy.CodeQueryInvalid),
	}
	rest, accepted := acceptUnchangedFailures(prev, varsBoard("label_values(env)", "now-1h", p1, p2, p3), issues)
	if got := unverifiedOf(accepted); !reflect.DeepEqual(got, []string{"p1 timeout", "$env timeout", "$pod timeout"}) || len(rest) != 2 {
		t.Errorf("same range: accepted %v, kept %v", got, rest)
	}
	rest, accepted = acceptUnchangedFailures(prev, varsBoard("label_values(env)", "now-24h", p1, p2, p3), issues[3:])
	if got := unverifiedOf(accepted); !reflect.DeepEqual(got, []string{"p2 empty"}) || len(rest) != 1 {
		t.Errorf("a grown range: accepted %v, kept %v", got, rest)
	}
	if rest, accepted := acceptUnchangedFailures(nil, prev, issues); len(rest) != len(issues) || !accepted.Empty() {
		t.Error("a create accepts nothing")
	}
	if rest, accepted := acceptUnchangedFailures(prev, varsBoard("label_values(region)", "now-1h", p1, p2, p3), issues[:3]); len(rest) != 3 || !accepted.Empty() {
		t.Errorf("a changed variable is not accepted: %v", unverifiedOf(accepted))
	}
	failed := []spec.Issue{issue("/panels/0/queries/0", queryproxy.CodeVariableFailed)}
	if rest, _ := acceptUnchangedFailures(prev, prev, failed); len(rest) != 1 {
		t.Error("a failed variable with no slow variable is not accepted")
	}
	if !needsFullCheck(prev, varsBoard("label_values(env)", "now-6h")) {
		t.Error("a time change needs a full check")
	}
	macro := varsBoard("label_values(env)", "now-1h", statPanel("p1", "Pods", `up{dashboard="$__dashboard"}`, 0))
	renamed := *macro
	renamed.Title = "Other"
	if !needsFullCheck(macro, &renamed) {
		t.Error("a title change under $__dashboard needs a full check")
	}
	plain := *prev
	plain.Title = "Other"
	if needsFullCheck(prev, &plain) {
		t.Error("a title change without $__dashboard needs no full check")
	}
	viaVariable := varsBoard(`label_values({dash="${__dashboard}"}, env)`, "now-1h")
	if !usesDashboardMacro(viaVariable) {
		t.Error("a variable query naming $__dashboard uses the macro")
	}
}

func TestAProvisionedDashboardHidesPanelsThatOnlyReturnedNothing(t *testing.T) {
	t.Parallel()
	u := Unverified{
		Panels: []UnverifiedPanel{
			{PanelID: "empty", Issues: []spec.Issue{issue("/panels/0", queryproxy.CodeQueryEmpty)}},
			{PanelID: "mixed", Issues: []spec.Issue{issue("/panels/1", queryproxy.CodeQueryEmpty), issue("/panels/1", queryproxy.CodeQueryTimeout)}},
		},
		Variables: []UnverifiedVariable{{Name: "env", Issues: []spec.Issue{issue("/variables/0", queryproxy.CodeQueryEmpty)}}},
	}
	if got := unverifiedOf(u.Shown(true)); !reflect.DeepEqual(got, []string{"mixed "}) {
		t.Errorf("provisioned = %v", got)
	}
	if got := u.Shown(false); !reflect.DeepEqual(got, u) {
		t.Errorf("a workspace dashboard shows everything: %+v", got)
	}
}

func TestABuildIsDescribedByWhatItChanged(t *testing.T) {
	t.Parallel()
	before := &spec.Dashboard{Title: "Shop", Time: spec.TimeRange{From: "now-1h", To: "now"}, Panels: []spec.Panel{
		statPanel("a", "A", "a", 0), statPanel("b", "B", "b", 6), statPanel("c", "C", "c", 12), statPanel("d", "D", "d", 18),
		statPanel("e", "E", "e", 0), statPanel("f", "F", "f", 0),
	}}
	after := &spec.Dashboard{Title: "Shop", Time: spec.TimeRange{From: "now-1h", To: "now"}, Panels: []spec.Panel{
		statPanel("a", "A2", "a", 0), statPanel("b", "B2", "b2", 6), statPanel("c", "C2", "c", 12), statPanel("d", "D", "d2", 18),
		statPanel("e", "E", "e", 6), statPanel("n1", "", "n", 0), statPanel("n2", "N2", "n", 0),
	}}
	want := []string{`added "n1" and "N2"`, `removed "F"`, `renamed "A" to "A2" and "B" to "B2" and 1 more`, `changed "B2" and "D"`, `moved "E"`}
	if got := changeParts(before, after); !reflect.DeepEqual(got, want) {
		t.Errorf("parts = %q", got)
	}
	shifted := func(row int) []spec.Panel {
		return []spec.Panel{statPanel("a", "A", "a", row), statPanel("b", "B", "b", row), statPanel("c", "C", "c", row), statPanel("d", "D", "d", row), statPanel("e", "E", "e", row)}
	}
	many := &spec.Dashboard{Title: "Shop", Time: before.Time, Panels: append(shifted(6), statPanel("n", "N", "n", 0))}
	if got := changeParts(&spec.Dashboard{Title: "Shop", Time: before.Time, Panels: shifted(0)}, many); !reflect.DeepEqual(got, []string{`added "N"`, "moved 5 panels"}) {
		t.Errorf("many moved panels = %q", got)
	}
	if got := changeSentence([]string{"added x", "removed y"}); got != "Added x; removed y." {
		t.Errorf("sentence = %q", got)
	}
	if got := restoreSentence(3, []string{"removed y"}); got != "Restored version 3 (removed y)." {
		t.Errorf("restore = %q", got)
	}

	settings := func(edit func(d *spec.Dashboard)) []string {
		next := *before
		edit(&next)
		return settingParts(before, &next)
	}
	for _, c := range []struct {
		edit func(d *spec.Dashboard)
		want string
	}{
		{func(d *spec.Dashboard) { d.Title = strings.Repeat("t", 70) }, `renamed the dashboard to "` + strings.Repeat("t", 57) + `..."`},
		{func(d *spec.Dashboard) { d.Description = "x" }, "changed the description"},
		{func(d *spec.Dashboard) { d.Tags = []string{"x"} }, "changed the tags"},
		{func(d *spec.Dashboard) { d.Time.From = "now-2h" }, "changed the time range"},
		{func(d *spec.Dashboard) { d.Variables = []spec.Variable{{Name: "x"}} }, "changed the variables"},
		{func(d *spec.Dashboard) { d.Links = []spec.DashboardLink{{Title: "x"}} }, "changed the links"},
		{func(d *spec.Dashboard) { d.Refresh = "1m" }, "changed the dashboard settings"},
	} {
		if got := settings(c.edit); !reflect.DeepEqual(got, []string{c.want}) {
			t.Errorf("settings = %q, want %q", got, c.want)
		}
	}
	if got := nameList([]string{"a", "b", "c", "d", "e", "f"}); got != `"a", "b", "c", "d" and 2 more` {
		t.Errorf("names = %s", got)
	}
	if got := creationSummary(&spec.Dashboard{}); got != "" {
		t.Errorf("an empty build = %q", got)
	}
	if got := creationSummary(&spec.Dashboard{Panels: []spec.Panel{{Type: spec.Row, Panels: []spec.Panel{{ID: "x", Type: "stat"}}}}}); got != `Built the dashboard with 1 panel: "x".` {
		t.Errorf("one panel in a row = %q", got)
	}
	for _, c := range []struct {
		p    BuildProgress
		want string
	}{
		{BuildProgress{Panels: 2, PlannedPanels: 5}, "2 of 5 panels"},
		{BuildProgress{Panels: 1}, "1 panel"},
		{BuildProgress{Panels: 4, PlannedPanels: 3}, "4 panels"},
	} {
		if got := stoppedSummary(c.p); got != "Saved what the agent built before it stopped: "+c.want {
			t.Errorf("stopped %+v = %q", c.p, got)
		}
	}
	if validatePlannedPanels(1) != nil || validatePlannedPanels(maxPlannedPanels) != nil || validatePlannedPanels(maxPlannedPanels+1) == nil {
		t.Error("planned panels run from 1 to the maximum")
	}
	if got := (BuildProgress{Panels: 5, PlannedPanels: 3}).Pending(); got != 0 {
		t.Errorf("pending = %d", got)
	}
}

func TestErrorsReadAsSentencesAndMapToTheirStatus(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		err  error
		want string
	}{
		{&ConflictError{Latest: 4}, "dashboard has a newer version 4"},
		{&InvalidSpecError{Issues: make([]spec.Issue, 2)}, "spec is invalid: 2 issue(s)"},
		{&InvalidInputError{Message: "bad input"}, "bad input"},
	} {
		if c.err.Error() != c.want {
			t.Errorf("%T = %q", c.err, c.err.Error())
		}
	}
	e := newEnv(t)
	if e.svc.Placement() == nil {
		t.Error("no placement guard")
	}
	for _, c := range []struct {
		err    error
		status int
		body   string
	}{
		{ErrBeingCreated, http.StatusConflict, `{"error":"the agent is still creating this dashboard; try again when it finishes","code":"dashboard_being_created"}`},
		{&InvalidInputError{Message: "bad input"}, http.StatusBadRequest, `{"error":"bad input","code":"invalid_request"}`},
		{ErrUserSessionRequired, http.StatusForbidden, ""},
		{errors.New("boom"), http.StatusInternalServerError, `{"error":"internal error","code":"internal"}`},
	} {
		rec := httptest.NewRecorder()
		c2, _ := gin.CreateTestContext(rec)
		c2.Request = httptest.NewRequest("GET", "/", nil)
		e.svc.Fail(c2, "test", c.err)
		if c.body == "" {
			if rec.Code != c.status {
				t.Errorf("%v = %d", c.err, rec.Code)
			}
			continue
		}
		wantBody(t, rec, c.status, c.body)
	}

	ed := e.user("Ed", auth.RoleEditor)
	id, _ := e.create(ed, e.general, board("Shop", "up", "rate"))
	next := spec.Dashboard{}
	if err := json.Unmarshal([]byte(board("Shop", "up", "rate2", "sum")), &next); err != nil {
		t.Fatal(err)
	}
	check, err := e.svc.CheckProposal(e.ctx(ed), ed, id, 1, &next, true)
	if err != nil || check != (QueryCheck{Checked: 2, WithData: 2}) {
		t.Errorf("proposal check = %+v %v", check, err)
	}
	if _, err := e.svc.CheckProposal(e.ctx(ed), ed, id, 9, &next, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing base = %v", err)
	}
}

func TestAPanelChangesWithTheIntervalAndTheDatasourceItReaches(t *testing.T) {
	t.Parallel()
	board := func(step, stores, filters string) *spec.Dashboard {
		stepped := statPanel("stepped", "Stepped", "up", 0)
		stepped.Interval = "${step}"
		stepped.Queries = append(stepped.Queries,
			spec.Query{Query: "down", Interval: "${step}"},
			spec.Query{Expression: &spec.Expression{Type: spec.ExpressionMath, Math: "$A + $B"}})
		chosen := statPanel("chosen", "Chosen", "up", 6)
		chosen.Datasource = "${store}"
		return &spec.Dashboard{SpecVersion: "0", Title: "Reached", Time: spec.TimeRange{From: "now-1h", To: "now"},
			Variables: []spec.Variable{
				{Name: "step", Type: spec.IntervalVariable, Query: step},
				{Name: "store", Type: spec.DatasourceVariable, Regex: stores},
				{Name: "filters", Type: spec.AdhocVariable, Datasource: "${store}", Label: filters},
			},
			Panels: []spec.Panel{stepped, chosen, statPanel("fixed", "Fixed", "up", 12)},
		}
	}
	prev := board("1m,5m", "prod.*", "Filters")
	for _, c := range []struct {
		name              string
		next              *spec.Dashboard
		panels, variables []string
	}{
		{"nothing", board("1m,5m", "prod.*", "Filters"), nil, nil},
		{"the interval", board("1m,10m", "prod.*", "Filters"), []string{"stepped"}, []string{"step"}},
		{"the datasource", board("1m,5m", "dev.*", "Filters"), []string{"stepped", "chosen", "fixed"}, []string{"store", "filters"}},
		{"a filter that applies to every query", board("1m,5m", "prod.*", "Narrow"), []string{"stepped", "chosen", "fixed"}, []string{"filters"}},
	} {
		if panels, variables := ChangedSince(prev, c.next); !reflect.DeepEqual(panels, c.panels) || !reflect.DeepEqual(variables, c.variables) {
			t.Errorf("changing %s changed panels %v and variables %v, want %v and %v", c.name, panels, variables, c.panels, c.variables)
		}
	}
}

func TestAFolderCursorComesBackWholeAndADamagedOneIsRefused(t *testing.T) {
	t.Parallel()
	folder, err := db.ParseUUID("0190a5c0-0000-7000-8000-00000000abcd")
	if err != nil {
		t.Fatal(err)
	}
	const id = "0190a5c0-0000-7000-8000-00000000abce"
	at := time.Date(2026, 11, 20, 10, 0, 0, 123000, time.UTC)
	whole := encodeFolderCursor(true, false, false, "Checkout", folder, at, id)
	got, err := decodeFolderCursor(whole)
	if err != nil || !got.Personal || got.Own || got.General || got.Title != "Checkout" || got.FolderID != folder || !got.UpdatedAt.Equal(at) || got.ID.String() != id {
		t.Fatalf("decoded %+v, %v", got, err)
	}

	raw, err := base64.RawURLEncoding.DecodeString(whole)
	if err != nil {
		t.Fatal(err)
	}
	edited := func(change func(map[string]any)) string {
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		change(fields)
		out, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(out)
	}
	for name, cursor := range map[string]string{
		"not base64":         "!!",
		"not JSON":           base64.RawURLEncoding.EncodeToString([]byte("x")),
		"no owner":           edited(func(f map[string]any) { delete(f, "o") }),
		"no title":           edited(func(f map[string]any) { delete(f, "t") }),
		"a folder id cut":    edited(func(f map[string]any) { f["f"] = "0190" }),
		"a dashboard id cut": edited(func(f map[string]any) { f["i"] = "0190" }),
	} {
		if _, err := decodeFolderCursor(cursor); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("%s: %v, want ErrInvalidCursor", name, err)
		}
	}
}
