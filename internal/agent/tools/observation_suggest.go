package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/observations"
)

const (
	nameSuggestBlockChange = "suggest_block_change"

	suggestedChangeNote = "the block stays as it is until a user who can edit accepts the suggestion; answer in one or two sentences what you suggested and why, and name the block by its words, never by an id"

	descSuggestBlockChange = "Suggest new content for a text or panel block, or the removal of a block, for a user who can edit to accept or reject. In a comment or a discussion, suggest. When a user who can edit asks you to change the page, edit it directly with update_block."

	schemaSuggestBlockChange = `{"type":"object","properties":{` + propObservationID + `,` + propBlockID + `,` + propBlockVersion + `,` + propBlockMarkdown + `,` + propBlockPanel + `,` + propBlockVariables + `,` + propBlockFrom + `,` + propBlockTo +
		`,"remove":{"type":"boolean","description":"True suggests removing the block. Send without markdown or panel."}},"required":["observation_id","block_id","version"],"additionalProperties":false}`
)

func init() { registerEntries((*Registry).observationSuggestEntries) }

func (r *Registry) observationSuggestEntries() []entry {
	return []entry{
		{Tool{Name: nameSuggestBlockChange, Description: descSuggestBlockChange, InputSchema: json.RawMessage(schemaSuggestBlockChange), MinRole: auth.RoleViewer}, r.suggestBlockChange},
	}
}

type suggestBlockInput struct {
	ObservationID string              `json:"observation_id"`
	BlockID       string              `json:"block_id"`
	Version       *int                `json:"version"`
	Markdown      *string             `json:"markdown"`
	Panel         json.RawMessage     `json:"panel"`
	Variables     map[string][]string `json:"variables"`
	From          string              `json:"from"`
	To            string              `json:"to"`
	Remove        bool                `json:"remove"`
}

type blockSuggestedOut struct {
	SuggestionID  string `json:"suggestion_id"`
	ObservationID string `json:"observation_id"`
	BlockID       string `json:"block_id"`
	Action        string `json:"action"`
	State         string `json:"state"`
	URL           string `json:"url"`
	Note          string `json:"note"`
}

func (r *Registry) suggestBlockChange(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Observations == nil {
		return Result{}, errObservationsNotConfigured
	}
	var in suggestBlockInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	observationID, res, ok := parseObservationID(in.ObservationID)
	if !ok {
		return res, nil
	}
	blockID, res, ok := parseBlockID(in.BlockID)
	if !ok {
		return res, nil
	}
	content := blockUpdateInput{Markdown: in.Markdown, Panel: in.Panel, Variables: in.Variables, From: in.From, To: in.To}
	switch {
	case in.Version == nil:
		return invalid("version is required; read it with %s", nameGetObservation), nil
	case in.Remove == content.carriesBody():
		return invalid("send markdown for a text block, panel for a panel block, or remove: true, and only one of them"), nil
	}
	runID, err := r.observationRun(ctx)
	if err != nil {
		return Result{}, err
	}
	principal, _ := auth.FromContext(ctx)
	var change observations.BlockChange
	if res, ok, err := r.blockBody(ctx, principal, blockID, content, &change); err != nil || !ok {
		return res, err
	}
	action := observations.SuggestReplace
	if in.Remove {
		action = observations.SuggestRemove
	}
	made, err := r.deps.Observations.SuggestChange(ctx, principal, blockID, observations.ChangeSuggestion{ObservationID: observationID, Version: *in.Version, Action: action, Body: change.Body, RunID: runID})
	if errors.Is(err, observations.ErrNothingToUpdate) {
		return invalid("the block already has this content"), nil
	}
	if err != nil {
		return r.observationFailure(ctx, "Suggested a change", err)
	}
	return success("Suggested a change to block "+made.BlockID, blockSuggestedOut{
		SuggestionID: made.ID, ObservationID: made.ObservationID, BlockID: made.BlockID, Action: string(made.Action), State: string(made.State),
		URL: r.deps.Observations.URL(ctx, made.ObservationID), Note: suggestedChangeNote,
	}), nil
}
