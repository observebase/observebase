package logattrs

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"reflect"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestSafeNamesTheInnermostErrorWithoutItsText(t *testing.T) {
	t.Parallel()
	secret := errors.New("password=hunter2")
	cases := []struct {
		name string
		err  error
		want []any
	}{
		{"plain", secret, []any{slog.String("error_type", "*errors.errorString")}},
		{"wrapped", fmt.Errorf("query %q: %w", "select 1", &fs.PathError{Op: "open", Path: "/x", Err: secret}),
			[]any{slog.String("error_type", "*errors.errorString")}},
		{"joined", errors.Join(secret, fmt.Errorf("x: %w", &pgconn.PgError{Code: "23505", Message: "dup"})),
			[]any{slog.String("error_type", "*pgconn.PgError"), slog.String("sqlstate", "23505")}},
		{"empty join", errors.Join(), []any{slog.String("error_type", "<nil>")}},
		{"malformed sqlstate", &pgconn.PgError{Code: "drop table"}, []any{slog.String("error_type", "*pgconn.PgError")}},
		{"errno", fmt.Errorf("dial: %w", syscall.ECONNREFUSED),
			[]any{slog.String("error_type", "syscall.Errno"), slog.String("errno", syscall.ECONNREFUSED.Error())}},
	}
	for _, c := range cases {
		if got := Safe(c.err); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: Safe = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFailurePutsTheCodeAndExtrasBeforeTheSafeAttributes(t *testing.T) {
	t.Parallel()
	got := Failure("query_failed", errors.New("secret"), slog.String("dashboard_id", "d1"))
	want := []any{
		slog.String("error_code", "query_failed"),
		slog.String("dashboard_id", "d1"),
		slog.String("error_type", "*errors.errorString"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Failure = %v, want %v", got, want)
	}
}
