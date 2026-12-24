package stream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	maxActivityStreamsPerUser = 5
	maxActivityStreamsPerProc = 500
	activityBatch             = 100
	heldRetryInterval         = time.Second
)

type ActivityLog interface {
	Audience(ctx context.Context, p auth.Principal) (folders.Audience, error)
	Start(ctx context.Context, lastEventID string) (activity.Position, bool, error)
	Horizon(ctx context.Context) (activity.Horizon, error)
	After(ctx context.Context, a folders.Audience, f activity.Filter, from activity.Position, horizon activity.Horizon, limit int) (activity.Page, error)
	FoldersBetween(ctx context.Context, after, to activity.Position) ([]pgtype.UUID, error)
}

type Principals interface {
	RequestPrincipal(r *http.Request) (auth.Principal, bool, error)
}

type ActivityHandler struct {
	broker        *events.Broker
	log           ActivityLog
	principals    Principals
	logger        *slog.Logger
	pingInterval  time.Duration
	retryInterval time.Duration
	lifetime      time.Duration
	slots         *slots
}

func NewActivityHandler(b *events.Broker, log ActivityLog, principals Principals, logger *slog.Logger) *ActivityHandler {
	return &ActivityHandler{
		broker:        b,
		log:           log,
		principals:    principals,
		logger:        logger,
		pingInterval:  pingInterval,
		retryInterval: heldRetryInterval,
		lifetime:      maxStreamLifetime,
		slots:         newSlots(maxActivityStreamsPerUser, maxActivityStreamsPerProc),
	}
}

func (h *ActivityHandler) Open() int { return h.slots.open() }

func (h *ActivityHandler) Register(api auth.Routes) {
	api.GET("/activity/stream", auth.RoleViewer, auth.Read, h.serve)
}

type activityReader struct {
	c        *gin.Context
	log      ActivityLog
	logger   *slog.Logger
	filter   activity.Filter
	audience folders.Audience
	from     activity.Position

	checkedFolders []pgtype.UUID
	foldersReadAt  time.Time
	failedChecks   int
}

func (h *ActivityHandler) serve(c *gin.Context) {
	ctx := c.Request.Context()
	filter, err := activity.ParseFilter(c.Request.URL.Query())
	if err != nil {
		abort(c, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	principal, _ := auth.FromContext(ctx)
	key := string(principal.Kind) + ":" + principal.ID
	if status, reason := h.slots.acquire(key); status != 0 {
		abortTooManyStreams(c, status, reason, tooManyEventStreams)
		return
	}
	defer h.slots.release(key)

	follower, err := h.broker.Follow(ctx)
	if err != nil {
		abort(c, http.StatusServiceUnavailable, "shutting_down", "server is shutting down")
		return
	}
	defer follower.Close()
	own, err := h.broker.SubscribeUser(ctx, principal.ID)
	if err != nil {
		abort(c, http.StatusServiceUnavailable, "shutting_down", "server is shutting down")
		return
	}
	defer own.Close()

	from, reset, err := h.log.Start(ctx, c.GetHeader("Last-Event-ID"))
	if err != nil {
		h.refuse(c, "start activity stream", err)
		return
	}
	audience, err := h.log.Audience(ctx, principal)
	if err != nil {
		h.refuse(c, "read activity stream audience", err)
		return
	}

	header := c.Writer.Header()
	header.Set("Content-Type", eventStreamContent)
	header.Set("Cache-Control", "no-store")
	header.Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	defer func() { _ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{}) }()
	if !write(c, fmt.Sprintf("retry: %d\n\n", retryMilliseconds)) || !writeEvent(c, "ready", struct{}{}) {
		return
	}
	if reset && !writeEvent(c, "reset", struct{}{}) {
		return
	}
	reader := &activityReader{c: c, log: h.log, logger: h.logger, filter: filter, audience: audience, from: from}
	sayClosed(c, h.follow(reader, follower, own))
}

func (h *ActivityHandler) refuse(c *gin.Context, action string, err error) {
	switch {
	case errors.Is(err, activity.ErrInvalidLastEventID):
		abort(c, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, folders.ErrForbidden):
		abort(c, http.StatusForbidden, forbidden.Code, forbidden.AccessMessage)
	case clientgone.Handle(c, h.logger, action, err):
	default:
		h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("activity_stream_failed", err)...)
		abort(c, http.StatusInternalServerError, "internal", "internal error")
	}
}

type finishedDraft struct {
	DraftID string `json:"draft_id"`
}

func (h *ActivityHandler) follow(r *activityReader, follower *events.Follower, own *events.Subscription) closeReason {
	ping := time.NewTicker(h.pingInterval)
	defer ping.Stop()
	lifetime := time.NewTimer(h.lifetime)
	defer lifetime.Stop()
	var retry <-chan time.Time
	drain := func(wake *events.Wake) closeReason {
		held, end := h.drain(r, wake)
		retry = nil
		if held {
			retry = time.After(h.retryInterval)
		}
		return end
	}
	end := drain(nil)
	for end == stillOpen {
		select {
		case <-follower.Wakes():
			end = drain(follower.LatestWake())
		case e := <-own.Events():
			end = tellFinishedDraft(r.c, e)
		case <-own.Done():
			end = endOfOwnEvents(own)
		case <-retry:
			end = drain(nil)
		case <-ping.C:
			if end = h.ping(r); end == stillOpen {
				end = drain(nil)
			}
		case <-lifetime.C:
			end = closedLifetime
		case <-follower.Done():
			end = closedStopping
		case <-r.c.Request.Context().Done():
			end = unannounced
		}
	}
	return end
}

func tellFinishedDraft(c *gin.Context, e events.Event) closeReason {
	if e.Type == events.TypeDraftFinished && !writeEvent(c, e.Type, finishedDraft{DraftID: e.DraftID}) {
		return unannounced
	}
	return stillOpen
}

func endOfOwnEvents(own *events.Subscription) closeReason {
	if own.Dropped() {
		return closedSlowSubscriber
	}
	return closedStopping
}

type horizonKey struct{}

type pageKey struct {
	audience string
	from     activity.Position
}

func pageKeyOf(a folders.Audience, f activity.Filter, from activity.Position) (pageKey, error) {
	body, err := json.Marshal(struct {
		Audience folders.Audience
		Filter   activity.Filter
	}{a, f})
	return pageKey{audience: string(body), from: from}, err
}

func (r *activityReader) next(ctx context.Context, wake *events.Wake) (activity.Page, error) {
	horizon, err := events.OncePerWake(wake, horizonKey{}, func() (activity.Horizon, error) { return r.log.Horizon(ctx) })
	if err != nil {
		return activity.Page{}, err
	}
	key, err := pageKeyOf(r.audience, r.filter, r.from)
	if err != nil {
		return activity.Page{}, err
	}
	return events.OncePerWake(wake, key, func() (activity.Page, error) {
		return r.log.After(ctx, r.audience, r.filter, r.from, horizon, activityBatch)
	})
}

func (h *ActivityHandler) drain(r *activityReader, wake *events.Wake) (held bool, end closeReason) {
	ctx := r.c.Request.Context()
	for {
		page, err := r.next(ctx, wake)
		if err != nil {
			return false, r.readFailed(err)
		}
		unknown, err := r.unknownFolders(ctx, wake, page.To)
		if err != nil {
			return false, r.readFailed(err)
		}
		if len(unknown) > 0 {
			if read, end := h.readAccessFor(r, unknown); !read {
				return end == stillOpen, end
			}
			continue
		}
		for _, e := range page.Events {
			if !writeFrame(r.c, e.Seq, "activity", activity.JSONOf(e)) {
				return false, unannounced
			}
		}
		r.from = page.To
		if len(page.Events) < activityBatch {
			return page.Held, stillOpen
		}
	}
}

func (r *activityReader) readFailed(err error) closeReason {
	ctx := r.c.Request.Context()
	if ctx.Err() != nil {
		return unannounced
	}
	r.logger.ErrorContext(ctx, "read activity stream", logattrs.Failure("activity_stream_failed", err)...)
	return closedReadFailed
}

type foldersKey struct {
	after, to activity.Position
}

func (r *activityReader) unknownFolders(ctx context.Context, wake *events.Wake, to activity.Position) ([]pgtype.UUID, error) {
	if to == r.from {
		return nil, nil
	}
	named, err := events.OncePerWake(wake, foldersKey{after: r.from, to: to}, func() ([]pgtype.UUID, error) {
		return r.log.FoldersBetween(ctx, r.from, to)
	})
	if err != nil {
		return nil, err
	}
	var unknown []pgtype.UUID
	for _, id := range named {
		if !slices.Contains(r.audience.Folders, id) && !slices.Contains(r.checkedFolders, id) {
			unknown = append(unknown, id)
		}
	}
	return unknown, nil
}

func (h *ActivityHandler) readAccessFor(r *activityReader, unknown []pgtype.UUID) (read bool, end closeReason) {
	if time.Since(r.foldersReadAt) < h.retryInterval {
		return false, stillOpen
	}
	r.foldersReadAt = time.Now()
	valid, failed := h.refresh(r)
	if end := endAfterCheck(valid, failed, maxFailedChecks); end != stillOpen || failed {
		return false, end
	}
	r.checkedFolders = append(r.checkedFolders, unknown...)
	return true, stillOpen
}

func (h *ActivityHandler) ping(r *activityReader) closeReason {
	valid, failed := h.refresh(r)
	if failed {
		r.failedChecks++
	} else {
		r.failedChecks = 0
	}
	if end := endAfterCheck(valid, failed, maxFailedChecks-r.failedChecks); end != stillOpen {
		return end
	}
	if !write(r.c, ": ping\n\n") {
		return unannounced
	}
	return stillOpen
}

func (h *ActivityHandler) refresh(r *activityReader) (valid, failed bool) {
	request := r.c.Request
	ctx, cancel := context.WithTimeout(request.Context(), sessionCheckTimeout)
	defer cancel()
	principal, ok, err := h.principals.RequestPrincipal(request.WithContext(ctx))
	if err != nil {
		return h.checkFailed(request, "re-check activity stream credentials", "stream_auth_check_failed", err)
	}
	if !ok {
		return false, false
	}
	audience, err := h.log.Audience(ctx, principal)
	switch {
	case err == nil:
		r.audience = audience
		return true, false
	case errors.Is(err, folders.ErrForbidden):
		return false, false
	}
	return h.checkFailed(request, "re-check activity stream access", "stream_access_check_failed", err)
}

func (h *ActivityHandler) checkFailed(r *http.Request, message, code string, err error) (valid, failed bool) {
	if r.Context().Err() == nil {
		h.logger.WarnContext(r.Context(), message, logattrs.Failure(code, err)...)
	}
	return r.Context().Err() == nil, true
}

func writeFrame(c *gin.Context, id int64, name string, data any) bool {
	body, err := json.Marshal(data)
	if err != nil {
		return false
	}
	return write(c, fmt.Sprintf("id: %d\nevent: %s\ndata: %s\n\n", id, name, body))
}
