package webhooks

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	leaseTTL      = 60 * time.Second
	pollInterval  = 5 * time.Second
	maxConcurrent = 4
	pageSize      = 20
	maxPerClaim   = 50
	maxClaimTime  = 20 * time.Second
	finishTimeout = 5 * time.Second
)

var errLeaseLost = errors.New("webhook lease lost")

type Principals interface {
	Principal(ctx context.Context, kind auth.PrincipalKind, id string) (auth.Principal, error)
}

type Followers interface {
	Follow(ctx context.Context) (*events.Follower, error)
}

type WorkerDeps struct {
	DB         *db.DB
	Activity   *activity.Store
	Principals Principals
	Sender     Sender
	Key        sealed.Sealer
	Followers  Followers
	Served     *workspace.Served
	On         func(context.Context) bool
	InstanceID string
	Logger     *slog.Logger
	Now        func() time.Time
}

type Worker struct {
	WorkerDeps
	source source
}

func NewWorker(d WorkerDeps) *Worker {
	if d.Served == nil {
		panic("webhooks.NewWorker needs the served workspaces")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	d.Key = sealed.OrUnset(d.Key)
	return &Worker{WorkerDeps: d, source: source{store: d.Activity}}
}

func (w *Worker) Run(ctx context.Context) {
	w.Served.Each(ctx, w.runIn)
}

func (w *Worker) runIn(ctx context.Context) {
	var wakes <-chan struct{}
	var gone <-chan struct{}
	if w.Followers != nil {
		follower, err := w.Followers.Follow(ctx)
		if err == nil {
			defer follower.Close()
			wakes, gone = follower.Wakes(), follower.Done()
		} else if !errors.Is(err, events.ErrClosed) {
			w.Logger.WarnContext(ctx, "webhook worker cannot follow activity", logattrs.Failure("follow_failed", err)...)
		}
	}
	timer := time.NewTicker(pollInterval)
	defer timer.Stop()
	for {
		w.pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-wakes:
		case <-gone:
			wakes, gone = nil, nil
		}
	}
}

func (w *Worker) on(ctx context.Context) bool { return w.On == nil || w.On(ctx) }

func (w *Worker) pass(ctx context.Context) {
	slots := make(chan struct{}, maxConcurrent)
	claimed := []pgtype.UUID{}
	var running sync.WaitGroup
	defer running.Wait()
	for ctx.Err() == nil {
		if !w.on(ctx) {
			return
		}
		slots <- struct{}{}
		row, err := w.DB.Queries().ClaimWebhook(ctx, dbsqlc.ClaimWebhookParams{
			InstanceID: pgtype.Text{String: w.InstanceID, Valid: true}, LeaseSeconds: leaseTTL.Seconds(), Done: claimed,
		})
		if err != nil {
			<-slots
			if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
				w.Logger.ErrorContext(ctx, "claim webhook", logattrs.Failure("webhook_claim_failed", err)...)
			}
			return
		}
		claimed = append(claimed, row.ID)
		running.Go(func() {
			defer func() { <-slots }()
			w.serve(ctx, row)
		})
	}
}

type claim struct {
	row      dbsqlc.Webhook
	failures int32
}

func (w *Worker) audienceOf(ctx context.Context, row dbsqlc.Webhook) (audience, bool) {
	owner, err := w.Principals.Principal(ctx, auth.PrincipalKind(row.OwnerKind), row.OwnerID.String())
	switch {
	case errors.Is(err, auth.ErrPrincipalGone) || (err == nil && !owner.Role.AtLeast(auth.RoleAdmin)):
		w.disable(ctx, row, ReasonOwner)
		return audience{}, false
	case err != nil:
		if ctx.Err() == nil {
			w.logFailure(ctx, "read webhook owner", "webhook_owner_failed", err, row)
		}
		return audience{}, false
	}
	got, err := w.source.audience(ctx, owner)
	if err != nil {
		if ctx.Err() == nil {
			w.logFailure(ctx, "read webhook audience", "webhook_audience_failed", err, row)
		}
		return audience{}, false
	}
	return got, true
}

func (w *Worker) serve(ctx context.Context, row dbsqlc.Webhook) {
	defer w.release(ctx, row)
	audience, ok := w.audienceOf(ctx, row)
	if !ok {
		return
	}
	c := &claim{row: row, failures: row.ConsecutiveFailures}
	at := cursor{xid: row.CursorXid.Uint64, seq: row.CursorSeq}
	started := time.Now()
	sent := 0
	for {
		page, to, readSize, err := w.readPage(ctx, row, audience, at)
		if err != nil {
			return
		}
		for i := 0; i < len(page); {
			if sent >= maxPerClaim || time.Since(started) >= maxClaimTime {
				return
			}
			if stale := expiredRun(page[i:], w.Now()); stale > 0 {
				if !w.expire(ctx, c, page[i:i+stale]) {
					return
				}
				i += stale
				continue
			}
			if !w.send(ctx, c, page[i]) {
				return
			}
			sent++
			i++
		}
		if to != at && !w.advanceTo(ctx, c, to) {
			return
		}
		at = to
		if readSize < pageSize {
			return
		}
	}
}

func (w *Worker) readPage(ctx context.Context, row dbsqlc.Webhook, audience audience, at cursor) (kept []activity.Event, to cursor, readSize int, err error) {
	page, to, err := w.source.next(ctx, audience, row.EventTypes, at, pageSize)
	if err != nil {
		if ctx.Err() == nil {
			w.logFailure(ctx, "read activity for webhook", "webhook_read_failed", err, row)
		}
		return nil, at, 0, err
	}
	kept, err = keepAssigned(ctx, w.DB.Queries(), row.AssignedTo, page)
	if err != nil {
		if ctx.Err() == nil {
			w.logFailure(ctx, "read the agents of the webhook's runs", "webhook_assigned_failed", err, row)
		}
		return nil, at, 0, err
	}
	return kept, to, len(page), nil
}

func (w *Worker) send(ctx context.Context, c *claim, e activity.Event) bool {
	if !w.on(ctx) {
		return false
	}
	current, err := w.DB.Queries().RenewWebhookLease(ctx, dbsqlc.RenewWebhookLeaseParams{
		ID: c.row.ID, LeaseID: c.row.LeaseID, LeaseSeconds: leaseTTL.Seconds(),
	})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			w.logFailure(ctx, "renew webhook lease", "webhook_lease_failed", err, c.row)
		}
		return false
	}
	if current.OwnerKind != c.row.OwnerKind || current.OwnerID != c.row.OwnerID || !slices.Equal(current.EventTypes, c.row.EventTypes) || current.AssignedTo != c.row.AssignedTo {
		return false
	}
	secret, err := openSecret(ctx, w.Key, c.row.ID, current.SecretCiphertext)
	if errors.Is(err, ErrSecretUnreadable) || errors.Is(err, ErrNoSecretKey) {
		w.disable(ctx, c.row, ReasonSecretUnreadable)
		return false
	}
	if err != nil {
		if ctx.Err() == nil {
			w.logFailure(ctx, "open webhook secret", "webhook_secret_lookup_failed", err, c.row)
		}
		return false
	}
	body, deliveryID, err := eventPayload(c.row.ID.String(), current.Format, e)
	if err != nil {
		w.logFailure(ctx, "encode webhook payload", "webhook_payload_failed", err, c.row)
		return false
	}
	got, err := deliver(ctx, w.Sender, w.Now(), destination{url: current.Url, allowPrivate: current.AllowPrivate, granted: current.PrivateGranted}, secret, deliveryID, e.Type, body)
	if err != nil {
		return false
	}
	return w.record(ctx, c, e, deliveryID, got)
}

func (w *Worker) record(ctx context.Context, c *claim, e activity.Event, deliveryID string, got attempt) bool {
	recordCtx, cancel := finishContext(ctx)
	defer cancel()
	failed := got.outcome == outcomeFailed
	failures := int32(0)
	var reason string
	err := w.DB.InTx(recordCtx, func(q *dbsqlc.Queries) error {
		if _, err := q.InsertWebhookDelivery(recordCtx, deliveryParams(c.row.ID, deliveryID, e.Type, pgtype.Int8{Int64: e.Seq, Valid: true}, got)); err != nil {
			return err
		}
		var changed int64
		var err error
		if failed {
			failures = c.failures + 1
			reason = disableReason(failures, got)
			changed, err = q.FailWebhook(recordCtx, dbsqlc.FailWebhookParams{
				ID: c.row.ID, LeaseID: c.row.LeaseID, ConsecutiveFailures: failures,
				RetryInSeconds: nextAttempt(int(failures), got.status, got.retryAfter).Seconds(),
				DisabledAt:     pgtype.Timestamptz{Time: w.Now(), Valid: reason != ""},
				DisabledReason: pgtype.Text{String: reason, Valid: reason != ""},
			})
		} else {
			changed, err = q.AdvanceWebhook(recordCtx, dbsqlc.AdvanceWebhookParams{
				ID: c.row.ID, LeaseID: c.row.LeaseID,
				CursorXid: pgtype.Uint64{Uint64: cursorOf(e).xid, Valid: true}, CursorSeq: cursorOf(e).seq,
			})
		}
		if err != nil {
			return err
		}
		if changed == 0 {
			return errLeaseLost
		}
		return nil
	})
	if err != nil {
		if !errors.Is(err, errLeaseLost) {
			w.logFailure(ctx, "record webhook delivery", "webhook_record_failed", err, c.row)
		}
		return false
	}
	c.failures = failures
	w.recordDelivery(ctx, c.row, e, got)
	if failed {
		w.Logger.WarnContext(ctx, "webhook delivery failed",
			slog.String("webhook_id", c.row.ID.String()), slog.Int("status_code", got.status), slog.String("error_code", got.errorCode))
		if reason != "" {
			w.Logger.InfoContext(ctx, "webhook disabled", slog.String("webhook_id", c.row.ID.String()), slog.String("reason", reason))
		}
	}
	return !failed
}

func (w *Worker) expire(ctx context.Context, c *claim, stale []activity.Event) bool {
	recordCtx, cancel := finishContext(ctx)
	defer cancel()
	last := cursorOf(stale[len(stale)-1])
	err := w.DB.InTx(recordCtx, func(q *dbsqlc.Queries) error {
		changed, err := q.AdvanceWebhook(recordCtx, dbsqlc.AdvanceWebhookParams{
			ID: c.row.ID, LeaseID: c.row.LeaseID,
			CursorXid: pgtype.Uint64{Uint64: last.xid, Valid: true}, CursorSeq: last.seq,
		})
		if err != nil {
			return err
		}
		if changed == 0 {
			return errLeaseLost
		}
		for _, e := range stale {
			passedOver := deliveryParams(c.row.ID, deliveryIDOf(c.row.ID.String(), e), e.Type, pgtype.Int8{Int64: e.Seq, Valid: true},
				attempt{outcome: outcomeSkipped, errorCode: errorExpired})
			if _, err := q.InsertWebhookDelivery(recordCtx, passedOver); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if !errors.Is(err, errLeaseLost) {
			w.logFailure(ctx, "record expired webhook events", "webhook_expire_failed", err, c.row)
		}
		return false
	}
	c.failures = 0
	return true
}

func (w *Worker) recordDelivery(ctx context.Context, row dbsqlc.Webhook, e activity.Event, got attempt) {
	outcome := audit.OutcomeSuccess
	if got.outcome != outcomeDelivered {
		outcome = audit.OutcomeFailed
	}
	err := audit.RecordNow(context.WithoutCancel(ctx), audit.Event{
		Action:   "webhook.deliver",
		Outcome:  outcome,
		Reason:   got.errorCode,
		Status:   got.status,
		Target:   audit.Target{Kind: "webhook", ID: row.ID.String(), Name: row.Name},
		Duration: got.duration,
		Data:     map[string]any{"event_type": e.Type},
	})
	if err != nil && !errors.Is(err, audit.ErrNotInstalled) {
		w.logFailure(ctx, "record webhook delivery for audit", "webhook_audit_failed", err, row)
	}
}

func disableReason(failures int32, got attempt) string {
	switch {
	case got.gone:
		return ReasonGone
	case failures >= failingAfter:
		return ReasonFailing
	}
	return ""
}

func (w *Worker) advanceTo(ctx context.Context, c *claim, to cursor) bool {
	recordCtx, cancel := finishContext(ctx)
	defer cancel()
	changed, err := w.DB.Queries().AdvanceWebhook(recordCtx, dbsqlc.AdvanceWebhookParams{
		ID: c.row.ID, LeaseID: c.row.LeaseID,
		CursorXid: pgtype.Uint64{Uint64: to.xid, Valid: true}, CursorSeq: to.seq,
	})
	if err != nil {
		w.logFailure(ctx, "advance webhook cursor", "webhook_advance_failed", err, c.row)
		return false
	}
	c.failures = 0
	return changed > 0
}

func (w *Worker) disable(ctx context.Context, row dbsqlc.Webhook, reason string) {
	disableCtx, cancel := finishContext(ctx)
	defer cancel()
	changed, err := w.DB.Queries().DisableLeasedWebhook(disableCtx, dbsqlc.DisableLeasedWebhookParams{
		ID: row.ID, LeaseID: row.LeaseID, Reason: pgtype.Text{String: reason, Valid: true},
	})
	if err != nil {
		w.logFailure(ctx, "disable webhook", "webhook_disable_failed", err, row)
		return
	}
	if changed > 0 {
		w.Logger.InfoContext(ctx, "webhook disabled", slog.String("webhook_id", row.ID.String()), slog.String("reason", reason))
	}
}

func (w *Worker) release(ctx context.Context, row dbsqlc.Webhook) {
	releaseCtx, cancel := finishContext(ctx)
	defer cancel()
	if _, err := w.DB.Queries().ReleaseWebhook(releaseCtx, dbsqlc.ReleaseWebhookParams{ID: row.ID, LeaseID: row.LeaseID}); err != nil {
		w.logFailure(ctx, "release webhook", "webhook_release_failed", err, row)
	}
}

func (w *Worker) logFailure(ctx context.Context, message, code string, err error, row dbsqlc.Webhook) {
	w.Logger.ErrorContext(ctx, message, logattrs.Failure(code, err, slog.String("webhook_id", row.ID.String()))...)
}

func finishContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
}
