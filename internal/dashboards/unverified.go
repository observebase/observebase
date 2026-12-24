package dashboards

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

type Unverified struct {
	Panels    []UnverifiedPanel    `json:"panels"`
	Variables []UnverifiedVariable `json:"variables"`
}

type UnverifiedPanel struct {
	PanelID string           `json:"panel_id"`
	Issues  []spec.Issue     `json:"issues"`
	Reason  UnverifiedReason `json:"reason,omitempty"`
}

type UnverifiedVariable struct {
	Name   string           `json:"name"`
	Issues []spec.Issue     `json:"issues"`
	Reason UnverifiedReason `json:"reason,omitempty"`
}

func (u Unverified) Empty() bool {
	return len(u.Panels) == 0 && len(u.Variables) == 0
}

func (u Unverified) Shown(provisioned bool) Unverified {
	if !provisioned {
		return u
	}
	onlyEmpty := func(issues []spec.Issue) bool {
		return slices.ContainsFunc(issues, func(is spec.Issue) bool { return is.Code == queryproxy.CodeQueryEmpty }) &&
			!slices.ContainsFunc(issues, func(is spec.Issue) bool { return is.Code != queryproxy.CodeQueryEmpty })
	}
	return Unverified{
		Panels:    slices.DeleteFunc(slices.Clone(u.Panels), func(p UnverifiedPanel) bool { return onlyEmpty(p.Issues) }),
		Variables: slices.DeleteFunc(slices.Clone(u.Variables), func(v UnverifiedVariable) bool { return onlyEmpty(v.Issues) }),
	}
}

func (u Unverified) withEmptyLists() Unverified {
	out := Unverified{Panels: make([]UnverifiedPanel, len(u.Panels)), Variables: make([]UnverifiedVariable, len(u.Variables))}
	for i, p := range u.Panels {
		out.Panels[i] = UnverifiedPanel{PanelID: p.PanelID, Issues: nonNilIssues(p.Issues), Reason: p.Reason}
	}
	for i, v := range u.Variables {
		out.Variables[i] = UnverifiedVariable{Name: v.Name, Issues: nonNilIssues(v.Issues), Reason: v.Reason}
	}
	return out
}

func nonNilIssues(issues []spec.Issue) []spec.Issue {
	if issues == nil {
		return []spec.Issue{}
	}
	return issues
}

func (u Unverified) Panel(id string) (UnverifiedPanel, bool) {
	i := slices.IndexFunc(u.Panels, func(p UnverifiedPanel) bool { return p.PanelID == id })
	if i < 0 {
		return UnverifiedPanel{}, false
	}
	return u.Panels[i], true
}

func (u Unverified) Variable(name string) (UnverifiedVariable, bool) {
	i := slices.IndexFunc(u.Variables, func(v UnverifiedVariable) bool { return v.Name == name })
	if i < 0 {
		return UnverifiedVariable{}, false
	}
	return u.Variables[i], true
}

func UnverifiedOf(d *spec.Dashboard, issues []spec.Issue) (Unverified, []spec.Issue) {
	byPanel := map[string][]spec.Issue{}
	byVariable := map[string][]spec.Issue{}
	var rest []spec.Issue
	entries := d.AllPanels()
	for _, is := range issues {
		if i, ok := variableIndex(is.Path); ok && i < len(d.Variables) {
			name := d.Variables[i].Name
			byVariable[name] = append(byVariable[name], storable(is))
			continue
		}
		if id, ok := owningPanel(entries, is.Path); ok {
			byPanel[id] = append(byPanel[id], storable(is))
			continue
		}
		rest = append(rest, is)
	}
	var out Unverified
	for _, e := range entries {
		if found := byPanel[e.Panel.ID]; len(found) > 0 {
			out.Panels = append(out.Panels, UnverifiedPanel{PanelID: e.Panel.ID, Issues: found})
			delete(byPanel, e.Panel.ID)
		}
	}
	for _, v := range d.Variables {
		if found := byVariable[v.Name]; len(found) > 0 {
			out.Variables = append(out.Variables, UnverifiedVariable{Name: v.Name, Issues: found})
			delete(byVariable, v.Name)
		}
	}
	return out, rest
}

func storable(is spec.Issue) spec.Issue {
	is.Message = strings.ReplaceAll(is.Message, "\x00", "\uFFFD")
	return is
}

func variableIndex(path string) (int, bool) {
	token, ok := strings.CutPrefix(path, "/variables/")
	if !ok {
		return 0, false
	}
	token, _, _ = strings.Cut(token, "/")
	i, err := strconv.Atoi(token)
	if err != nil || i < 0 || strconv.Itoa(i) != token {
		return 0, false
	}
	return i, true
}

func owningPanel(entries []spec.PanelEntry, path string) (string, bool) {
	best, id := -1, ""
	for _, e := range entries {
		if (path == e.Pointer || strings.HasPrefix(path, e.Pointer+"/")) && len(e.Pointer) > best {
			best, id = len(e.Pointer), e.Panel.ID
		}
	}
	return id, best >= 0
}

func CarryUnverified(prev *spec.Dashboard, prevUnverified Unverified, next *spec.Dashboard, issues []spec.Issue) (Unverified, []spec.Issue) {
	failing, blocking := UnverifiedOf(next, issues)
	var carried Unverified
	for _, p := range failing.Panels {
		if _, was := prevUnverified.Panel(p.PanelID); was && prev != nil && panelUnchanged(prev, next, p.PanelID) {
			carried.Panels = append(carried.Panels, p)
			continue
		}
		blocking = append(blocking, p.Issues...)
	}
	for _, v := range failing.Variables {
		if _, was := prevUnverified.Variable(v.Name); was && prev != nil && variableUnchanged(prev, next, v.Name) {
			carried.Variables = append(carried.Variables, v)
			continue
		}
		blocking = append(blocking, v.Issues...)
	}
	slices.SortStableFunc(blocking, func(a, b spec.Issue) int { return strings.Compare(a.Path, b.Path) })
	return carried.because(ReasonCarried), blocking
}

type QueryCheck struct {
	Checked  int
	WithData int
}

func CheckOf(prev, next *spec.Dashboard, u Unverified) QueryCheck {
	changed, _ := ChangedSince(prev, next)
	check := QueryCheck{Checked: len(changed)}
	for _, id := range changed {
		if _, listed := u.Panel(id); !listed {
			check.WithData++
		}
	}
	return check
}

func ChangedSince(prev, next *spec.Dashboard) (panels, variables []string) {
	for _, e := range next.DataPanels() {
		if prev == nil || !panelUnchanged(prev, next, e.Panel.ID) {
			panels = append(panels, e.Panel.ID)
		}
	}
	for _, v := range next.Variables {
		if prev == nil || !variableUnchanged(prev, next, v.Name) {
			variables = append(variables, v.Name)
		}
	}
	return panels, variables
}

func CarryUnchanged(prev *spec.Dashboard, prevUnverified Unverified, next *spec.Dashboard, changedPanels, changedVariables []string) Unverified {
	var carried Unverified
	if prev == nil {
		return carried
	}
	for _, e := range next.DataPanels() {
		was, listed := prevUnverified.Panel(e.Panel.ID)
		if !listed || slices.Contains(changedPanels, e.Panel.ID) {
			continue
		}
		from, ok := prev.FindPanel(e.Panel.ID)
		if !ok {
			continue
		}
		carried.Panels = append(carried.Panels, UnverifiedPanel{PanelID: was.PanelID, Issues: repointed(was.Issues, from.Pointer, e.Pointer), Reason: ReasonCarried})
	}
	for i, v := range next.Variables {
		was, listed := prevUnverified.Variable(v.Name)
		if !listed || slices.Contains(changedVariables, v.Name) {
			continue
		}
		from := slices.IndexFunc(prev.Variables, func(p spec.Variable) bool { return p.Name == v.Name })
		if from < 0 {
			continue
		}
		carried.Variables = append(carried.Variables, UnverifiedVariable{Name: was.Name, Issues: repointed(was.Issues, "/variables/"+strconv.Itoa(from), "/variables/"+strconv.Itoa(i)), Reason: ReasonCarried})
	}
	return carried
}

func repointed(issues []spec.Issue, from, to string) []spec.Issue {
	out := make([]spec.Issue, len(issues))
	for i, is := range issues {
		if rest, ok := strings.CutPrefix(is.Path, from); ok && (rest == "" || strings.HasPrefix(rest, "/")) {
			is.Path = to + rest
		}
		out[i] = is
	}
	return out
}

func needsFullCheck(prev, next *spec.Dashboard) bool {
	if prev.Time != next.Time {
		return true
	}
	return prev.Title != next.Title && usesDashboardMacro(next)
}

func usesDashboardMacro(d *spec.Dashboard) bool {
	for _, e := range d.DataPanels() {
		for _, q := range e.Panel.Queries {
			if !q.IsExpression() && !q.IsDashboardSource() && referencesDashboardMacro(q.Query) {
				return true
			}
		}
	}
	return slices.ContainsFunc(d.Variables, func(v spec.Variable) bool {
		return referencesDashboardMacro(v.Query) || referencesDashboardMacro(v.Regex)
	})
}

func referencesDashboardMacro(text string) bool {
	refs, err := spec.ScanQuery(text)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(spec.FlattenReferences(refs), func(ref spec.Reference) bool {
		return ref.Kind == spec.MacroRef && ref.Name == "__dashboard"
	})
}

func panelUnchanged(prev, next *spec.Dashboard, id string) bool {
	was, ok := prev.FindDataPanel(id)
	if !ok {
		return false
	}
	now, ok := next.FindDataPanel(id)
	if !ok || !queriesUnchanged(prev, was.Panel, next, now.Panel) {
		return false
	}
	wasSource, wasReuses := prev.SourceOf(id)
	nowSource, nowReuses := next.SourceOf(id)
	if wasReuses != nowReuses {
		return false
	}
	return !wasReuses || queriesUnchanged(prev, wasSource.Panel, next, nowSource.Panel)
}

type checkedPanelFields struct {
	Type          spec.PanelType
	TimeFrom      string
	TimeShift     string
	MaxDataPoints int
	Interval      string
}

func checkedFieldsOf(p *spec.Panel) checkedPanelFields {
	return checkedPanelFields{Type: p.Type, TimeFrom: p.TimeFrom, TimeShift: p.TimeShift, MaxDataPoints: p.MaxDataPoints, Interval: p.Interval}
}

func queriesUnchanged(prev *spec.Dashboard, was *spec.Panel, next *spec.Dashboard, now *spec.Panel) bool {
	if checkedFieldsOf(was) != checkedFieldsOf(now) || len(was.Queries) != len(now.Queries) {
		return false
	}
	for j := range was.Queries {
		a, okA := queryKey(was, j)
		b, okB := queryKey(now, j)
		if !okA || !okB || a != b {
			return false
		}
	}
	before, okBefore := reachedByPanel(prev, was)
	after, okAfter := reachedByPanel(next, now)
	return okBefore && okAfter && maps.Equal(before, after)
}

func variableUnchanged(prev, next *spec.Dashboard, name string) bool {
	if !declares(prev, name) || !declares(next, name) {
		return false
	}
	before, okBefore := reached(prev, []string{name}, nil)
	after, okAfter := reached(next, []string{name}, nil)
	return okBefore && okAfter && maps.Equal(before, after)
}

func declares(d *spec.Dashboard, name string) bool {
	return slices.ContainsFunc(d.Variables, func(v spec.Variable) bool { return v.Name == name })
}

func queryKey(p *spec.Panel, j int) (string, bool) {
	q := p.Queries[j]
	q.Ref = p.QueryRef(j)
	q.Datasource = p.QueryDatasource(j)
	raw, err := json.Marshal(q)
	return string(raw), err == nil
}

func reachedByPanel(d *spec.Dashboard, p *spec.Panel) (map[string]string, bool) {
	var names []string
	datasources := map[string]bool{}
	if name, ok := spec.IntervalVariableName(p.Interval); ok {
		names = append(names, name)
	}
	for j, q := range p.Queries {
		if q.IsExpression() || q.IsDashboardSource() {
			continue
		}
		names = append(names, variableNames(q.Query)...)
		if name, ok := spec.IntervalVariableName(q.Interval); ok {
			names = append(names, name)
		}
		datasources[p.QueryDatasource(j)] = true
		if name, ok := spec.DatasourceVariableName(p.QueryDatasource(j)); ok {
			names = append(names, name)
		}
	}
	return reached(d, names, datasources)
}

func reached(d *spec.Dashboard, names []string, datasources map[string]bool) (map[string]string, bool) {
	declared := map[string]*spec.Variable{}
	for i := range d.Variables {
		declared[d.Variables[i].Name] = &d.Variables[i]
	}
	queue := slices.Clone(names)
	someReferenced := slices.ContainsFunc(slices.Collect(maps.Keys(datasources)), isDatasourceReference)
	for _, v := range d.Variables {
		if v.Type.AppliesToQueries() && len(datasources) > 0 && (datasources[v.Datasource] || someReferenced || isDatasourceReference(v.Datasource)) {
			queue = append(queue, v.Name)
		}
	}
	out := map[string]string{}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		v, ok := declared[name]
		if !ok {
			continue
		}
		if _, seen := out[name]; seen {
			continue
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, false
		}
		out[name] = string(raw)
		queue = append(queue, variableNames(v.Query)...)
		queue = append(queue, variableNames(v.Regex)...)
		if ref, ok := spec.DatasourceVariableName(v.Datasource); ok {
			queue = append(queue, ref)
		}
	}
	return out, true
}

func isDatasourceReference(ref string) bool {
	_, ok := spec.DatasourceVariableName(ref)
	return ok
}

func variableNames(text string) []string {
	refs, err := spec.ScanQuery(text)
	if err != nil {
		return nil
	}
	var names []string
	for _, ref := range spec.FlattenReferences(refs) {
		if ref.Kind == spec.VariableRef {
			names = append(names, ref.Name)
		}
	}
	return names
}

type acceptedEmptyKey struct{}

func withAcceptedEmpty(ctx context.Context) context.Context {
	return context.WithValue(ctx, acceptedEmptyKey{}, true)
}

func acceptsEmpty(ctx context.Context) bool {
	accepted, _ := ctx.Value(acceptedEmptyKey{}).(bool)
	return accepted
}

func acceptEmpty(ctx context.Context, d *spec.Dashboard, issues []spec.Issue) ([]spec.Issue, Unverified) {
	if !acceptsEmpty(ctx) {
		return issues, Unverified{}
	}
	empty := slices.DeleteFunc(slices.Clone(issues), func(is spec.Issue) bool { return is.Code != queryproxy.CodeQueryEmpty })
	accepted, _ := UnverifiedOf(d, empty)
	return slices.DeleteFunc(slices.Clone(issues), func(is spec.Issue) bool { return is.Code == queryproxy.CodeQueryEmpty }), accepted.because(ReasonEmpty)
}

func (u Unverified) with(more Unverified) Unverified {
	panels := slices.Clone(u.Panels)
	for _, p := range more.Panels {
		i := slices.IndexFunc(panels, func(q UnverifiedPanel) bool { return q.PanelID == p.PanelID })
		if i < 0 {
			panels = append(panels, p)
			continue
		}
		panels[i].Issues = mergedIssues(panels[i].Issues, p.Issues)
	}
	variables := slices.Clone(u.Variables)
	for _, v := range more.Variables {
		i := slices.IndexFunc(variables, func(q UnverifiedVariable) bool { return q.Name == v.Name })
		if i < 0 {
			variables = append(variables, v)
			continue
		}
		variables[i].Issues = mergedIssues(variables[i].Issues, v.Issues)
	}
	return Unverified{Panels: panels, Variables: variables}
}

func mergedIssues(have, more []spec.Issue) []spec.Issue {
	out := slices.Clone(have)
	for _, is := range more {
		if !slices.Contains(out, is) {
			out = append(out, is)
		}
	}
	return out
}
