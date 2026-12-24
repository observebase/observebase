package tctest

import (
	"context"
	"strings"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

const (
	attempts = 8
	backoff  = 500 * time.Millisecond
)

func Retry[T testcontainers.Container](ctx context.Context, start func() (T, error)) (T, error) {
	return retry(ctx, attempts, backoff, start)
}

func retry[T testcontainers.Container](ctx context.Context, limit int, pause time.Duration, start func() (T, error)) (T, error) {
	var zero T
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		c, err := start()
		if err == nil || attempt == limit || !isTransientReaperFailure(err) {
			return c, err
		}
		_ = testcontainers.TerminateContainer(c)
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(time.Duration(attempt) * pause):
		}
	}
}

func isTransientReaperFailure(err error) bool {
	msg := err.Error()
	if !strings.Contains(msg, "reaper:") {
		return false
	}
	reuse := strings.Contains(msg, "wait for reaper")
	create := strings.Contains(msg, "new reaper: run container:")
	return (reuse || create) && reaperNotRunning(msg)
}

func reaperNotRunning(msg string) bool {
	return strings.Contains(msg, "unexpected container status") || strings.Contains(msg, "container exited with code 0")
}
