package workspace

import (
	"context"
	"log/slog"
	"slices"
)

const logKey = "workspace_id"

type logHandler struct {
	slog.Handler
	root  slog.Handler
	steps []func(slog.Handler) slog.Handler
}

func LogHandler(next slog.Handler) slog.Handler {
	return logHandler{Handler: next, root: next}
}

func (h logHandler) Handle(ctx context.Context, r slog.Record) error {
	w, ok := From(ctx)
	if !ok {
		return h.Handler.Handle(ctx, r)
	}
	scoped := h.root.WithAttrs([]slog.Attr{slog.String(logKey, w.ID.String())})
	for _, step := range h.steps {
		scoped = step(scoped)
	}
	return scoped.Handle(ctx, r)
}

func (h logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return h.then(func(next slog.Handler) slog.Handler { return next.WithAttrs(attrs) })
}

func (h logHandler) WithGroup(name string) slog.Handler {
	return h.then(func(next slog.Handler) slog.Handler { return next.WithGroup(name) })
}

func (h logHandler) then(step func(slog.Handler) slog.Handler) slog.Handler {
	return logHandler{Handler: step(h.Handler), root: h.root, steps: append(slices.Clip(h.steps), step)}
}
