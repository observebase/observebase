package tctest

import (
	"context"
	"errors"
	"testing"

	"github.com/testcontainers/testcontainers-go"
)

const (
	reuseFailure  = "create container: wait for reaper: reaper: unexpected container status \"exited\""
	createFailure = "new reaper: run container: reaper: container exited with code 0"
)

func TestTransientReaperFailuresAreTheOnlyOnesRetried(t *testing.T) {
	t.Parallel()
	cases := []struct {
		msg  string
		want bool
	}{
		{reuseFailure, true},
		{createFailure, true},
		{"reaper: wait for reaper: connection refused", false},
		{"reaper: something else: unexpected container status", false},
		{"postgres: container exited with code 0", false},
	}
	for _, c := range cases {
		if got := isTransientReaperFailure(errors.New(c.msg)); got != c.want {
			t.Errorf("isTransientReaperFailure(%q) = %v, want %v", c.msg, got, c.want)
		}
	}
}

func TestRetryStartsAgainAfterATransientReaperFailure(t *testing.T) {
	t.Parallel()
	calls := 0
	c, err := retry(t.Context(), 3, 0, func() (*testcontainers.DockerContainer, error) {
		calls++
		if calls < 3 {
			return nil, errors.New(reuseFailure)
		}
		return &testcontainers.DockerContainer{}, nil
	})
	if err != nil || c == nil || calls != 3 {
		t.Fatalf("retry = %v, %v after %d calls, want a container after 3", c, err, calls)
	}
}

func TestRetryGivesUpAtTheLimitOrOnAnyOtherFailure(t *testing.T) {
	t.Parallel()
	for _, msg := range []string{createFailure, "pull image: denied"} {
		calls := 0
		_, err := retry(t.Context(), 2, 0, func() (*testcontainers.DockerContainer, error) {
			calls++
			return nil, errors.New(msg)
		})
		want := 2
		if msg != createFailure {
			want = 1
		}
		if err == nil || err.Error() != msg || calls != want {
			t.Errorf("%q: err %v after %d calls, want it after %d", msg, err, calls, want)
		}
	}
}

func TestRetryStopsWhenTheContextEnds(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Retry(ctx, func() (*testcontainers.DockerContainer, error) {
		t.Fatal("start ran after the context ended")
		return nil, nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}

	ctx, cancel = context.WithCancel(t.Context())
	_, err := retry(ctx, 3, 1<<40, func() (*testcontainers.DockerContainer, error) {
		cancel()
		return nil, errors.New(reuseFailure)
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled during the pause", err)
	}
}
