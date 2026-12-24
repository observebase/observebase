package stream

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
)

type ChatAccess interface {
	CanReadChat(ctx context.Context, by auth.Principal, id pgtype.UUID) error
}

type ChatHandler struct {
	broker       *events.Broker
	principals   Principals
	access       ChatAccess
	logger       *slog.Logger
	pingInterval time.Duration
	lifetime     time.Duration
	slots        *slots
}

func NewChatHandler(b *events.Broker, principals Principals, access ChatAccess, logger *slog.Logger) *ChatHandler {
	return &ChatHandler{broker: b, principals: principals, access: access, logger: logger, pingInterval: pingInterval, lifetime: maxStreamLifetime, slots: newSlots(maxStreamsPerUser, maxStreamsPerProc)}
}

func (h *ChatHandler) Open() int { return h.slots.open() }

func (h *ChatHandler) Register(api auth.Routes) {
	api.GET("/chats/:id/events", auth.RoleViewer, auth.Read, h.serve)
}

type chatReadyData struct {
	ChatID string `json:"chat_id"`
}

func (h *ChatHandler) serve(c *gin.Context) {
	raw := c.Param("id")
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil || len(raw) != uuidTextBytes {
		abort(c, http.StatusBadRequest, "invalid_request", "id must be a UUID")
		return
	}
	principal, _ := auth.FromContext(c.Request.Context())
	key := string(principal.Kind) + ":" + principal.ID
	if status, reason := h.slots.acquire(key); status != 0 {
		abortTooManyStreams(c, status, reason, tooManyEventStreams)
		return
	}
	defer h.slots.release(key)

	chatID := id.String()
	sub, err := h.broker.SubscribeChat(c.Request.Context(), chatID)
	if err != nil {
		abort(c, http.StatusServiceUnavailable, "shutting_down", "server is shutting down")
		return
	}
	defer sub.Close()

	if !h.readable(c, principal, id) {
		return
	}

	header := c.Writer.Header()
	header.Set("Content-Type", eventStreamContent)
	header.Set("Cache-Control", "no-store")
	header.Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	defer func() { _ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{}) }()
	if !write(c, fmt.Sprintf("retry: %d\n\n", retryMilliseconds)) || !writeEvent(c, "ready", chatReadyData{ChatID: chatID}) {
		return
	}
	sayClosed(c, h.follow(c, sub, id))
}

func (h *ChatHandler) readable(c *gin.Context, principal auth.Principal, id pgtype.UUID) bool {
	err := h.access.CanReadChat(c.Request.Context(), principal, id)
	switch {
	case err == nil:
		return true
	case clientgone.Is(c.Request.Context(), err):
		clientgone.Abort(c, h.logger, "read chat for event stream")
	case errors.Is(err, revisions.ErrChatNotFound):
		abort(c, http.StatusNotFound, "not_found", err.Error())
	default:
		h.logger.ErrorContext(c.Request.Context(), "read chat for event stream", logattrs.Failure("chat_stream_failed", err, slog.String("chat_id", id.String()))...)
		abort(c, http.StatusInternalServerError, "internal", "internal error")
	}
	return false
}

func (h *ChatHandler) follow(c *gin.Context, sub *events.Subscription, id pgtype.UUID) closeReason {
	ping := time.NewTicker(h.pingInterval)
	defer ping.Stop()
	lifetime := time.NewTimer(h.lifetime)
	defer lifetime.Stop()
	failedChecks := 0
	for {
		select {
		case ev := <-sub.Events():
			if !writeEvent(c, ev.Type, chatFrame(ev)) {
				return unannounced
			}
		case <-ping.C:
			valid, failed := h.stillAllowed(c, id)
			if failed {
				failedChecks++
			} else {
				failedChecks = 0
			}
			if end := endAfterCheck(valid, failed, maxFailedChecks-failedChecks); end != stillOpen {
				return end
			}
			if !write(c, ": ping\n\n") {
				return unannounced
			}
		case <-lifetime.C:
			return closedLifetime
		case <-sub.Done():
			if sub.Dropped() {
				return closedSlowSubscriber
			}
			return closedStopping
		case <-c.Request.Context().Done():
			return unannounced
		}
	}
}

func chatFrame(ev events.Event) any {
	if ev.Type == events.TypeResync {
		return resyncChatData{ChatID: ev.ChatID}
	}
	return ev
}

type resyncChatData struct {
	ChatID string `json:"chat_id"`
}

func (h *ChatHandler) stillAllowed(c *gin.Context, id pgtype.UUID) (valid, failed bool) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), sessionCheckTimeout)
	defer cancel()
	principal, ok, err := h.principals.RequestPrincipal(c.Request.WithContext(ctx))
	if err != nil {
		return h.checkFailed(c, "re-check event stream credentials", "stream_auth_check_failed", err)
	}
	if !ok {
		return false, false
	}
	switch err := h.access.CanReadChat(ctx, principal, id); {
	case err == nil:
		return true, false
	case errors.Is(err, revisions.ErrChatNotFound):
		return false, false
	default:
		return h.checkFailed(c, "re-check event stream chat access", "stream_access_check_failed", err, slog.String("chat_id", id.String()))
	}
}

func (h *ChatHandler) checkFailed(c *gin.Context, message, code string, err error, attrs ...any) (valid, failed bool) {
	if c.Request.Context().Err() == nil {
		h.logger.WarnContext(c.Request.Context(), message, logattrs.Failure(code, err, attrs...)...)
	}
	return c.Request.Context().Err() == nil, true
}
