package tools

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/observations"
)

func checkListState(state observations.State) (Result, bool) {
	if state != "" && state != observations.StateOpen && state != observations.StateResolved {
		return invalid("state must be open or resolved"), false
	}
	return Result{}, true
}

type observationListIn struct {
	FolderID          string `json:"folder_id"`
	State             string `json:"state"`
	Title             string `json:"title"`
	Limit             *int   `json:"limit"`
	Cursor            string `json:"cursor"`
	IncludeAgents     bool   `json:"include_agents"`
	IncludeRestricted bool   `json:"include_restricted"`
}

func (in observationListIn) checked() (observations.ListFilter, int, Result, bool) {
	if res, ok := checkLength("title", in.Title, maxNameBytes); !ok {
		return observations.ListFilter{}, 0, res, false
	}
	folderID, res, ok := parseFolderID(in.FolderID)
	if !ok {
		return observations.ListFilter{}, 0, res, false
	}
	filter := observations.ListFilter{FolderID: folderID, State: observations.State(in.State), Query: in.Title, IncludeAgents: in.IncludeAgents}
	if res, ok := checkListState(filter.State); !ok {
		return observations.ListFilter{}, 0, res, false
	}
	limit, res, ok := boundedInt(in.Limit, defaultListObservations, 1, maxListObservations, "limit")
	if !ok {
		return observations.ListFilter{}, 0, res, false
	}
	if res, ok := checkLength("cursor", in.Cursor, maxNameBytes); !ok {
		return observations.ListFilter{}, 0, res, false
	}
	return filter, limit, Result{}, true
}

func (r *Registry) listObservations(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Observations == nil {
		return Result{}, errObservationsNotConfigured
	}
	var in observationListIn
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	filter, limit, res, ok := in.checked()
	if !ok {
		return res, nil
	}
	titles, res, ok, err := r.restrictedTitles(ctx, in.IncludeRestricted)
	if err != nil || !ok {
		return res, err
	}
	principal, _ := auth.FromContext(ctx)
	for {
		listing, err := r.deps.Observations.List(ctx, principal, filter, httpapi.PageRequest{Limit: limit, Cursor: in.Cursor})
		if err != nil {
			return r.observationFailure(ctx, "Listed observations", err)
		}
		titles.restart()
		list, next := listing.Observations, listing.NextCursor
		list = slices.DeleteFunc(list, func(o observations.Observation) bool { return !titles.keep(o.Folder.ID, o.ID) })
		out := observationListOut{Observations: make([]observations.ObservationJSON, len(list)), TotalCount: listing.Total, LeftOut: titles.leftOut, LeftOutWhy: titles.note("observation", "observations")}
		for i, o := range list {
			out.Observations[i] = observations.ObservationOf(o, r.deps.Observations.URL(ctx, o.ID))
		}
		if next != "" {
			out.NextCursor = &next
		}
		kept, cut := fit(out.Observations, listBudget-jsonSize(observationListOut{Observations: []observations.ObservationJSON{}, NextCursor: out.NextCursor, TotalCount: out.TotalCount, LeftOutWhy: out.LeftOutWhy}))
		if !cut || len(list) <= 1 {
			titles.done(ctx)
			return success("Listed "+plural(len(out.Observations), "observation", "observations"), out), nil
		}
		limit = max(len(kept), 1)
	}
}
