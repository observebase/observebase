package auth

import (
	"context"

	"github.com/observebase/observebase/internal/forbidden"
)

type RoleGrant struct {
	By     Principal
	UserID string
	From   Role
	To     Role
}

type RoleGuard func(ctx context.Context, grant RoleGrant) error

type RoleRefusedError struct {
	NeededRole Role
}

func (e *RoleRefusedError) Error() string {
	return "this role change needs the role " + string(e.NeededRole)
}

func (e *RoleRefusedError) Answer(caller Principal) forbidden.Body {
	return forbidden.NeedsRole(string(neededRole(caller, e.NeededRole)))
}

func allowRoles(context.Context, RoleGrant) error { return nil }

func (s *Service) allowRole(ctx context.Context, grant RoleGrant) error {
	if err := onlySuperusersGrantAuditor(grant); err != nil {
		return err
	}
	return s.guardRole(ctx, grant)
}

func (s *Service) GuardRolesWith(guard RoleGuard) {
	if guard != nil {
		s.guardRole = guard
	}
}

func (s *Service) AllowInvite(ctx context.Context, by Principal, from, to Role) error {
	return s.allowRole(ctx, RoleGrant{By: by, From: from, To: to})
}
