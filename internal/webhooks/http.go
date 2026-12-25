package webhooks

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	maxBodyBytes    = 16 << 10
	defaultPageSize = 50
)

type Handler struct {
	svc    *Service
	logger *slog.Logger
}

func NewHandler(svc *Service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	g := api.Group("/webhooks")
	g.GET("", auth.RoleAdmin, auth.Read, h.list)
	g.POST("", auth.RoleAdmin, auth.BrowserOnly, h.create)
	g.PATCH("/:id", auth.RoleAdmin, auth.BrowserOnly, h.update)
	g.DELETE("/:id", auth.RoleAdmin, auth.BrowserOnly, h.remove)
	g.POST("/:id/secret", auth.RoleAdmin, auth.BrowserOnly, h.rotate)
	g.POST("/:id/test", auth.RoleAdmin, auth.Write, h.test)
	g.POST("/:id/skip", auth.RoleAdmin, auth.Write, h.skip)
	g.GET("/:id/deliveries", auth.RoleAdmin, auth.Read, h.deliveries)
}

type webhookJSON struct {
	ID                  string       `json:"id"`
	Name                string       `json:"name"`
	URL                 string       `json:"url"`
	Format              string       `json:"format"`
	EventTypes          []string     `json:"event_types"`
	AssignedTo          *string      `json:"assigned_to"`
	AllowPrivate        bool         `json:"allow_private"`
	Owner               actor.JSON   `json:"owner"`
	Enabled             bool         `json:"enabled"`
	State               string       `json:"state"`
	DisabledReason      *string      `json:"disabled_reason"`
	DisabledAt          *string      `json:"disabled_at"`
	ConsecutiveFailures int          `json:"consecutive_failures"`
	NextAttemptAt       string       `json:"next_attempt_at"`
	Waiting             *waitingJSON `json:"waiting_events"`
	CreatedAt           string       `json:"created_at"`
	UpdatedAt           string       `json:"updated_at"`
}

type waitingJSON struct {
	Count int  `json:"count"`
	More  bool `json:"more"`
}

type skippedJSON struct {
	Webhook webhookJSON  `json:"webhook"`
	Skipped deliveryJSON `json:"skipped"`
}

type createdJSON struct {
	Webhook webhookJSON `json:"webhook"`
	Secret  string      `json:"secret"`
}

type deliveryListJSON struct {
	Deliveries []deliveryJSON `json:"deliveries"`
	httpapi.Page
}

type deliveryJSON struct {
	ID          string  `json:"id"`
	DeliveryID  string  `json:"delivery_id"`
	EventType   string  `json:"event_type"`
	ActivitySeq *int64  `json:"activity_seq"`
	AttemptedAt string  `json:"attempted_at"`
	DurationMs  int     `json:"duration_ms"`
	StatusCode  *int    `json:"status_code"`
	Outcome     string  `json:"outcome"`
	ErrorCode   *string `json:"error_code"`
}

func newWebhookJSON(w Webhook) webhookJSON {
	out := webhookJSON{
		ID: w.ID, Name: w.Name, URL: w.URL, Format: w.Format, EventTypes: w.EventTypes, AssignedTo: httpapi.OptionalString(w.AssignedTo), AllowPrivate: w.AllowPrivate, Owner: w.Owner.JSON(), Enabled: w.Enabled, State: stateOf(w.Enabled, w.ConsecutiveFailures),
		DisabledReason: httpapi.OptionalString(w.DisabledReason), ConsecutiveFailures: w.ConsecutiveFailures,
		NextAttemptAt: httpapi.FormatTime(w.NextAttemptAt), CreatedAt: httpapi.FormatTime(w.CreatedAt), UpdatedAt: httpapi.FormatTime(w.UpdatedAt),
	}
	if w.DisabledAt != nil {
		at := httpapi.FormatTime(*w.DisabledAt)
		out.DisabledAt = &at
	}
	if w.Waiting != nil {
		out.Waiting = &waitingJSON{Count: w.Waiting.Count, More: w.Waiting.More}
	}
	return out
}

func newDeliveryJSON(d Delivery) deliveryJSON {
	return deliveryJSON{
		ID: strconv.FormatInt(d.ID, 10), DeliveryID: d.DeliveryID, EventType: d.EventType, ActivitySeq: d.ActivitySeq,
		AttemptedAt: httpapi.FormatTime(d.AttemptedAt), DurationMs: d.DurationMs, StatusCode: d.StatusCode,
		Outcome: d.Outcome, ErrorCode: httpapi.OptionalString(d.ErrorCode),
	}
}

type webhookListJSON struct {
	Webhooks []webhookJSON `json:"webhooks"`
	httpapi.Page
}

func (h *Handler) list(c *gin.Context) {
	window, ok := httpapi.OffsetPageParams(c, httpapi.MaxPageLimit)
	if !ok {
		return
	}
	list, total, err := h.svc.Page(c.Request.Context(), window)
	if err != nil {
		h.fail(c, "list webhooks", err)
		return
	}
	out := make([]webhookJSON, 0, len(list))
	for _, w := range list {
		out = append(out, newWebhookJSON(w))
	}
	c.JSON(http.StatusOK, webhookListJSON{Webhooks: out, Page: window.Page(total)})
}

func (h *Handler) create(c *gin.Context) {
	var body struct {
		Name         *string   `json:"name"`
		URL          *string   `json:"url"`
		Format       *string   `json:"format"`
		EventTypes   *[]string `json:"event_types"`
		AssignedTo   *string   `json:"assigned_to"`
		AllowPrivate bool      `json:"allow_private"`
	}
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	if body.Name == nil || body.URL == nil || body.EventTypes == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "name, url and event_types are required")
		return
	}
	created, err := h.svc.Create(c.Request.Context(), httpapi.Caller(c), Input{Name: *body.Name, URL: *body.URL, Format: deref(body.Format), EventTypes: *body.EventTypes, AssignedTo: deref(body.AssignedTo), AllowPrivate: body.AllowPrivate})
	if err != nil {
		h.fail(c, "create webhook", err)
		return
	}
	c.JSON(http.StatusCreated, createdJSON{Webhook: newWebhookJSON(created.Webhook), Secret: created.Secret})
}

func (h *Handler) update(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Name         *string   `json:"name"`
		URL          *string   `json:"url"`
		Format       *string   `json:"format"`
		EventTypes   *[]string `json:"event_types"`
		AssignedTo   *string   `json:"assigned_to"`
		AllowPrivate *bool     `json:"allow_private"`
		Enabled      *bool     `json:"enabled"`
		Owner        *string   `json:"owner"`
	}
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	updated, err := h.svc.Update(c.Request.Context(), httpapi.Caller(c), id, Patch{Name: body.Name, URL: body.URL, Format: body.Format, EventTypes: body.EventTypes, AssignedTo: body.AssignedTo, AllowPrivate: body.AllowPrivate, Enabled: body.Enabled, Owner: body.Owner})
	if err != nil {
		h.fail(c, "update webhook", err)
		return
	}
	c.JSON(http.StatusOK, newWebhookJSON(updated))
}

func (h *Handler) remove(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.Delete(c.Request.Context(), httpapi.Caller(c), id); err != nil {
		h.fail(c, "delete webhook", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) rotate(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	rotated, err := h.svc.RotateSecret(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		h.fail(c, "rotate webhook secret", err)
		return
	}
	c.JSON(http.StatusOK, createdJSON{Webhook: newWebhookJSON(rotated.Webhook), Secret: rotated.Secret})
}

func (h *Handler) test(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	tested, err := h.svc.Test(c.Request.Context(), id)
	if err != nil {
		h.fail(c, "test webhook", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"delivery": newDeliveryJSON(tested)})
}

func (h *Handler) skip(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	skipped, updated, err := h.svc.SkipEvent(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		h.fail(c, "skip webhook event", err)
		return
	}
	c.JSON(http.StatusOK, skippedJSON{Webhook: newWebhookJSON(updated), Skipped: newDeliveryJSON(skipped)})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (h *Handler) deliveries(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	page, ok := httpapi.PageParams(c, defaultPageSize)
	if !ok {
		return
	}
	listing, err := h.svc.Deliveries(c.Request.Context(), id, page)
	if err != nil {
		h.fail(c, "list webhook deliveries", err)
		return
	}
	body := deliveryListJSON{Deliveries: make([]deliveryJSON, 0, len(listing.Deliveries)), Page: httpapi.NewPage(listing.NextCursor, listing.Total)}
	for _, d := range listing.Deliveries {
		body.Deliveries = append(body.Deliveries, newDeliveryJSON(d))
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	var invalid *InvalidError
	var hostErr *egress.HostError
	if clientgone.Handle(c, h.logger, action, err) {
		return
	}
	switch {
	case errors.As(err, &invalid):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", invalid.Message)
	case errors.Is(err, ErrInvalidCursor):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "cursor is not valid")
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrNoSecretKey):
		httpapi.AbortError(c, http.StatusConflict, "secret_key_missing", err.Error())
	case errors.Is(err, ErrSecretUnreadable):
		httpapi.AbortError(c, http.StatusConflict, "secret_unreadable", err.Error())
	case errors.Is(err, ErrNothingToSkip):
		httpapi.AbortError(c, http.StatusConflict, "nothing_to_skip", "the webhook has no failing event to skip; skipping applies only while it is retrying")
	case errors.Is(err, ErrChanged):
		httpapi.AbortError(c, http.StatusConflict, "webhook_changed", err.Error())
	case errors.Is(err, ErrBusy):
		httpapi.AbortError(c, http.StatusConflict, "webhook_busy", err.Error())
	case errors.Is(err, ErrTooMany):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "too_many_webhooks", "at most 20 webhooks can be set up")
	case errors.Is(err, egress.ErrPrivateAddress):
		httpapi.AbortError(c, http.StatusForbidden, egress.CodePrivateAddress, egress.ErrPrivateAddress.Error())
	case errors.Is(err, egress.ErrNotAllowed) && errors.As(err, &hostErr):
		httpapi.AbortError(c, http.StatusForbidden, "outbound_domain_not_allowed", hostErr.Host+" is not on the outbound allowlist.")
	default:
		h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}
