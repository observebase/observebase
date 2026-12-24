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
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/studio"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	maxRunning   = 10
	settleWithin = 10 * time.Second

	codeInternal = "internal"
)

var (
	errLostHold = errors.New("another worker holds this draft, or its person canceled it")

	stopped  = &tools.DraftEndedError{Code: "agent_unavailable", Message: tools.ErrDraftStopped.Error()}
	agentOff = &tools.DraftEndedError{Code: "agent_off", Message: "the built-in agent is off in this workspace"}
	noAccess = &tools.DraftEndedError{Code: forbidden.Code, Message: "you no longer have access to this workspace"}
)

func (j *Jobs) Run(ctx context.Context, served workspace.Set) {
	var attempts sync.WaitGroup
	defer attempts.Wait()
	slots := make(chan struct{}, maxRunning)
	look := time.NewTicker(j.cfg.Pace.Look)
	defer look.Stop()
	for {
		queued := j.queued.next()
		j.takeAll(ctx, served, slots, &attempts)
		select {
		case <-ctx.Done():
			return
		case <-queued:
		case <-look.C:
		}
	}
}

func (j *Jobs) takeAll(ctx context.Context, served workspace.Set, slots chan struct{}, attempts *sync.WaitGroup) {
	for took := true; took; {
		took = false
		for _, w := range served.All() {
			if ctx.Err() != nil || !j.answers() {
				return
			}
			select {
			case slots <- struct{}{}:
			default:
				return
			}
			wctx := workspace.With(ctx, w)
			row, ok := j.take(wctx)
			if !ok {
				<-slots
				continue
			}
			took = true
			attempts.Go(func() {
				j.attempt(wctx, row)
				<-slots
				j.queued.fire()
			})
		}
	}
}

func (j *Jobs) take(ctx context.Context) (dbsqlc.DraftJob, bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleWithin)
	defer cancel()
	row, err := j.cfg.DB.Queries().ClaimDraftJob(ctx, dbsqlc.ClaimDraftJobParams{Lease: interval(j.cfg.Pace.Lease), MaxAttempts: maxAttempts, Lifetime: interval(j.cfg.Pace.Lifetime)})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		j.cfg.Logger.WarnContext(ctx, "claim a draft", logattrs.Failure("draft_claim_failed", err)...)
	}
	return row, err == nil
}

func (j *Jobs) attempt(ctx context.Context, row dbsqlc.DraftJob) {
	work, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	j.hold(row.ID, stop)
	defer j.unhold(row.ID)
	go j.renew(work, stop, row)
	result, err := j.write(work, row)
	if errors.Is(context.Cause(work), errLostHold) {
		return
	}
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleWithin)
	defer cancel()
	err = j.settle(settle, row, result, err, ctx.Err() != nil)
	if err != nil && !errors.Is(err, errLostHold) {
		j.cfg.Logger.ErrorContext(settle, "settle a draft", logattrs.Failure("draft_settle_failed", err, slog.String("draft_id", row.ID.String()))...)
	}
}

func (j *Jobs) hold(id pgtype.UUID, stop context.CancelCauseFunc) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.held[id] = stop
}

func (j *Jobs) unhold(id pgtype.UUID) {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.held, id)
}

func (j *Jobs) letGo(id pgtype.UUID) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if stop, ok := j.held[id]; ok {
		stop(errLostHold)
	}
}

func (j *Jobs) renew(ctx context.Context, stop context.CancelCauseFunc, row dbsqlc.DraftJob) {
	tick := time.NewTicker(j.cfg.Pace.Renew)
	defer tick.Stop()
	heldUntil := time.Now().Add(j.cfg.Pace.Lease)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		asked := time.Now()
		renewed, err := j.renewOnce(ctx, row)
		switch {
		case err == nil && renewed == 1:
			heldUntil = asked.Add(j.cfg.Pace.Lease)
		case err == nil, time.Now().After(heldUntil):
			stop(errLostHold)
			return
		}
	}
}

func (j *Jobs) renewOnce(ctx context.Context, row dbsqlc.DraftJob) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, j.cfg.Pace.Renew)
	defer cancel()
	return j.cfg.DB.Queries().RenewDraftJob(ctx, dbsqlc.RenewDraftJobParams{ID: row.ID, ClaimEpoch: row.ClaimEpoch, Lease: interval(j.cfg.Pace.Lease)})
}

type written struct {
	query *tools.Draft
	agent *tools.AgentDraftResult
}

func (j *Jobs) write(ctx context.Context, row dbsqlc.DraftJob) (out written, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("draft %w", tools.ErrPanicked)
		}
	}()
	if !j.cfg.On(ctx) {
		return written{}, agentOff
	}
	ctx, err = j.asRequester(ctx, row)
	if err != nil {
		return written{}, err
	}
	defer j.recordReads(ctx, time.Now(), &err)
	if row.Kind == KindQuery {
		in, err := decoded[tools.DraftInput](row.Request)
		if err != nil {
			return written{}, err
		}
		draft, err := j.writer.WriteQueryDraft(ctx, in, j.charge(ctx, row.ID))
		return written{query: &draft}, err
	}
	in, err := decoded[tools.AgentDraftInput](row.Request)
	if err != nil {
		return written{}, err
	}
	result, err := j.writer.WriteAgentDraft(ctx, in, j.charge(ctx, row.ID))
	return written{agent: &result}, err
}

func (j *Jobs) asRequester(ctx context.Context, row dbsqlc.DraftJob) (context.Context, error) {
	requester, err := j.cfg.Principals.Principal(ctx, auth.PrincipalKind(row.RequestedByKind), row.RequestedByID.String())
	switch {
	case errors.Is(err, auth.ErrPrincipalGone):
		return ctx, noAccess
	case err != nil:
		return ctx, fmt.Errorf("read who asked for the draft: %w", err)
	}
	if asked := auth.Role(row.RequestedRole); requester.Role.AtLeast(asked) {
		requester.Role = asked
	}
	from := origin.Origin{Kind: origin.Kind(row.Origin.String), Client: row.OriginClient.String}
	ctx = origin.With(auth.WithPrincipal(ctx, requester), from)
	ctx = audit.Open(ctx, audit.Scope{
		Actor: auth.AuditActor(requester), Initiator: audit.InitiatorUser, Auth: audit.Auth{Method: audit.AuthNone},
		Origin: audit.Origin{Kind: row.Origin.String, Client: row.OriginClient.String, Tool: "draft_" + row.Kind},
	})
	return datasource.WithAccess(ctx, datasource.Access{By: requester}), nil
}

func (j *Jobs) recordReads(ctx context.Context, started time.Time, failed *error) {
	outcome := audit.OutcomeSuccess
	if *failed != nil {
		outcome = audit.OutcomeFailed
	}
	recorded := audit.RecordNotedQueries(context.WithoutCancel(ctx), audit.Event{Outcome: outcome, Duration: time.Since(started)})
	if recorded != nil && !errors.Is(recorded, audit.ErrNotInstalled) {
		j.cfg.Logger.WarnContext(ctx, "record a draft's reads", logattrs.Failure("audit_record_failed", recorded)...)
	}
}

func (j *Jobs) charge(ctx context.Context, id pgtype.UUID) tools.DraftCharge {
	kept := context.WithoutCancel(ctx)
	return func(usage tools.DraftUsage, costUSD *float64) error {
		ctx, cancel := context.WithTimeout(kept, settleWithin)
		defer cancel()
		err := j.cfg.DB.InTx(ctx, func(q *dbsqlc.Queries) error {
			row, err := q.LockDraftJob(ctx, id)
			if err != nil {
				return err
			}
			run, err := runOf(ctx, q, row)
			if err != nil {
				return err
			}
			cost := pgtype.Float8{}
			if costUSD != nil {
				cost = pgtype.Float8{Float64: *costUSD, Valid: true}
			}
			return q.ChargeDraftRun(ctx, dbsqlc.ChargeDraftRunParams{
				ID: run, CostUsd: cost, InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens,
				CacheReadTokens: usage.CacheReadTokens, CacheWriteTokens: usage.CacheWriteTokens,
			})
		})
		if err != nil {
			return fmt.Errorf("charge a draft: %w", err)
		}
		return nil
	}
}

func runOf(ctx context.Context, q *dbsqlc.Queries, row dbsqlc.DraftJob) (pgtype.UUID, error) {
	if row.RunID.Valid {
		return row.RunID, nil
	}
	return q.InsertDraftRun(ctx, row.ID)
}

func (j *Jobs) settle(ctx context.Context, row dbsqlc.DraftJob, result written, err error, stopping bool) error {
	switch {
	case err == nil:
		saved := j.succeed(ctx, row, result)
		if saved == nil || errors.Is(saved, errLostHold) {
			return saved
		}
		return j.fail(ctx, row, saved)
	case stopping:
		return j.release(ctx, row, 1)
	case !j.agentStopped(err):
		return j.fail(ctx, row, err)
	case row.Attempt < maxAttempts:
		return j.release(ctx, row, 0)
	}
	return j.fail(ctx, row, stopped)
}

func (j *Jobs) answers() bool { return j.cfg.Model != nil && j.cfg.Model.Available() }

func (j *Jobs) agentStopped(err error) bool {
	return errors.Is(err, tools.ErrDraftStopped) || errors.Is(err, tools.ErrDraftUnavailable) && !j.answers()
}

func (j *Jobs) release(ctx context.Context, row dbsqlc.DraftJob, handedBack int32) error {
	return j.cfg.DB.Queries().ReleaseDraftJob(ctx, dbsqlc.ReleaseDraftJobParams{ID: row.ID, ClaimEpoch: row.ClaimEpoch, HandedBack: handedBack})
}

func (j *Jobs) succeed(ctx context.Context, held dbsqlc.DraftJob, out written) error {
	err := j.cfg.DB.InTx(ctx, func(q *dbsqlc.Queries) error {
		row, err := q.LockHeldDraftJob(ctx, dbsqlc.LockHeldDraftJobParams{ID: held.ID, ClaimEpoch: held.ClaimEpoch})
		if errors.Is(err, pgx.ErrNoRows) {
			return errLostHold
		}
		if err != nil {
			return err
		}
		var result any = out.query
		if row.Kind == KindAgent {
			result = out.agent
			if out.agent.Draft != nil {
				if err := keepAgent(ctx, q, row, out.agent.Draft); err != nil {
					return err
				}
			}
		}
		raw, _ := json.Marshal(result)
		if err := q.SucceedDraftJob(ctx, dbsqlc.SucceedDraftJobParams{ID: row.ID, Result: raw}); err != nil {
			return err
		}
		return announce(ctx, q, row.ID, row.RequestedByID)
	})
	if err == nil {
		j.ended.fire()
	}
	return err
}

func keepAgent(ctx context.Context, q *dbsqlc.Queries, row dbsqlc.DraftJob, draft *tools.AgentDraft) error {
	run, err := runOf(ctx, q, row)
	if err != nil {
		return err
	}
	kept := dbsqlc.InsertDraftOfRunParams{RunID: run}
	if draft.Change != nil {
		if kept.AgentID, err = db.ParseUUID(draft.Change.AgentID); err != nil {
			return fmt.Errorf("draft agent id: %w", err)
		}
		kept.BaseVersion = pgtype.Int4{Int32: httpapi.Int32(draft.Change.BaseVersion), Valid: true}
		if _, err := q.LockCustomAgent(ctx, kept.AgentID); errors.Is(err, pgx.ErrNoRows) {
			return studio.ErrNotFound
		} else if err != nil {
			return err
		}
	}
	draft.RunID = run.String()
	if kept.Body, err = tools.EncodeAgentDraft(*draft); err != nil {
		return err
	}
	return q.InsertDraftOfRun(ctx, kept)
}

func (j *Jobs) fail(ctx context.Context, row dbsqlc.DraftJob, cause error) error {
	end, known := tools.DraftEndOf(ctx, cause)
	if !known {
		j.cfg.Logger.ErrorContext(ctx, "write a draft", logattrs.Failure("draft_failed", cause, slog.String("draft_id", row.ID.String()))...)
		end = &tools.DraftEndedError{Code: codeInternal, Message: "internal error"}
	}
	err := j.cfg.DB.InTx(ctx, func(q *dbsqlc.Queries) error {
		failed, err := q.FailDraftJob(ctx, dbsqlc.FailDraftJobParams{ID: row.ID, ClaimEpoch: row.ClaimEpoch, FailureCode: end.Code, FailureMessage: end.Message})
		switch {
		case err != nil:
			return err
		case failed == 0:
			return errLostHold
		}
		return announce(ctx, q, row.ID, row.RequestedByID)
	})
	if err == nil {
		j.ended.fire()
	}
	return err
}

func announce(ctx context.Context, q *dbsqlc.Queries, draft, asker pgtype.UUID) error {
	return events.Notify(ctx, q, 0, &events.Event{Type: events.TypeDraftFinished, UserID: asker.String(), DraftID: draft.String()})
}

func (j *Jobs) Sweep(ctx context.Context) error {
	err := j.cfg.DB.InTx(ctx, func(q *dbsqlc.Queries) error {
		dead, err := q.FailDeadDraftJobs(ctx, dbsqlc.FailDeadDraftJobsParams{MaxAttempts: maxAttempts, Lifetime: interval(j.cfg.Pace.Lifetime), FailureCode: stopped.Code, FailureMessage: stopped.Message})
		if err != nil {
			return err
		}
		for _, d := range dead {
			if err := announce(ctx, q, d.ID, d.RequestedByID); err != nil {
				return err
			}
		}
		_, err = q.DeleteFinishedDraftJobs(ctx, interval(KeptFor))
		return err
	})
	if err != nil {
		return fmt.Errorf("sweep drafts: %w", err)
	}
	return nil
}

func interval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: d.Microseconds(), Valid: true}
}
