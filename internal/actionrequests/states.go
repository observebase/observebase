package actionrequests

import (
	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/lifecycle"
)

type State string

type Move string

const (
	StateWaiting   State = "waiting"
	StateRunning   State = "running"
	StateSucceeded State = "succeeded"
	StateFailed    State = "failed"
	StateUnknown   State = "unknown"
	StateRejected  State = "rejected"
	StateExpired   State = "expired"

	MovePropose Move = "propose"
	MoveApprove Move = "approve"
	MoveReject  Move = "reject"
	MoveExpire  Move = "expire"
	MoveFinish  Move = "finish"
)

var Machine = lifecycle.Machine[State, Move]{
	Name:     "action request",
	States:   []State{StateWaiting, StateRunning, StateSucceeded, StateFailed, StateUnknown, StateRejected, StateExpired},
	Terminal: []State{StateSucceeded, StateFailed, StateUnknown, StateRejected, StateExpired},
	Meaning: map[State]string{
		StateWaiting:   "The call waits for a user to approve or reject it. Nothing has been sent to the server.",
		StateRunning:   "A user approved the call and it is being sent, once.",
		StateSucceeded: "The server answered that the call worked; the result is kept.",
		StateFailed:    "The call was not sent, or the server answered that it failed.",
		StateUnknown:   "The call was sent and no answer came back, so it may have run. It is never sent again.",
		StateRejected:  "A user rejected the call. It was not sent.",
		StateExpired:   "Nobody decided within an hour. It was not sent.",
	},
	Arrive: map[State]string{
		StateWaiting:   activity.TypeActionRequestOpened,
		StateRunning:   activity.TypeActionRequestApproved,
		StateSucceeded: activity.TypeActionRequestSucceeded,
		StateFailed:    activity.TypeActionRequestFailed,
		StateUnknown:   activity.TypeActionRequestUnknown,
		StateRejected:  activity.TypeActionRequestRejected,
		StateExpired:   activity.TypeActionRequestExpired,
	},
	Moves: []lifecycle.Move[State, Move]{
		{Action: MovePropose, To: []State{StateWaiting}, Who: []lifecycle.Who{lifecycle.Requester}},
		{Action: MoveApprove, From: []State{StateWaiting}, To: []State{StateRunning}, Who: []lifecycle.Who{lifecycle.Editor, lifecycle.Admin}},
		{Action: MoveReject, From: []State{StateWaiting}, To: []State{StateRejected}, Who: []lifecycle.Who{lifecycle.Requester, lifecycle.Editor, lifecycle.Admin}},
		{Action: MoveExpire, From: []State{StateWaiting}, To: []State{StateExpired}, Who: []lifecycle.Who{lifecycle.System}},
		{Action: MoveFinish, From: []State{StateRunning}, To: []State{StateSucceeded, StateFailed, StateUnknown}, Who: []lifecycle.Who{lifecycle.System}},
	},
}
