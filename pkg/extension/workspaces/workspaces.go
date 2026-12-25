package workspaces

import (
	"context"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacepath"
	"github.com/observebase/observebase/internal/workspaces"
	"github.com/observebase/observebase/internal/workspacesettings"
)

type (
	Service = workspaces.Service
	State   = workspaces.State
	Action  = workspaces.Action
	Rows    = db.Rows
	Refusal = lifecycle.Refusal
)

const (
	Active    = workspaces.StateActive
	Suspended = workspaces.StateSuspended
	Deleting  = workspaces.StateDeleting

	Rename  = workspaces.ActionRename
	Suspend = workspaces.ActionSuspend
	Resume  = workspaces.ActionResume
	Delete  = workspaces.ActionDelete

	EventCreated = workspaces.EventCreated
	EventUpdated = workspaces.EventUpdated
	EventPurged  = workspaces.EventPurged

	MaxNameRunes = workspacesettings.MaxNameRunes
)

var (
	ErrNotFound    = workspaces.ErrNotFound
	ErrInvalidName = workspacesettings.ErrNameInvalid

	Allow          = workspaces.Allow
	AllowedActions = workspaces.AllowedActions
	EventFor       = workspaces.EventFor
	In             = workspaces.In

	First               = workspace.Default().ID
	ValidSlug           = workspacepath.ValidSlug
	ReservedSettingKeys = workspacesettings.ReservedKeys
)

func IDFrom(ctx context.Context) (uuid.UUID, bool) {
	w, ok := workspace.From(ctx)
	return w.ID, ok
}
