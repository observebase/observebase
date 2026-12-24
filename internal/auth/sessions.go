package auth

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/opaquetoken"
)

const (
	actionSessionEnd       audit.Action = "auth.session_end"
	actionSessionsEndOther audit.Action = "auth.sessions_end_others"
)

type browserSessionJSON struct {
	ID        string `json:"id"`
	CreatedAt string `json:"created_at"`
	ExpiresAt string `json:"expires_at"`
	Current   bool   `json:"current"`
}

func (s *Service) requireOwnBrowser(c *gin.Context) {
	s.requireBrowserWith(c, "browser sessions are listed and ended in a signed-in browser, never with a token")
}

func (s *Service) currentSessionHash(c *gin.Context) []byte {
	cookie, err := c.Request.Cookie(s.sessionCookie)
	if err != nil {
		return nil
	}
	return opaquetoken.Hash(cookie.Value)
}

func (s *Service) abortSessionInternal(c *gin.Context, what string, err error) {
	if clientgone.Handle(c, s.logger, what, err) {
		return
	}
	s.logger.ErrorContext(c.Request.Context(), what, logattrs.Failure("browser_session_failed", err)...)
	abortError(c, http.StatusInternalServerError, "internal", "internal error")
}

func sessionTarget(id string) audit.Target {
	return audit.Target{Kind: "session", ID: id}
}

func (s *Service) listBrowserSessions(c *gin.Context) {
	rows, err := s.queries.ListBrowserSessions(c.Request.Context(), dbsqlc.ListBrowserSessionsParams{UserID: callerID(c), CurrentHash: s.currentSessionHash(c)})
	if err != nil {
		s.abortSessionInternal(c, "list browser sessions", err)
		return
	}
	sessions := make([]browserSessionJSON, 0, len(rows))
	for _, r := range rows {
		sessions = append(sessions, browserSessionJSON{ID: r.ID.String(), CreatedAt: formatTime(r.CreatedAt.Time), ExpiresAt: formatTime(r.ExpiresAt.Time), Current: r.Current})
	}
	c.JSON(http.StatusOK, gin.H{"sessions": sessions})
}

func (s *Service) endBrowserSession(c *gin.Context) {
	ctx := c.Request.Context()
	id, err := db.ParseUUID(c.Param("id"))
	if err != nil {
		abortError(c, http.StatusNotFound, "not_found", "session not found")
		return
	}
	var current bool
	err = s.inTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		current, err = q.EndBrowserSession(ctx, dbsqlc.EndBrowserSessionParams{ID: id, UserID: callerID(c), CurrentHash: s.currentSessionHash(c)})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: actionSessionEnd, Target: sessionTarget(id.String())})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		abortError(c, http.StatusNotFound, "not_found", "session not found")
		return
	}
	if err != nil {
		s.abortSessionInternal(c, "end a browser session", err)
		return
	}
	if current {
		s.ClearSessionCookie(c)
	}
	c.Status(http.StatusNoContent)
}

func (s *Service) endOtherBrowserSessions(c *gin.Context) {
	ctx := c.Request.Context()
	var ended int32
	err := s.inTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		ended, err = q.EndOtherBrowserSessions(ctx, dbsqlc.EndOtherBrowserSessionsParams{UserID: callerID(c), CurrentHash: s.currentSessionHash(c)})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: actionSessionsEndOther, Target: audit.Target{Kind: "user", ID: callerID(c).String()}, Data: map[string]any{"count": ended}})
	})
	if err != nil {
		s.abortSessionInternal(c, "end the other browser sessions", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ended": ended})
}
