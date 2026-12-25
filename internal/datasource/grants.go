package datasource

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/logattrs"
)

type Grants func(ctx context.Context, userID uuid.UUID) (uids []string, err error)

func (r *Registry) GrantWith(grants Grants) {
	if grants != nil {
		r.grants.Store(&grants)
	}
}

func grantable(in Instance) bool {
	return in.Source == SourceApp && in.Audience == AudienceAdmins
}

func (r *Registry) granted(ctx context.Context, a Access, among ...Instance) []string {
	grants := r.grants.Load()
	user := a.By.UserID()
	if grants == nil || a.Reads(AudienceAdmins) || !user.Valid || !a.By.Role.AtLeast(auth.RoleViewer) || !slices.ContainsFunc(among, grantable) {
		return nil
	}
	uids, err := (*grants)(ctx, user.Bytes)
	if err != nil {
		if ctx.Err() == nil {
			r.logger.ErrorContext(ctx, "datasource grants not read, so only Admins read the restricted datasources", logattrs.Failure("datasource_grants_failed", err)...)
		}
		return nil
	}
	var held []string
	for _, in := range among {
		if grantable(in) && slices.Contains(uids, in.UID) {
			held = append(held, in.UID)
		}
	}
	return held
}

func (r *Registry) admits(ctx context.Context, a Access, in Instance) error {
	switch {
	case a.Reads(in.Audience):
		return nil
	case len(r.granted(ctx, a, in)) == 0:
		return a.Refusal(in.Audience)
	case a.Audience == AudienceEveryone:
		return ErrWithheld
	}
	return nil
}

func (r *Registry) GrantedTo(ctx context.Context) []string {
	a, ok := AccessFrom(ctx)
	if !ok || a.Audience == AudienceEveryone {
		return nil
	}
	return r.granted(ctx, a, r.all(ctx)...)
}
