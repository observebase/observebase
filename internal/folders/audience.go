package folders

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
)

type Audience struct {
	Folders      []pgtype.UUID
	Admin        bool
	ReadsPrivate bool
	ReaderKind   string
	ReaderID     pgtype.UUID
}

func (a Audience) Sight() *actor.Sight {
	reader := actor.Reader{Kind: a.ReaderKind, ID: a.ReaderID, Admin: a.Admin, Folders: a.Folders}
	return actor.NewSight(func(context.Context) (actor.Reader, error) { return reader, nil })
}

func AudienceOf(p auth.Principal, levels Levels) (Audience, error) {
	id, err := db.ParseUUID(p.ID)
	if err != nil {
		return Audience{}, ErrForbidden
	}
	return Audience{
		Folders:      levels.Visible(),
		Admin:        p.Role.AtLeast(auth.RoleAdmin),
		ReadsPrivate: p.Superuser(),
		ReaderKind:   string(p.Kind),
		ReaderID:     id,
	}, nil
}
