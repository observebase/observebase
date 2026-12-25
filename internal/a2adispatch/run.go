package a2adispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/transcript"
)

const (
	messageRefused       = "the A2A agent refused the run"
	messageNoAnswer      = "the A2A agent did not answer the handoff in time, and the run was not sent again in case the agent had taken it"
	messageNoTask        = "the A2A agent answered the handoff without a task to follow"
	messageUnknownTask   = "the A2A agent no longer knows the run's task"
	messageAuthRefused   = "the A2A agent refused this server's credentials"
	messageAuthRequired  = "the A2A agent asked for credentials this server cannot give it"
	messageInputRequired = "the A2A agent asked for input; questions are answered only in a block thread or the agent's chat"
	messageAskedNothing  = "The agent asked for more input."
	messageAgentFailed   = "the A2A agent ended its task as failed"
	messageAgentRejected = "the A2A agent rejected the task"
	messageAgentCanceled = "the A2A agent canceled its task"
	messageCanceled      = "the run was canceled"
)

func (d *Dispatcher) dispatch(ctx context.Context, row dbsqlc.Agent, agent a2a.Agent, card a2a.Card) {
	c := claimerOf(row)
	for ctx.Err() == nil && d.timeToSend(ctx) {
		taken, found, err := d.claims.Take(ctx, c)
		if err != nil {
			if !errors.Is(err, claims.ErrNotAWorker) && !cut(err) {
				d.logger.WarnContext(ctx, "take a run for an A2A agent", logattrs.Failure("a2a_take_failed", err, slog.String("custom_agent_id", row.ID.String()))...)
			}
			return
		}
		if !found || !d.handOff(ctx, row, agent, card, taken) {
			return
		}
	}
}

func (d *Dispatcher) handOff(ctx context.Context, row dbsqlc.Agent, agent a2a.Agent, card a2a.Card, taken claims.Taken) bool {
	run, req := taken.Claimed.Row, taken.Claimed.Request
	input, err := json.Marshal(transcript.Fit(runInput(run, req, row), transcript.DefaultTotal))
	if err != nil {
		d.release(ctx, row, run)
		return false
	}
	earlier, err := d.taskOf(ctx, run)
	if err != nil {
		d.logger.WarnContext(ctx, "read the earlier A2A task of a run", logattrs.Failure("a2a_task_read_failed", err, slog.String("agent_request_id", run.ID.String()))...)
		d.release(ctx, row, run)
		return false
	}
	if earlier.unanswered() {
		d.end(ctx, run, revisions.FailureAgentFailed, messageNoAnswer)
		return true
	}
	answer, answering, err := d.answerOf(ctx, run, earlier)
	if err != nil {
		d.logger.WarnContext(ctx, "read the answer to an A2A agent's question", logattrs.Failure("a2a_answer_read_failed", err, slog.String("agent_request_id", run.ID.String()))...)
		d.release(ctx, row, run)
		return false
	}
	rec := record{SentAt: d.now(), Follow: d.followOf(card)}
	var msg a2a.Message
	if answering {
		rec.TaskID, rec.ContextID, rec.Answered = earlier.TaskID, earlier.ContextID, earlier.Answered
		msg = a2a.Message{ContextID: earlier.ContextID, TaskID: earlier.TaskID, Text: answer.Text}
	} else {
		d.cancelTask(ctx, run, agent, earlier.TaskID)
		expires, _ := time.Parse(time.RFC3339, taken.Session.ExpiresAt)
		msg = a2a.Handoff{
			ThreadID: threadOf(run),
			Cause:    req.Prompt,
			RunInput: input,
			Session:  a2a.Session{URL: taken.Session.URL, Token: taken.Session.Token, ExpiresAt: expires},
		}.Message()
	}
	d.withPush(run, &rec, &msg)
	if stored, err := d.keepRecord(ctx, run, rec); err != nil || !stored {
		if err != nil {
			d.logger.WarnContext(ctx, "mark an A2A run as being sent", logattrs.Failure("a2a_task_store_failed", err, slog.String("agent_request_id", run.ID.String()))...)
		}
		d.release(ctx, row, run)
		return false
	}
	if rec.Follow == followStream {
		return d.streamHandOff(ctx, row, agent, run, rec, msg, answer.MessageID)
	}
	task, err := d.send(ctx, agent, msg)
	if msg.Push != nil && errors.Is(err, a2a.ErrPushNotSupported) {
		if !d.timeToSend(ctx) {
			d.unsent(ctx, row, run, rec)
			return false
		}
		rec.Follow, rec.PushHash, msg.Push = followPoll, nil, nil
		task, err = d.send(ctx, agent, msg)
	}
	if err == nil && answering {
		rec.Answered = answer.MessageID
	}
	taking, _ := d.answered(ctx, row, agent, run, rec, task, err)
	return taking
}

func (d *Dispatcher) withPush(run revisions.Run, rec *record, msg *a2a.Message) {
	if rec.Follow != followPush {
		return
	}
	token, hash := a2a.NewPushToken()
	rec.PushHash = hash
	msg.Push = &a2a.Push{URL: d.pushTo.JoinPath("a2a", "push", run.WorkspaceID.String(), run.ID.String()).String(), Token: token} //nolint:gosec // both segments are UUIDs
}

func (d *Dispatcher) send(ctx context.Context, agent a2a.Agent, msg a2a.Message) (a2a.Task, error) {
	sendCtx, cancel := context.WithTimeout(ctx, d.sendFor)
	defer cancel()
	return agent.Send(sendCtx, msg)
}

func (d *Dispatcher) answered(ctx context.Context, row dbsqlc.Agent, agent a2a.Agent, run revisions.Run, rec record, task a2a.Task, err error) (taking, following bool) {
	switch {
	case errors.Is(err, a2a.ErrNotSent):
		d.unsent(ctx, row, run, rec)
		d.reachable(ctx, row, false)
		return false, false
	case timedOut(ctx, err) || transportFailed(err):
		d.reachable(ctx, row, false)
		d.end(ctx, run, revisions.FailureAgentFailed, messageNoAnswer)
		return false, false
	case cut(err):
		d.end(ctx, run, revisions.FailureAgentFailed, messageNoAnswer)
		return false, false
	case errors.Is(err, a2a.ErrUnauthenticated):
		d.end(ctx, run, revisions.FailureA2AAuthRequired, messageAuthRefused)
		return false, false
	case err != nil:
		d.reachable(ctx, row, true)
		d.end(ctx, run, revisions.FailureAgentFailed, messageRefused)
		return false, false
	}
	d.reachable(ctx, row, true)
	d.known.For(ctx).markPolled(row.ID, run, d.now())
	if task.ID == "" {
		if a2a.Outcome(task.State) == a2a.MoveCompleted {
			d.settle(ctx, row, agent, run, task)
		} else {
			d.end(ctx, run, revisions.FailureAgentFailed, messageNoTask)
		}
		return true, false
	}
	rec.TaskID, rec.ContextID, rec.SentAt = task.ID, task.ContextID, time.Time{}
	if stored, err := d.keepRecord(cleanup(ctx), run, rec); err != nil || !stored {
		if err != nil {
			d.logger.WarnContext(ctx, "keep the A2A task of a run", logattrs.Failure("a2a_task_store_failed", err, slog.String("agent_request_id", run.ID.String()))...)
		}
		d.cancelTask(ctx, run, agent, task.ID)
		return true, false
	}
	return true, d.settle(ctx, row, agent, run, task)
}

func (d *Dispatcher) follow(ctx context.Context, row dbsqlc.Agent, agent a2a.Agent, run revisions.Run) {
	rec, err := d.taskOf(ctx, run)
	if err != nil {
		d.logger.WarnContext(ctx, "follow an A2A run", logattrs.Failure("a2a_task_read_failed", err, slog.String("agent_request_id", run.ID.String()))...)
		return
	}
	switch {
	case rec.Epoch != run.ClaimEpoch:
		return
	case rec.unanswered():
		if d.now().Sub(rec.SentAt) > d.sendFor+cleanupFor {
			d.end(ctx, run, revisions.FailureAgentFailed, messageNoAnswer)
		}
		return
	case rec.TaskID == "":
		d.release(ctx, row, run)
		return
	}
	if !d.known.For(ctx).due(row.ID, run, d.now(), d.pollEvery(run, rec)) {
		d.renew(ctx, row, agent, run, rec.TaskID)
		return
	}
	task, err := agent.Get(ctx, rec.TaskID)
	switch {
	case timedOut(ctx, err):
		d.reachable(ctx, row, false)
		return
	case cut(err):
		return
	case transportFailed(err):
		d.reachable(ctx, row, false)
		return
	case errors.Is(err, a2a.ErrUnauthenticated):
		d.end(ctx, run, revisions.FailureA2AAuthRequired, messageAuthRefused)
		return
	case errors.Is(err, a2a.ErrTaskNotFound):
		d.reachable(ctx, row, true)
		d.end(ctx, run, revisions.FailureAgentFailed, messageUnknownTask)
		return
	case err != nil:
		d.reachable(ctx, row, true)
		return
	}
	d.reachable(ctx, row, true)
	if task.ID == "" {
		task.ID = rec.TaskID
	}
	d.settle(ctx, row, agent, run, task)
}

func (d *Dispatcher) settle(ctx context.Context, row dbsqlc.Agent, agent a2a.Agent, run revisions.Run, task a2a.Task) (going bool) {
	switch a2a.Outcome(task.State) {
	case a2a.MoveCompleted:
		d.finish(ctx, row, run, tools.RunFinish{Outcome: string(revisions.StateSucceeded)})
	case a2a.MoveFailed:
		d.finish(ctx, row, run, tools.RunFinish{Outcome: string(revisions.StateFailed), Message: failedMessage(task)})
	case a2a.MoveCanceled:
		d.finish(ctx, row, run, tools.RunFinish{Outcome: string(revisions.StateFailed), Message: messageAgentCanceled})
	case a2a.MoveFailedAuth:
		d.cancelTask(ctx, run, agent, task.ID)
		d.end(ctx, run, revisions.FailureA2AAuthRequired, messageAuthRequired)
	case a2a.MoveInputRequired:
		return d.park(ctx, agent, run, task)
	default:
		return d.renew(ctx, row, agent, run, task.ID)
	}
	return false
}

func (d *Dispatcher) park(ctx context.Context, agent a2a.Agent, run revisions.Run, task a2a.Task) (going bool) {
	parked, err := d.runs.AwaitInput(ctx, run, cmp.Or(strings.TrimSpace(task.Message), messageAskedNothing))
	switch {
	case errors.Is(err, revisions.ErrNoThreadToAsk):
		d.streams.stopUpTo(run)
		d.cancelTask(ctx, run, agent, task.ID)
		d.end(ctx, run, revisions.FailureAgentFailed, messageInputRequired)
		return false
	case err != nil:
		d.logger.WarnContext(ctx, "park an A2A run that asked for input", logattrs.Failure("a2a_park_failed", err, slog.String("agent_request_id", run.ID.String()))...)
		return ctx.Err() == nil
	}
	d.streams.stopUpTo(run)
	if parked {
		d.claims.DropTokens(cleanup(ctx), run)
	}
	return false
}

func (d *Dispatcher) answerOf(ctx context.Context, run revisions.Run, earlier record) (revisions.StoredAnswer, bool, error) {
	if earlier.TaskID == "" {
		return revisions.StoredAnswer{}, false, nil
	}
	stored, found, err := d.runs.AnswerOf(ctx, run)
	if err != nil || !found || stored.MessageID == earlier.Answered {
		return revisions.StoredAnswer{}, false, err
	}
	return stored, true, nil
}

func failedMessage(task a2a.Task) string {
	switch {
	case task.Message != "":
		return task.Message
	case task.State == a2a.StateRejected:
		return messageAgentRejected
	}
	return messageAgentFailed
}

func (d *Dispatcher) renew(ctx context.Context, row dbsqlc.Agent, agent a2a.Agent, run revisions.Run, taskID string) (held bool) {
	answer, err := d.claims.Report(ctx, claimerOf(row), claims.ReportInput{RunID: run.ID.String(), Attempt: int(run.Attempts), ClaimEpoch: int(run.ClaimEpoch)})
	switch {
	case errors.Is(err, claims.ErrNotYourRun):
		d.streams.stopUpTo(run)
		return false
	case cut(err):
		return ctx.Err() == nil
	case err != nil:
		d.logger.WarnContext(ctx, "renew the lease of an A2A run", logattrs.Failure("a2a_renew_failed", err, slog.String("agent_request_id", run.ID.String()))...)
		return true
	case !answer.Stop:
		return true
	}
	d.streams.stopUpTo(run)
	d.cancelTask(ctx, run, agent, taskID)
	if answer.State == string(revisions.StateCanceling) {
		d.end(ctx, run, revisions.FailureCanceled, messageCanceled)
	}
	return false
}

func (d *Dispatcher) finish(ctx context.Context, row dbsqlc.Agent, run revisions.Run, in tools.RunFinish) {
	d.streams.stopUpTo(run)
	ctx = cleanup(ctx)
	runCtx, req, err := d.claims.ClaimedRun(ctx, claimerOf(row), run.ID.String(), int(run.Attempts), int(run.ClaimEpoch))
	if err == nil {
		_, err = d.finisher.Finish(runCtx, req, in)
	}
	if err != nil && !errors.Is(err, claims.ErrNotYourRun) {
		d.logger.WarnContext(ctx, "finish an A2A run", logattrs.Failure("a2a_finish_failed", err, slog.String("agent_request_id", run.ID.String()))...)
	}
}

func (d *Dispatcher) end(ctx context.Context, run revisions.Run, failure revisions.FailureCode, message string) {
	d.streams.stopUpTo(run)
	ctx = cleanup(ctx)
	_, err := d.runs.End(ctx, run, revisions.Ending{Failure: failure, Message: message})
	switch {
	case errors.Is(err, revisions.ErrLeaseLost):
		return
	case err != nil:
		d.logger.WarnContext(ctx, "end an A2A run", logattrs.Failure("a2a_end_failed", err, slog.String("agent_request_id", run.ID.String()))...)
		return
	}
	d.claims.DropTokens(ctx, run)
}

func (d *Dispatcher) unsent(ctx context.Context, row dbsqlc.Agent, run revisions.Run, rec record) {
	if _, err := d.keepRecord(cleanup(ctx), run, record{TaskID: rec.TaskID, ContextID: rec.ContextID, Answered: rec.Answered}); err != nil {
		d.logger.WarnContext(ctx, "mark an A2A run as not sent", logattrs.Failure("a2a_task_store_failed", err, slog.String("agent_request_id", run.ID.String()))...)
	}
	d.release(ctx, row, run)
}

func (d *Dispatcher) release(ctx context.Context, row dbsqlc.Agent, run revisions.Run) {
	d.streams.stopUpTo(run)
	ctx = cleanup(ctx)
	if _, err := d.claims.Release(ctx, claimerOf(row), run.ID.String(), int(run.Attempts), int(run.ClaimEpoch)); err != nil && !errors.Is(err, claims.ErrNotYourRun) {
		d.logger.WarnContext(ctx, "hand an A2A run back", logattrs.Failure("a2a_release_failed", err, slog.String("agent_request_id", run.ID.String()))...)
	}
}

func (d *Dispatcher) cancelTask(ctx context.Context, run revisions.Run, agent a2a.Agent, taskID string) {
	if taskID == "" {
		return
	}
	if _, err := agent.Cancel(cleanup(ctx), taskID); err != nil && !errors.Is(err, a2a.ErrNotCancelable) && !errors.Is(err, a2a.ErrTaskNotFound) {
		d.logger.DebugContext(ctx, "cancel an A2A task", logattrs.Failure("a2a_cancel_failed", err, slog.String("agent_request_id", run.ID.String()))...)
	}
}
