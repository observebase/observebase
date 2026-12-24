package modellists

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/llm/listing"
)

type listed struct {
	models []listing.Model
	err    error
}

func listAsync(ctx context.Context, q *Queue, req listing.Request) <-chan listed {
	out := make(chan listed, 1)
	go func() {
		models, err := q.List(ctx, req)
		out <- listed{models, err}
	}()
	return out
}

func listening(t *testing.T, q *Queue) {
	t.Helper()
	if job, err := q.Claim(t.Context(), 0); job != nil || err != nil {
		t.Fatalf("claim = %v, %v", job, err)
	}
}

func claimed(t *testing.T, q *Queue) *tools.ModelListJob {
	t.Helper()
	job, err := q.Claim(t.Context(), 5*time.Second)
	if err != nil || job == nil {
		t.Fatalf("claim = %v, %v", job, err)
	}
	return job
}

func failureCode(t *testing.T, err error) string {
	t.Helper()
	var failure *listing.Failure
	if !errors.As(err, &failure) {
		t.Fatalf("err = %v, want a listing failure", err)
	}
	return failure.Code
}

func TestAListWaitsForAnAnsweringHarness(t *testing.T) {
	t.Parallel()
	q := New(Config{Timeout: 20 * time.Second})
	if _, err := q.List(t.Context(), listing.Request{}); !errors.Is(err, listing.ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable before any harness polled", err)
	}
	listening(t, q)
	if !q.Available() {
		t.Fatal("a harness that just polled is not available")
	}
	result := listAsync(t.Context(), q, listing.Request{Provider: "anthropic", BaseURL: "http://gw", APIKey: "k"})
	job := claimed(t, q)
	if job.Provider != "anthropic" || job.BaseURL != "http://gw" || job.APIKey != "k" || job.TimeoutSeconds != 20 {
		t.Errorf("job = %+v", job)
	}
	err := q.Finish(t.Context(), tools.ModelListReport{ID: job.ID, Models: []listing.Model{{ID: " a ", Label: "A"}, {ID: "a", Label: "dup"}, {ID: "b"}}})
	if err != nil {
		t.Fatal(err)
	}
	got := <-result
	if got.err != nil || len(got.models) != 2 || got.models[0] != (listing.Model{ID: "a", Label: "A"}) || got.models[1] != (listing.Model{ID: "b", Label: "b"}) {
		t.Errorf("result = %+v", got)
	}
}

func TestAFailureReportedByTheHarnessIsAListingFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ reported, want string }{
		{listing.FailureUnauthorized, listing.FailureUnauthorized},
		{"made up", listing.FailureError},
	} {
		q := New(Config{Timeout: time.Second})
		listening(t, q)
		result := listAsync(t.Context(), q, listing.Request{})
		job := claimed(t, q)
		if err := q.Finish(t.Context(), tools.ModelListReport{ID: job.ID, Failure: tc.reported}); err != nil {
			t.Fatal(err)
		}
		if got := failureCode(t, (<-result).err); got != tc.want {
			t.Errorf("%s: code = %s, want %s", tc.reported, got, tc.want)
		}
	}
}

func TestAnAnswerForARequestThatIsNotClaimedOrEndedIsRefused(t *testing.T) {
	t.Parallel()
	q := New(Config{Timeout: time.Second})
	listening(t, q)
	if err := q.Finish(t.Context(), tools.ModelListReport{ID: "models_unknown"}); !errors.Is(err, tools.ErrModelListEnded) {
		t.Errorf("unknown id: err = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	result := listAsync(ctx, q, listing.Request{})
	for q.Available() && func() bool { q.mu.Lock(); defer q.mu.Unlock(); return len(q.waiting) == 0 }() {
		time.Sleep(time.Millisecond)
	}
	var id string
	q.mu.Lock()
	for k := range q.jobs {
		id = k
	}
	q.mu.Unlock()
	if err := q.Finish(t.Context(), tools.ModelListReport{ID: id}); !errors.Is(err, tools.ErrModelListEnded) {
		t.Errorf("unclaimed: err = %v", err)
	}
	cancel()
	if got := <-result; !errors.Is(got.err, context.Canceled) {
		t.Errorf("err = %v, want canceled", got.err)
	}
	if err := q.Finish(t.Context(), tools.ModelListReport{ID: id}); !errors.Is(err, tools.ErrModelListEnded) {
		t.Errorf("ended: err = %v", err)
	}
}

func TestLosingTheHarnessEndsEveryRequest(t *testing.T) {
	t.Parallel()
	q := New(Config{Timeout: time.Second})
	listening(t, q)
	waiting := listAsync(t.Context(), q, listing.Request{})
	held := listAsync(t.Context(), q, listing.Request{})
	job := claimed(t, q)
	for {
		q.mu.Lock()
		both := len(q.jobs) == 2
		q.mu.Unlock()
		if both {
			break
		}
		time.Sleep(time.Millisecond)
	}
	q.Lost()
	for _, r := range []<-chan listed{waiting, held} {
		if got := <-r; !errors.Is(got.err, listing.ErrUnavailable) {
			t.Errorf("err = %v, want ErrUnavailable", got.err)
		}
	}
	if err := q.Finish(t.Context(), tools.ModelListReport{ID: job.ID}); !errors.Is(err, tools.ErrModelListEnded) {
		t.Errorf("finish after loss: %v", err)
	}
	if q.Available() {
		t.Error("a lost harness is still available")
	}
}

func TestAHarnessThatNeverAnswersTimesTheRequestOut(t *testing.T) {
	t.Parallel()
	q := New(Config{Timeout: 10*time.Millisecond - answerSlack})
	listening(t, q)
	_, err := q.List(t.Context(), listing.Request{})
	if got := failureCode(t, err); got != listing.FailureTimeout {
		t.Errorf("code = %s", got)
	}
	if len(q.jobs) != 0 || len(q.waiting) != 0 {
		t.Error("a timed out request stays queued")
	}
}

func TestClaimWaitsForARequestAndStopsWithItsContext(t *testing.T) {
	t.Parallel()
	q := New(Config{Timeout: time.Second})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if job, err := q.Claim(ctx, time.Minute); job != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("claim = %v, %v", job, err)
	}
	if job, err := q.Claim(t.Context(), time.Millisecond); job != nil || err != nil {
		t.Errorf("claim = %v, %v", job, err)
	}
}

func TestAListWithACanceledContextDoesNotQueue(t *testing.T) {
	t.Parallel()
	q := New(Config{Timeout: time.Second})
	listening(t, q)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := q.List(ctx, listing.Request{}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}
