package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	maxBodyBytes     = 16 << 10
	defaultPageLimit = 20
)

type Handler struct {
	svc    *Service
	logger *slog.Logger
}

func NewHandler(svc *Service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	api.GET("/mail-server", auth.RoleAdmin, auth.Read, h.getMailServer)
	api.PUT("/mail-server", auth.RoleAdmin, auth.BrowserOnly, h.setMailServer)
	api.DELETE("/mail-server", auth.RoleAdmin, auth.BrowserOnly, h.removeMailServer)
	api.GET("/notifications", auth.RoleAdmin, auth.Read, h.list)
	api.POST("/notifications/test", auth.RoleAdmin, auth.BrowserOnly, h.test)
}

type mailServerJSON struct {
	Host         string  `json:"host"`
	Port         int     `json:"port"`
	Security     string  `json:"security"`
	Username     *string `json:"username"`
	PasswordSet  bool    `json:"password_set"`
	FromAddress  string  `json:"from_address"`
	AllowPrivate bool    `json:"allow_private"`
	UpdatedBy    string  `json:"updated_by"`
	UpdatedAt    string  `json:"updated_at"`
}

func newMailServerJSON(m MailServer) mailServerJSON {
	return mailServerJSON{
		Host: m.Host, Port: m.Port, Security: m.Security, Username: httpapi.OptionalString(m.Username), PasswordSet: m.PasswordSet,
		FromAddress: m.FromAddress, AllowPrivate: m.AllowPrivate, UpdatedBy: m.UpdatedBy, UpdatedAt: httpapi.FormatTime(m.UpdatedAt),
	}
}

func (h *Handler) getMailServer(c *gin.Context) {
	body := struct {
		MailServer   *mailServerJSON `json:"mail_server"`
		SecretKeySet bool            `json:"secret_key_set"`
	}{SecretKeySet: h.svc.SecretKeySet()}
	got, err := h.svc.MailServer(c.Request.Context())
	switch {
	case err == nil:
		out := newMailServerJSON(got)
		body.MailServer = &out
	case !errors.Is(err, ErrNoMailServer):
		h.fail(c, "get mail server", err)
		return
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) setMailServer(c *gin.Context) {
	var body struct {
		Host         string  `json:"host"`
		Port         int     `json:"port"`
		Security     string  `json:"security"`
		Username     string  `json:"username"`
		Password     *string `json:"password"`
		FromAddress  string  `json:"from_address"`
		AllowPrivate bool    `json:"allow_private"`
	}
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	by, _ := auth.FromContext(c.Request.Context())
	saved, err := h.svc.SetMailServer(c.Request.Context(), by, MailServerInput(body))
	if err != nil {
		h.fail(c, "set mail server", err)
		return
	}
	c.JSON(http.StatusOK, newMailServerJSON(saved))
}

func (h *Handler) removeMailServer(c *gin.Context) {
	by, _ := auth.FromContext(c.Request.Context())
	if err := h.svc.RemoveMailServer(c.Request.Context(), by); err != nil {
		h.fail(c, "remove mail server", err)
		return
	}
	c.Status(http.StatusNoContent)
}

type recipientJSON struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type notificationJSON struct {
	ID            string        `json:"id"`
	User          recipientJSON `json:"user"`
	Channel       string        `json:"channel"`
	Kind          string        `json:"kind"`
	State         string        `json:"state"`
	Attempts      int           `json:"attempts"`
	NextAttemptAt *string       `json:"next_attempt_at"`
	ErrorCode     *string       `json:"error_code"`
	StatusCode    *int          `json:"status_code"`
	CreatedAt     string        `json:"created_at"`
	FinishedAt    *string       `json:"finished_at"`
}

func newNotificationJSON(n Notification) notificationJSON {
	out := notificationJSON{
		ID: n.ID, User: recipientJSON{ID: n.UserID, Name: n.UserName, Email: n.UserEmail}, Channel: n.Channel, Kind: n.Kind, State: n.State,
		Attempts: n.Attempts, ErrorCode: httpapi.OptionalString(n.ErrorCode), StatusCode: n.StatusCode, CreatedAt: httpapi.FormatTime(n.CreatedAt),
	}
	if n.State == StateWaiting {
		at := httpapi.FormatTime(n.NextAttemptAt)
		out.NextAttemptAt = &at
	} else {
		at := httpapi.FormatTime(n.FinishedAt)
		out.FinishedAt = &at
	}
	return out
}

type listJSON struct {
	Notifications []notificationJSON `json:"notifications"`
	httpapi.Page
}

func (h *Handler) list(c *gin.Context) {
	window, ok := httpapi.OffsetPageParams(c, defaultPageLimit)
	if !ok {
		return
	}
	rows, total, err := h.svc.List(c.Request.Context(), window)
	if err != nil {
		h.fail(c, "list notifications", err)
		return
	}
	out := listJSON{Notifications: make([]notificationJSON, len(rows)), Page: window.Page(total)}
	for i, n := range rows {
		out.Notifications[i] = newNotificationJSON(n)
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) test(c *gin.Context) {
	var body struct {
		UserID string `json:"user_id"`
		TeamID string `json:"team_id"`
	}
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	to, err := recipient(body.UserID, body.TeamID)
	if err != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	count, err := h.svc.Test(c.Request.Context(), to)
	if err != nil {
		h.fail(c, "send test notification", err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"count": count})
}

func recipient(user, group string) (To, error) {
	if (user == "") == (group == "") {
		return To{}, errors.New("pass user_id or team_id, not both")
	}
	var to To
	var err error
	if user != "" {
		to.UserID, err = db.ParseUUID(user)
	} else {
		to.UserGroupID, err = db.ParseUUID(group)
	}
	if err != nil {
		return To{}, errors.New("user_id and team_id must be UUIDs")
	}
	return to, nil
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	var problem *InvalidError
	var host *egress.HostError
	if clientgone.Handle(c, h.logger, action, err) {
		return
	}
	switch {
	case errors.As(err, &problem):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", problem.Message)
	case errors.Is(err, egress.ErrPrivateAddress):
		httpapi.AbortError(c, http.StatusForbidden, egress.CodePrivateAddress, egress.ErrPrivateAddress.Error())
	case errors.Is(err, egress.ErrNotAllowed) && errors.As(err, &host):
		httpapi.AbortError(c, http.StatusForbidden, "outbound_domain_not_allowed", host.Host+" is not on the outbound allowlist.")
	case errors.Is(err, ErrNoSecretKey):
		httpapi.AbortError(c, http.StatusConflict, "secret_key_missing", ErrNoSecretKey.Error())
	case errors.Is(err, ErrChanged):
		httpapi.AbortError(c, http.StatusConflict, "mail_server_changed", ErrChanged.Error())
	case errors.Is(err, ErrNoMailServer):
		httpapi.AbortError(c, http.StatusNotFound, "mail_server_missing", ErrNoMailServer.Error())
	case errors.Is(err, ErrNobody):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "nobody_to_notify", ErrNobody.Error())
	default:
		h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}

func noRowsAs(err, as error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return as
	}
	return err
}

func wrap(action string, err error) error {
	var problem *InvalidError
	var host *egress.HostError
	switch {
	case errors.As(err, &problem), errors.As(err, &host), errors.Is(err, ErrNoMailServer), errors.Is(err, ErrChanged), errors.Is(err, ErrNobody), errors.Is(err, context.Canceled):
		return err
	}
	return fmt.Errorf("%s: %w", action, err)
}
