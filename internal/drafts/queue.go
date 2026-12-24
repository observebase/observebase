package drafts

import (
	"cmp"
	"context"
	"errors"
	"sync"
	"time"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/llm/pricing"
	"github.com/observebase/observebase/internal/metrics"
	"github.com/observebase/observebase/internal/opaquetoken"
)

const listenWindow = 40 * time.Second

var (
	errOutOfTurn = errors.New("this draft is not waiting for a model turn")
	errNoModel   = errors.New("no model is configured")
)

type Metrics interface {
	ModelCall(provider, model, outcome string, took time.Duration, usage metrics.Tokens)
}

type Model struct {
	Settings *claims.ModelSettings
	Unpriced bool
}

type Config struct {
	Model   func(ctx context.Context) (Model, error)
	Timeout time.Duration
	Metrics Metrics
	Prices  pricing.Table
	Now     func() time.Time
}

type Queue struct {
	cfg Config

	mu       sync.Mutex
	waiting  []*job
	jobs     map[string]*job
	late     map[string]lateTurn
	wake     chan struct{}
	polling  int
	lastPoll time.Time
}

type answer struct {
	turn tools.DraftTurn
	err  error
}

type job struct {
	id      string
	req     tools.DraftRequest
	model   Model
	turns   chan answer
	replies chan []tools.DraftResult
	ended   chan struct{}
	once    sync.Once
	claimed bool
	owed    bool
	err     error
}

type lateTurn struct {
	model  Model
	charge tools.DraftCharge
}

func (j *job) end(err error) {
	j.once.Do(func() {
		j.err = err
		close(j.ended)
	})
}

func New(cfg Config) *Queue {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Queue{cfg: cfg, jobs: map[string]*job{}, late: map[string]lateTurn{}, wake: make(chan struct{})}
}

func (q *Queue) Available() bool {
	if q.cfg.Model == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.polling > 0 || (!q.lastPoll.IsZero() && q.cfg.Now().Sub(q.lastPoll) < listenWindow)
}

func (q *Queue) Start(ctx context.Context, req tools.DraftRequest) (tools.DraftSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !q.Available() {
		return nil, tools.ErrDraftUnavailable
	}
	id, _, err := opaquetoken.New("draft_")
	if err != nil {
		return nil, err
	}
	model, err := q.cfg.Model(ctx)
	if err != nil {
		return nil, err
	}
	if model.Settings == nil {
		return nil, tools.ErrDraftUnavailable
	}
	j := &job{id: id, req: req, model: model, turns: make(chan answer, 1), replies: make(chan []tools.DraftResult), ended: make(chan struct{})}
	return &session{queue: q, job: j}, nil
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
	if j.owed {
		q.late[j.id] = lateTurn{model: j.model, charge: j.req.Charge}
	}
	for i, w := range q.waiting {
		if w == j {
			q.waiting = append(q.waiting[:i], q.waiting[i+1:]...)
			break
		}
	}
}

func (q *Queue) Lost() {
	q.mu.Lock()
	jobs := make([]*job, 0, len(q.jobs))
	for _, j := range q.jobs {
		jobs = append(jobs, j)
	}
	q.jobs, q.late = map[string]*job{}, map[string]lateTurn{}
	q.waiting = nil
	q.lastPoll = time.Time{}
	q.mu.Unlock()
	for _, j := range jobs {
		j.end(tools.ErrDraftStopped)
	}
}

func (q *Queue) Claim(ctx context.Context, wait time.Duration) (*tools.DraftJob, error) {
	if q.cfg.Model == nil {
		return nil, errNoModel
	}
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
			j.claimed, j.owed = true, true
			q.mu.Unlock()
			return q.offer(j), nil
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

func (q *Queue) offer(j *job) *tools.DraftJob {
	return &tools.DraftJob{
		ID:             j.id,
		System:         j.req.System,
		Prompt:         j.req.Prompt,
		Context:        j.req.Context,
		Tools:          j.req.Tools,
		Model:          j.model.Settings,
		TimeoutSeconds: int(q.cfg.Timeout.Seconds()),
	}
}

func (q *Queue) Finish(ctx context.Context, report tools.DraftReport) (tools.DraftReply, error) {
	j, late, err := q.reported(report.ID)
	if err != nil {
		return tools.DraftReply{}, err
	}
	if j == nil {
		if err := q.charge(late, report); err != nil {
			return tools.DraftReply{}, err
		}
		return tools.DraftReply{Done: true}, nil
	}
	a := answer{}
	if report.Turn != nil {
		a.turn = *report.Turn
	} else {
		a.err = &tools.DraftModelError{Failure: report.Failure}
	}
	if err := q.charge(late, report); err != nil {
		a.err = err
	}
	j.turns <- a
	select {
	case results := <-j.replies:
		q.owe(j)
		return tools.DraftReply{Results: results}, nil
	case <-j.ended:
		return tools.DraftReply{Done: true}, nil
	case <-ctx.Done():
		return tools.DraftReply{}, ctx.Err()
	}
}

func (q *Queue) reported(id string) (*job, lateTurn, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if late, ok := q.late[id]; ok {
		delete(q.late, id)
		return nil, late, nil
	}
	j, ok := q.jobs[id]
	switch {
	case !ok || !j.claimed:
		return nil, lateTurn{}, tools.ErrDraftEnded
	case !j.owed:
		return nil, lateTurn{}, errOutOfTurn
	}
	j.owed = false
	return j, lateTurn{model: j.model, charge: j.req.Charge}, nil
}

func (q *Queue) owe(j *job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.jobs[j.id] == j {
		j.owed = true
		return
	}
	q.late[j.id] = lateTurn{model: j.model, charge: j.req.Charge}
}

func (q *Queue) charge(turn lateTurn, report tools.DraftReport) error {
	q.record(turn.model.Settings, report)
	if report.Turn == nil {
		return nil
	}
	return turn.charge(report.Turn.Usage, q.cost(turn.model, report.Turn.Usage))
}

func (q *Queue) cost(model Model, u tools.DraftUsage) *float64 {
	if model.Unpriced {
		return nil
	}
	settings := model.Settings
	usd, ok := q.cfg.Prices.Cost(cmp.Or(settings.Model, settings.Provider), pricing.Tokens{Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.CacheReadTokens, CacheWrite: u.CacheWriteTokens})
	if !ok {
		return nil
	}
	return &usd
}

func (q *Queue) record(settings *claims.ModelSettings, report tools.DraftReport) {
	if q.cfg.Metrics == nil {
		return
	}
	outcome := "ok"
	var usage metrics.Tokens
	switch {
	case report.Turn != nil:
		u := report.Turn.Usage
		usage = metrics.Tokens{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens}
	case report.Failure == tools.DraftFailureCallTimeout, report.Failure == tools.DraftFailureRateLimited, report.Failure == tools.DraftFailureProviderAuth, report.Failure == tools.DraftFailureProviderError:
		outcome = report.Failure
	default:
		outcome = "error"
	}
	q.cfg.Metrics.ModelCall(settings.Provider, cmp.Or(settings.Model, settings.Provider), outcome, time.Duration(report.DurationMS)*time.Millisecond, usage)
}

type session struct {
	queue   *Queue
	job     *job
	started bool
}

func (s *session) Next(ctx context.Context, results []tools.DraftResult) (tools.DraftTurn, error) {
	j := s.job
	if !s.started {
		s.started = true
		s.queue.enqueue(j)
	} else {
		select {
		case j.replies <- results:
		case <-j.ended:
			return tools.DraftTurn{}, j.err
		case <-ctx.Done():
			return tools.DraftTurn{}, ctx.Err()
		}
	}
	select {
	case a := <-j.turns:
		return a.turn, a.err
	case <-j.ended:
		return tools.DraftTurn{}, j.err
	case <-ctx.Done():
		return tools.DraftTurn{}, ctx.Err()
	}
}

func (s *session) Close() {
	s.queue.remove(s.job)
	s.job.end(nil)
}
