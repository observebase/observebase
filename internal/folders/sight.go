package folders

import (
	"context"
	"errors"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
)

func (a *Access) Sight(p auth.Principal) *actor.Sight {
	return actor.NewSight(func(ctx context.Context) (actor.Reader, error) {
		levels, err := a.Levels(ctx, p)
		if err != nil && !errors.Is(err, ErrForbidden) {
			return actor.Reader{}, err
		}
		id, _ := db.ParseUUID(p.ID)
		return actor.Reader{Kind: string(p.Kind), ID: id, Admin: p.Role.AtLeast(auth.RoleAdmin), Folders: levels.Visible()}, nil
	})
}
