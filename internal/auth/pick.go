package auth

import (
	"cmp"
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/workspace"
)

const activeWorkspace = "active"

const (
	lastWorkspaceCookie = "observebase_last_workspace"
	lastWorkspaceTTL    = 365 * 24 * time.Hour
)

func (s *Service) KeyWorkspace(c *gin.Context) workspace.Workspace {
	return s.keyWorkspace(c.Request.Context(), c.GetHeader("Authorization"), loginAddress(c))
}

func (s *Service) keyWorkspace(ctx context.Context, header, address string) workspace.Workspace {
	token, ok := keyToken(header)
	if !ok || s.keyMissLimit.Spent(ctx, address) {
		return workspace.Nowhere()
	}
	w, found, err := s.database.KeyWorkspace(ctx, opaquetoken.Hash(token))
	if err != nil {
		s.logger.WarnContext(ctx, "workspace of a key not found", logattrs.Failure("key_workspace_lookup_failed", err)...)
		return workspace.Nowhere()
	}
	if found && s.cfg.Served.Serves(w) {
		return w
	}
	s.keyMissLimit.Allow(ctx, address)
	return workspace.Nowhere()
}

func (s *Service) Home(r *http.Request) (string, bool) {
	joined, ok := s.sessionWorkspaces(r)
	if !ok {
		return "", false
	}
	return s.homeOf(joined, s.lastWorkspaceOf(r))
}

func (s *Service) RememberWorkspace(w http.ResponseWriter, r *http.Request, slug string) {
	if s.lastWorkspaceOf(r) == slug {
		return
	}
	joined, ok := s.sessionWorkspaces(r)
	if !ok {
		return
	}
	if home, _ := s.homeOf(joined, slug); home != slug {
		return
	}
	http.SetCookie(w, BrowserCookie(s.lastWorkspace, slug, int(lastWorkspaceTTL.Seconds()), s.secureCookies))
}

func (s *Service) sessionWorkspaces(r *http.Request) ([]dbsqlc.ListUserWorkspacesRow, bool) {
	row, ok, err := s.sessionRow(r)
	if err != nil {
		s.logger.WarnContext(r.Context(), "session of a landing not found", logattrs.Failure("session_lookup_failed", err)...)
		return nil, false
	}
	if !ok {
		return nil, false
	}
	joined, err := s.userWorkspaces(r.Context(), row.ID)
	if err != nil {
		s.logger.WarnContext(r.Context(), "workspaces of a landing not found", logattrs.Failure("home_workspace_lookup_failed", err)...)
		return nil, false
	}
	return joined, true
}

func (s *Service) lastWorkspaceOf(r *http.Request) string {
	if c, err := r.Cookie(s.lastWorkspace); err == nil {
		return c.Value
	}
	return ""
}

func (s *Service) userWorkspaces(ctx context.Context, user pgtype.UUID) ([]dbsqlc.ListUserWorkspacesRow, error) {
	var joined []dbsqlc.ListUserWorkspacesRow
	err := s.database.InOwnerTx(ctx, func(q *dbsqlc.Queries) (err error) {
		joined, err = q.ListUserWorkspaces(ctx, user)
		return err
	})
	return joined, err
}

func (s *Service) homeOf(joined []dbsqlc.ListUserWorkspacesRow, last string) (string, bool) {
	first, oldest := "", ""
	for _, j := range joined {
		w := workspace.Workspace{ID: j.ID.Bytes}
		if j.State != activeWorkspace || !s.cfg.Served.Serves(w) {
			continue
		}
		switch {
		case j.Slug == last:
			return j.Slug, true
		case w == workspace.Default():
			first = j.Slug
		case oldest == "":
			oldest = j.Slug
		}
	}
	home := cmp.Or(first, oldest)
	return home, home != ""
}
