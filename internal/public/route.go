package public

import (
	"context"
	"errors"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/workspace"
)

func (s *Service) linkWorkspace(ctx context.Context, served *workspace.Served, token string) (workspace.Workspace, bool, error) {
	hash := opaquetoken.Hash(token)
	for _, w := range served.ToSearch(ctx) {
		_, err := s.db.Queries().PublicLinkWorkspace(workspace.With(ctx, w), hash)
		if err == nil {
			return w, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return workspace.Workspace{}, false, err
		}
	}
	return workspace.Workspace{}, false, nil
}

func (h *Handler) InLinkWorkspace(c *gin.Context) {
	token := c.Param("token")
	if !validTokenShape(token) {
		c.Next()
		return
	}
	w, found, err := h.links.linkWorkspace(c.Request.Context(), h.served, token)
	if err != nil {
		h.fail(c, "find the workspace of a public link", err)
		return
	}
	if found {
		c.Request = c.Request.WithContext(workspace.With(c.Request.Context(), w))
	}
	c.Next()
}
