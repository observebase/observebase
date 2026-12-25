package users

import (
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/lifecycle"
)

type State string

const (
	StateInvited     State = "invited"
	StateActive      State = "active"
	StateDeactivated State = "deactivated"
	StateRemoved     State = "removed"
)

type Action string

const (
	ActionInvite     Action = "invite"
	ActionWithdraw   Action = "withdraw"
	ActionJoin       Action = "join"
	ActionProvision  Action = "provision"
	ActionIdentify   Action = "change_identity"
	ActionSetRole    Action = "set_role"
	ActionSignOut    Action = "sign_out"
	ActionDeactivate Action = "deactivate"
	ActionReactivate Action = "reactivate"
	ActionRemove     Action = "remove"
)

const eventSignedIn = "auth.login"

var UserMachine = lifecycle.Machine[State, Action]{
	Name:     "user",
	States:   []State{StateInvited, StateActive, StateDeactivated, StateRemoved},
	Terminal: []State{StateRemoved},
	Meaning: map[State]string{
		StateInvited:     "An Admin invited the email and nobody has signed in with it; listed by `GET /invites`, not by `GET /users`.",
		StateActive:      "Can sign in and work.",
		StateDeactivated: "Cannot sign in; their sessions and connected agents are gone and their work is kept.",
		StateRemoved:     "The invite was withdrawn, or the deactivated user and their My Dashboards were deleted.",
	},
	Arrive: map[State]string{
		StateInvited:     activity.TypeUserInvited,
		StateActive:      eventSignedIn,
		StateDeactivated: activity.TypeUserDeactivated,
		StateRemoved:     activity.TypeUserRemoved,
	},
	Moves: []lifecycle.Move[State, Action]{
		{Action: ActionInvite, To: []State{StateInvited}, Who: []lifecycle.Who{lifecycle.Admin}},
		{Action: ActionInvite, From: []State{StateInvited}, Event: activity.TypeUserInviteUpdated, Who: []lifecycle.Who{lifecycle.Admin}},
		{Action: ActionWithdraw, From: []State{StateInvited}, To: []State{StateRemoved}, Event: activity.TypeUserInviteWithdrawn, Who: []lifecycle.Who{lifecycle.Admin}},
		{Action: ActionJoin, To: []State{StateActive}, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionJoin, From: []State{StateInvited}, To: []State{StateActive}, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionProvision, To: []State{StateActive}, Event: activity.TypeUserProvisioned, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionProvision, From: []State{StateInvited}, To: []State{StateActive}, Event: activity.TypeUserProvisioned, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionIdentify, From: []State{StateActive, StateDeactivated}, Event: activity.TypeUserIdentityChanged, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionSetRole, From: []State{StateActive, StateDeactivated}, Event: activity.TypeUserRoleChanged, Who: []lifecycle.Who{lifecycle.Admin}},
		{Action: ActionSignOut, From: []State{StateActive}, Event: activity.TypeUserSignedOutEverywhere, Who: []lifecycle.Who{lifecycle.InstallManager}},
		{Action: ActionDeactivate, From: []State{StateActive}, To: []State{StateDeactivated}, Who: []lifecycle.Who{lifecycle.InstallManager}},
		{Action: ActionReactivate, From: []State{StateDeactivated}, To: []State{StateActive}, Event: activity.TypeUserReactivated, Who: []lifecycle.Who{lifecycle.InstallManager}},
		{Action: ActionRemove, From: []State{StateDeactivated}, To: []State{StateRemoved}, Who: []lifecycle.Who{lifecycle.InstallManager}},
	},
}

type facts struct {
	state      State
	roleLocked bool
	self       bool
	superuser  bool
	caller     auth.Principal
}

func stateOf(deactivatedAt pgtype.Timestamptz) State {
	if deactivatedAt.Valid {
		return StateDeactivated
	}
	return StateActive
}

func factsOf(caller auth.Principal, id pgtype.UUID, source auth.RoleSource, deactivatedAt pgtype.Timestamptz, superuser bool) facts {
	return facts{state: stateOf(deactivatedAt), roleLocked: source.Locked(), self: caller.ID == id.String(), superuser: superuser, caller: caller}
}

func factsElsewhere(caller auth.Principal, id pgtype.UUID, deactivatedAt pgtype.Timestamptz, superuser bool) facts {
	f := factsOf(caller, id, auth.SourceManual, deactivatedAt, superuser)
	f.roleLocked = true
	return f
}

func (f facts) can(w lifecycle.Who) bool {
	if f.caller.Kind != auth.KindUser {
		return false
	}
	switch w {
	case lifecycle.Admin:
		return f.caller.Role.AtLeast(auth.RoleAdmin)
	case lifecycle.InstallManager:
		return f.caller.ManagesInstall
	}
	return false
}

func (f facts) blocked(a Action) bool {
	switch a {
	case ActionSetRole:
		return f.roleLocked
	case ActionDeactivate:
		return f.self || f.beyondCaller()
	case ActionSignOut, ActionReactivate, ActionRemove:
		return f.beyondCaller()
	}
	return false
}

func (f facts) beyondCaller() bool {
	return f.superuser && !f.caller.InstallSuperuser
}

func allowedActions(f facts) []Action {
	return slices.DeleteFunc(UserMachine.Allowed(f.state, f.can), f.blocked)
}
