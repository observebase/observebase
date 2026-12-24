package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	maxUncovered         = 50
	maxNotes             = 20
	maxStoredInventories = 256
)

var (
	numericPanels = []spec.PanelType{spec.Stat, spec.Gauge, spec.BarGauge, spec.Timeseries}
	legendPanels  = []spec.PanelType{spec.Timeseries, spec.BarChart}
)

type coverage struct {
	Uncovered      []string `json:"uncovered"`
	UncoveredTotal int      `json:"uncovered_total"`
}

type advice struct {
	*coverage
	Notes []string `json:"notes,omitempty"`
}

func adviceFor(doc *spec.Dashboard, inventory []datasource.Family) advice {
	if doc == nil {
		return advice{}
	}
	return adviceAbout(doc, inventory, doc.AllPanels())
}

func adviceAbout(doc *spec.Dashboard, inventory []datasource.Family, noted []spec.PanelEntry) advice {
	var out advice
	if inventory != nil {
		out.coverage = uncoveredBy(doc.AllPanels(), inventory)
	}
	for _, e := range noted {
		out.Notes = append(out.Notes, panelNotes(e.Panel)...)
	}
	out.Notes = out.Notes[:min(len(out.Notes), maxNotes)]
	return out
}

func uncoveredBy(entries []spec.PanelEntry, inventory []datasource.Family) *coverage {
	var texts []string
	for _, e := range entries {
		for _, q := range e.Panel.Queries {
			if q.Query != "" {
				texts = append(texts, q.Query)
			}
		}
	}
	out := &coverage{Uncovered: []string{}}
	for _, f := range inventory {
		if slices.ContainsFunc(texts, func(text string) bool { return queriesFamily(text, f) }) {
			continue
		}
		out.UncoveredTotal++
		if len(out.Uncovered) < maxUncovered {
			out.Uncovered = append(out.Uncovered, clip(f.Name, maxStepNameBytes))
		}
	}
	return out
}

func queriesFamily(text string, f datasource.Family) bool {
	return slices.ContainsFunc(f.SeriesNames(), func(name string) bool { return containsName(text, name) })
}

func containsName(text, name string) bool {
	for from := 0; from < len(text); {
		at := strings.Index(text[from:], name)
		if at < 0 {
			return false
		}
		start, end := from+at, from+at+len(name)
		if (start == 0 || !isNameByte(text[start-1])) && (end == len(text) || !isNameByte(text[end])) {
			return true
		}
		from = start + 1
	}
	return false
}

func isNameByte(c byte) bool {
	return c == '_' || c == ':' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func panelNotes(p *spec.Panel) []string {
	id := clip(p.ID, maxStepNameBytes)
	var notes []string
	if slices.Contains(legendPanels, p.Type) && slices.ContainsFunc(p.Queries, func(q spec.Query) bool { return q.Query != "" && q.Legend == "" }) {
		notes = append(notes, fmt.Sprintf("panel %s has a query with no legend; set legend when it returns several series", id))
	}
	if slices.Contains(numericPanels, p.Type) && p.Unit == "" {
		notes = append(notes, fmt.Sprintf("panel %s is numeric and has no unit", id))
	}
	if p.Type == spec.Stat && p.Description == "" {
		notes = append(notes, fmt.Sprintf("stat panel %s has no description", id))
	}
	return notes
}

var noteableVariables = []spec.VariableType{spec.QueryVariable, spec.CustomVariable, spec.TextboxVariable, spec.IntervalVariable, spec.ConstantVariable}

func (a *advice) noteDroppedVariables(before, after *spec.Dashboard) {
	if before == nil || after == nil {
		return
	}
	for _, v := range after.Variables {
		if len(a.Notes) >= maxNotes {
			return
		}
		if slices.Contains(noteableVariables, v.Type) && referencesVariable(before, v.Name) && !referencesVariable(after, v.Name) {
			a.Notes = append(a.Notes, fmt.Sprintf("variable %s is no longer used by any panel or other variable after this save; remove it or use it again", clip(v.Name, maxStepNameBytes)))
		}
	}
}

func referencesVariable(d *spec.Dashboard, name string) bool {
	rest := *d
	rest.Variables = slices.DeleteFunc(slices.Clone(d.Variables), func(v spec.Variable) bool { return v.Name == name })
	body, err := json.Marshal(rest)
	if err != nil {
		return true
	}
	quoted, err := json.Marshal(name)
	if err != nil {
		return true
	}
	text := string(body)
	return mentionsVariable(text, "${"+name, "}", ":") ||
		mentionsVariable(text, "[["+name, "]]", ":") ||
		mentionsVariable(text, "$"+name, "") ||
		strings.Contains(text, `"repeat":`+string(quoted))
}

func mentionsVariable(text, prefix string, closers ...string) bool {
	for from := 0; from < len(text); {
		at := strings.Index(text[from:], prefix)
		if at < 0 {
			return false
		}
		end := from + at + len(prefix)
		switch {
		case end == len(text):
			return true
		case len(closers) == 0 || closers[0] == "":
			if !isNameByte(text[end]) {
				return true
			}
		case strings.HasPrefix(text[end:], closers[0]) || (len(closers) > 1 && strings.HasPrefix(text[end:], closers[1])):
			return true
		}
		from += at + 1
	}
	return false
}

func withAdvice(ctx context.Context, out savedOut, doc *spec.Dashboard) savedOut {
	inventory, _ := inventories.get(ctx)
	out.advice = adviceFor(doc, inventory)
	body, err := json.Marshal(out.advice)
	if err != nil {
		return out
	}
	var cut bool
	out.Panels, cut = fit(out.Panels, listBudget-len(body))
	out.Truncated = out.Truncated || cut
	return out
}

func buildAdvice(ctx context.Context, out buildOut, doc *spec.Dashboard, saved []string) buildOut {
	inventory, _ := inventories.get(ctx)
	noted := slices.DeleteFunc(doc.AllPanels(), func(e spec.PanelEntry) bool { return !slices.Contains(saved, e.Panel.ID) })
	out.advice = adviceAbout(doc, inventory, noted)
	rest := out
	rest.ChangedPanels, rest.Reverified = nil, nil
	body, err := json.Marshal(rest)
	if err != nil {
		return out
	}
	out.ChangedPanels, _ = fit(out.ChangedPanels, listBudget-len(body))
	changedBody, err := json.Marshal(out.ChangedPanels)
	if err != nil {
		return out
	}
	out.Reverified, _ = fit(out.Reverified, listBudget-len(body)-len(changedBody))
	return out
}

type inventoryStore struct {
	mu       sync.Mutex
	families map[string][]datasource.Family
	order    []string
}

var inventories = &inventoryStore{families: map[string][]datasource.Family{}}

func inventoryKey(ctx context.Context) (string, bool) {
	if run, inRun := RunFrom(ctx); inRun {
		return "run:" + run.RequestID, run.RequestID != ""
	}
	principal, ok := auth.FromContext(ctx)
	return "principal:" + string(principal.Kind) + ":" + principal.ID, ok && principal.ID != ""
}

func (s *inventoryStore) put(ctx context.Context, families []datasource.Family) {
	key, ok := inventoryKey(ctx)
	if !ok {
		return
	}
	if families == nil {
		families = []datasource.Family{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.order = slices.DeleteFunc(s.order, func(k string) bool { return k == key })
	if len(s.order) == maxStoredInventories {
		delete(s.families, s.order[0])
		s.order = s.order[1:]
	}
	s.order = append(s.order, key)
	s.families[key] = families
}

func (s *inventoryStore) get(ctx context.Context) ([]datasource.Family, bool) {
	key, ok := inventoryKey(ctx)
	if !ok {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	families, found := s.families[key]
	return families, found
}
