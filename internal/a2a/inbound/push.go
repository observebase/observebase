package inbound

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/observebase/observebase/internal/a2a/serve"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	NotificationTokenHeader = "X-A2A-Notification-Token" //nolint:gosec // a header name, not a credential
	PushGiveUp              = time.Hour
)

var ErrUndeliverable = errors.New("the push notification cannot be delivered")

type Push struct {
	Run        Run
	Config     serve.PushConfig
	FinishedAt time.Time
	Stored     any
}

type Pushes interface {
	Due(ctx context.Context) ([]Push, error)
	Done(ctx context.Context, p Push) error
}

type Poster interface {
	Post(ctx context.Context, url string, header http.Header, body []byte) (int, error)
}

func Deliver(pushes Pushes, poster Poster, now func() time.Time, logger *slog.Logger) func(context.Context) error {
	return func(ctx context.Context) error {
		due, err := pushes.Due(ctx)
		if err != nil {
			return err
		}
		var errs []error
		for _, p := range due {
			if !settle(ctx, poster, p, now(), logger) {
				continue
			}
			if err := pushes.Done(ctx, p); err != nil {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	}
}

func settle(ctx context.Context, poster Poster, p Push, now time.Time, logger *slog.Logger) bool {
	body, err := serve.PushBody(taskOf(p.Run))
	if err != nil {
		logger.WarnContext(ctx, "build an A2A push notification", logattrs.Failure("a2a_push_unbuildable", err, slog.String("run_id", p.Run.ID))...)
		return true
	}
	header := http.Header{"Content-Type": {"application/json"}}
	if p.Config.Credentials != "" {
		header.Set("Authorization", p.Config.Scheme+" "+p.Config.Credentials)
	}
	if p.Config.Token != "" {
		header.Set(NotificationTokenHeader, p.Config.Token)
	}
	status, err := poster.Post(ctx, p.Config.URL, header, body)
	switch {
	case err == nil && status >= 200 && status < 300:
		return true
	case errors.Is(err, ErrUndeliverable), err == nil && refused(status):
		logger.WarnContext(ctx, "an A2A push notification was refused", pushAttrs(p, status, err)...)
		return true
	case now.Sub(p.FinishedAt) > PushGiveUp:
		logger.WarnContext(ctx, "gave up on an A2A push notification", pushAttrs(p, status, err)...)
		return true
	}
	return false
}

func refused(status int) bool {
	return status >= 400 && status < 500 && status != http.StatusRequestTimeout && status != http.StatusTooManyRequests
}

func pushAttrs(p Push, status int, err error) []any {
	attrs := []any{slog.String("run_id", p.Run.ID), slog.Int("status", status)}
	if err != nil {
		return logattrs.Failure("a2a_push_failed", err, attrs...)
	}
	return attrs
}
