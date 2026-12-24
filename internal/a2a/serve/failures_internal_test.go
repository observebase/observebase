package serve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	wire "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
)

func after(ctx context.Context, t *testing.T, err error) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	f := failures{logger: slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	ctx, callCtx := a2asrv.NewCallContext(ctx, nil)
	resp := &a2asrv.Response{Err: err}
	if got := f.After(ctx, callCtx, resp); got != nil {
		t.Fatal(got)
	}
	return buf.String(), resp.Err
}

func TestFailuresKeepsOnlyWhatTheCallerMaySee(t *testing.T) {
	t.Parallel()
	public := wire.NewError(wire.ErrInvalidParams, "subject is not a service")
	logged, got := after(t.Context(), t, fmt.Errorf("internal context: %w", public))
	if !errors.Is(got, public) || got.Error() != "subject is not a service" || logged != "" {
		t.Fatalf("got %v, logged %q", got, logged)
	}
	_, got = after(t.Context(), t, fmt.Errorf("pg: secret: %w", wire.ErrTaskNotFound))
	if !errors.Is(got, wire.ErrTaskNotFound) || got.Error() != wire.ErrTaskNotFound.Error() {
		t.Fatalf("got %v", got)
	}
	logged, got = after(t.Context(), t, errors.New("token obt_abc"))
	if !errors.Is(got, wire.ErrInternalError) || strings.Contains(logged, "obt_") || !strings.Contains(logged, "error_type") {
		t.Fatalf("got %v, logged %q", got, logged)
	}
}

func TestFailuresLogsAGoneClientAtDebugOnly(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	logged, got := after(ctx, t, context.Canceled)
	if !errors.Is(got, context.Canceled) || !strings.Contains(logged, "client went away") {
		t.Fatalf("got %v, logged %q", got, logged)
	}
	logged, got = after(t.Context(), t, context.DeadlineExceeded)
	if !errors.Is(got, context.DeadlineExceeded) || logged != "" {
		t.Fatalf("got %v, logged %q", got, logged)
	}
	if _, got := after(t.Context(), t, nil); got != nil {
		t.Fatal(got)
	}
}

func TestScrubbedReplacesErrorsAtEveryDepth(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := slog.New(scrubbed{slog.NewJSONHandler(&buf, nil)}).With("cause", errors.New("obt_one")).WithGroup("g")
	logger.Info("m", "error", errors.New("obt_two"), //nolint:sloglint // a2a-go logs errors under this key
		slog.Group("inner", slog.Any("err", errors.New("obt_three")), "n", 1), "plain", "kept") //nolint:sloglint // a2a-go logs errors under this key
	out := buf.String()
	if strings.Contains(out, "obt_") || !strings.Contains(out, `"plain":"kept"`) || !strings.Contains(out, `"n":1`) || strings.Count(out, "error_type") != 3 {
		t.Fatalf("log %s", out)
	}
}
