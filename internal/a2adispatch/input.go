package a2adispatch

import (
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/transcript"
)

const definitionKind = "a2a"

func threadOf(run revisions.Run) string {
	if run.ThreadID.Valid {
		return run.ThreadID.String()
	}
	return run.ID.String()
}

func messageOf(run revisions.Run) string {
	switch {
	case run.ThreadMessageID.Valid:
		return run.ThreadMessageID.String()
	case run.MessageID.Valid:
		return run.MessageID.String()
	}
	return run.ID.String()
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func resultOf(req revisions.Request) string {
	switch {
	case req.Source == revisions.SourceSuggest:
		return transcript.ResultProposal
	case req.Investigates() || req.Source == revisions.SourceInvestigate:
		return transcript.ResultAnswer
	}
	return transcript.ResultVersion
}

func runInput(run revisions.Run, req revisions.Request, agent dbsqlc.Agent) transcript.RunInput {
	message := transcript.Message{
		ID: messageOf(run), Author: req.RequestedBy.Name, Kind: "message", CreatedAt: run.CreatedAt.Time.UTC(), Body: req.Prompt,
	}
	cause := transcript.Cause{
		Kind: "message", ContinueNote: req.ContinueNote,
		Pointer: transcript.Pointer{ObservationID: optional(req.ObservationID), BlockID: optional(req.BlockID), ThreadAsk: req.ThreadAsk},
	}
	if req.CustomAgent != nil && req.CustomAgent.TriggerID != "" {
		cause.Kind, message.Kind = "wake", "wake"
		cause.Wake = &transcript.Wake{Trigger: req.CustomAgent.TriggerID, At: message.CreatedAt, Hop: req.CustomAgent.Hop}
	}
	cause.Message = message
	var thread *string
	if run.ThreadID.Valid {
		thread = optional(run.ThreadID.String())
	}
	return transcript.RunInput{
		Version: transcript.Version,
		Run: transcript.Run{
			ID: run.ID.String(), Kind: run.Kind, Intent: run.Intent,
			Place: transcript.Place{ChatID: run.ChatID.String(), ThreadID: thread, MessageID: messageOf(run)},
		},
		Layers: transcript.Layers{
			Definition: transcript.Definition{Kind: definitionKind, Name: agent.Name, Instructions: agent.Instructions.String},
			Cause:      cause,
		},
		Finish: transcript.Finish{Result: resultOf(req), Tool: transcript.EndTool},
	}
}
