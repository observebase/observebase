package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

type suggestedOut struct {
	Suggested bool            `json:"suggested"`
	PanelID   string          `json:"panel_id"`
	Panel     json.RawMessage `json:"panel"`
}

func (r *Registry) suggestPanel(ctx context.Context, principal auth.Principal, run Run, rawSpec json.RawMessage) (Result, error) {
	parsed, err := spec.Parse(rawSpec)
	if err != nil {
		return suggestionFailure(err)
	}
	entry, ok := parsed.FindPanel(run.PanelID)
	if !ok {
		return invalid("keep panel %q in the Spec; this run changes only that panel", run.PanelID), nil
	}
	raw, err := json.Marshal(entry.Panel)
	if err != nil {
		return Result{}, err
	}
	return r.proposePanel(ctx, principal, run, raw)
}

func (r *Registry) proposePanel(ctx context.Context, principal auth.Principal, run Run, raw json.RawMessage) (Result, error) {
	var head struct {
		Type spec.PanelType `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return invalid("the panel must be a JSON object"), nil
	}
	if res, ok := panelStaysPanel(run, head.Type); !ok {
		return res, nil
	}
	candidate, err := spec.ApplyPanelPatch(run.Base, spec.PanelPatch{Upsert: []json.RawMessage{raw}})
	if err != nil {
		return suggestionFailure(err)
	}
	entry, ok := candidate.FindPanel(run.PanelID)
	if !ok {
		return invalid("this run proposes a change to panel %s; the upserted panel must have that id", run.PanelID), nil
	}
	panel, err := json.Marshal(entry.Panel)
	if err != nil {
		return Result{}, err
	}
	if len(panel) > spec.MaxSuggestedPanelBytes {
		return toolError(codeTooLarge, fmt.Sprintf("the panel is %d bytes, over the %d byte limit", len(panel), spec.MaxSuggestedPanelBytes)), nil
	}
	if issues := importOnlyIssues(candidate, run.Base); len(issues) > 0 {
		return suggestionRejected(issues), nil
	}
	if head.Type.IsData() {
		issues, err := r.deps.Runner.CheckPanels(ctx, candidate, Now(ctx), queryproxy.UserFor(principal), []string{run.PanelID})
		if err != nil {
			return Result{}, err
		}
		if len(issues) > 0 {
			blocking, err := r.blockingSuggestionIssues(ctx, run, candidate, issues)
			if err != nil {
				return Result{}, err
			}
			if len(blocking) > 0 {
				return suggestionRejected(blocking), nil
			}
		}
	}
	return success("Proposed a change to panel "+clip(run.PanelID, maxStepNameBytes), suggestedOut{Suggested: true, PanelID: run.PanelID, Panel: panel}), nil
}

func panelStaysPanel(run Run, t spec.PanelType) (Result, bool) {
	if t == spec.Row {
		return invalid("panel %q must stay a panel, not a row", run.PanelID), false
	}
	return Result{}, true
}

func (r *Registry) blockingSuggestionIssues(ctx context.Context, run Run, candidate *spec.Dashboard, issues []spec.Issue) ([]spec.Issue, error) {
	id, err := db.ParseUUID(run.DashboardID)
	if err != nil {
		return nil, fmt.Errorf("run dashboard id: %w", err)
	}
	_, base, err := r.deps.Dashboards.GetVersion(ctx, id, run.ParentVersion)
	if errors.Is(err, dashboards.ErrNotFound) {
		return issues, nil
	}
	if err != nil {
		return nil, err
	}
	_, blocking := dashboards.CarryUnverified(base.Spec, base.Unverified, candidate, issues)
	return blocking, nil
}

func suggestionFailure(err error) (Result, error) {
	var invalidSpec *spec.ValidationError
	if errors.As(err, &invalidSpec) {
		return suggestionRejected(invalidSpec.Issues), nil
	}
	var patchErr *spec.PatchError
	if errors.As(err, &patchErr) {
		return suggestionRejected(patchErr.Issues), nil
	}
	return Result{}, err
}

func suggestionRejected(issues []spec.Issue) Result {
	step := "Suggestion rejected: " + plural(len(issues), "issue", "issues") + issueCodes(issues)
	kept, truncated := fit(slices.Clone(issues), listBudget)
	return failure(step, invalidSpecOut{Code: codeInvalidSpec, Message: invalidSpecMessage, Issues: kept, Truncated: truncated})
}
