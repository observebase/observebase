package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const lockNotAvailable = "55P03"

var (
	ErrNoThreadToAsk = errors.New("the run has no thread to ask in")
	ErrNothingAsked  = errors.New("no run in this thread waits for an answer")
	ErrAskedBusy     = errors.New("the run waiting in this thread is being changed")
)

type HeldTasks interface {
	CancelHeldTask(ctx context.Context, run Run)
}

func (s *Service) HeldTasksWith(p HeldTasks) {
	s.heldTasks = p
}

type Answer struct {
	MessageID pgtype.UUID
	Text      string
}

func (s *Service) AwaitInput(ctx context.Context, claimed Run, question string) (bool, error) {
	if s.conversations == nil || !claimed.ThreadID.Valid || !claimed.ConversationID.Valid {
		return false, ErrNoThreadToAsk
	}
	parkCtx, cancel := finishContext(ctx)
	defer cancel()
	parked := false
	err := s.db.InTx(parkCtx, func(q *dbsqlc.Queries) error {
		place, err := askedPlace(parkCtx, q, claimed)
		if err != nil {
			return err
		}
		if _, err := subject.Lock(parkCtx, q, place, subject.Shared); err != nil {
			return fmt.Errorf("lock the conversation of the question: %w", err)
		}
		page, err := q.RunThreadIsPageDiscussion(parkCtx, dbsqlc.RunThreadIsPageDiscussionParams{ConversationID: claimed.ConversationID, ThreadID: claimed.ThreadID})
		if err != nil {
			return fmt.Errorf("read whether the run asks in a page discussion: %w", err)
		}
		if page {
			return ErrNoThreadToAsk
		}
		id, err := q.ParkRun(parkCtx, dbsqlc.ParkRunParams{ID: claimed.ID, ClaimEpoch: claimed.ClaimEpoch, FromStates: RunMachine.From(ActionAwaitInput)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("park agent request: %w", err)
		}
		row, err := LoadRun(parkCtx, q, id)
		if err != nil {
			return fmt.Errorf("get parked agent request: %w", err)
		}
		if err := recordRun(parkCtx, q, row, ActionAwaitInput); err != nil {
			return err
		}
		parked = true
		_, err = s.conversations.AgentAsked(parkCtx, q, row, question)
		return err
	})
	if err != nil {
		return false, err
	}
	return parked, nil
}

func askedPlace(ctx context.Context, q *dbsqlc.Queries, claimed Run) (subject.Place, error) {
	owner, err := q.GetConversationSubject(ctx, claimed.ConversationID)
	if err != nil {
		return subject.Place{}, fmt.Errorf("read what the conversation of the question is about: %w", err)
	}
	place := subject.Place{Conversation: claimed.ConversationID}
	switch {
	case owner.DashboardID.Valid:
		place.Kind, place.ID = subject.Dashboard, owner.DashboardID
	case owner.ObservationID.Valid:
		place.Kind, place.ID = subject.Observation, owner.ObservationID
	}
	return place, nil
}

func (s *Service) LockAsked(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, agent, chat, thread pgtype.UUID) (Run, error) {
	id, err := q.LockParkedRunInThread(ctx, dbsqlc.LockParkedRunInThreadParams{AgentID: agent, ConversationID: chat, ThreadID: thread})
	return s.askedRun(ctx, q, by, agent, id, err)
}

func (s *Service) LockAskedNow(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, agent, chat, thread pgtype.UUID) (Run, error) {
	id, err := q.LockParkedRunInThreadNow(ctx, dbsqlc.LockParkedRunInThreadNowParams{AgentID: agent, ConversationID: chat, ThreadID: thread})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == lockNotAvailable {
		return Run{}, ErrAskedBusy
	}
	return s.askedRun(ctx, q, by, agent, id, err)
}

func (s *Service) askedRun(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, agent, id pgtype.UUID, lockErr error) (Run, error) {
	if errors.Is(lockErr, pgx.ErrNoRows) {
		return Run{}, ErrNothingAsked
	}
	if lockErr != nil {
		return Run{}, fmt.Errorf("lock the run waiting in the thread: %w", lockErr)
	}
	if err := s.mayRunA2A(ctx, by, agent); err != nil {
		return Run{}, err
	}
	return LoadRun(ctx, q, id)
}

func (s *Service) AnswerAsked(ctx context.Context, q *dbsqlc.Queries, run Run, answer Answer) (Run, error) {
	id, err := q.ResumeRun(ctx, dbsqlc.ResumeRunParams{ID: run.ID, FromStates: RunMachine.From(ActionAnswer), MessageID: answer.MessageID, Reply: answer.Text})
	if errors.Is(err, pgx.ErrNoRows) {
		return Run{}, ErrNothingAsked
	}
	if err != nil {
		return Run{}, fmt.Errorf("answer agent request: %w", err)
	}
	row, err := LoadRun(ctx, q, id)
	if err != nil {
		return Run{}, fmt.Errorf("get answered agent request: %w", err)
	}
	return row, recordRun(ctx, q, row, ActionAnswer)
}

type StoredAnswer struct {
	MessageID string `json:"message_id"`
	Text      string `json:"text"`
}

func (s *Service) AnswerOf(ctx context.Context, run Run) (StoredAnswer, bool, error) {
	raw, err := s.db.Queries().GetRunReply(ctx, dbsqlc.GetRunReplyParams{ID: run.ID, ClaimEpoch: run.ClaimEpoch})
	if err != nil {
		return StoredAnswer{}, false, fmt.Errorf("read the answer stored on run %s: %w", run.ID, err)
	}
	if string(raw) == "null" {
		return StoredAnswer{}, false, nil
	}
	var answer StoredAnswer
	if err := json.Unmarshal(raw, &answer); err != nil {
		return StoredAnswer{}, false, fmt.Errorf("decode the answer stored on run %s: %w", run.ID, err)
	}
	return answer, true, nil
}

func endedHeldByNoWorker(prior string, ended Run) bool {
	if AssigneeKind(ended.AssignedKind) != AssignA2A {
		return false
	}
	return State(prior) == StateQueued || State(prior) == StateInputRequired
}
