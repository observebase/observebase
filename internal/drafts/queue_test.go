package drafts_test

import (
	"context"
	"errors"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/drafts"
	"github.com/observebase/observebase/internal/llm/pricing"
	"github.com/observebase/observebase/internal/metrics"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type call struct {
	provider, model, outcome string
	took                     time.Duration
	usage                    metrics.Tokens
}

type recorder struct{ calls []call }

func (r *recorder) ModelCall(provider, model, outcome string, took time.Duration, usage metrics.Tokens) {
	r.calls = append(r.calls, call{provider, model, outcome, took, usage})
}

var settings = &claims.ModelSettings{Provider: "anthropic", Model: "claude"}

func model(context.Context) (drafts.Model, error) { return drafts.Model{Settings: settings}, nil }

func free(tools.DraftUsage, *float64) error { return nil }

func canceled(t *testing.T) context.Context {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

func listening(t *testing.T, cfg drafts.Config) *drafts.Queue {
	t.Helper()
	q := drafts.New(cfg)
	if job, err := q.Claim(t.Context(), 0); job != nil || err != nil {
		t.Fatalf("Claim = %v, %v", job, err)
	}
	return q
}

func claimed(t *testing.T, q *drafts.Queue, req tools.DraftRequest) (tools.DraftSession, *tools.DraftJob) {
	t.Helper()
	s, err := q.Start(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Next(canceled(t), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Next = %v", err)
	}
	job, err := q.Claim(t.Context(), time.Minute)
	if err != nil || job == nil {
		t.Fatalf("Claim = %v, %v", job, err)
	}
	return s, job
}

func TestWithoutAModelNothingIsAvailableOrClaimed(t *testing.T) {
	t.Parallel()
	q := drafts.New(drafts.Config{})
	if q.Available() {
		t.Error("Available() with no model")
	}
	if _, err := q.Start(t.Context(), tools.DraftRequest{}); !errors.Is(err, tools.ErrDraftUnavailable) {
		t.Errorf("Start = %v", err)
	}
	if _, err := q.Claim(t.Context(), time.Minute); err == nil || err.Error() != "no model is configured" {
		t.Errorf("Claim = %v", err)
	}
}

func TestAHarnessListensWhilePollingAndFortySecondsAfter(t *testing.T) {
	t.Parallel()
	c := &clock{now: time.Unix(1_700_000_000, 0)}
	q := drafts.New(drafts.Config{Model: model, Now: c.Now})
	if q.Available() {
		t.Fatal("Available() before any poll")
	}
	if _, err := q.Start(t.Context(), tools.DraftRequest{}); !errors.Is(err, tools.ErrDraftUnavailable) {
		t.Errorf("Start = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() {
		_, err := q.Claim(ctx, time.Hour)
		done <- err
	}()
	for !q.Available() {
		runtime.Gosched()
	}
	c.advance(time.Hour)
	if !q.Available() {
		t.Error("not Available() while polling")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("Claim = %v", err)
	}
	c.advance(39 * time.Second)
	if !q.Available() {
		t.Error("not Available() 39s after a poll")
	}
	c.advance(time.Second)
	if q.Available() {
		t.Error("Available() 40s after a poll")
	}
}

func TestStartHonoursACanceledContext(t *testing.T) {
	t.Parallel()
	q := listening(t, drafts.Config{Model: model})
	if _, err := q.Start(canceled(t), tools.DraftRequest{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Start = %v", err)
	}
}

func TestADraftRunsTurnsThroughClaimAndFinish(t *testing.T) {
	t.Parallel()
	rec := &recorder{}
	unnamed := &claims.ModelSettings{Provider: "openai"}
	q := listening(t, drafts.Config{Model: func(context.Context) (drafts.Model, error) { return drafts.Model{Settings: unnamed}, nil }, Timeout: 90 * time.Second, Metrics: rec})
	req := tools.DraftRequest{System: "sys", Prompt: "q", Context: "facts", Tools: []tools.DraftToolSpec{{Name: "draft_query"}}, Charge: free}
	s, err := q.Start(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	first := tools.DraftTurn{Stop: "tool_use", ToolCalls: []tools.DraftCall{{ID: "c1", Name: "draft_query"}}, Usage: tools.DraftUsage{InputTokens: 10, OutputTokens: 2, CacheReadTokens: 3, CacheWriteTokens: 4}}
	results := []tools.DraftResult{{CallID: "c1", Content: "lint failed", IsError: true}}
	type outcome struct {
		turn tools.DraftTurn
		err  error
	}
	seen := make(chan outcome, 2)
	go func() {
		turn, err := s.Next(t.Context(), nil)
		seen <- outcome{turn, err}
		turn, err = s.Next(t.Context(), results)
		seen <- outcome{turn, err}
		s.Close()
	}()

	job, err := q.Claim(t.Context(), time.Minute)
	if err != nil || job == nil || !strings.HasPrefix(job.ID, "draft_") {
		t.Fatalf("Claim = %+v, %v", job, err)
	}
	want := tools.DraftJob{ID: job.ID, System: "sys", Prompt: "q", Context: "facts", Tools: req.Tools, Model: unnamed, TimeoutSeconds: 90}
	if !reflect.DeepEqual(*job, want) {
		t.Errorf("job = %+v", *job)
	}
	reply, err := q.Finish(t.Context(), tools.DraftReport{ID: job.ID, Turn: &first, DurationMS: 1500})
	if err != nil || !reflect.DeepEqual(reply, tools.DraftReply{Results: results}) {
		t.Errorf("first Finish = %+v, %v", reply, err)
	}
	reply, err = q.Finish(t.Context(), tools.DraftReport{ID: job.ID, Failure: tools.DraftFailureRateLimited, DurationMS: 20})
	if err != nil || !reflect.DeepEqual(reply, tools.DraftReply{Done: true}) {
		t.Errorf("second Finish = %+v, %v", reply, err)
	}
	if got := <-seen; !reflect.DeepEqual(got, outcome{turn: first}) {
		t.Errorf("first Next = %+v", got)
	}
	var modelErr *tools.DraftModelError
	if got := <-seen; !errors.As(got.err, &modelErr) || modelErr.Failure != tools.DraftFailureRateLimited {
		t.Errorf("second Next = %+v", got)
	}
	if _, err := q.Finish(t.Context(), tools.DraftReport{ID: job.ID, Turn: &first}); !errors.Is(err, tools.ErrDraftEnded) {
		t.Errorf("Finish after the end = %v", err)
	}
	wantCalls := []call{
		{"openai", "openai", "ok", 1500 * time.Millisecond, metrics.Tokens{InputTokens: 10, OutputTokens: 2, CacheReadTokens: 3, CacheWriteTokens: 4}},
		{"openai", "openai", "rate_limited", 20 * time.Millisecond, metrics.Tokens{}},
	}
	if !reflect.DeepEqual(rec.calls, wantCalls) {
		t.Errorf("calls = %+v", rec.calls)
	}
}

func TestFinishRefusesADraftThatIsNotWaitingForATurn(t *testing.T) {
	t.Parallel()
	q := listening(t, drafts.Config{Model: model})
	if _, err := q.Finish(t.Context(), tools.DraftReport{ID: "draft_unknown"}); !errors.Is(err, tools.ErrDraftEnded) {
		t.Errorf("unknown id = %v", err)
	}
	s, job := claimed(t, q, tools.DraftRequest{Charge: free})
	waiting, err := q.Start(t.Context(), tools.DraftRequest{Charge: free})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = waiting.Next(canceled(t), nil)
	turn := &tools.DraftTurn{Stop: "end"}
	if _, err := q.Finish(canceled(t), tools.DraftReport{ID: job.ID, Turn: turn}); !errors.Is(err, context.Canceled) {
		t.Errorf("first Finish = %v", err)
	}
	if _, err := q.Finish(t.Context(), tools.DraftReport{ID: job.ID, Turn: turn}); err == nil || err.Error() != "this draft is not waiting for a model turn" {
		t.Errorf("second Finish = %v", err)
	}
	if _, err := s.Next(canceled(t), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("Next = %v", err)
	}
	s.Close()
	if turn, err := s.Next(t.Context(), nil); err != nil || !reflect.DeepEqual(turn, tools.DraftTurn{}) {
		t.Errorf("Next after Close = %+v, %v", turn, err)
	}
	waiting.Close()
	if job, err := q.Claim(t.Context(), 0); job != nil || err != nil {
		t.Errorf("a closed draft was claimed: %+v, %v", job, err)
	}
}

func TestLostEndsEveryDraftAndStopsListening(t *testing.T) {
	t.Parallel()
	q := listening(t, drafts.Config{Model: model})
	s, err := q.Start(t.Context(), tools.DraftRequest{Charge: free})
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error)
	go func() {
		_, err := s.Next(t.Context(), nil)
		ended <- err
	}()
	job, err := q.Claim(t.Context(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	q.Lost()
	if err := <-ended; !errors.Is(err, tools.ErrDraftStopped) {
		t.Errorf("Next = %v", err)
	}
	if q.Available() {
		t.Error("Available() after Lost")
	}
	if _, err := q.Finish(t.Context(), tools.DraftReport{ID: job.ID}); !errors.Is(err, tools.ErrDraftEnded) {
		t.Errorf("Finish = %v", err)
	}
}

func TestEachReportedCallIsCountedByItsOutcome(t *testing.T) {
	t.Parallel()
	cases := []struct {
		failure string
		want    string
	}{
		{tools.DraftFailureCallTimeout, "call_timeout"},
		{tools.DraftFailureRateLimited, "rate_limited"},
		{tools.DraftFailureProviderAuth, "provider_auth"},
		{tools.DraftFailureProviderError, "provider_error"},
		{tools.DraftFailureNoFixture, "error"},
		{tools.DraftFailureError, "error"},
	}
	for _, c := range cases {
		t.Run(c.failure, func(t *testing.T) {
			t.Parallel()
			rec := &recorder{}
			q := listening(t, drafts.Config{Model: model, Metrics: rec})
			_, job := claimed(t, q, tools.DraftRequest{Charge: free})
			_, _ = q.Finish(canceled(t), tools.DraftReport{ID: job.ID, Failure: c.failure, DurationMS: 5})
			if want := []call{{"anthropic", "claude", c.want, 5 * time.Millisecond, metrics.Tokens{}}}; !reflect.DeepEqual(rec.calls, want) {
				t.Errorf("calls = %+v", rec.calls)
			}
		})
	}
}

func TestADraftDoesNotStartWithoutAModelForItsWorkspace(t *testing.T) {
	t.Parallel()
	gone := &claims.UnavailableError{Reason: "no model provider is connected"}
	cases := map[string]struct {
		model func(context.Context) (drafts.Model, error)
		want  error
	}{
		"no settings":      {func(context.Context) (drafts.Model, error) { return drafts.Model{}, nil }, tools.ErrDraftUnavailable},
		"a refused lookup": {func(context.Context) (drafts.Model, error) { return drafts.Model{}, gone }, gone},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			q := listening(t, drafts.Config{Model: c.model})
			if _, err := q.Start(t.Context(), tools.DraftRequest{}); !errors.Is(err, c.want) {
				t.Errorf("Start = %v, want %v", err, c.want)
			}
		})
	}
}

func TestAReportedTurnCarriesItsCostOnlyWhenItsModelHasAPrice(t *testing.T) {
	t.Parallel()
	priced, err := pricing.Parse([]byte("models:\n  claude: { input: 2, output: 4, cache_read: 1, cache_write: 3 }\n"))
	if err != nil {
		t.Fatal(err)
	}
	other, err := pricing.Parse([]byte("models:\n  other: { input: 2, output: 4, cache_read: 1, cache_write: 3 }\n"))
	if err != nil {
		t.Fatal(err)
	}
	four := 4.0
	cases := []struct {
		name     string
		prices   pricing.Table
		unpriced bool
		want     *float64
	}{
		{"a priced model", priced, false, &four},
		{"a model the table lacks", other, false, nil},
		{"no table", pricing.Table{}, false, nil},
		{"a model of a provider the table does not price", priced, true, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			q := listening(t, drafts.Config{Model: func(context.Context) (drafts.Model, error) {
				return drafts.Model{Settings: settings, Unpriced: c.unpriced}, nil
			}, Prices: c.prices})
			var got *float64
			s, err := q.Start(t.Context(), tools.DraftRequest{Charge: func(_ tools.DraftUsage, costUSD *float64) error {
				got = costUSD
				return nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				_, _ = s.Next(t.Context(), nil)
				s.Close()
			}()
			job, err := q.Claim(t.Context(), time.Minute)
			if err != nil || job == nil {
				t.Fatalf("Claim = %v, %v", job, err)
			}
			report := tools.DraftTurn{Stop: "end_turn", Usage: tools.DraftUsage{InputTokens: 1_000_000, OutputTokens: 500_000}}
			if _, err := q.Finish(t.Context(), tools.DraftReport{ID: job.ID, Turn: &report}); err != nil {
				t.Fatal(err)
			}
			if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
				t.Errorf("cost = %v, want %v", got, c.want)
			}
		})
	}
}

func TestATurnReportedAfterItsDraftEndedIsStillCharged(t *testing.T) {
	t.Parallel()
	charged := 0
	q := listening(t, drafts.Config{Model: model})
	s, job := claimed(t, q, tools.DraftRequest{Charge: func(usage tools.DraftUsage, _ *float64) error {
		charged += int(usage.InputTokens)
		return nil
	}})
	s.Close()
	late := tools.DraftReport{ID: job.ID, Turn: &tools.DraftTurn{Stop: "end_turn", Usage: tools.DraftUsage{InputTokens: 7}}}
	if reply, err := q.Finish(t.Context(), late); err != nil || !reply.Done || charged != 7 {
		t.Errorf("late Finish = %+v, %v with %d charged, want done and 7", reply, err, charged)
	}
	if _, err := q.Finish(t.Context(), late); !errors.Is(err, tools.ErrDraftEnded) || charged != 7 {
		t.Errorf("a repeated late Finish = %v with %d charged, want it refused and nothing more charged", err, charged)
	}
}

func TestATurnThatCannotBeChargedFailsItsDraft(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	q := listening(t, drafts.Config{Model: model})
	refuse := tools.DraftRequest{Charge: func(tools.DraftUsage, *float64) error { return boom }}
	turn := &tools.DraftTurn{Stop: "end_turn"}
	s, err := q.Start(t.Context(), refuse)
	if err != nil {
		t.Fatal(err)
	}
	failed := make(chan error, 1)
	go func() {
		_, err := s.Next(t.Context(), nil)
		failed <- err
		s.Close()
	}()
	job, err := q.Claim(t.Context(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Finish(t.Context(), tools.DraftReport{ID: job.ID, Turn: turn}); err != nil {
		t.Errorf("Finish = %v", err)
	}
	if err := <-failed; !errors.Is(err, boom) {
		t.Errorf("Next = %v, want the failed charge", err)
	}

	ended, late := claimed(t, q, refuse)
	ended.Close()
	if _, err := q.Finish(t.Context(), tools.DraftReport{ID: late.ID, Turn: turn}); !errors.Is(err, boom) {
		t.Errorf("a late turn that cannot be charged = %v", err)
	}
}
