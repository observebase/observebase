package serve

import (
	"context"
	"errors"
	"log/slog"

	wire "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"

	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/logattrs"
)

var callerErrors = []error{
	wire.ErrParseError,
	wire.ErrInvalidRequest,
	wire.ErrMethodNotFound,
	wire.ErrInvalidParams,
	wire.ErrTaskNotFound,
	wire.ErrTaskNotCancelable,
	wire.ErrPushNotificationNotSupported,
	wire.ErrUnsupportedOperation,
	wire.ErrUnsupportedContentType,
	wire.ErrInvalidAgentResponse,
	wire.ErrExtendedCardNotConfigured,
	wire.ErrExtensionSupportRequired,
	wire.ErrVersionNotSupported,
	wire.ErrUnauthenticated,
	wire.ErrUnauthorized,
}

type failures struct {
	a2asrv.PassthroughCallInterceptor
	logger *slog.Logger
}

func (f failures) After(ctx context.Context, callCtx *a2asrv.CallContext, resp *a2asrv.Response) error {
	err := resp.Err
	if err == nil {
		return nil
	}
	var public *wire.Error
	switch {
	case errors.As(err, &public):
		resp.Err = public
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		if clientgone.Is(ctx, err) {
			f.logger.DebugContext(ctx, "a2a request: client went away", slog.String("method", callCtx.Method()))
		}
		return nil
	}
	for _, sentinel := range callerErrors {
		if errors.Is(err, sentinel) {
			resp.Err = sentinel
			return nil
		}
	}
	f.logger.ErrorContext(ctx, "a2a request failed", logattrs.Failure("internal", err, slog.String("method", callCtx.Method()))...)
	resp.Err = wire.ErrInternalError
	return nil
}

type scrubbed struct{ slog.Handler }

func (s scrubbed) Handle(ctx context.Context, r slog.Record) error {
	clean := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	r.Attrs(func(a slog.Attr) bool {
		clean.AddAttrs(scrub(a)...)
		return true
	})
	return s.Handler.Handle(ctx, clean)
}

func (s scrubbed) WithAttrs(attrs []slog.Attr) slog.Handler {
	var clean []slog.Attr
	for _, a := range attrs {
		clean = append(clean, scrub(a)...)
	}
	return scrubbed{s.Handler.WithAttrs(clean)}
}

func (s scrubbed) WithGroup(name string) slog.Handler { return scrubbed{s.Handler.WithGroup(name)} }

func scrub(a slog.Attr) []slog.Attr {
	v := a.Value.Resolve()
	if err, ok := v.Any().(error); ok && v.Kind() == slog.KindAny {
		var out []slog.Attr
		for _, safe := range logattrs.Safe(err) {
			if attr, ok := safe.(slog.Attr); ok {
				out = append(out, attr)
			}
		}
		return out
	}
	if v.Kind() == slog.KindGroup {
		var group []any
		for _, inner := range v.Group() {
			for _, c := range scrub(inner) {
				group = append(group, c)
			}
		}
		return []slog.Attr{slog.Group(a.Key, group...)}
	}
	return []slog.Attr{a}
}
