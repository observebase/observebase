package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/notifications"
	"github.com/observebase/observebase/internal/placement"
)

const (
	AskPersonTool = "ask_person"

	NobodyAnsweredMessage = "nobody answered the agent's question in 7 days"

	stepAsked = "Asked a question and waits for the answer"
)

var (
	ErrMayNotAsk       = errors.New("this run may not ask a person")
	ErrAskSettled      = errors.New("this run can no longer ask: it was told to stop or to finish, or it already saved its result")
	ErrAskLeaksAnswer  = errors.New("this run read data only Admins can query, so it may not ask where others read")
	ErrNotAskedOfYou   = errors.New("only the person who started this run can answer its question")
	ErrQuestionSettled = errors.New("this run waits for no answer")
)

type AskedBeforeError struct {
	Question string
	Answer   string
}

func (e *AskedBeforeError) Error() string { return "this run already asked that question" }

var originsWithAPerson = []string{runOriginUser, runOriginMention, runOriginA2A}

func (r Run) mayAsk(agent *AgentScope) bool {
	return AssigneeKind(r.AssignedKind) == AssignBuiltin && auth.PrincipalKind(r.RequestedByKind) == auth.KindUser && r.ConversationID.Valid &&
		slices.Contains(originsWithAPerson, r.RunOrigin) && (agent == nil || agent.Asked) &&
		Intent(r.Intent) != IntentSuggest && r.RunKind != KindSearch
}

func (s *Service) AskPerson(ctx context.Context, id pgtype.UUID, claimEpoch int, questions []Question, conversation []byte) error {
	questions, err := CleanQuestions(questions)
	if err != nil {
		return err
	}
	row, err := LoadRun(ctx, s.db.Queries(), id)
	if err != nil {
		return fmt.Errorf("read the run that asks: %w", err)
	}
	if !RequestOf(row).MayAsk || s.conversations == nil {
		return ErrMayNotAsk
	}
	encoded, err := json.Marshal(questions)
	if err != nil {
		return fmt.Errorf("encode the questions of a run: %w", err)
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		place, err := askedPlace(ctx, q, row)
		if err != nil {
			return err
		}
		locked, err := subject.Lock(ctx, q, place, subject.Shared)
		if err != nil {
			return fmt.Errorf("lock the conversation of the question: %w", err)
		}
		if err := mayAskHere(ctx, q, row, locked.Folder); err != nil {
			return err
		}
		if err := refuseAskedBefore(ctx, q, id, questions); err != nil {
			return err
		}
		parked, err := parkToAsk(ctx, q, row, httpapi.Int32(claimEpoch))
		if err != nil {
			return err
		}
		message, err := s.conversations.AgentAsked(ctx, q, parked, questionsText(questions))
		if err != nil {
			return err
		}
		asked, err := q.AddRunQuestion(ctx, dbsqlc.AddRunQuestionParams{RunID: id, MessageID: message, Questions: encoded, Conversation: conversation, WaitDays: QuestionWaitDays})
		if err != nil {
			return fmt.Errorf("store the questions of a run: %w", err)
		}
		if err := recordRun(ctx, q, parked, ActionAwaitInput); err != nil {
			return err
		}
		return notifications.EnqueueQuestion(ctx, q, asked)
	})
}

func parkToAsk(ctx context.Context, q *dbsqlc.Queries, row Run, epoch int32) (Run, error) {
	if err := appendStep(ctx, q, row.ID, epoch, Step{At: time.Now().UTC(), Attempt: int(row.Attempts), Phase: "discover", Tool: AskPersonTool, Status: "ok", Message: stepAsked}); err != nil {
		return Run{}, err
	}
	if _, err := q.ParkRun(ctx, dbsqlc.ParkRunParams{ID: row.ID, ClaimEpoch: epoch, FromStates: RunMachine.From(ActionAwaitInput)}); errors.Is(err, pgx.ErrNoRows) {
		return Run{}, ErrAskSettled
	} else if err != nil {
		return Run{}, fmt.Errorf("park a run that asks: %w", err)
	}
	parked, err := LoadRun(ctx, q, row.ID)
	if err != nil {
		return Run{}, fmt.Errorf("read a run that asks: %w", err)
	}
	if parked.ConcludeRequestedAt.Valid || parked.SavedVersion() {
		return Run{}, ErrAskSettled
	}
	if err := q.DeleteRunTokens(ctx, row.ID); err != nil {
		return Run{}, fmt.Errorf("delete the tokens of a run that asks: %w", err)
	}
	return parked, nil
}

func mayAskHere(ctx context.Context, q *dbsqlc.Queries, row Run, folder pgtype.UUID) error {
	if row.ChatID.Valid {
		return nil
	}
	err := placement.Answer(ctx, q, row.ID, folder)
	if errors.Is(err, folders.ErrRestrictedAnswer) {
		return ErrAskLeaksAnswer
	}
	return err
}

func refuseAskedBefore(ctx context.Context, q *dbsqlc.Queries, run pgtype.UUID, questions []Question) error {
	earlier, err := listAsked(ctx, q, []pgtype.UUID{run}, nil)
	if err != nil {
		return err
	}
	for _, asked := range earlier {
		for _, question := range questions {
			if answer, found := asked.answerTo(question.Question); found {
				return &AskedBeforeError{Question: question.Question, Answer: answer}
			}
		}
	}
	return nil
}

func listAsked(ctx context.Context, q *dbsqlc.Queries, runs, messages []pgtype.UUID) ([]Asked, error) {
	if len(runs) == 0 && len(messages) == 0 {
		return nil, nil
	}
	rows, err := q.ListRunQuestions(ctx, dbsqlc.ListRunQuestionsParams{RunIds: runs, MessageIds: messages})
	if err != nil {
		return nil, fmt.Errorf("list the questions of runs: %w", err)
	}
	out := make([]Asked, len(rows))
	for i, row := range rows {
		if out[i], err = askedOf(row); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func AskedByRun(ctx context.Context, q *dbsqlc.Queries, run pgtype.UUID) ([]Asked, error) {
	return listAsked(ctx, q, []pgtype.UUID{run}, nil)
}

func AskedInMessages(ctx context.Context, q *dbsqlc.Queries, messages []pgtype.UUID) (map[pgtype.UUID]Asked, error) {
	rows, err := listAsked(ctx, q, nil, messages)
	if err != nil {
		return nil, err
	}
	out := make(map[pgtype.UUID]Asked, len(rows))
	for _, asked := range rows {
		out[asked.MessageID] = asked
	}
	return out, nil
}

func (s *Service) AnswerQuestions(ctx context.Context, id pgtype.UUID, by auth.Principal, answers []QuestionAnswer) (Run, error) {
	return s.answerOpen(ctx, id, by, func(questions []Question) (dbsqlc.AnswerRunQuestionParams, string, error) {
		cleaned, err := cleanAnswers(questions, answers)
		if err != nil {
			return dbsqlc.AnswerRunQuestionParams{}, "", err
		}
		encoded, err := json.Marshal(cleaned)
		if err != nil {
			return dbsqlc.AnswerRunQuestionParams{}, "", fmt.Errorf("encode the answers of a run: %w", err)
		}
		return dbsqlc.AnswerRunQuestionParams{Answers: encoded}, answersText(questions, cleaned), nil
	})
}

func (s *Service) AnswerInWords(ctx context.Context, id pgtype.UUID, by auth.Principal, text string) (Run, error) {
	reply, err := CheckPrompt("prompt", text)
	if err != nil {
		return Run{}, &InvalidQuestionError{Message: err.Error()}
	}
	return s.answerOpen(ctx, id, by, func([]Question) (dbsqlc.AnswerRunQuestionParams, string, error) {
		return dbsqlc.AnswerRunQuestionParams{Reply: pgtype.Text{String: reply, Valid: true}}, answersText(nil, []QuestionAnswer{{Text: reply}}), nil
	})
}

func (s *Service) answerOpen(ctx context.Context, id pgtype.UUID, by auth.Principal, answer func([]Question) (dbsqlc.AnswerRunQuestionParams, string, error)) (Run, error) {
	row, err := s.GetByID(ctx, id)
	if err != nil {
		return Run{}, err
	}
	if !isRequester(row, by) {
		if _, _, err := s.pageOf(ctx, by, id).resolve(id); err != nil {
			return Run{}, err
		}
		return Run{}, ErrNotAskedOfYou
	}
	if err := s.refuseWhileUnavailable(ctx, id); err != nil {
		return Run{}, err
	}
	var resumed Run
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		open, err := lockOpenQuestion(ctx, q, id)
		if err != nil {
			return err
		}
		var questions []Question
		if err := json.Unmarshal(open.Questions, &questions); err != nil {
			return errors.New("decode the questions of a run")
		}
		params, shown, err := answer(questions)
		if err != nil {
			return err
		}
		params.ID, params.AnsweredByID, params.AnsweredByName = open.ID, row.RequestedByID, by.Name
		answeredAt, err := q.AnswerRunQuestion(ctx, params)
		if err != nil {
			return fmt.Errorf("answer the questions of a run: %w", err)
		}
		if err := s.showAnswer(ctx, q, open.MessageID, saidBy(by.Name, answeredAt.Time, shown)); err != nil {
			return err
		}
		if err := recordRunChange(ctx, q, id, "run.answer"); err != nil {
			return err
		}
		resumed, err = resumeAsked(ctx, q, id)
		return err
	})
	return resumed, err
}

func (s *Service) OpenQuestionText(ctx context.Context, id pgtype.UUID) (string, error) {
	asked, err := AskedByRun(ctx, s.db.Queries(), id)
	if err != nil {
		return "", err
	}
	for _, a := range asked {
		if a.State == QuestionOpen {
			return questionsText(a.Questions), nil
		}
	}
	return "", nil
}

func (s *Service) showAnswer(ctx context.Context, q *dbsqlc.Queries, message pgtype.UUID, text string) error {
	if !message.Valid || s.conversations == nil {
		return nil
	}
	return s.conversations.QuestionAnswered(ctx, q, message, text)
}

func lockOpenQuestion(ctx context.Context, q *dbsqlc.Queries, run pgtype.UUID) (dbsqlc.LockOpenRunQuestionRow, error) {
	if _, err := q.LockAskingRun(ctx, run); errors.Is(err, pgx.ErrNoRows) {
		return dbsqlc.LockOpenRunQuestionRow{}, ErrQuestionSettled
	} else if err != nil {
		return dbsqlc.LockOpenRunQuestionRow{}, fmt.Errorf("lock a run that asks: %w", err)
	}
	open, err := q.LockOpenRunQuestion(ctx, run)
	if errors.Is(err, pgx.ErrNoRows) {
		return dbsqlc.LockOpenRunQuestionRow{}, ErrQuestionSettled
	}
	if err != nil {
		return dbsqlc.LockOpenRunQuestionRow{}, fmt.Errorf("lock the questions of a run: %w", err)
	}
	return open, nil
}

func (s *Service) refuseWhileUnavailable(ctx context.Context, id pgtype.UUID) error {
	if s.BuiltIn(ctx) {
		return nil
	}
	if !s.turnedOff(ctx) {
		return ErrUnavailable
	}
	err := s.db.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		if _, err := lockOpenQuestion(ctx, q, id); err != nil {
			return err
		}
		return s.endWhileOff(ctx, q, savepoint, id)
	})
	if err != nil {
		return err
	}
	return ErrUnavailable
}

func (s *Service) EndAskingWhileOff(ctx context.Context, by auth.Principal, chat, thread pgtype.UUID) error {
	if !s.turnedOff(ctx) {
		return ErrUnavailable
	}
	err := s.db.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		run, err := s.LockAskingIn(ctx, q, by, chat, thread)
		if err != nil {
			return err
		}
		return s.endWhileOff(ctx, q, savepoint, run.ID)
	})
	if errors.Is(err, ErrNothingAsked) {
		return nil
	}
	return err
}

func resumeAsked(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (Run, error) {
	resumed, err := q.ResumeAskedRun(ctx, dbsqlc.ResumeAskedRunParams{ID: id, FromStates: RunMachine.From(ActionAnswer)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Run{}, ErrQuestionSettled
	}
	row, err := LoadRunOf(ctx, q, resumed, err)
	if err != nil {
		return Run{}, fmt.Errorf("continue a run that asked: %w", err)
	}
	if err := recordRun(ctx, q, row, ActionAnswer); err != nil {
		return Run{}, err
	}
	return row, notifyWorkers(ctx, q, id.String())
}

func (s *Service) AskingIn(ctx context.Context, by auth.Principal, chat, thread pgtype.UUID) (dbsqlc.RunAskingInPlaceRow, bool, error) {
	person, ok := personID(by)
	if !ok {
		return dbsqlc.RunAskingInPlaceRow{}, false, nil
	}
	agent, err := s.db.Queries().RunAskingInPlace(ctx, dbsqlc.RunAskingInPlaceParams{RequestedByID: person, ConversationID: chat, ThreadID: thread})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbsqlc.RunAskingInPlaceRow{}, false, nil
	}
	if err != nil {
		return dbsqlc.RunAskingInPlaceRow{}, false, fmt.Errorf("read which run asks in a conversation: %w", err)
	}
	return agent, true, nil
}

func (s *Service) LockAskingIn(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, chat, thread pgtype.UUID) (Run, error) {
	person, ok := personID(by)
	if !ok {
		return Run{}, ErrNothingAsked
	}
	id, err := q.LockRunAskingInPlace(ctx, dbsqlc.LockRunAskingInPlaceParams{RequestedByID: person, ConversationID: chat, ThreadID: thread})
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Run{}, ErrNothingAsked
	case errors.As(err, &pgErr) && pgErr.Code == lockNotAvailable:
		return Run{}, ErrAskedBusy
	case err != nil:
		return Run{}, fmt.Errorf("lock the run that asks in a conversation: %w", err)
	}
	return LoadRun(ctx, q, id)
}

func (s *Service) AnswerWithMessage(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, run Run, text string) (Run, error) {
	open, err := lockOpenQuestion(ctx, q, run.ID)
	if errors.Is(err, ErrQuestionSettled) {
		return Run{}, ErrNothingAsked
	}
	if err != nil {
		return Run{}, err
	}
	reply := pgtype.Text{String: text, Valid: true}
	if _, err := q.AnswerRunQuestion(ctx, dbsqlc.AnswerRunQuestionParams{ID: open.ID, Reply: reply, AnsweredByID: run.RequestedByID, AnsweredByName: by.Name}); err != nil {
		return Run{}, fmt.Errorf("answer the questions of a run: %w", err)
	}
	return resumeAsked(ctx, q, run.ID)
}

func personID(by auth.Principal) (pgtype.UUID, bool) {
	id, err := db.ParseUUID(by.ID)
	return id, err == nil && by.Kind == auth.KindUser
}

func waitsOutside(state, assignee string) bool {
	return State(state) == StateInputRequired && AssigneeKind(assignee) != AssignBuiltin
}

func withdrawToConclude(ctx context.Context, q *dbsqlc.Queries, row Run) (Run, error) {
	if State(row.State) != StateInputRequired {
		return row, nil
	}
	if err := q.WithdrawRunQuestion(ctx, row.ID); err != nil {
		return Run{}, fmt.Errorf("withdraw the question of a run: %w", err)
	}
	return resumeAsked(ctx, q, row.ID)
}

func endUnanswered(ctx context.Context, q *dbsqlc.Queries) ([]Run, error) {
	ids, err := q.LockRunsNobodyAnswered(ctx, RunMachine.From(ActionExpire))
	if err != nil {
		return nil, fmt.Errorf("lock the runs nobody answered: %w", err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if err := q.ExpireRunQuestions(ctx, ids); err != nil {
		return nil, fmt.Errorf("expire the questions nobody answered: %w", err)
	}
	ended, err := endRuns(ctx, q, ids, StateFailed, NobodyAnsweredMessage, FailureQuestionUnanswered, nil)
	if err != nil {
		return nil, fmt.Errorf("end the runs nobody answered: %w", err)
	}
	return ended, nil
}
