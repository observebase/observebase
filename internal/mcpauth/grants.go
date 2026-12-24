package mcpauth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/presence"
)

const (
	defaultGrantLimit = 50
	maxGrantBodyBytes = 1 << 10
	reasonUser        = "user"
	reasonAdmin       = "admin"
)

type grantClientJSON struct {
	ID           string  `json:"id"`
	Name         *string `json:"name"`
	RedirectHost string  `json:"redirect_host"`
	Local        bool    `json:"local"`
}

type grantUserJSON struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type grantJSON struct {
	ID            string          `json:"id"`
	Client        grantClientJSON `json:"client"`
	User          grantUserJSON   `json:"user"`
	CreatedAt     string          `json:"created_at"`
	LastUsedAt    *string         `json:"last_used_at"`
	ExpiresAt     string          `json:"expires_at"`
	State         string          `json:"state"`
	RevokedReason *string         `json:"revoked_reason"`
	Mode          string          `json:"mode"`
	Presence      string          `json:"presence"`
	LastSeenAt    *string         `json:"last_seen_at"`
}

type grantListJSON struct {
	Grants []grantJSON `json:"grants"`
	httpapi.Page
}

type grantPage struct {
	limit    int
	offset   int
	ended    bool
	before   pgtype.Timestamptz
	beforeID pgtype.UUID
}

type grantFetcher struct {
	rows  func(ctx context.Context, page grantPage) ([]dbsqlc.ListOAuthGrantsRow, error)
	count func(ctx context.Context, ended bool) (int64, error)
}

func newGrantJSON(row dbsqlc.ListOAuthGrantsRow) grantJSON {
	var first string
	if len(row.ClientRedirectUris) > 0 {
		first = row.ClientRedirectUris[0]
	}
	out := grantJSON{
		ID: row.ID.String(),
		Client: grantClientJSON{
			ID:           row.ClientID,
			Name:         displayName(row.ClientName),
			RedirectHost: redirectHost(first),
			Local:        isLoopback(first),
		},
		User:      grantUserJSON{ID: row.UserID.String(), Name: row.UserName, Email: row.UserEmail},
		CreatedAt: httpapi.FormatTime(row.CreatedAt.Time),
		ExpiresAt: httpapi.FormatTime(row.ExpiresAt.Time),
		State:     grantStateOf(grantFacts{revoked: row.RevokedAt.Valid, created: row.CreatedAt.Time, expires: row.ExpiresAt.Time, now: row.CheckedAt.Time}),
		Mode:      row.Mode,
		Presence:  string(presence.Of(row.WorkerSeenAt.Time, row.WorkerSeenAt.Valid, row.WorkerWorking, row.CheckedAt.Time)),
	}
	if row.RevokedReason.Valid {
		out.RevokedReason = &row.RevokedReason.String
	}
	if row.WorkerSeenAt.Valid {
		seen := httpapi.FormatTime(row.WorkerSeenAt.Time)
		out.LastSeenAt = &seen
	}
	if row.LastUsedAt.Valid {
		used := httpapi.FormatTime(row.LastUsedAt.Time)
		out.LastUsedAt = &used
	}
	return out
}

func includeEnded(c *gin.Context) (bool, bool) {
	switch c.DefaultQuery("include_ended", "false") {
	case "false":
		return false, true
	case "true":
		return true, true
	}
	httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "include_ended must be true or false")
	return false, false
}

func (s *Server) listGrants(c *gin.Context, action string, fetch grantFetcher) {
	paging, ok := httpapi.PageParams(c, defaultGrantLimit)
	if !ok {
		return
	}
	limit := paging.Limit
	after, ok := httpapi.DecodeTimeCursor(paging.Cursor)
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "cursor is not valid")
		return
	}
	ended, ok := includeEnded(c)
	if !ok {
		return
	}
	page := grantPage{limit: limit + 1, offset: paging.Offset, ended: ended}
	if after != nil {
		page.before = pgtype.Timestamptz{Time: after.Time, Valid: true}
		page.beforeID = after.ID
	}
	rows, err := fetch.rows(c.Request.Context(), page)
	if err != nil {
		s.abortInternal(c, action, err)
		return
	}
	total, err := fetch.count(c.Request.Context(), ended)
	if err != nil {
		s.abortInternal(c, action, err)
		return
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		next = httpapi.EncodeTimeCursor(last.CreatedAt.Time, last.ID.String())
	}
	body := grantListJSON{Grants: []grantJSON{}, Page: httpapi.NewPage(next, int(total))}
	for _, row := range rows {
		body.Grants = append(body.Grants, newGrantJSON(row))
	}
	c.JSON(http.StatusOK, body)
}

func (s *Server) listMyGrants(c *gin.Context) {
	userID, err := db.ParseUUID(httpapi.Caller(c).ID)
	if err != nil {
		s.abortInternal(c, "list connected agents", err)
		return
	}
	s.listGrants(c, "list connected agents", grantFetcher{
		rows: func(ctx context.Context, page grantPage) ([]dbsqlc.ListOAuthGrantsRow, error) {
			rows, err := s.db.Queries().ListUserOAuthGrants(ctx, dbsqlc.ListUserOAuthGrantsParams{
				UserID:        userID,
				IncludeEnded:  page.ended,
				BeforeCreated: page.before,
				BeforeID:      page.beforeID,
				Lim:           httpapi.Int32(page.limit),
				RowOffset:     httpapi.Int32(page.offset),
			})
			out := make([]dbsqlc.ListOAuthGrantsRow, len(rows))
			for i, row := range rows {
				out[i] = dbsqlc.ListOAuthGrantsRow(row)
			}
			return out, err
		},
		count: func(ctx context.Context, ended bool) (int64, error) {
			return s.db.Queries().CountUserOAuthGrants(ctx, dbsqlc.CountUserOAuthGrantsParams{UserID: userID, IncludeEnded: ended})
		},
	})
}

func (s *Server) listAllGrants(c *gin.Context) {
	s.listGrants(c, "list all connected agents", grantFetcher{
		rows: func(ctx context.Context, page grantPage) ([]dbsqlc.ListOAuthGrantsRow, error) {
			return s.db.Queries().ListOAuthGrants(ctx, dbsqlc.ListOAuthGrantsParams{
				IncludeEnded:  page.ended,
				BeforeCreated: page.before,
				BeforeID:      page.beforeID,
				Lim:           httpapi.Int32(page.limit),
				RowOffset:     httpapi.Int32(page.offset),
			})
		},
		count: func(ctx context.Context, ended bool) (int64, error) {
			return s.db.Queries().CountOAuthGrants(ctx, ended)
		},
	})
}

func (s *Server) disconnectMine(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	caller := httpapi.Caller(c)
	userID, err := db.ParseUUID(caller.ID)
	if err != nil {
		s.abortInternal(c, "disconnect agent", err)
		return
	}
	ctx := c.Request.Context()
	by := activity.By(ctx, caller)
	n, err := s.revokeRecorded(ctx, id, reasonUser, &by, func(q *dbsqlc.Queries) (int64, error) {
		return q.RevokeUserOAuthGrant(ctx, dbsqlc.RevokeUserOAuthGrantParams{UserID: userID, ID: id})
	})
	s.finishDisconnect(c, id, reasonUser, n, err)
}

type setGrantModeRequest struct {
	Mode string `json:"mode"`
}

func (s *Server) updateMine(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var body setGrantModeRequest
	if !httpapi.DecodeBody(c, &body, maxGrantBodyBytes) {
		return
	}
	if body.Mode != string(grantmode.Direct) && body.Mode != string(grantmode.Propose) {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "mode must be direct or propose")
		return
	}
	caller := httpapi.Caller(c)
	userID, err := db.ParseUUID(caller.ID)
	if err != nil {
		s.abortInternal(c, "update connected agent", err)
		return
	}
	row, err := s.db.Queries().SetMyOAuthGrantMode(c.Request.Context(), dbsqlc.SetMyOAuthGrantModeParams{Mode: body.Mode, ID: id, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "connected agent not found")
		return
	}
	if err != nil {
		s.abortInternal(c, "update connected agent", err)
		return
	}
	s.logger.InfoContext(c.Request.Context(), "oauth grant mode set",
		slog.String("grant_id", id.String()),
		slog.String("mode", body.Mode),
		slog.String("actor_id", caller.ID))
	c.JSON(http.StatusOK, newGrantJSON(dbsqlc.ListOAuthGrantsRow(row)))
}

func (s *Server) disconnectAny(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	caller := httpapi.Caller(c)
	adminID, err := db.ParseUUID(caller.ID)
	if err != nil {
		s.abortInternal(c, "disconnect agent", err)
		return
	}
	ctx := c.Request.Context()
	by := activity.By(ctx, caller)
	n, err := s.revokeRecorded(ctx, id, reasonAdmin, &by, func(q *dbsqlc.Queries) (int64, error) {
		return q.RevokeOAuthGrant(ctx, dbsqlc.RevokeOAuthGrantParams{Reason: reasonAdmin, By: adminID, ID: id})
	})
	s.finishDisconnect(c, id, reasonAdmin, n, err)
}

func (s *Server) finishDisconnect(c *gin.Context, id pgtype.UUID, reason string, revoked int64, err error) {
	switch {
	case err != nil:
		s.abortInternal(c, "disconnect agent", err)
	case revoked == 0:
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "connected agent not found")
	default:
		s.logger.InfoContext(c.Request.Context(), "oauth grant revoked",
			slog.String("grant_id", id.String()),
			slog.String("reason", reason),
			slog.String("actor_id", httpapi.Caller(c).ID))
		c.Status(http.StatusNoContent)
	}
}
