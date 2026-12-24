package datasource

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const timeoutRounding = 100 * time.Millisecond

var (
	ErrInvalidQuery   = errors.New("invalid query")
	ErrForbiddenQuery = errors.New("query not allowed")
	ErrLimitExceeded  = errors.New("query limit exceeded")
	ErrTimeout        = errors.New("query timed out")
	ErrUnavailable    = errors.New("datasource unavailable")
	ErrNotFound       = errors.New("not found")

	ErrNotReadOnly     = refine(ErrForbiddenQuery)
	ErrUnsafeGrant     = refine(ErrForbiddenQuery)
	ErrAuthFailed      = refine(ErrUnavailable)
	ErrHostNotAllowed  = refine(ErrUnavailable)
	ErrNoSecretKey     = refine(ErrUnavailable)
	ErrUnreadable      = refine(ErrUnavailable)
	ErrNotLoadable     = refine(ErrUnavailable)
	ErrOutboundBlocked = refine(ErrUnavailable)
	ErrPrivateAddress  = refine(ErrUnavailable)
	ErrProxy           = refine(ErrUnavailable)
	ErrNotServed       = refine(ErrUnavailable)

	ErrWrongFlavor        = refine(ErrInvalidQuery)
	ErrIsOpenSearch       = refine(ErrWrongFlavor)
	ErrIsElasticsearch    = refine(ErrWrongFlavor)
	ErrUnsupportedVersion = refine(ErrInvalidQuery)
	ErrNoIndex            = refine(ErrInvalidQuery)
	ErrNoTimeField        = refine(ErrInvalidQuery)
	ErrNoRoleField        = refine(ErrInvalidQuery)

	ErrRangeInFuture = refine(ErrInvalidQuery)
	ErrRangeTooLong  = refine(ErrLimitExceeded)
)

type refinedKind struct{ parent error }

func refine(parent error) error { return &refinedKind{parent: parent} }

func (k *refinedKind) Error() string { return k.parent.Error() }

func (k *refinedKind) Unwrap() error { return k.parent }

type UpstreamError struct {
	Kind    error
	Message string
	Status  int
}

func (e *UpstreamError) Error() string {
	if e.Kind == nil || strings.HasPrefix(e.Message, e.Kind.Error()) {
		return e.Message
	}
	return e.Kind.Error() + ": " + e.Message
}

func (e *UpstreamError) Unwrap() error { return e.Kind }

type ConfigError struct{ Message string }

func (e *ConfigError) Error() string { return e.Message }

func ConfigErrorf(format string, args ...any) error {
	return &ConfigError{Message: fmt.Sprintf(format, args...)}
}

func ErrorfStatus(kind error, status int, format string, args ...any) error {
	if kind == nil {
		kind = ErrUnavailable
	}
	return &UpstreamError{Kind: kind, Message: fmt.Sprintf(format, args...), Status: status}
}

func IsTransient(err error) bool {
	return errors.Is(err, ErrUnavailable) || errors.Is(err, ErrTimeout) || errors.Is(err, context.Canceled)
}

func Errorf(kind error, format string, args ...any) error {
	if kind == nil {
		kind = ErrUnavailable
	}
	return &UpstreamError{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

func ContextError(ctx context.Context, err error, timeout time.Duration) error {
	switch {
	case deadlinePassed(ctx) || errors.Is(err, context.DeadlineExceeded):
		if timeout <= 0 {
			return Errorf(ErrTimeout, "query timed out")
		}
		if timeout >= timeoutRounding {
			timeout = timeout.Round(timeoutRounding)
		}
		return Errorf(ErrTimeout, "query timed out after %s", timeout)
	case errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled):
		return context.Canceled
	}
	return nil
}

func deadlinePassed(ctx context.Context) bool {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}
	deadline, ok := ctx.Deadline()
	return ok && !time.Now().Before(deadline)
}
