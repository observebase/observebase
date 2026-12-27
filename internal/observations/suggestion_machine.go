package observations

import (
	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/lifecycle"
)

type SuggestionState string

const (
	SuggestionOpen      SuggestionState = "open"
	SuggestionAccepted  SuggestionState = "accepted"
	SuggestionRejected  SuggestionState = "rejected"
	SuggestionWithdrawn SuggestionState = "withdrawn"
)

type SuggestionAction string

const (
	SuggestionSuggest  SuggestionAction = "suggest"
	SuggestionAccept   SuggestionAction = "accept"
	SuggestionReject   SuggestionAction = "reject"
	SuggestionWithdraw SuggestionAction = "withdraw"
)

var SuggestionMachine = lifecycle.Machine[SuggestionState, SuggestionAction]{
	Name:     "observation_suggestion",
	States:   []SuggestionState{SuggestionOpen, SuggestionAccepted, SuggestionRejected, SuggestionWithdrawn},
	Terminal: []SuggestionState{SuggestionAccepted, SuggestionRejected, SuggestionWithdrawn},
	Meaning: map[SuggestionState]string{
		SuggestionOpen:      "Waiting for an editor; the block is unchanged. It is out of date once the block has a newer version or is gone.",
		SuggestionAccepted:  "An editor accepted it, and the block was changed or removed.",
		SuggestionRejected:  "An editor rejected it; the block is unchanged.",
		SuggestionWithdrawn: "Its author took it back; the block is unchanged.",
	},
	Arrive: map[SuggestionState]string{
		SuggestionOpen:      activity.TypeObservationChangeSuggested,
		SuggestionAccepted:  activity.TypeObservationBlockUpdated,
		SuggestionRejected:  activity.TypeObservationChangeRejected,
		SuggestionWithdrawn: activity.TypeObservationChangeWithdrawn,
	},
	Moves: []lifecycle.Move[SuggestionState, SuggestionAction]{
		{Action: SuggestionSuggest, To: []SuggestionState{SuggestionOpen}, Who: []lifecycle.Who{lifecycle.Commenter}},
		{Action: SuggestionAccept, From: []SuggestionState{SuggestionOpen}, To: []SuggestionState{SuggestionAccepted}, Who: editor},
		{Action: SuggestionReject, From: []SuggestionState{SuggestionOpen}, To: []SuggestionState{SuggestionRejected}, Who: editor},
		{Action: SuggestionWithdraw, From: []SuggestionState{SuggestionOpen}, To: []SuggestionState{SuggestionWithdrawn}, Who: []lifecycle.Who{lifecycle.Requester}},
	},
}
