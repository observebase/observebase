package auth

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
)

type PrincipalKind string

const (
	KindUser           PrincipalKind = "user"
	KindServiceAccount PrincipalKind = "service_account"
)

type Principal struct {
	Kind   PrincipalKind `json:"kind"`
	ID     string        `json:"id"`
	Email  string        `json:"email,omitempty"`
	Name   string        `json:"name"`
	Role   Role          `json:"role"`
	Groups []string      `json:"-"`

	InstallSuperuser bool `json:"install_superuser,omitempty"`
	ManagesInstall   bool `json:"manages_install,omitempty"`

	CLISession string `json:"-"`
	CLIWrites  bool   `json:"-"`
}

func (p Principal) Superuser() bool {
	return p.Role == RoleSuperuser
}

func (p Principal) UserID() pgtype.UUID {
	var id pgtype.UUID
	if p.Kind == KindUser {
		_ = id.Scan(p.ID)
	}
	return id
}

func (p Principal) Delegated() Principal {
	p.Role = p.Role.Delegated()
	p.InstallSuperuser = false
	p.ManagesInstall = false
	return p
}

type principalKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}
