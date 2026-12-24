package workspaces

import (
	"slices"

	"github.com/observebase/observebase/internal/lifecycle"
)

type State string

const (
	StateActive    State = "active"
	StateSuspended State = "suspended"
	StateDeleting  State = "deleting"
	StatePurged    State = "purged"
)

type Action string

const (
	ActionCreate  Action = "create"
	ActionRename  Action = "rename"
	ActionSuspend Action = "suspend"
	ActionResume  Action = "resume"
	ActionDelete  Action = "delete"
	ActionPurge   Action = "purge"
)

const (
	EventCreated   = "workspace.create"
	EventUpdated   = "workspace.update"
	EventSuspended = "workspace.suspend"
	EventResumed   = "workspace.resume"
	EventDeleted   = "workspace.delete"
	EventPurged    = "workspace.purge"
)

var Machine = lifecycle.Machine[State, Action]{
	Name:     "workspace",
	States:   []State{StateActive, StateSuspended, StateDeleting, StatePurged},
	Terminal: []State{StatePurged},
	Meaning: map[State]string{
		StateActive:    "Served: its members sign in to it, and its jobs, triggers and webhooks run.",
		StateSuspended: "Not served: requests, jobs and triggers stop, and its data is kept and still pruned.",
		StateDeleting:  "Not served; once every server has stopped serving it, the server deletes its data.",
		StatePurged:    "Its data and its secret keys are gone; its audit events stay until audit retention removes them.",
	},
	Arrive: map[State]string{
		StateActive:    EventCreated,
		StateSuspended: EventSuspended,
		StateDeleting:  EventDeleted,
		StatePurged:    EventPurged,
	},
	Moves: []lifecycle.Move[State, Action]{
		{Action: ActionCreate, To: []State{StateActive}, Who: []lifecycle.Who{lifecycle.InstallManager}},
		{Action: ActionRename, From: []State{StateActive, StateSuspended}, Event: EventUpdated, Who: []lifecycle.Who{lifecycle.InstallManager}},
		{Action: ActionSuspend, From: []State{StateActive}, To: []State{StateSuspended}, Who: []lifecycle.Who{lifecycle.InstallManager}},
		{Action: ActionResume, From: []State{StateSuspended}, To: []State{StateActive}, Event: EventResumed, Who: []lifecycle.Who{lifecycle.InstallManager}},
		{Action: ActionDelete, From: []State{StateActive, StateSuspended}, To: []State{StateDeleting}, Who: []lifecycle.Who{lifecycle.InstallManager}},
		{Action: ActionPurge, From: []State{StateDeleting}, To: []State{StatePurged}, Who: []lifecycle.Who{lifecycle.System}},
	},
}

func Allow(from State, a Action) error {
	if _, ok := Machine.Find(from, a); ok {
		return nil
	}
	return Machine.Refuse(from, a, managesInstall)
}

func EventFor(a Action, to State) string {
	return Machine.EventFor(a, to)
}

func AllowedActions(state State, first bool) []Action {
	allowed := Machine.Allowed(state, managesInstall)
	if first {
		allowed = slices.DeleteFunc(allowed, func(a Action) bool { return a == ActionSuspend || a == ActionDelete })
	}
	if allowed == nil {
		return []Action{}
	}
	return allowed
}

func managesInstall(who lifecycle.Who) bool {
	return who == lifecycle.InstallManager
}
