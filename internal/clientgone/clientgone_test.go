package clientgone_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/logtest"
)

func TestIsCountsOnlyACancellationOfTheRequestItself(t *testing.T) {
	t.Parallel()
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"the request was cancelled", cancelled, context.Canceled, true},
		{"a wrapped cancellation of a cancelled request", cancelled, fmt.Errorf("query: %w", context.Canceled), true},
		{"a cancellation while the request lives", context.Background(), context.Canceled, false},
		{"another error of a cancelled request", cancelled, errors.New("boom"), false},
		{"a deadline", cancelled, context.DeadlineExceeded, false},
		{"no error", cancelled, nil, false},
	} {
		if got := clientgone.Is(tc.ctx, tc.err); got != tc.want {
			t.Errorf("%s: Is = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestHandleAbortsWith499AndADebugLineOnlyWhenTheClientWentAway(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		cancel  bool
		err     error
		handled bool
		status  int
	}{
		{"client gone", true, context.Canceled, true, clientgone.Status},
		{"server error", false, errors.New("db down"), false, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			logger, logs := logtest.New()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequestWithContext(ctx, http.MethodGet, "/x", nil)

			if got := clientgone.Handle(c, logger, "list things", tc.err); got != tc.handled {
				t.Fatalf("Handle = %v", got)
			}
			c.Writer.WriteHeaderNow()
			if rec.Code != tc.status || c.IsAborted() != tc.handled {
				t.Errorf("status %d aborted %v", rec.Code, c.IsAborted())
			}
			if tc.handled {
				if record := logs.Find(t, "list things: client went away"); record["level"] != "DEBUG" {
					t.Errorf("record = %v", record)
				}
			} else if logs.String() != "" {
				t.Errorf("logged %s", logs)
			}
		})
	}
}

func TestWriteHeaderAnswers499WithADebugLine(t *testing.T) {
	t.Parallel()
	logger, logs := logtest.New()
	rec := httptest.NewRecorder()

	clientgone.WriteHeader(rec, httptest.NewRequest(http.MethodPost, "/mcp", nil), logger, "resolve bearer key")

	if rec.Code != clientgone.Status || rec.Body.Len() != 0 {
		t.Errorf("status %d body %q", rec.Code, rec.Body)
	}
	if record := logs.Find(t, "resolve bearer key: client went away"); record["level"] != "DEBUG" {
		t.Errorf("record = %v", record)
	}
}
