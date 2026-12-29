package revisions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/usertext"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	MaxStartedThreads   = 4
	MaxThreadTitleRunes = 80
	startedAuthorKind   = "agent"
)

var ErrCannotStartThreads = errors.New("only a running request in the main chat can start threads")

type ThreadRoomError struct {
	Free int
}

func (e *ThreadRoomError) Error() string {
	if e.Free == 0 {
		return fmt.Sprintf("no thread was started: at most %d threads you started may run at the same time, and no place is free now", MaxStartedThreads)
	}
	return fmt.Sprintf("no thread was started: you may start at most %d now", e.Free)
}

type ThreadRequest struct {
	Title   string
	Request string
}

func opensEmptyThread(asked []ThreadRequest) bool {
	return len(asked) == 1 && asked[0].Request == ""
}

type StartedThread struct {
	ThreadID pgtype.UUID
	RunID    pgtype.UUID
	Title    string
}

type startedThread struct {
	parent Run
	title  string
}

type startedRefs struct {
	Title     string `json:"title"`
	RunID     string `json:"run_id"`
	MessageID string `json:"message_id"`
}

func (t *startedThread) refs() startedRefs {
	return startedRefs{Title: t.title, RunID: t.parent.ID.String(), MessageID: t.parent.MessageID.String()}
}

func (t *startedThread) author() dbsqlc.InsertChatTurnMessageParams {
	return dbsqlc.InsertChatTurnMessageParams{AuthorKind: startedAuthorKind, AuthorID: t.parent.AgentID, AuthorName: agentNameOf(t.parent)}
}

func (t *startedThread) parentID() pgtype.UUID {
	if t == nil {
		return pgtype.UUID{}
	}
	return t.parent.ID
}

type ChatRun struct {
	InChat         bool
	KeptWithAdmins bool
}

func (s *Service) ChatRun(ctx context.Context, chat, run pgtype.UUID) (ChatRun, error) {
	kept, err := s.db.Queries().GetChatRunKept(ctx, dbsqlc.GetChatRunKeptParams{RunID: run, ChatID: chat})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ChatRun{}, nil
	case err != nil:
		return ChatRun{}, fmt.Errorf("read a run of the chat: %w", err)
	}
	return ChatRun{InChat: true, KeptWithAdmins: kept}, nil
}

func (r Request) MayStartThreads() bool {
	return r.ChatID != "" && !r.InThread && r.ParentID == "" && !r.ThreadAsk && !r.Search && r.Intent == IntentAsk && r.Assignee == AssignBuiltin
}

func checkThreadRequests(asked []ThreadRequest) ([]ThreadRequest, error) {
	if len(asked) == 0 || len(asked) > MaxStartedThreads {
		return nil, refused("start 1 to %d threads", MaxStartedThreads)
	}
	checked := make([]ThreadRequest, len(asked))
	for i, ask := range asked {
		title, err := usertext.Clean("title", strings.TrimSpace(ask.Title), usertext.Line(MaxThreadTitleRunes))
		if err != nil {
			return nil, &StartError{Message: err.Error(), Cause: err}
		}
		if title == "" {
			return nil, refused("title must not be empty")
		}
		if len(asked) == 1 && strings.TrimSpace(ask.Request) == "" {
			checked[i] = ThreadRequest{Title: title}
			continue
		}
		request, err := CheckPrompt("request", ask.Request)
		if err != nil {
			return nil, &StartError{Message: err.Error(), Cause: err}
		}
		checked[i] = ThreadRequest{Title: title, Request: request}
	}
	return checked, nil
}

func (s *Service) StartThreads(ctx context.Context, by auth.Principal, id pgtype.UUID, claimEpoch int32, asked []ThreadRequest) ([]StartedThread, error) {
	asked, err := checkThreadRequests(asked)
	if err != nil {
		return nil, err
	}
	parent, err := LoadRun(ctx, s.db.Queries(), id)
	if err != nil {
		return nil, fmt.Errorf("read the run that starts threads: %w", err)
	}
	if !RequestOf(parent).MayStartThreads() {
		return nil, ErrCannotStartThreads
	}
	if !s.BuiltIn(ctx) {
		return nil, ErrUnavailable
	}
	if err := s.checkRun(ctx, targetOf(parent), by); err != nil {
		return nil, err
	}
	if opensEmptyThread(asked) {
		return nil, s.openEmptyThread(ctx, parent, claimEpoch, asked[0].Title)
	}
	ctx, err = s.againScope(ctx, by, parent)
	if err != nil {
		return nil, err
	}
	ctx = withRerunOf(withKindOpen(WithBuildNew(ctx, false), true), pgtype.UUID{})
	var started []StartedThread
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		started, err = s.startThreadsIn(ctx, q, by, parent, claimEpoch, asked)
		return err
	})
	return started, err
}

func (s *Service) openEmptyThread(ctx context.Context, parent Run, claimEpoch int32, title string) error {
	named, err := s.db.Queries().NameThreadOfReply(ctx, dbsqlc.NameThreadOfReplyParams{ID: parent.ID, ClaimEpoch: claimEpoch, Title: title})
	if err != nil {
		return fmt.Errorf("name the thread below the reply of a run: %w", err)
	}
	if named == 0 {
		return ErrCannotStartThreads
	}
	return nil
}

func (s *Service) startThreadsIn(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, parent Run, claimEpoch int32, asked []ThreadRequest) ([]StartedThread, error) {
	_, err := q.LockRunToStartThreads(ctx, dbsqlc.LockRunToStartThreadsParams{ID: parent.ID, ClaimEpoch: claimEpoch})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCannotStartThreads
	}
	if err != nil {
		return nil, fmt.Errorf("lock the run that starts threads: %w", err)
	}
	slot, err := takeChat(ctx, s.conversations, q, by, chatChoice{mode: sameChat, id: parent.ChatID}, startedSubject(parent))
	if err != nil {
		return nil, err
	}
	if slot.created {
		return nil, ErrCannotStartThreads
	}
	before, err := q.ListStartedThreads(ctx, parent.ID)
	if err != nil {
		return nil, fmt.Errorf("list the threads the run started: %w", err)
	}
	started := make([]StartedThread, len(asked))
	var missing []int
	for i, ask := range asked {
		at := slices.IndexFunc(before, func(row dbsqlc.ListStartedThreadsRow) bool {
			return row.Title == ask.Title && row.Request == ask.Request
		})
		if at < 0 {
			missing = append(missing, i)
			continue
		}
		started[i] = StartedThread{ThreadID: before[at].ThreadID, RunID: before[at].RunID, Title: ask.Title}
	}
	if len(missing) == 0 {
		return started, nil
	}
	if err := roomForThreads(ctx, q, parent, len(before), len(missing)); err != nil {
		return nil, err
	}
	for _, i := range missing {
		row, err := s.startThread(ctx, q, by, parent, asked[i])
		if err != nil {
			return nil, err
		}
		started[i] = StartedThread{ThreadID: row.ThreadID, RunID: row.ID, Title: asked[i].Title}
	}
	return started, nil
}

func roomForThreads(ctx context.Context, q *dbsqlc.Queries, parent Run, before, wanted int) error {
	if err := q.LockRunQueue(ctx, workspace.LockKey(ctx, "agent_requests:observebase")); err != nil {
		return fmt.Errorf("lock observebase requests: %w", err)
	}
	active, err := q.CountActiveStartedRunsBy(ctx, parent.RequestedByID)
	if err != nil {
		return fmt.Errorf("count the active threads of the requester: %w", err)
	}
	if free := max(MaxStartedThreads-max(int(active), before), 0); wanted > free {
		return &ThreadRoomError{Free: free}
	}
	return nil
}

func startedSubject(parent Run) chatSubject {
	if parent.Input.SubjectObservationID.Valid {
		return chatSubject{observation: parent.Input.SubjectObservationID}
	}
	return chatSubject{dashboard: parent.DashboardID}
}

func (s *Service) startThread(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, parent Run, ask ThreadRequest) (Run, error) {
	started := &startedThread{parent: parent, title: ask.Title}
	chat := chatChoice{mode: sameChat, id: parent.ChatID}
	from, to := optionalTime(parent.Input.ContextFrom), optionalTime(parent.Input.ContextTo)
	if SourceOf(parent) == SourceObservebase {
		return s.enqueueObservebase(ctx, q, by, ask.Request, observebaseTurn{chat: chat, from: from, to: to, started: started})
	}
	return s.enqueueInvestigate(ctx, q, InvestigateParams{
		DashboardID: parent.DashboardID, PanelID: parent.Input.PanelID.String, Prompt: ask.Request, From: from, To: to, By: by,
		ObservationID: parent.Input.SubjectObservationID, Point: pointAgain(parent, by), Private: true, chat: chat, started: started,
	})
}

func (s *Service) cancelStartedThreads(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint, parent pgtype.UUID, by auth.Principal, requesterID pgtype.UUID) (int, error) {
	children, err := q.LockRunsStartedBy(ctx, dbsqlc.LockRunsStartedByParams{ParentID: parent, FromStates: RunMachine.From(ActionCancel)})
	if err != nil {
		return 0, fmt.Errorf("lock the threads of a stopped run: %w", err)
	}
	for _, child := range children {
		if _, _, err := s.cancelIn(ctx, q, savepoint, child, by, requesterID); err != nil {
			return 0, err
		}
	}
	return len(children), nil
}
