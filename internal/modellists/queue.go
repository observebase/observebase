package modellists

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/llm/listing"
	"github.com/observebase/observebase/internal/opaquetoken"
)

const listenWindow = 40 * time.Second

const answerSlack = 5 * time.Second

type Config struct {
	Timeout time.Duration
	Now     func() time.Time
}

type Queue struct {
	cfg Config

	mu       sync.Mutex
	waiting  []*job
	jobs     map[string]*job
	wake     chan struct{}
	polling  int
	lastPoll time.Time
}

type outcome struct {
	models []listing.Model
	err    error
}

type job struct {
	id      string
	req     listing.Request
	done    chan outcome
	claimed bool
}

func New(cfg Config) *Queue {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Queue{cfg: cfg, jobs: map[string]*job{}, wake: make(chan struct{})}
}

func (q *Queue) Available() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.polling > 0 || (!q.lastPoll.IsZero() && q.cfg.Now().Sub(q.lastPoll) < listenWindow)
}

func (q *Queue) List(ctx context.Context, req listing.Request) ([]listing.Model, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !q.Available() {
		return nil, listing.ErrUnavailable
	}
	id, _, err := opaquetoken.New("models_")
	if err != nil {
		return nil, err
	}
	j := &job{id: id, req: req, done: make(chan outcome, 1)}
	q.enqueue(j)
	defer q.remove(j)
	timer := time.NewTimer(q.cfg.Timeout + answerSlack)
	defer timer.Stop()
	select {
	case o := <-j.done:
		return o.models, o.err
	case <-timer.C:
		return nil, &listing.Failure{Code: listing.FailureTimeout}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (q *Queue) enqueue(j *job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.jobs[j.id] = j
	q.waiting = append(q.waiting, j)
	close(q.wake)
	q.wake = make(chan struct{})
}

func (q *Queue) remove(j *job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.jobs, j.id)
	q.waiting = slices.DeleteFunc(q.waiting, func(w *job) bool { return w == j })
}

func (q *Queue) Lost() {
	q.mu.Lock()
	jobs := make([]*job, 0, len(q.jobs))
	for _, j := range q.jobs {
		jobs = append(jobs, j)
	}
	q.jobs = map[string]*job{}
	q.waiting = nil
	q.lastPoll = time.Time{}
	q.mu.Unlock()
	for _, j := range jobs {
		j.done <- outcome{err: listing.ErrUnavailable}
	}
}

func (q *Queue) Claim(ctx context.Context, wait time.Duration) (*tools.ModelListJob, error) {
	q.mu.Lock()
	q.polling++
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		q.polling--
		q.lastPoll = q.cfg.Now()
		q.mu.Unlock()
	}()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		q.mu.Lock()
		if len(q.waiting) > 0 {
			j := q.waiting[0]
			q.waiting = q.waiting[1:]
			j.claimed = true
			q.mu.Unlock()
			return &tools.ModelListJob{
				ID: j.id, Provider: j.req.Provider, BaseURL: j.req.BaseURL, APIKey: j.req.APIKey,
				PrivateNetworks: j.req.PrivateNetworks,
				TimeoutSeconds:  int(q.cfg.Timeout.Seconds()),
			}, nil
		}
		wake := q.wake
		q.mu.Unlock()
		select {
		case <-wake:
		case <-timer.C:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (q *Queue) Finish(_ context.Context, report tools.ModelListReport) error {
	q.mu.Lock()
	j, ok := q.jobs[report.ID]
	claimed := ok && j.claimed
	delete(q.jobs, report.ID)
	q.mu.Unlock()
	if !claimed {
		return tools.ErrModelListEnded
	}
	if report.Failure != "" {
		code := report.Failure
		if !slices.Contains(listing.Failures, code) {
			code = listing.FailureError
		}
		j.done <- outcome{err: &listing.Failure{Code: code}}
		return nil
	}
	j.done <- outcome{models: listing.Clean(report.Models)}
	return nil
}
