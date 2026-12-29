package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"net/url"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	leaseTTL      = 90 * time.Second
	attemptLimit  = 60 * time.Second
	pollInterval  = 5 * time.Second
	maxConcurrent = 4
	finishTimeout = 5 * time.Second
	firstRetry    = 15 * time.Second
	longestRetry  = 15 * time.Minute
	giveUpAfter   = 24 * time.Hour
	maxAlerts     = 20

	errorNoMailServer     = "mail_server_missing"
	errorSecret           = "secret_unreadable"
	errorUserRemoved      = "user_removed"
	errorInvalidAddress   = "invalid_address"
	errorExpired          = "expired"
	errorInternal         = "internal"
	errorUnreachable      = "unreachable"
	errorBlockedAddress   = "blocked_address"
	errorDomainNotAllowed = "domain_not_allowed"
	errorTLS              = "tls_failed"
	errorLogin            = "login_refused"
	errorSender           = "sender_refused"
	errorRecipient        = "recipient_refused"
	errorRefused          = "message_refused"
)

type MailSender interface {
	SendMail(ctx context.Context, m egress.Mail) error
}

type WorkerDeps struct {
	DB     *db.DB
	Sender MailSender
	Key    sealed.Sealer
	Served *workspace.Served
	Base   func(context.Context) *url.URL
	Logger *slog.Logger
}

type Worker struct{ WorkerDeps }

func NewWorker(d WorkerDeps) *Worker {
	if d.Served == nil {
		panic("notifications.NewWorker needs the served workspaces")
	}
	d.Key = sealed.OrUnset(d.Key)
	return &Worker{WorkerDeps: d}
}

func (w *Worker) Run(ctx context.Context) {
	w.Served.Each(ctx, w.runIn)
}

func (w *Worker) runIn(ctx context.Context) {
	timer := time.NewTicker(pollInterval)
	defer timer.Stop()
	for {
		w.pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

func (w *Worker) pass(ctx context.Context) {
	slots := make(chan struct{}, maxConcurrent)
	var running sync.WaitGroup
	defer running.Wait()
	for ctx.Err() == nil {
		slots <- struct{}{}
		row, err := w.DB.Queries().ClaimNotification(ctx, dbsqlc.ClaimNotificationParams{LeaseSeconds: leaseTTL.Seconds(), GiveUpSeconds: giveUpAfter.Seconds()})
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
				w.Logger.ErrorContext(ctx, "claim notification", logattrs.Failure("notification_claim_failed", err)...)
			}
			return
		}
		running.Go(func() {
			defer func() { <-slots }()
			w.serve(ctx, row)
		})
	}
}

type result struct {
	code      string
	status    int
	permanent bool
	unsent    bool
	duration  time.Duration
}

func (w *Worker) serve(ctx context.Context, row dbsqlc.ClaimNotificationRow) {
	attemptCtx, stop := context.WithTimeout(ctx, attemptLimit)
	defer stop()
	got, err := w.attempt(attemptCtx, row)
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	if err != nil {
		if ctx.Err() == nil {
			w.logFailure(ctx, "send notification", "notification_attempt_failed", err, row)
			got = result{code: errorInternal}
			_, err = w.DB.Queries().RetryNotification(finishCtx, w.retry(row, got))
		} else {
			_, err = w.DB.Queries().ReleaseNotification(finishCtx, dbsqlc.ReleaseNotificationParams{ID: row.ID, LeaseID: row.LeaseID})
		}
		if err != nil {
			w.logFailure(ctx, "release notification", "notification_release_failed", err, row)
		}
		return
	}
	if err := w.record(finishCtx, row, got); err != nil {
		w.logFailure(ctx, "record notification", "notification_record_failed", err, row)
		return
	}
	w.audit(ctx, row, got)
}

func (w *Worker) attempt(ctx context.Context, row dbsqlc.ClaimNotificationRow) (result, error) {
	if row.Expired {
		return result{code: errorExpired, permanent: true, unsent: true}, nil
	}
	to, failed, err := w.recipient(ctx, row)
	if err != nil || failed != "" {
		return result{code: failed, permanent: true, unsent: true}, err
	}
	server, err := w.DB.Queries().GetMailServer(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return result{code: errorNoMailServer}, nil
	}
	if err != nil {
		return result{}, err
	}
	from, err := mail.ParseAddress(server.FromAddress)
	if err != nil {
		return result{}, err
	}
	password, err := w.password(ctx, server)
	if errors.Is(err, sealed.ErrUnreadable) || errors.Is(err, sealed.ErrNoKey) {
		return result{code: errorSecret}, nil
	}
	if err != nil {
		return result{}, err
	}
	base := w.Base(ctx)
	message, err := w.message(ctx, row, base)
	if err != nil {
		return result{}, err
	}
	body, err := message.encode(from, to, row.ID.String(), row.CreatedAt.Time)
	if err != nil {
		return result{}, err
	}
	greeting := ""
	if base != nil {
		greeting = base.Hostname()
	}
	started := time.Now()
	err = w.Sender.SendMail(ctx, egress.Mail{
		Host: server.Host, Port: int(server.Port), Security: server.Security, Username: server.Username.String, Password: password, Greeting: greeting,
		From: from.Address, To: to.Address, Message: body, Reach: egress.ReachFor(server.AllowPrivate, server.PrivateGranted),
	})
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		return result{}, ctx.Err()
	}
	got := resultOf(err)
	got.duration = time.Since(started)
	return got, nil
}

func (w *Worker) message(ctx context.Context, row dbsqlc.ClaimNotificationRow, base *url.URL) (message, error) {
	switch Kind(row.Kind) {
	case KindTest:
		return testMessage(base), nil
	case KindAlert:
		alerts, err := w.DB.Queries().ListNotifiedAlerts(ctx, dbsqlc.ListNotifiedAlertsParams{Ids: row.AlertIds, RowLimit: maxAlerts})
		if err != nil {
			return message{}, err
		}
		if len(alerts) == 0 {
			return message{}, errors.New("the alerts of a notification are gone")
		}
		return alertMessage(alerts, len(row.AlertIds), base), nil
	case KindQuestion:
		asked, err := w.DB.Queries().GetNotifiedQuestion(ctx, row.QuestionID)
		if err != nil {
			return message{}, err
		}
		return questionMessage(asked, base), nil
	}
	return message{}, fmt.Errorf("no message for notification kind %q", row.Kind)
}

func (w *Worker) recipient(ctx context.Context, row dbsqlc.ClaimNotificationRow) (to *mail.Address, failed string, err error) {
	user, err := w.DB.Queries().NotificationRecipient(ctx, dbsqlc.NotificationRecipientParams{UserID: row.UserID, Kind: row.Kind})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errorUserRemoved, nil
	}
	if err != nil {
		return nil, "", err
	}
	to, err = mail.ParseAddress(user.Email)
	if err != nil {
		return nil, errorInvalidAddress, nil //nolint:nilerr // the stored result names the invalid address
	}
	to.Name = user.Name
	return to, "", nil
}

func (w *Worker) password(ctx context.Context, server dbsqlc.MailServer) (string, error) {
	if server.PasswordCiphertext == nil {
		return "", nil
	}
	plain, err := w.Key.Open(ctx, sealed.PurposeMailPassword, server.ID, server.PasswordCiphertext)
	return string(plain), err
}

func resultOf(err error) result {
	if err == nil {
		return result{}
	}
	var refused *egress.MailError
	if errors.As(err, &refused) {
		got := result{code: errorRefused, status: refused.Status, permanent: refused.Permanent()}
		switch {
		case errors.Is(err, egress.ErrMailTLS):
			got.code = errorTLS
		case errors.Is(err, egress.ErrMailLogin):
			got.code = errorLogin
		case errors.Is(err, egress.ErrMailSender):
			got.code = errorSender
		case errors.Is(err, egress.ErrMailRecipient):
			got.code = errorRecipient
		}
		return got
	}
	switch {
	case errors.Is(err, egress.ErrBlockedAddress):
		return result{code: errorBlockedAddress}
	case errors.Is(err, egress.ErrNotAllowed):
		return result{code: errorDomainNotAllowed}
	}
	return result{code: errorUnreachable}
}

func retryDelay(attempts int32) time.Duration {
	delay := firstRetry
	for range attempts {
		delay *= 2
		if delay >= longestRetry {
			return longestRetry
		}
	}
	return delay
}

func (w *Worker) retry(row dbsqlc.ClaimNotificationRow, got result) dbsqlc.RetryNotificationParams {
	return dbsqlc.RetryNotificationParams{
		ID: row.ID, LeaseID: row.LeaseID, ErrorCode: pgtype.Text{String: got.code, Valid: true}, StatusCode: statusOf(got), RetryInSeconds: retryDelay(row.Attempts).Seconds(),
	}
}

func statusOf(got result) pgtype.Int4 {
	return pgtype.Int4{Int32: int32(got.status), Valid: got.status != 0} //nolint:gosec // an SMTP reply code has three digits
}

func (w *Worker) record(ctx context.Context, row dbsqlc.ClaimNotificationRow, got result) error {
	if got.code != "" && !got.permanent {
		_, err := w.DB.Queries().RetryNotification(ctx, w.retry(row, got))
		return err
	}
	state, attempted := StateSent, int32(1)
	if got.code != "" {
		state = StateFailed
	}
	if got.unsent {
		attempted = 0
	}
	_, err := w.DB.Queries().FinishNotification(ctx, dbsqlc.FinishNotificationParams{
		ID: row.ID, LeaseID: row.LeaseID, State: state, Attempted: attempted, ErrorCode: pgtype.Text{String: got.code, Valid: got.code != ""}, StatusCode: statusOf(got),
	})
	return err
}

func (w *Worker) audit(ctx context.Context, row dbsqlc.ClaimNotificationRow, got result) {
	outcome := audit.OutcomeSuccess
	if got.code != "" {
		outcome = audit.OutcomeFailed
		w.Logger.WarnContext(ctx, "notification not sent",
			slog.String("notification_id", row.ID.String()), slog.Int("status_code", got.status), slog.String("error_code", got.code))
	}
	err := audit.RecordNow(context.WithoutCancel(ctx), audit.Event{
		Action: "notification.deliver", Outcome: outcome, Reason: got.code, Status: got.status, Duration: got.duration,
		Target: audit.Target{Kind: "notification", ID: row.ID.String()},
		Data:   map[string]any{"kind": row.Kind, "channel": row.Channel, "recipient_id": row.UserID.String()},
	})
	if err != nil && !errors.Is(err, audit.ErrNotInstalled) {
		w.logFailure(ctx, "record notification for audit", "notification_audit_failed", err, row)
	}
}

func (w *Worker) logFailure(ctx context.Context, message, code string, err error, row dbsqlc.ClaimNotificationRow) {
	w.Logger.ErrorContext(ctx, message, logattrs.Failure(code, err, slog.String("notification_id", row.ID.String()))...)
}
