package drafts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/draftbudget"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	KindQuery = "query"
	KindAgent = "agent"

	StateQueued    = "queued"
	StateRunning   = "running"
	StateSucceeded = "succeeded"
	StateFailed    = "failed"
	StateCanceled  = "canceled"

	KeptFor = 24 * time.Hour

	maxAttempts  = 2
	cancelWithin = 5 * time.Second
)

var (
	ErrNotFound = errors.New("draft not found")

	errInternal = errors.New("the draft failed on the server")
)

type Writer interface {
	CheckQueryDraft(ctx context.Context, in tools.DraftInput) error
	WriteQueryDraft(ctx context.Context, in tools.DraftInput, charge tools.DraftCharge) (tools.Draft, error)
	CheckAgentDraft(ctx context.Context, in tools.AgentDraftInput) error
	WriteAgentDraft(ctx context.Context, in tools.AgentDraftInput, charge tools.DraftCharge) (tools.AgentDraftResult, error)
}

type Principals interface {
	Principal(ctx context.Context, kind auth.PrincipalKind, id string) (auth.Principal, error)
}

type Pace struct {
	Lease    time.Duration
	Renew    time.Duration
	Look     time.Duration
	Lifetime time.Duration
}

func DefaultPace() Pace {
	return Pace{Lease: 30 * time.Second, Renew: 5 * time.Second, Look: 5 * time.Second, Lifetime: 5 * time.Minute}
}

type JobsConfig struct {
	DB         *db.DB
	Model      tools.DraftModel
	On         func(context.Context) bool
	Principals Principals
	Pace       Pace
	Logger     *slog.Logger
}

type Jobs struct {
	cfg    JobsConfig
	writer Writer
	queued *signal
	ended  *signal

	mu   sync.Mutex
	held map[pgtype.UUID]context.CancelCauseFunc
}

func NewJobs(cfg JobsConfig) *Jobs {
	return &Jobs{cfg: cfg, queued: newSignal(), ended: newSignal(), held: map[pgtype.UUID]context.CancelCauseFunc{}}
}

func (j *Jobs) WriteWith(w Writer) { j.writer = w }

type Job struct {
	ID         string                  `json:"id"`
	Kind       string                  `json:"kind"`
	State      string                  `json:"state"`
	Request    string                  `json:"request"`
	Previous   *tools.AgentDraft       `json:"previous,omitempty"`
	Query      *tools.Draft            `json:"query,omitempty"`
	Agent      *tools.AgentDraftResult `json:"agent,omitempty"`
	Failure    *Failure                `json:"failure,omitempty"`
	CreatedAt  time.Time               `json:"created_at"`
	FinishedAt *time.Time              `json:"finished_at"`
}

type Failure struct {
	Code  string `json:"code"`
	Error string `json:"error"`
}

func (j *Jobs) QueueQuery(ctx context.Context, in tools.DraftInput) (Job, error) {
	if err := j.writer.CheckQueryDraft(ctx, in); err != nil {
		return Job{}, err
	}
	return j.queue(ctx, KindQuery, in)
}

func (j *Jobs) QueueAgent(ctx context.Context, in tools.AgentDraftInput) (Job, error) {
	if err := j.writer.CheckAgentDraft(ctx, in); err != nil {
		return Job{}, err
	}
	return j.queue(ctx, KindAgent, in)
}

func (j *Jobs) queue(ctx context.Context, kind string, in any) (Job, error) {
	principal, _ := auth.FromContext(ctx)
	asker, err := askerOf(principal)
	if err != nil {
		return Job{}, err
	}
	request, _ := json.Marshal(in)
	from, client := origin.From(ctx).Columns()
	key := string(principal.Kind) + ":" + principal.ID
	var row dbsqlc.DraftJob
	err = j.cfg.DB.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.LockDraftAsker(ctx, workspace.LockKey(ctx, "drafts:"+key)); err != nil {
			return err
		}
		unfinished, err := q.CountUnfinishedDraftJobs(ctx, dbsqlc.CountUnfinishedDraftJobsParams(asker))
		if err != nil {
			return err
		}
		if unfinished >= tools.MaxDraftsPerCaller {
			return tools.ErrDraftTooMany
		}
		allowed, resetsIn, err := draftbudget.Spend(ctx, q, key)
		if err != nil {
			return err
		}
		if !allowed {
			return &tools.DraftBudgetError{ResetsIn: resetsIn}
		}
		row, err = q.InsertDraftJob(ctx, dbsqlc.InsertDraftJobParams{
			Kind: kind, Request: request,
			RequestedByKind: asker.RequestedByKind, RequestedByID: asker.RequestedByID, RequestedByName: principal.Name,
			RequestedRole: string(principal.Role), Origin: from, OriginClient: client,
		})
		return err
	})
	switch {
	case errors.Is(err, tools.ErrDraftTooMany):
		return Job{}, err
	case err != nil:
		return Job{}, fmt.Errorf("queue a draft: %w", err)
	}
	j.queued.fire()
	return j.jobOf(ctx, row)
}

type asker struct {
	RequestedByKind string
	RequestedByID   pgtype.UUID
}

func askerOf(p auth.Principal) (asker, error) {
	id, err := db.ParseUUID(p.ID)
	if err != nil {
		return asker{}, fmt.Errorf("requester id: %w", err)
	}
	return asker{RequestedByKind: string(p.Kind), RequestedByID: id}, nil
}

func (j *Jobs) Read(ctx context.Context, id string) (Job, error) {
	row, err := j.own(ctx, id)
	if err != nil {
		return Job{}, err
	}
	return j.jobOf(ctx, row)
}

func (j *Jobs) own(ctx context.Context, id string) (dbsqlc.DraftJob, error) {
	principal, _ := auth.FromContext(ctx)
	asker, err := askerOf(principal)
	if err != nil {
		return dbsqlc.DraftJob{}, err
	}
	draft, err := db.ParseUUID(id)
	if err != nil {
		return dbsqlc.DraftJob{}, ErrNotFound
	}
	row, err := j.cfg.DB.Queries().GetDraftJob(ctx, dbsqlc.GetDraftJobParams{ID: draft, RequestedByKind: asker.RequestedByKind, RequestedByID: asker.RequestedByID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return dbsqlc.DraftJob{}, ErrNotFound
	case err != nil:
		return dbsqlc.DraftJob{}, fmt.Errorf("read a draft: %w", err)
	}
	return row, nil
}

func (j *Jobs) Cancel(ctx context.Context, id string) error {
	row, err := j.own(ctx, id)
	if err != nil {
		return err
	}
	canceled, err := j.cfg.DB.Queries().CancelDraftJob(ctx, dbsqlc.CancelDraftJobParams{ID: row.ID, RequestedByKind: row.RequestedByKind, RequestedByID: row.RequestedByID})
	if err != nil {
		return fmt.Errorf("cancel a draft: %w", err)
	}
	if canceled > 0 {
		j.letGo(row.ID)
	}
	return nil
}

func (j *Jobs) jobOf(ctx context.Context, row dbsqlc.DraftJob) (Job, error) {
	job := Job{ID: row.ID.String(), Kind: row.Kind, State: row.State, CreatedAt: row.CreatedAt.Time}
	if row.FinishedAt.Valid {
		job.FinishedAt = &row.FinishedAt.Time
	}
	if row.FailureCode.Valid {
		job.Failure = &Failure{Code: row.FailureCode.String, Error: row.FailureMessage.String}
	}
	if row.Kind == KindQuery {
		in, err := decoded[tools.DraftInput](row.Request)
		job.Request = in.Question
		if err == nil && row.Result != nil {
			job.Query, err = decoded[*tools.Draft](row.Result)
		}
		return job, err
	}
	in, err := decoded[tools.AgentDraftInput](row.Request)
	job.Request, job.Previous = in.Request, in.Previous
	if err == nil && row.Result != nil {
		job.Agent, err = decoded[*tools.AgentDraftResult](row.Result)
	}
	if err == nil && job.Agent != nil && job.Agent.Draft != nil {
		err = j.withStoredDraft(ctx, row, job.Agent)
	}
	return job, err
}

func decoded[T any](raw []byte) (v T, err error) {
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, fmt.Errorf("decode a stored draft: %w", err)
	}
	return v, nil
}

func (j *Jobs) withStoredDraft(ctx context.Context, row dbsqlc.DraftJob, result *tools.AgentDraftResult) error {
	stored, err := j.cfg.DB.Queries().GetAgentDraft(ctx, dbsqlc.GetAgentDraftParams{RunID: row.RunID, RequestedByKind: row.RequestedByKind, RequestedByID: row.RequestedByID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return fmt.Errorf("read a drafted agent: %w", err)
	}
	draft, err := tools.DecodeAgentDraft(stored.RunID.String(), stored.Body)
	if err != nil {
		return err
	}
	if draft.Number != result.Draft.Number {
		result.Backtests = []tools.DraftBacktest{}
	}
	result.Draft = &draft
	return nil
}

func (j *Jobs) AskQuery(ctx context.Context, in tools.DraftInput) (tools.Draft, error) {
	queued, err := j.QueueQuery(ctx, in)
	if err != nil {
		return tools.Draft{}, err
	}
	done, err := j.await(ctx, queued.ID)
	if err != nil {
		return tools.Draft{}, err
	}
	return *done.Query, nil
}

func (j *Jobs) AskAgent(ctx context.Context, in tools.AgentDraftInput) (tools.AgentDraftResult, error) {
	queued, err := j.QueueAgent(ctx, in)
	if err != nil {
		return tools.AgentDraftResult{}, err
	}
	done, err := j.await(ctx, queued.ID)
	if err != nil {
		return tools.AgentDraftResult{}, err
	}
	return *done.Agent, nil
}

func (j *Jobs) await(ctx context.Context, id string) (Job, error) {
	look := time.NewTicker(j.cfg.Pace.Look)
	defer look.Stop()
	for {
		ended := j.ended.next()
		job, err := j.Read(ctx, id)
		if err != nil && ctx.Err() == nil {
			return Job{}, err
		}
		switch {
		case job.State == StateSucceeded:
			return job, nil
		case job.State == StateFailed && job.Failure.Code == codeInternal:
			return Job{}, errInternal
		case job.State == StateFailed:
			return Job{}, &tools.DraftEndedError{Code: job.Failure.Code, Message: job.Failure.Error}
		case job.State == StateCanceled:
			return Job{}, context.Canceled
		}
		select {
		case <-ended:
		case <-look.C:
		case <-ctx.Done():
			return Job{}, errors.Join(ctx.Err(), j.cancelFor(ctx, id))
		}
	}
}

func (j *Jobs) cancelFor(gone context.Context, id string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(gone), cancelWithin)
	defer cancel()
	return j.Cancel(ctx, id)
}

type signal struct {
	mu sync.Mutex
	ch chan struct{}
}

func newSignal() *signal { return &signal{ch: make(chan struct{})} }

func (s *signal) next() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ch
}

func (s *signal) fire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.ch)
	s.ch = make(chan struct{})
}
