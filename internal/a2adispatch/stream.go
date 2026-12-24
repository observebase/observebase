package a2adispatch

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/workspace"
)

type stream struct {
	epoch int32
	agent pgtype.UUID
	in    uuid.UUID
	since time.Time
	ctx   context.Context
	stop  context.CancelFunc
}

type streams struct {
	mu     sync.Mutex
	runs   map[pgtype.UUID]*stream
	closed bool
	wg     sync.WaitGroup
}

func newStreams() *streams {
	return &streams{runs: map[pgtype.UUID]*stream{}}
}

func (s *streams) start(ctx context.Context, agent pgtype.UUID, run revisions.Run) (context.Context, context.CancelFunc, bool) {
	sctx, stop := context.WithCancel(context.WithoutCancel(ctx))
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		stop()
		return sctx, stop, false
	}
	if old := s.runs[run.ID]; old != nil {
		old.stop()
	}
	me := &stream{epoch: run.ClaimEpoch, agent: agent, in: workspaceOf(ctx), since: time.Now(), ctx: sctx, stop: stop}
	s.runs[run.ID] = me
	context.AfterFunc(sctx, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.runs[run.ID] == me {
			delete(s.runs, run.ID)
		}
	})
	s.wg.Add(1)
	return sctx, stop, true
}

func workspaceOf(ctx context.Context) uuid.UUID {
	w, _ := workspace.From(ctx)
	return w.ID
}

func (s *streams) live(run revisions.Run) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.runs[run.ID]
	return st != nil && st.epoch == run.ClaimEpoch && st.ctx.Err() == nil
}

func (s *streams) stopUpTo(run revisions.Run) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.runs[run.ID]; st != nil && st.epoch <= run.ClaimEpoch {
		st.stop()
	}
}

func (s *streams) stopWhere(gone func(pgtype.UUID, *stream) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, st := range s.runs {
		if gone(id, st) {
			st.stop()
		}
	}
}

func (s *streams) stopAgent(agent pgtype.UUID) {
	s.stopWhere(func(_ pgtype.UUID, st *stream) bool { return st.agent == agent })
}

func (s *streams) keepWorkspaces(served []workspace.Workspace) {
	kept := make(map[uuid.UUID]bool, len(served))
	for _, w := range served {
		kept[w.ID] = true
	}
	s.stopWhere(func(_ pgtype.UUID, st *stream) bool { return !kept[st.in] })
}

func (s *streams) keepAgents(ctx context.Context, agents []dbsqlc.Agent, listedAt time.Time) {
	in := workspaceOf(ctx)
	listed := make(map[pgtype.UUID]bool, len(agents))
	for _, row := range agents {
		listed[row.ID] = true
	}
	s.stopWhere(func(_ pgtype.UUID, st *stream) bool {
		return st.in == in && !listed[st.agent] && st.since.Before(listedAt)
	})
}

func (s *streams) keepHeld(ctx context.Context, agent pgtype.UUID, held []revisions.Run, listedAt time.Time) {
	in := workspaceOf(ctx)
	holding := make(map[pgtype.UUID]int32, len(held))
	for _, run := range held {
		holding[run.ID] = run.ClaimEpoch
	}
	s.stopWhere(func(id pgtype.UUID, st *stream) bool {
		epoch, ok := holding[id]
		return st.in == in && st.agent == agent && st.since.Before(listedAt) && (!ok || epoch != st.epoch)
	})
}

func (s *streams) close() {
	s.mu.Lock()
	s.closed = true
	for _, st := range s.runs {
		st.stop()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

type firstAnswer struct {
	task a2a.Task
	err  error
}

func taskOfEvent(ev a2a.Event) a2a.Task {
	return a2a.Task{ID: ev.TaskID, ContextID: ev.ContextID, State: ev.State, At: ev.At, Message: ev.Message}
}

func (d *Dispatcher) streamHandOff(ctx context.Context, row dbsqlc.Agent, agent a2a.Agent, run revisions.Run, rec record, msg a2a.Message, answeredID string) bool {
	sctx, stop, started := d.streams.start(ctx, row.ID, run)
	if !started {
		d.unsent(ctx, row, run, rec)
		return false
	}
	first := make(chan firstAnswer, 1)
	keep := make(chan bool, 1)
	go func() {
		defer d.streams.wg.Done()
		defer stop()
		d.follower(sctx, stop, row, agent, run, msg, first, keep)
	}()
	timer := time.NewTimer(d.sendFor)
	var got firstAnswer
	select {
	case got = <-first:
	case <-timer.C:
		stop()
		got = <-first
		if errors.Is(got.err, context.Canceled) || got.err == nil && got.task.ID == "" && got.task.State == "" {
			got.err = context.DeadlineExceeded
		}
	case <-ctx.Done():
		stop()
		got = <-first
	}
	timer.Stop()
	if got.err == nil && answeredID != "" {
		rec.Answered = answeredID
	}
	taking, following := d.answered(ctx, row, agent, run, rec, got.task, got.err)
	keep <- following
	return taking
}

func (d *Dispatcher) follower(ctx context.Context, stop context.CancelFunc, row dbsqlc.Agent, agent a2a.Agent, run revisions.Run, msg a2a.Message, first chan<- firstAnswer, keep <-chan bool) {
	answered := false
	var taskID string
	var renewed time.Time
	for ev, err := range agent.Stream(ctx, msg) {
		if !answered {
			answered = true
			first <- firstAnswer{task: taskOfEvent(ev), err: err}
			if !<-keep {
				return
			}
			taskID, renewed = ev.TaskID, time.Now()
			go d.watch(ctx, stop, run)
			continue
		}
		if err != nil || !d.applyEvent(ctx, row, agent, run, taskID, ev, &renewed) {
			return
		}
	}
	if !answered {
		first <- firstAnswer{}
		<-keep
	}
}

func (d *Dispatcher) applyEvent(ctx context.Context, row dbsqlc.Agent, agent a2a.Agent, run revisions.Run, taskID string, ev a2a.Event, renewed *time.Time) bool {
	switch a2a.Outcome(ev.State) {
	case a2a.MoveNone:
		return true
	case a2a.MoveWorking:
		if time.Since(*renewed) < d.renewEvery {
			return true
		}
		*renewed = time.Now()
	}
	task := taskOfEvent(ev)
	task.ID = taskID
	return d.settle(ctx, row, agent, run, task)
}

func (d *Dispatcher) watch(ctx context.Context, stop context.CancelFunc, run revisions.Run) {
	leader := time.NewTicker(d.leaderFor / 2)
	defer leader.Stop()
	hold := time.NewTicker(d.holdEvery)
	defer hold.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-leader.C:
			if d.leaderGone() {
				stop()
				return
			}
		case <-hold.C:
			if !d.stillHeld(ctx, run) {
				stop()
				return
			}
		}
	}
}

func (d *Dispatcher) stillHeld(ctx context.Context, run revisions.Run) bool {
	now, err := d.runs.GetByID(ctx, run.ID)
	switch {
	case errors.Is(err, revisions.ErrRequestNotFound):
		return false
	case err != nil:
		return ctx.Err() == nil
	}
	return held(now) && now.ClaimEpoch == run.ClaimEpoch
}
