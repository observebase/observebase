package tools

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/search"
)

const (
	nameFindExisting = "find_existing"

	descFindExisting = "Check what already exists before you build a dashboard or an observation. Pass the request in `ask`, plus the metric names, selectors, services and datasource uids it names when you know them. Returns a verdict (same, related or none) and up to 5 matching dashboards and observations the key may read, each with its grade, its url, its folder, who owns it, when and by whom it last changed, and the signals that matched (title words, metrics, services, selectors, datasources). `same` means one already covers the ask, so point to it instead of building another; `related` means one covers part of it, so say what is missing or build beside it only when the request needs something it lacks. `checked` counts what was compared, and not_indexed counts what could not be compared yet. A build run must call this before it creates anything."

	codeCheckExistingFirst    = "check_existing_first"
	messageCheckExistingFirst = "call find_existing with the request first; it lists dashboards and observations that may already cover it"

	existingPool         = 25
	maxExistingAskBytes  = 2000
	maxExistingItems     = 20
	maxExistingItemBytes = 512
)

var schemaFindExisting = `{"type":"object","properties":{` +
	`"ask":{"type":"string","minLength":1,"maxLength":` + strconv.Itoa(maxExistingAskBytes) + `,"description":"The request in plain words, such as create a dashboard for checkout latency."},` +
	`"metric_names":{"type":"array","maxItems":` + strconv.Itoa(maxExistingItems) + `,"items":{"type":"string"},"description":"Metric names the request names, such as node_cpu_seconds_total."},` +
	`"selectors":{"type":"array","maxItems":` + strconv.Itoa(maxExistingItems) + `,"items":{"type":"string"},"description":"Selectors the request names, such as {service_name=\"checkout\"}."},` +
	`"services":{"type":"array","maxItems":` + strconv.Itoa(maxExistingItems) + `,"items":{"type":"string"},"description":"Services the request names."},` +
	`"datasource_uids":{"type":"array","maxItems":` + strconv.Itoa(maxExistingItems) + `,"items":{"type":"string"},"description":"Datasources the request is about. Default the datasources of the run."},` +
	`"kinds":{"type":"array","maxItems":2,"items":{"type":"string","enum":["dashboard","observation"]},"description":"Only these kinds. Default both."}},` +
	`"required":["ask"],"additionalProperties":false}`

type ExistingCheck struct {
	Matches []ExistingMatch
}

type ExistingMatch struct {
	Kind  string       `json:"kind"`
	ID    string       `json:"id"`
	Grade string       `json:"grade"`
	Why   []search.Why `json:"why,omitempty"`
}

func init() { registerEntries((*Registry).findExistingEntries) }

func (r *Registry) findExistingEntries() []entry {
	return []entry{
		{Tool{Name: nameFindExisting, Description: descFindExisting, InputSchema: json.RawMessage(schemaFindExisting), ReadOnly: true, MinRole: auth.RoleViewer}, r.findExisting},
	}
}

type findExistingInput struct {
	Ask            string   `json:"ask"`
	MetricNames    []string `json:"metric_names"`
	Selectors      []string `json:"selectors"`
	Services       []string `json:"services"`
	DatasourceUIDs []string `json:"datasource_uids"`
	Kinds          []string `json:"kinds"`
}

type existingMatchOut struct {
	Kind      search.Kind      `json:"kind"`
	ID        string           `json:"id"`
	Title     string           `json:"title"`
	URL       string           `json:"url"`
	Folder    *searchFolderOut `json:"folder"`
	Owner     string           `json:"owner"`
	ChangedAt string           `json:"changed_at"`
	ChangedBy string           `json:"changed_by"`
	Grade     search.Grade     `json:"grade"`
	Why       []search.Why     `json:"why"`
}

type existingCheckedOut struct {
	Dashboards   int `json:"dashboards"`
	Observations int `json:"observations"`
	NotIndexed   int `json:"not_indexed"`
}

type findExistingOut struct {
	Verdict search.Grade       `json:"verdict"`
	Matches []existingMatchOut `json:"matches"`
	Checked existingCheckedOut `json:"checked"`
	leftOutOut
}

func (r *Registry) findExisting(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Search == nil {
		return Result{}, errSearchNotConfigured
	}
	var in findExistingInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	kinds, res, ok := in.validate()
	if !ok {
		return res, nil
	}
	run, _ := RunFrom(ctx)
	uids := in.DatasourceUIDs
	if len(uids) == 0 {
		uids = run.Datasources
	}
	titles, res, ok, err := r.restrictedTitles(ctx, false)
	if err != nil || !ok {
		return res, err
	}
	principal, _ := auth.FromContext(ctx)
	found, err := r.deps.Search.Existing(ctx, principal, search.ExistingRequest{
		AskInput: search.AskInput{
			Text:            in.Ask,
			MetricNames:     in.MetricNames,
			Selectors:       in.Selectors,
			Services:        in.Services,
			DatasourceUIDs:  uids,
			DatasourceTypes: r.datasourceTypes(ctx, uids),
		},
		Kinds: kinds,
		Limit: existingPool,
	})
	if err != nil {
		return searchFailure(err)
	}
	found.Matches = keepReadable(titles, found.Matches, func(m search.Match) (string, string) { return m.Folder.ID, m.ID })
	found.Matches = found.Matches[:min(len(found.Matches), search.MaxExistingMatches)]
	titles.done(ctx)
	out := findExistingOut{
		Verdict:    search.GradeNone,
		Matches:    make([]existingMatchOut, 0, len(found.Matches)),
		Checked:    existingCheckedOut{Dashboards: found.Checked.Dashboards, Observations: found.Checked.Observations, NotIndexed: found.Checked.NotIndexed},
		leftOutOut: titles.report("match", "matches"),
	}
	check := &ExistingCheck{Matches: make([]ExistingMatch, 0, len(found.Matches))}
	for _, m := range found.Matches {
		out.Matches = append(out.Matches, existingMatchOf(m))
		check.Matches = append(check.Matches, ExistingMatch{Kind: string(m.Kind), ID: m.ID, Grade: string(m.Grade), Why: m.Why})
	}
	if len(found.Matches) > 0 {
		out.Verdict = found.Matches[0].Grade
	}
	res = success(existingStep(out), out)
	res.Existing = check
	return res, nil
}

func (in findExistingInput) validate() ([]search.Kind, Result, bool) {
	if strings.TrimSpace(in.Ask) == "" {
		return nil, invalid("ask is required"), false
	}
	if res, ok := checkLength("ask", in.Ask, maxExistingAskBytes); !ok {
		return nil, res, false
	}
	for field, items := range map[string][]string{"metric_names": in.MetricNames, "selectors": in.Selectors, "services": in.Services, "datasource_uids": in.DatasourceUIDs} {
		if res, ok := checkItems(field, items); !ok {
			return nil, res, false
		}
	}
	kinds := make([]search.Kind, len(in.Kinds))
	for i, name := range in.Kinds {
		kinds[i] = search.Kind(name)
		if kinds[i] != search.KindDashboard && kinds[i] != search.KindObservation {
			return nil, invalid("kinds must each be dashboard or observation"), false
		}
	}
	return kinds, Result{}, true
}

func existingCheckRefusal(run Run) (Result, bool) {
	if run.Mode == ModeCreate && !run.ExistingChecked && !run.BuildNew {
		return toolError(codeCheckExistingFirst, messageCheckExistingFirst), true
	}
	return Result{}, false
}

func ExistingCheckLapsed(name, code string) bool {
	return name == nameFindExisting && code != codeInvalidRequest
}

func CreatesNew(name string) bool {
	return name == nameCreateDashboard || name == nameCreateObservation
}

func existingStep(out findExistingOut) string {
	if len(out.Matches) == 0 {
		return "Checked what already exists and found nothing like it"
	}
	return "Checked what already exists and found " + plural(len(out.Matches), "match", "matches") + ", the best " + string(out.Verdict)
}

func checkItems(field string, items []string) (Result, bool) {
	if len(items) > maxExistingItems {
		return invalid("%s takes at most %d items", field, maxExistingItems), false
	}
	for _, item := range items {
		if res, ok := checkLength(field, item, maxExistingItemBytes); !ok {
			return res, false
		}
	}
	return Result{}, true
}

func (r *Registry) datasourceTypes(ctx context.Context, uids []string) []string {
	if r.deps.Datasources == nil {
		return nil
	}
	var types []string
	for _, uid := range uids {
		if inst, err := r.deps.Datasources.Describe(ctx, uid); err == nil {
			types = append(types, string(typeOf(inst)))
		}
	}
	return types
}

func existingMatchOf(m search.Match) existingMatchOut {
	out := existingMatchOut{
		Kind:      m.Kind,
		ID:        m.ID,
		Title:     m.Title,
		URL:       m.URL,
		Owner:     m.Owner,
		ChangedAt: m.ChangedAt.UTC().Format(time.RFC3339),
		ChangedBy: m.ChangedBy,
		Grade:     m.Grade,
		Why:       m.Why,
	}
	if m.Folder.ID != "" {
		out.Folder = &searchFolderOut{ID: m.Folder.ID, Title: m.Folder.Title}
	}
	return out
}
