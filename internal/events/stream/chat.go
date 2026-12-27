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
	AgentFeed(ctx context.Context, by auth.Principal, chatID pgtype.UUID) (revisions.AgentFeed, error)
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

	feed := &feedStream{broker: h.broker}
	defer feed.close()
	if !h.readable(c, principal, id, feed) {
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
	sayClosed(c, h.follow(c, sub, feed, id))
}

func (h *ChatHandler) check(ctx context.Context, principal auth.Principal, id pgtype.UUID, feed *feedStream) (feedChanged bool, err error) {
	if err := h.access.CanReadChat(ctx, principal, id); err != nil {
		return false, err
	}
	now, err := h.access.AgentFeed(ctx, principal, id)
	if err != nil {
		return false, err
	}
	return feed.follow(ctx, now)
}

func (h *ChatHandler) readable(c *gin.Context, principal auth.Principal, id pgtype.UUID, feed *feedStream) bool {
	_, err := h.check(c.Request.Context(), principal, id, feed)
	switch {
	case err == nil:
		return true
	case errors.Is(err, events.ErrClosed):
		abort(c, http.StatusServiceUnavailable, "shutting_down", "server is shutting down")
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

func (h *ChatHandler) follow(c *gin.Context, sub *events.Subscription, feed *feedStream, id pgtype.UUID) closeReason {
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
		case ev := <-feed.events():
			if shown, ok := feed.frame(ev); ok && !writeEvent(c, shown.Type, shown) {
				return unannounced
			}
		case <-ping.C:
			if end := h.ping(c, id, feed, &failedChecks); end != stillOpen {
				return end
			}
		case <-lifetime.C:
			return closedLifetime
		case <-sub.Done():
			return endOf(sub)
		case <-feed.done():
			return endOf(feed.sub)
		case <-c.Request.Context().Done():
			return unannounced
		}
	}
}

func (h *ChatHandler) ping(c *gin.Context, id pgtype.UUID, feed *feedStream, failedChecks *int) closeReason {
	feedChanged, valid, failed := h.stillAllowed(c, id, feed)
	if failed {
		*failedChecks++
	} else {
		*failedChecks = 0
	}
	if end := endAfterCheck(valid, failed, maxFailedChecks-*failedChecks); end != stillOpen {
		return end
	}
	if feedChanged && !writeEvent(c, events.TypeResync, resyncChatData{ChatID: id.String()}) || !write(c, ": ping\n\n") {
		return unannounced
	}
	return stillOpen
}

func endOf(sub *events.Subscription) closeReason {
	if sub.Dropped() {
		return closedSlowSubscriber
	}
	return closedStopping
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

func (h *ChatHandler) stillAllowed(c *gin.Context, id pgtype.UUID, feed *feedStream) (feedChanged, valid, failed bool) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), sessionCheckTimeout)
	defer cancel()
	principal, ok, err := h.principals.RequestPrincipal(c.Request.WithContext(ctx))
	if err != nil {
		valid, failed = h.checkFailed(c, "re-check event stream credentials", "stream_auth_check_failed", err)
		return false, valid, failed
	}
	if !ok {
		return false, false, false
	}
	switch feedChanged, err = h.check(ctx, principal, id, feed); {
	case err == nil:
		return feedChanged, true, false
	case errors.Is(err, revisions.ErrChatNotFound):
		return false, false, false
	default:
		valid, failed = h.checkFailed(c, "re-check event stream chat access", "stream_access_check_failed", err, slog.String("chat_id", id.String()))
		return false, valid, failed
	}
}

func (h *ChatHandler) checkFailed(c *gin.Context, message, code string, err error, attrs ...any) (valid, failed bool) {
	if c.Request.Context().Err() == nil {
		h.logger.WarnContext(c.Request.Context(), message, logattrs.Failure(code, err, attrs...)...)
	}
	return c.Request.Context().Err() == nil, true
}
