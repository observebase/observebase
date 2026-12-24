package mcpauth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/workspace"
)

type Access struct {
	Principal auth.Principal
	Client    string
	GrantID   string
	Mode      grantmode.Mode
	Workspace workspace.Workspace
}

func (s *Server) Authenticate(ctx context.Context, header string) (Access, bool, error) {
	scheme, token, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || !opaquetoken.Shaped(token, opaquetoken.OAuthAccessPrefix) {
		return Access{}, false, nil
	}
	hash := opaquetoken.Hash(token)
	access, held, err := inHoldingWorkspace(ctx, s.turnedOn(ctx), func(wctx context.Context) (Access, bool, error) {
		return s.accessIn(wctx, hash)
	})
	if err != nil || !held {
		return Access{}, false, err
	}
	return access, access.GrantID != "", nil
}

func (s *Server) accessIn(ctx context.Context, hash []byte) (Access, bool, error) {
	row, err := s.db.Queries().GetOAuthAccess(ctx, hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return Access{}, false, nil
	}
	if err != nil {
		return Access{}, false, err
	}
	if _, ours := s.resourceSlug(row.Resource); !ours {
		return Access{}, false, nil
	}
	principal, err := s.users.Principal(ctx, auth.KindUser, row.UserID.String())
	if errors.Is(err, auth.ErrPrincipalGone) {
		return Access{}, true, nil
	}
	if err != nil {
		return Access{}, false, err
	}
	if !row.LastUsedAt.Valid || time.Since(row.LastUsedAt.Time) > grantTouchInterval {
		s.touch(ctx, row.ID)
	}
	w, _ := workspace.From(ctx)
	return Access{Principal: principal, Client: row.Name.String, GrantID: row.ID.String(), Mode: grantmode.Parse(row.Mode), Workspace: w}, true, nil
}

func (s *Server) touch(ctx context.Context, grantID pgtype.UUID) {
	tctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), grantTouchTimeout)
	defer cancel()
	err := s.db.Queries().TouchOAuthGrant(tctx, dbsqlc.TouchOAuthGrantParams{
		ID:     grantID,
		MinAge: pgtype.Interval{Microseconds: grantTouchInterval.Microseconds(), Valid: true},
	})
	if err != nil {
		s.logger.WarnContext(ctx, "update oauth grant last used", logattrs.Failure("oauth_grant_touch_failed", err)...)
	}
}
