package users

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
)

const maxInviteBodyBytes = 1 << 10

type inviteJSON struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Role      auth.Role `json:"role"`
	InvitedBy string    `json:"invited_by"`
	CreatedAt string    `json:"created_at"`
	UpdatedAt string    `json:"updated_at"`
	SignInURL string    `json:"sign_in_url"`
	Member    bool      `json:"member"`
}

type inviteListJSON struct {
	Invites []inviteJSON `json:"invites"`
	httpapi.Page
}

func (h *Handler) registerInvites(api auth.Routes) {
	g := api.Group("/invites")
	g.GET("", auth.RoleAdmin, auth.Read, h.listInvites)
	g.POST("", auth.RoleAdmin, auth.BrowserOnly, h.createInvite)
	g.DELETE("/:id", auth.RoleAdmin, auth.BrowserOnly, h.deleteInvite)
}

func newInviteJSON(signIn string, id pgtype.UUID, email, role, by string, created pgtype.Timestamptz, member bool) inviteJSON {
	return inviteJSON{
		ID:        id.String(),
		Email:     email,
		Role:      auth.Role(role),
		InvitedBy: by,
		CreatedAt: httpapi.FormatTime(created.Time),
		UpdatedAt: httpapi.FormatTime(created.Time),
		SignInURL: signIn,
		Member:    member,
	}
}

func (h *Handler) listInvites(c *gin.Context) {
	page, ok := httpapi.PageParams(c, defaultLimit)
	if !ok {
		return
	}
	after, ok := httpapi.DecodeTimeCursor(page.Cursor)
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "invalid cursor")
		return
	}
	params := dbsqlc.ListInvitesParams{RowLimit: httpapi.Int32(page.Limit + 1), RowOffset: httpapi.Int32(page.Offset)}
	if after != nil {
		params.CursorCreatedAt = pgtype.Timestamptz{Time: after.Time, Valid: true}
		params.CursorID = after.ID
	}
	rows, err := h.db.Queries().ListInvites(c.Request.Context(), params)
	var total int32
	if err == nil {
		total, err = h.db.Queries().CountInvites(c.Request.Context())
	}
	if err != nil {
		h.fail(c, "list invites", err)
		return
	}
	next := ""
	if len(rows) > page.Limit {
		rows = rows[:page.Limit]
		last := rows[page.Limit-1]
		next = httpapi.EncodeTimeCursor(last.CreatedAt.Time, last.ID.String())
	}
	body := inviteListJSON{Invites: []inviteJSON{}, Page: httpapi.NewPage(next, int(total))}
	signIn := h.auth.SignInURL(c.Request.Context())
	for _, r := range rows {
		body.Invites = append(body.Invites, newInviteJSON(signIn, r.ID, r.Email, r.Role, r.InvitedByName, r.CreatedAt, r.Member))
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) invited(c *gin.Context) (email string, role auth.Role, ok bool) {
	var req struct {
		Email string  `json:"email"`
		Role  *string `json:"role"`
	}
	if !httpapi.DecodeBody(c, &req, maxInviteBodyBytes) {
		return "", "", false
	}
	email = strings.TrimSpace(req.Email)
	if problem := auth.InviteEmailProblem(email); problem != "" {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", problem)
		return "", "", false
	}
	if req.Role == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", auth.InvalidRoleMessage)
		return "", "", false
	}
	role, ok = auth.ParseRole(*req.Role)
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", auth.InvalidRoleMessage)
		return "", "", false
	}
	if !h.auth.EmailMaySignIn(email) {
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "email_domain_not_allowed", "users with this email cannot sign in; add its domain to OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS first")
		return "", "", false
	}
	return email, role, true
}

func (h *Handler) createInvite(c *gin.Context) {
	email, role, ok := h.invited(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	caller := httpapi.Caller(c)
	callerID, err := db.ParseUUID(caller.ID)
	if err != nil {
		h.fail(c, "read caller id", err)
		return
	}
	var row dbsqlc.UpsertInviteRow
	member := false
	err = h.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		if member, err = q.EmailIsMember(ctx, email); err != nil || member {
			return err
		}
		previous, err := q.LockInviteRole(ctx, email)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := h.auth.AllowInvite(ctx, caller, auth.Role(previous), role); err != nil {
			return err
		}
		row, err = q.UpsertInvite(ctx, dbsqlc.UpsertInviteParams{
			Email: email, Role: string(role), InvitedByKind: string(caller.Kind), InvitedByID: callerID, InvitedByName: caller.Name,
		})
		if err != nil {
			return err
		}
		return recordInvite(ctx, q, caller, row, auth.Role(previous))
	})
	var refused *auth.RoleRefusedError
	if errors.As(err, &refused) {
		c.AbortWithStatusJSON(http.StatusForbidden, refused.Answer(caller))
		return
	}
	if err != nil {
		h.fail(c, "create invite", err)
		return
	}
	if member {
		httpapi.AbortError(c, http.StatusConflict, "already_member", "someone with this email has already signed in; change their role on the Users page")
		return
	}
	status := http.StatusOK
	if row.Inserted {
		status = http.StatusCreated
	}
	h.logger.InfoContext(ctx, "invite saved", slog.String("actor_id", caller.ID), slog.String("invite_id", row.ID.String()), slog.String("role", row.Role), slog.Bool("created", row.Inserted))
	c.JSON(status, newInviteJSON(h.auth.SignInURL(ctx), row.ID, row.Email, row.Role, row.InvitedByName, row.CreatedAt, false))
}

func (h *Handler) deleteInvite(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	caller := httpapi.Caller(c)
	err := h.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		email, err := q.DeleteInvite(ctx, id)
		if err != nil {
			return err
		}
		return recordInviteWithdrawn(ctx, q, caller, id, email)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "invite not found; it was withdrawn or the user has signed in")
		return
	}
	if err != nil {
		h.fail(c, "delete invite", err, slog.String("invite_id", id.String()))
		return
	}
	h.logger.InfoContext(ctx, "invite withdrawn", slog.String("actor_id", caller.ID), slog.String("invite_id", id.String()))
	c.Status(http.StatusNoContent)
}
