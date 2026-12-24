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
	"github.com/observebase/observebase/internal/livetext"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
)

const runEnded = "run.ended"

type RunAccess interface {
	OpenRun(ctx context.Context, by auth.Principal, id pgtype.UUID) (revisions.WatchedRun, error)
	RecheckRun(ctx context.Context, by auth.Principal, id pgtype.UUID) (revisions.WatchedRun, error)
}

type RunText interface {
	Read(ctx context.Context, id pgtype.UUID) (livetext.Text, bool, error)
}

type RunHandler struct {
	broker       *events.Broker
	principals   Principals
	access       RunAccess
	text         RunText
	logger       *slog.Logger
	pingInterval time.Duration
	lifetime     time.Duration
	slots        *slots
}

func NewRunHandler(b *events.Broker, principals Principals, access RunAccess, text RunText, logger *slog.Logger) *RunHandler {
	return &RunHandler{broker: b, principals: principals, access: access, text: text, logger: logger, pingInterval: pingInterval, lifetime: maxStreamLifetime, slots: newSlots(maxStreamsPerUser, maxStreamsPerProc)}
}

func (h *RunHandler) Open() int { return h.slots.open() }

func (h *RunHandler) Register(api auth.Routes) {
	api.GET("/runs/:id/events", auth.RoleViewer, auth.Read, h.serve)
}

type runTextData struct {
	RunID      string          `json:"run_id"`
	State      revisions.State `json:"state"`
	ClaimEpoch int             `json:"claim_epoch"`
	Text       *string         `json:"text"`
	End        int64           `json:"end"`
}

type runDeltaData struct {
	RunID      string `json:"run_id"`
	ClaimEpoch int    `json:"claim_epoch"`
	Start      int64  `json:"start"`
	End        int64  `json:"end"`
	Text       string `json:"text"`
}

type runStateData struct {
	RunID      string          `json:"run_id"`
	State      revisions.State `json:"state"`
	ClaimEpoch int             `json:"claim_epoch"`
}

func (h *RunHandler) serve(c *gin.Context) {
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

	sub, err := h.broker.SubscribeRun(c.Request.Context(), id.String())
	if err != nil {
		abort(c, http.StatusServiceUnavailable, "shutting_down", "server is shutting down")
		return
	}
	defer sub.Close()
	own, err := h.broker.SubscribeUser(c.Request.Context(), principal.ID)
	if err != nil {
		abort(c, http.StatusServiceUnavailable, "shutting_down", "server is shutting down")
		return
	}
	defer own.Close()

	w := &watchedRun{h: h, c: c, id: id}
	if !w.open(principal) {
		return
	}
	header := c.Writer.Header()
	header.Set("Content-Type", eventStreamContent)
	header.Set("Cache-Control", "no-store")
	header.Set("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	defer func() { _ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{}) }()
	if !write(c, fmt.Sprintf("retry: %d\n\n", retryMilliseconds)) {
		return
	}
	end := w.show("ready")
	if end == stillOpen {
		end = w.follow(sub, own)
	}
	sayClosed(c, end)
}

type watchedRun struct {
	h            *RunHandler
	c            *gin.Context
	id           pgtype.UUID
	run          revisions.WatchedRun
	text         livetext.Text
	failedChecks int
	unsure       bool
}

func (w *watchedRun) open(principal auth.Principal) bool {
	ctx := w.c.Request.Context()
	run, err := w.h.access.OpenRun(ctx, principal, w.id)
	if err == nil {
		err = w.read(ctx, run)
	}
	switch {
	case err == nil:
		return true
	case clientgone.Is(ctx, err):
		clientgone.Abort(w.c, w.h.logger, "read run for event stream")
	case errors.Is(err, revisions.ErrRequestNotFound):
		abort(w.c, http.StatusNotFound, "not_found", err.Error())
	default:
		w.h.logger.ErrorContext(ctx, "read run for event stream", logattrs.Failure("run_stream_failed", err, slog.String("agent_request_id", w.id.String()))...)
		abort(w.c, http.StatusInternalServerError, "internal", "internal error")
	}
	return false
}

func (w *watchedRun) read(ctx context.Context, run revisions.WatchedRun) error {
	text := livetext.Text{ClaimEpoch: run.ClaimEpoch}
	if run.ShowsText {
		stored, found, err := w.h.text.Read(ctx, w.id)
		if err != nil {
			return err
		}
		if found && stored.ClaimEpoch >= run.ClaimEpoch {
			text = stored
			run.ClaimEpoch = stored.ClaimEpoch
		}
	}
	w.run, w.text = run, text
	return nil
}

func (w *watchedRun) follow(sub, own *events.Subscription) closeReason {
	ping := time.NewTicker(w.h.pingInterval)
	defer ping.Stop()
	lifetime := time.NewTimer(w.h.lifetime)
	defer lifetime.Stop()
	for {
		select {
		case ev := <-sub.Events():
			if end := w.forwardAfter(own, ev); end != stillOpen {
				return end
			}
		case <-own.Events():
			if end := w.recheck(false); end != stillOpen {
				return end
			}
		case <-ping.C:
			if end := w.recheck(false); end != stillOpen {
				return end
			}
			if !write(w.c, ": ping\n\n") {
				return unannounced
			}
		case <-lifetime.C:
			return closedLifetime
		case <-sub.Done():
			if sub.Dropped() {
				return closedSlowSubscriber
			}
			return closedStopping
		case <-w.c.Request.Context().Done():
			return unannounced
		}
	}
}

func (w *watchedRun) forwardAfter(own *events.Subscription, ev events.Event) closeReason {
	select {
	case <-own.Events():
		if end := w.recheck(false); end != stillOpen {
			return end
		}
	default:
	}
	return w.forward(ev)
}

func (w *watchedRun) forward(ev events.Event) closeReason {
	switch ev.Type {
	case events.TypeResync:
		return w.resync()
	case events.TypeRunText:
		return w.forwardText(ev)
	case events.TypeRunChanged:
		return w.recheck(true)
	}
	return stillOpen
}

func (w *watchedRun) forwardText(ev events.Event) closeReason {
	switch {
	case w.unsure, !w.run.ShowsText, ev.ClaimEpoch < w.text.ClaimEpoch, ev.ClaimEpoch == w.text.ClaimEpoch && ev.End <= w.text.End:
		return stillOpen
	case ev.ClaimEpoch > w.text.ClaimEpoch && ev.Start != 0, ev.ClaimEpoch == w.text.ClaimEpoch && ev.Start != w.text.End:
		return w.resync()
	}
	w.text = livetext.Text{ClaimEpoch: ev.ClaimEpoch, End: ev.End}
	return w.send(events.TypeRunText, runDeltaData{RunID: w.id.String(), ClaimEpoch: ev.ClaimEpoch, Start: ev.Start, End: ev.End, Text: ev.Text})
}

func (w *watchedRun) changed(run revisions.WatchedRun) closeReason {
	if run.ClaimEpoch > w.text.ClaimEpoch {
		w.text = livetext.Text{ClaimEpoch: run.ClaimEpoch}
	}
	w.run = run
	name := events.TypeRunChanged
	if run.State.Terminal() {
		name = runEnded
	}
	if end := w.send(name, runStateData{RunID: w.id.String(), State: run.State, ClaimEpoch: run.ClaimEpoch}); end != stillOpen {
		return end
	}
	if run.State.Terminal() {
		return unannounced
	}
	return stillOpen
}

func (w *watchedRun) show(name string) closeReason {
	data := runTextData{RunID: w.id.String(), State: w.run.State, ClaimEpoch: w.run.ClaimEpoch, End: w.text.End}
	if w.run.ShowsText {
		data.Text = &w.text.Text
	}
	if end := w.send(name, data); end != stillOpen || !w.run.State.Terminal() {
		return end
	}
	return w.changed(w.run)
}

func (w *watchedRun) send(name string, data any) closeReason {
	if !writeEvent(w.c, name, data) {
		return unannounced
	}
	return stillOpen
}

func (w *watchedRun) resync() closeReason {
	run, valid, failed := w.check()
	if end := endAfterCheck(valid, failed, 0); end != stillOpen {
		return end
	}
	return w.showAgain(run)
}

func (w *watchedRun) showAgain(run revisions.WatchedRun) closeReason {
	ctx, cancel := context.WithTimeout(w.c.Request.Context(), sessionCheckTimeout)
	defer cancel()
	if err := w.read(ctx, run); err != nil {
		if w.c.Request.Context().Err() != nil {
			return unannounced
		}
		w.h.logger.ErrorContext(ctx, "read run text for event stream", logattrs.Failure("run_stream_failed", err, slog.String("agent_request_id", w.id.String()))...)
		return closedReadFailed
	}
	w.unsure = false
	return w.show(events.TypeResync)
}

func (w *watchedRun) recheck(announced bool) closeReason {
	run, valid, failed := w.check()
	if failed {
		w.failedChecks++
	} else {
		w.failedChecks = 0
	}
	if end := endAfterCheck(valid, failed, maxFailedChecks-w.failedChecks); end != stillOpen {
		return end
	}
	switch {
	case failed:
		w.unsure = true
		return stillOpen
	case w.unsure, run.ShowsText != w.run.ShowsText:
		return w.showAgain(run)
	case announced, run != w.run:
		return w.changed(run)
	}
	return stillOpen
}

func (w *watchedRun) check() (run revisions.WatchedRun, valid, failed bool) {
	ctx, cancel := context.WithTimeout(w.c.Request.Context(), sessionCheckTimeout)
	defer cancel()
	principal, ok, err := w.h.principals.RequestPrincipal(w.c.Request.WithContext(ctx))
	if err != nil {
		valid, failed = w.checkFailed("re-check event stream credentials", "stream_auth_check_failed", err)
		return run, valid, failed
	}
	if !ok {
		return run, false, false
	}
	run, err = w.h.access.RecheckRun(ctx, principal, w.id)
	switch {
	case err == nil:
		return run, true, false
	case errors.Is(err, revisions.ErrRequestNotFound):
		return run, false, false
	}
	valid, failed = w.checkFailed("re-check event stream run access", "stream_access_check_failed", err, slog.String("agent_request_id", w.id.String()))
	return run, valid, failed
}

func (w *watchedRun) checkFailed(message, code string, err error, attrs ...any) (valid, failed bool) {
	ctx := w.c.Request.Context()
	if ctx.Err() == nil {
		w.h.logger.WarnContext(ctx, message, logattrs.Failure(code, err, attrs...)...)
	}
	return ctx.Err() == nil, true
}
