package tools

import (
	"context"
	"encoding/json"

	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/services"
)

const (
	nameCheckChange = "check_change"

	descCheckChange = "Before you merge or deploy a code change, read which services it touches and what is known about them. Give the repository's web address and the changed paths, never the code itself. A service is matched by its links: a link to the repository matches every path, and a link to a folder in it matches the paths below. Each service comes with its owner, the services that call it, its latest alerts, and its runbooks and lessons from past incidents, which get_knowledge reads by their id. unmatched lists the paths that no service links to: nothing is known about them, which does not mean that they are safe. To make a service match, add a link to its code with save_service."

	schemaCheckChange = `{"type":"object","properties":{` +
		`"repository":{"type":"string","minLength":1,"maxLength":2000,"description":"The repository's web address, such as https://git.example.com/acme/shop."},` +
		`"paths":{"type":"array","minItems":1,"maxItems":500,"items":{"type":"string","minLength":1,"maxLength":1000},"description":"The changed files as paths inside the repository. For more than 500, give their folders."}},` +
		`"required":["repository","paths"],"additionalProperties":false}`

	touchedServices   = 20
	touchedPaths      = 20
	touchedAlerts     = 3
	touchedKnowledge  = 10
	touchedNeighbours = 20
)

func init() { registerEntries((*Registry).checkChangeEntries) }

func (r *Registry) checkChangeEntries() []entry {
	return []entry{
		{Tool{Name: nameCheckChange, Description: descCheckChange, InputSchema: json.RawMessage(schemaCheckChange), ReadOnly: true, MinRole: auth.RoleViewer}, r.checkChange},
	}
}

type touchedAlertOut struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	State     string `json:"state"`
	Severity  string `json:"severity"`
	StartedAt string `json:"started_at"`
}

type touchedKnowledgeOut struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
}

type touchedServiceOut struct {
	Service   string                `json:"service"`
	Owner     *services.Owner       `json:"owner"`
	Paths     []string              `json:"paths"`
	PathCount int                   `json:"path_count"`
	CalledBy  []neighbourOut        `json:"called_by"`
	Alerts    []touchedAlertOut     `json:"alerts"`
	Knowledge []touchedKnowledgeOut `json:"knowledge"`
	Truncated bool                  `json:"truncated"`
}

type checkChangeOut struct {
	Services       []touchedServiceOut `json:"services"`
	Unmatched      []string            `json:"unmatched"`
	UnmatchedCount int                 `json:"unmatched_count"`
	Truncated      bool                `json:"truncated"`
}

func (r *Registry) checkChange(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Services == nil || r.deps.Alerts == nil || r.deps.Knowledge == nil {
		return Result{}, errServicesNotConfigured
	}
	var in struct {
		Repository string   `json:"repository"`
		Paths      []string `json:"paths"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	found, err := r.deps.Services.OfCode(ctx, in.Repository, in.Paths)
	if err != nil {
		return serviceFailure(ctx, err)
	}
	out := checkChangeOut{Services: []touchedServiceOut{}, UnmatchedCount: len(found.Unmatched), Truncated: found.Truncated || len(found.Matches) > touchedServices}
	touched := make([]touchedServiceOut, 0, touchedServices)
	for _, match := range found.Matches[:min(len(found.Matches), touchedServices)] {
		one, err := r.touched(ctx, match)
		if err != nil {
			return serviceFailure(ctx, err)
		}
		touched = append(touched, one)
	}
	var cutPaths, cutServices bool
	out.Unmatched, cutPaths = fit(found.Unmatched, listBudget/4)
	out.Services, cutServices = fit(touched, listBudget-jsonSize(out))
	out.Truncated = out.Truncated || cutPaths || cutServices
	return success("Checked a change: it touches "+plural(len(found.Matches), "service", "services"), out), nil
}

func (r *Registry) touched(ctx context.Context, match services.CodeMatch) (touchedServiceOut, error) {
	principal, _ := auth.FromContext(ctx)
	name := match.Service.Name
	service, around, err := r.deps.Services.Named(ctx, name)
	if err != nil {
		return touchedServiceOut{}, err
	}
	fired, err := r.deps.Alerts.List(ctx, alerts.Query{Service: name, Limit: touchedAlerts})
	if err != nil {
		return touchedServiceOut{}, err
	}
	known, err := r.deps.Knowledge.List(ctx, principal, knowledge.ListQuery{Service: name, Limit: touchedKnowledge})
	if err != nil {
		return touchedServiceOut{}, err
	}
	_, callers := around.Around(service.ID)
	out := touchedServiceOut{
		Service: name, Owner: service.Owner, PathCount: len(match.Paths), Paths: match.Paths[:min(len(match.Paths), touchedPaths)],
		CalledBy: neighboursOf(callers[:min(len(callers), touchedNeighbours)]), Alerts: []touchedAlertOut{}, Knowledge: []touchedKnowledgeOut{},
		Truncated: len(match.Paths) > touchedPaths || len(callers) > touchedNeighbours || around.Truncated || fired.Next != nil || known.Next != nil,
	}
	for _, a := range fired.Alerts {
		out.Alerts = append(out.Alerts, touchedAlertOut{ID: a.ID, Title: a.Title, State: a.State, Severity: a.Severity, StartedAt: seconds(a.StartedAt)})
	}
	for _, k := range known.Entries {
		out.Knowledge = append(out.Knowledge, touchedKnowledgeOut{ID: k.ID, Kind: k.Kind, Title: k.Title})
	}
	return out, nil
}
