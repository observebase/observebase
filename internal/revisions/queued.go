package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/scheduler"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	QueuedTurnPollEvery    = 5 * time.Second
	QueuedTurnStartLease   = time.Minute
	MaxQueuedTurnAttempts  = 3
	queuedTurnBatch        = 20
	queuedTurnWaitForEnd   = 30 * time.Second
	queuedTurnKickBuffer   = 64
	actionChatQueueTurn    = audit.Action("chat.queue_turn")
	actionChatUnqueueTurn  = audit.Action("chat.unqueue_turn")
	CodeNoActiveTurn       = "no_active_turn"
	CodeQueuedTurnStarting = "queued_turn_starting"
)

var (
	ErrNoActiveTurn       = errors.New("this chat has no queued or running turn to wait for: send the question as a turn instead")
	ErrQueuedTurnStarting = errors.New("the queued turn is already starting, so it can no longer be changed or removed")
	ErrNoQueuedTurn       = errors.New("this chat has no queued turn")
)

type QueuedTurnState string

const (
	QueuedTurnWaiting  QueuedTurnState = "waiting"
	QueuedTurnStarting QueuedTurnState = "starting"
)

var QueuedTurnStates = lifecycle.Derived{Name: "queued turn", States: []lifecycle.DerivedState{
	{Name: string(QueuedTurnWaiting), When: "The chat's owner queued the question while a turn was queued or running; they can still replace or remove it."},
	{Name: string(QueuedTurnStarting), When: "Every turn of the chat ended, so the server is starting the question as the chat's next turn; it can no longer be changed, and it leaves the chat as a new turn, or as a failed turn when the checks of a new turn refuse it."},
}}

type QueuedTurn struct {
	ThreadID  pgtype.UUID
	Prompt    string
	Kind      string
	State     QueuedTurnState
	Context   []ContextRef
	CreatedAt time.Time
	UpdatedAt time.Time
}

type QueueTurnInput struct {
	Prompt   *string `json:"prompt"`
	ThreadID *string `json:"thread_id"`
	Kind     *string `json:"kind"`
	Model    *string `json:"model"`
	Effort   *string `json:"effort"`

	Context []ContextRef `json:"context"`
}

type queuedTurnRow = dbsqlc.ReadChatQueuedTurnsRow

func readQueuedTurns(ctx context.Context, q *dbsqlc.Queries, which dbsqlc.ReadChatQueuedTurnsParams) ([]queuedTurnRow, error) {
	rows, err := q.ReadChatQueuedTurns(ctx, which)
	if err != nil {
		return nil, fmt.Errorf("read queued chat turns: %w", err)
	}
	return rows, nil
}

func readQueuedTurn(ctx context.Context, q *dbsqlc.Queries, which dbsqlc.ReadChatQueuedTurnsParams) (queuedTurnRow, error) {
	rows, err := readQueuedTurns(ctx, q, which)
	if err != nil {
		return queuedTurnRow{}, err
	}
	if len(rows) == 0 {
		return queuedTurnRow{}, pgx.ErrNoRows
	}
	return rows[0], nil
}

func queuedTurnOfChat(chat pgtype.UUID) dbsqlc.ReadChatQueuedTurnsParams {
	return dbsqlc.ReadChatQueuedTurnsParams{ChatIds: []pgtype.UUID{chat}}
}

func queuedTurnOfScope(chat, thread pgtype.UUID) dbsqlc.ReadChatQueuedTurnsParams {
	if thread.Valid {
		return dbsqlc.ReadChatQueuedTurnsParams{ThreadIds: []pgtype.UUID{thread}}
	}
	return queuedTurnOfChat(chat)
}

func queuedTurnOfMessages(ids []pgtype.UUID) dbsqlc.ReadChatQueuedTurnsParams {
	return dbsqlc.ReadChatQueuedTurnsParams{MessageIds: ids}
}

func QueuedTurnOf(row dbsqlc.ReadChatQueuedTurnsRow) *QueuedTurn {
	return &QueuedTurn{
		ThreadID:  row.ThreadID,
		Prompt:    row.Prompt,
		Kind:      row.Kind,
		State:     queuedTurnStateOf(row),
		Context:   decodeContext(row.Context),
		CreatedAt: row.CreatedAt.Time.UTC(),
		UpdatedAt: row.UpdatedAt.Time.UTC(),
	}
}

func queuedTurnStateOf(row queuedTurnRow) QueuedTurnState {
	if row.DueAt.Valid || row.StartingUntil.Valid {
		return QueuedTurnStarting
	}
	return QueuedTurnWaiting
}

func checkQueueTurn(in QueueTurnInput, chat dbsqlc.GetOwnChatForQueueRow) (string, string, error) {
	if in.Prompt == nil {
		return "", "", refused("prompt is required")
	}
	prompt, err := CheckPrompt("prompt", *in.Prompt)
	if err != nil {
		return "", "", &StartError{Message: err.Error(), Cause: err}
	}
	kind := KindAsk
	if in.Kind != nil {
		kind = *in.Kind
	}
	switch {
	case !slices.Contains([]string{KindAuto, KindAsk, KindInvestigate, KindRevise}, kind):
		return "", "", refused("kind must be auto, ask, revise or investigate")
	case kind == KindRevise && !chat.DashboardID.Valid:
		return "", "", refused("kind revise needs a chat about a dashboard")
	}
	return prompt, kind, nil
}

func (s *Service) withChatSubject(ctx context.Context, id pgtype.UUID, by auth.Principal, ownerID pgtype.UUID) context.Context {
	chat, err := s.db.Queries().GetOwnChatForQueue(ctx, dbsqlc.GetOwnChatForQueueParams{ID: id, OwnerKind: string(by.Kind), OwnerID: ownerID})
	switch {
	case err != nil:
		return ctx
	case chat.ObservationID.Valid:
		return WithContextSubject(ctx, "observation", chat.ObservationID)
	case chat.DashboardID.Valid:
		return WithContextSubject(ctx, "dashboard", chat.DashboardID)
	}
	return ctx
}

func (s *Service) QueueTurn(ctx context.Context, by auth.Principal, id pgtype.UUID, in QueueTurnInput) (int, error) {
	thread, err := s.queuedThread(ctx, by, id, in.ThreadID)
	if err != nil {
		return 0, err
	}
	ownerID, err := db.ParseUUID(by.ID)
	if err != nil {
		return 0, fmt.Errorf("chat owner id: %w", err)
	}
	columns, err := actor.In(ctx, by, "").Columns()
	if err != nil {
		return 0, fmt.Errorf("chat owner: %w", err)
	}
	originKind, _ := origin.From(ctx).Columns()
	choice, err := s.ResolveChoice(ctx, in.Model, in.Effort)
	if err != nil {
		return 0, err
	}
	refs, dropped, err := s.CheckContext(s.withChatSubject(ctx, id, by, ownerID), by, in.Context)
	if err != nil {
		return 0, err
	}
	return dropped, s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		chat, err := q.GetOwnChatForQueue(ctx, dbsqlc.GetOwnChatForQueueParams{ID: id, OwnerKind: string(by.Kind), OwnerID: ownerID, ThreadID: thread})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return chatRefusal(ctx, q, by, id)
		case err != nil:
			return fmt.Errorf("get chat to queue in: %w", err)
		}
		prompt, kind, err := checkQueueTurn(in, chat)
		if err != nil {
			return err
		}
		if !chat.Active {
			return ErrNoActiveTurn
		}
		_, err = q.UpsertChatQueuedTurn(ctx, dbsqlc.UpsertChatQueuedTurnParams{ChatID: id, ThreadID: thread, Prompt: prompt, Kind: kind, RequestedByName: by.Name, Origin: originKind, Model: pgtype.Text{String: choice.Model, Valid: choice.Model != ""}, Effort: pgtype.Text{String: choice.Effort, Valid: choice.Effort != ""}, Context: encodeContext(refs)})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrQueuedTurnStarting
		case err != nil:
			return fmt.Errorf("queue chat turn: %w", err)
		}
		if chat.Archived {
			if err := bringBackChat(ctx, q, dbsqlc.UnarchiveChatParams{ID: id, OwnerKind: string(by.Kind), OwnerID: ownerID}); err != nil {
				return err
			}
		}
		target := audit.Target{Kind: "chat", ID: id.String(), DashboardID: nullUUID(chat.DashboardID), ObservationID: nullUUID(chat.ObservationID)}
		return audit.Record(ctx, q, audit.Event{Action: actionChatQueueTurn, Target: target, Chat: uuid.NullUUID{UUID: id.Bytes, Valid: true}, By: columns.AuditBy(), Data: audit.MessageData(prompt, "")})
	})
}

func (s *Service) RemoveQueuedTurn(ctx context.Context, by auth.Principal, id pgtype.UUID, threadID *string) error {
	thread, err := s.queuedThread(ctx, by, id, threadID)
	if err != nil {
		return err
	}
	ownerID, err := db.ParseUUID(by.ID)
	if err != nil {
		return fmt.Errorf("chat owner id: %w", err)
	}
	columns, err := actor.In(ctx, by, "").Columns()
	if err != nil {
		return fmt.Errorf("chat owner: %w", err)
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		chat, err := q.GetOwnChatForQueue(ctx, dbsqlc.GetOwnChatForQueueParams{ID: id, OwnerKind: string(by.Kind), OwnerID: ownerID, ThreadID: thread})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return chatRefusal(ctx, q, by, id)
		case err != nil:
			return fmt.Errorf("get chat to unqueue in: %w", err)
		}
		if _, err := q.RemoveChatQueuedTurn(ctx, dbsqlc.RemoveChatQueuedTurnParams{ChatID: id, ThreadID: thread}); err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("remove queued chat turn: %w", err)
			}
			return queuedTurnGone(ctx, q, id, thread)
		}
		target := audit.Target{Kind: "chat", ID: id.String(), DashboardID: nullUUID(chat.DashboardID), ObservationID: nullUUID(chat.ObservationID)}
		return audit.Record(ctx, q, audit.Event{Action: actionChatUnqueueTurn, Target: target, Chat: uuid.NullUUID{UUID: id.Bytes, Valid: true}, By: columns.AuditBy()})
	})
}

func queuedTurnGone(ctx context.Context, q *dbsqlc.Queries, chat, thread pgtype.UUID) error {
	_, err := readQueuedTurn(ctx, q, queuedTurnOfScope(chat, thread))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNoQueuedTurn
	case err != nil:
		return fmt.Errorf("get queued chat turn: %w", err)
	}
	return ErrQueuedTurnStarting
}

func (s *Service) queuedTurnIn(ctx context.Context, chat, thread pgtype.UUID) (*QueuedTurn, error) {
	row, err := readQueuedTurn(ctx, s.db.Queries(), queuedTurnOfScope(chat, thread))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("get queued chat turn: %w", err)
	}
	return QueuedTurnOf(row), nil
}

func (s *Service) queuedTurnsOfChats(ctx context.Context, chats []dbsqlc.ListChatsRow) (map[pgtype.UUID]*QueuedTurn, error) {
	if len(chats) == 0 {
		return nil, nil
	}
	ids := make([]pgtype.UUID, len(chats))
	for i, row := range chats {
		ids[i] = row.ID
	}
	rows, err := readQueuedTurns(ctx, s.db.Queries(), dbsqlc.ReadChatQueuedTurnsParams{ChatIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list queued chat turns: %w", err)
	}
	out := make(map[pgtype.UUID]*QueuedTurn, len(rows))
	for _, row := range rows {
		out[row.ChatID] = QueuedTurnOf(row)
	}
	return out, nil
}

func (s *Service) queuedTurnDue(ctx context.Context, q *dbsqlc.Queries, row Run) error {
	if !row.ChatID.Valid || !State(row.State).Terminal() {
		return nil
	}
	scopes := []pgtype.UUID{{}, row.ID}
	if row.ThreadID.Valid {
		scopes = append(scopes, row.ThreadID)
	}
	for _, thread := range scopes {
		if err := s.startQueuedOf(ctx, q, row.ChatID, thread); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) startQueuedOf(ctx context.Context, q *dbsqlc.Queries, chat, thread pgtype.UUID) error {
	marked, err := q.MarkChatQueuedTurnDue(ctx, dbsqlc.MarkChatQueuedTurnDueParams{ChatID: chat, ThreadID: thread})
	if err != nil {
		return fmt.Errorf("mark queued chat turn due: %w", err)
	}
	if marked == 0 {
		return nil
	}
	start := queuedStart{chat: chat, thread: thread}
	start.workspace, _ = workspace.From(ctx)
	select {
	case s.queuedKick <- start:
	default:
	}
	return nil
}

type queuedStart struct {
	workspace workspace.Workspace
	chat      pgtype.UUID
	thread    pgtype.UUID
}

func (k queuedStart) context(ctx context.Context) context.Context {
	if k.workspace.ID == uuid.Nil {
		return ctx
	}
	return workspace.With(ctx, k.workspace)
}

func (s *Service) startDueIn(served *workspace.Served) func(context.Context) error {
	return scheduler.PerWorkspace(served, func(ctx context.Context) error {
		_, err := s.StartDueQueuedTurns(ctx)
		return err
	})
}

func (s *Service) RunQueuedTurns(ctx context.Context, served *workspace.Served) {
	tick := time.NewTicker(QueuedTurnPollEvery)
	defer tick.Stop()
	startDue := s.startDueIn(served)
	for {
		select {
		case <-ctx.Done():
			return
		case kick := <-s.queuedKick:
			s.startChatQueuedTurn(kick.context(ctx), kick)
		case <-tick.C:
			if err := startDue(ctx); err != nil && ctx.Err() == nil {
				s.logger.WarnContext(ctx, "start queued chat turns", logattrs.Failure("queued_turn_claim_failed", err)...)
			}
		}
	}
}

func (s *Service) startChatQueuedTurn(ctx context.Context, start queuedStart) {
	waitCtx, cancel := context.WithTimeout(ctx, queuedTurnWaitForEnd)
	defer cancel()
	claimed, err := s.db.Queries().ClaimChatQueuedTurn(waitCtx, dbsqlc.ClaimChatQueuedTurnParams{ChatID: start.chat, ThreadID: start.thread, LeaseSeconds: QueuedTurnStartLease.Seconds()})
	var row queuedTurnRow
	if err == nil {
		row, err = readQueuedTurn(waitCtx, s.db.Queries(), queuedTurnOfMessages([]pgtype.UUID{claimed}))
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return
	case err != nil:
		if ctx.Err() == nil {
			s.logger.WarnContext(ctx, "claim queued chat turn", logattrs.Failure("queued_turn_claim_failed", err, slog.String("chat_id", start.chat.String()))...)
		}
		return
	}
	s.startQueuedTurn(ctx, row)
}

func (s *Service) StartDueQueuedTurns(ctx context.Context) (int, error) {
	claimed, err := s.db.Queries().ClaimDueChatQueuedTurns(ctx, dbsqlc.ClaimDueChatQueuedTurnsParams{RowLimit: queuedTurnBatch, LeaseSeconds: QueuedTurnStartLease.Seconds()})
	if err != nil {
		return 0, fmt.Errorf("claim queued chat turns: %w", err)
	}
	rows, err := readQueuedTurns(ctx, s.db.Queries(), queuedTurnOfMessages(claimed))
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		s.startQueuedTurn(ctx, row)
	}
	return len(rows), nil
}

type queuedRefusal struct {
	failure FailureCode
	message string
}

func (s *Service) startQueuedTurn(ctx context.Context, turn queuedTurnRow) {
	attrs := []any{slog.String("chat_id", turn.ChatID.String())}
	if err := s.startQueued(ctx, turn); err != nil && ctx.Err() == nil {
		s.logger.WarnContext(ctx, "start queued chat turn", logattrs.Failure("queued_turn_start_failed", err, attrs...)...)
	}
}

var errQueuedModelProviderGone = errors.New(modelProviderGoneMessage)

func (s *Service) startQueued(ctx context.Context, turn queuedTurnRow) error {
	q := s.db.Queries()
	chat, err := q.GetChatOfQueuedTurn(ctx, turn.ChatID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return s.queuedTurnFailed(ctx, turn, chat, fmt.Errorf("get chat of queued turn: %w", err))
	case chat.ArchivedAt.Valid:
		_, err := q.DeleteStartedChatQueuedTurn(ctx, dbsqlc.DeleteStartedChatQueuedTurnParams{ChatID: turn.ChatID, ClientID: turn.ClientID.String()})
		return err
	}
	requester, err := s.principals.Principal(ctx, auth.PrincipalKind(chat.OwnerKind), chat.OwnerID.String())
	switch {
	case errors.Is(err, auth.ErrPrincipalGone):
		return s.refuseQueuedTurn(ctx, turn, chat, queuedRefusal{failure: FailureRequesterGone, message: requesterGoneMessage})
	case err != nil:
		return s.queuedTurnFailed(ctx, turn, chat, fmt.Errorf("load chat owner: %w", err))
	}
	start, err := s.queuedStartRequest(ctx, turn, chat)
	switch {
	case errors.Is(err, errQueuedModelProviderGone):
		return s.refuseQueuedTurn(ctx, turn, chat, queuedRefusal{failure: FailureProviderError, message: modelProviderGoneMessage})
	case err != nil:
		return s.queuedTurnFailed(ctx, turn, chat, err)
	}
	_, err = s.Start(queuedTurnContext(ctx, requester, turn), requester, start)
	if err == nil {
		if _, err := q.DeleteStartedChatQueuedTurn(ctx, dbsqlc.DeleteStartedChatQueuedTurnParams{ChatID: turn.ChatID, ClientID: turn.ClientID.String()}); err != nil {
			return fmt.Errorf("delete started queued chat turn: %w", err)
		}
		return nil
	}
	if refusal, ok := queuedRefusalOf(err); ok {
		return s.refuseQueuedTurn(ctx, turn, chat, refusal)
	}
	return s.queuedTurnFailed(ctx, turn, chat, err)
}

func queuedTurnContext(ctx context.Context, requester auth.Principal, turn queuedTurnRow) context.Context {
	ctx = auth.WithPrincipal(ctx, requester)
	ctx = origin.With(ctx, origin.Origin{Kind: origin.Kind(turn.Origin.String)})
	return datasource.WithAccess(ctx, datasource.Access{By: requester})
}

func (s *Service) queuedStartRequest(ctx context.Context, turn queuedTurnRow, chat dbsqlc.GetChatOfQueuedTurnRow) (StartRequest, error) {
	prompt, kind, chatID, clientID := turn.Prompt, turn.Kind, turn.ChatID.String(), turn.ClientID.String()
	req := StartRequest{Prompt: &prompt, Kind: &kind, ChatID: &chatID, ClientID: &clientID, Context: decodeContext(turn.Context)}
	if turn.ThreadID.Valid {
		thread := turn.ThreadID.String()
		req.ThreadID = &thread
	}
	models, err := s.catalogue.For(ctx)
	if err != nil {
		return StartRequest{}, fmt.Errorf("read the model catalogue: %w", err)
	}
	if models.Lost(turn.Model.String) {
		return StartRequest{}, errQueuedModelProviderGone
	}
	model := models.RunModel(turn.Model.String)
	if turn.Model.Valid && model != "" {
		req.Model = &model
	}
	if turn.Effort.Valid && models.Takes(model, turn.Effort.String) {
		req.Effort = &turn.Effort.String
	}
	if chat.DashboardID.Valid {
		dashboard := chat.DashboardID.String()
		req.DashboardID = &dashboard
	}
	if chat.ObservationID.Valid {
		observation := chat.ObservationID.String()
		req.ObservationID = &observation
	}
	return req, nil
}

var (
	queuedForbidden = []error{ErrForbidden, ErrAssigneeUnavailable, ErrChatReadOnly, folders.ErrProvisioned, folders.ErrRestrictedAnswer}
	queuedCapped    = []error{ErrTooManyRequests, ErrAgentBusy, ErrTooManyRevisions}
	queuedInvalid   = []error{ErrClientIDReused, ErrUnknownPanel, ErrFindingApplied}
)

func queuedRefusalOf(err error) (queuedRefusal, bool) {
	is := func(target error) bool { return errors.Is(err, target) }
	var invalid *StartError
	var refused *AgentRefusal
	switch {
	case errors.As(err, &refused):
		return queuedRefusal{failure: FailureInvalidTask, message: "the queued question could not start: " + refused.Message}, true
	case is(ErrUnavailable):
		return queuedRefusal{failure: FailureAgentUnavailable, message: ErrUnavailable.Error()}, true
	case is(ErrModelUnpriced):
		return queuedRefusal{failure: FailureProviderError, message: "the queued question could not start: " + err.Error()}, true
	case slices.ContainsFunc(queuedCapped, is):
		return queuedRefusal{failure: FailureTooManyRequests, message: capMessage(err)}, true
	case slices.ContainsFunc(queuedForbidden, is), slices.ContainsFunc(missingForFail, is):
		return queuedRefusal{failure: FailureRequesterForbidden, message: queuedForbiddenMessage}, true
	case errors.As(err, &invalid), slices.ContainsFunc(queuedInvalid, is):
		return queuedRefusal{failure: FailureInvalidTask, message: queuedInvalidMessage}, true
	}
	return queuedRefusal{}, false
}

const (
	queuedForbiddenMessage = "the queued question could not start: you no longer have access to ask it here"
	queuedInvalidMessage   = "the queued question could not start: it is not a question this chat can take now"
	queuedFailedMessage    = "the queued question could not start after several tries"
)

func capMessage(err error) string {
	for _, target := range queuedCapped {
		if errors.Is(err, target) {
			return "the queued question could not start: " + target.Error()
		}
	}
	return "the queued question could not start: too many agent requests are queued or running"
}

func (s *Service) queuedTurnFailed(ctx context.Context, turn queuedTurnRow, chat dbsqlc.GetChatOfQueuedTurnRow, cause error) error {
	if turn.StartAttempts < MaxQueuedTurnAttempts || !chat.ID.Valid {
		return cause
	}
	s.logger.WarnContext(ctx, "queued chat turn failed to start", logattrs.Failure("queued_turn_start_failed", cause, slog.String("chat_id", turn.ChatID.String()))...)
	return s.refuseQueuedTurn(ctx, turn, chat, queuedRefusal{failure: FailureInternal, message: queuedFailedMessage})
}

func (s *Service) refuseQueuedTurn(ctx context.Context, turn queuedTurnRow, chat dbsqlc.GetChatOfQueuedTurnRow, refusal queuedRefusal) error {
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		queued, err := q.HasQueuedChatTurn(ctx, dbsqlc.HasQueuedChatTurnParams{ChatID: turn.ChatID, ClientID: turn.ClientID.String()})
		if err != nil {
			return fmt.Errorf("read refused queued chat turn: %w", err)
		}
		if !queued {
			return nil
		}
		params, err := refusedTurnParams(turn, chat, refusal)
		if err != nil {
			return err
		}
		id, err := q.InsertRefusedChatTurn(ctx, params)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return nil
		case err != nil:
			return fmt.Errorf("insert refused chat turn: %w", err)
		}
		row, err := LoadRun(ctx, q, id)
		if err != nil {
			return err
		}
		if err := q.TouchQueuedChat(ctx, turn.ChatID); err != nil {
			return fmt.Errorf("touch chat of refused turn: %w", err)
		}
		if err := notifyPlaced(ctx, q, runPlace{conversation: turn.ChatID, message: id}); err != nil {
			return err
		}
		return recordRun(ctx, q, row, ActionFail)
	})
}

func refusedTurnParams(turn queuedTurnRow, chat dbsqlc.GetChatOfQueuedTurnRow, refusal queuedRefusal) (dbsqlc.InsertRefusedChatTurnParams, error) {
	p := dbsqlc.InsertRefusedChatTurnParams{
		ChatID:          turn.ChatID,
		Intent:          string(IntentAsk),
		Kind:            runKindBuild,
		Prompt:          turn.Prompt,
		RequestedByKind: chat.OwnerKind,
		RequestedByID:   chat.OwnerID,
		RequestedByName: turn.RequestedByName,
		Origin:          turn.Origin,
		ClientID:        turn.ClientID.String(),
		FailureCode:     string(refusal.failure),
		Error:           refusal.message,
	}
	input := Input{Origin: turn.Origin}
	switch {
	case turn.Kind == KindRevise:
		p.Intent, p.Kind, p.DashboardID = string(IntentApply), runKindRevise, chat.DashboardID
	case turn.Kind == KindInvestigate:
		p.Kind = runKindInvestigate
	case chat.DashboardID.Valid || chat.ObservationID.Valid:
		p.Kind = runKindAsk
	}
	if turn.Kind != KindRevise {
		p.DashboardID, p.SubjectObservationID = chat.DashboardID, chat.ObservationID
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return p, fmt.Errorf("encode the refused turn's input: %w", err)
	}
	p.Input = encoded
	return p, nil
}
