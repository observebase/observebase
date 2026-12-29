package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations/digest"
	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	DefaultChatMessages = 50
	MaxChatMessages     = 200
)

var (
	ErrChatsUnreadable = errors.New("chat messages are not readable here")
	ErrInvalidCursor   = errors.New("cursor is not one this list issued")
)

type ChatGate interface {
	Chat(ctx context.Context, by auth.Principal, id pgtype.UUID) (revisions.Chat, error)
	ReadPrivateChat(ctx context.Context, by auth.Principal, id pgtype.UUID) (readOnly bool, err error)
	AgentFeed(ctx context.Context, by auth.Principal, chatID pgtype.UUID) (revisions.AgentFeed, error)
	ReadableRuns(ctx context.Context, by auth.Principal, ids []pgtype.UUID) (map[pgtype.UUID]bool, error)
	RecordSharedChatView(ctx context.Context, id pgtype.UUID)
	LockAskingInMessages(ctx context.Context, q *dbsqlc.Queries, message pgtype.UUID) ([]pgtype.UUID, error)
	CancelLocked(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint, by auth.Principal, runs []pgtype.UUID) error
}

func (s *Service) ReadChatsWith(gate ChatGate) {
	s.chats = gate
}

type ChatMessagesPage struct {
	ChatID     string
	ReadOnly   bool
	Messages   []ChatMessage
	NextCursor string
	Total      *int
	QueuedTurn *revisions.QueuedTurn
}

type ChatMessage struct {
	ID        string
	ChatID    string
	Kind      string
	Body      string
	Author    actor.Actor
	CreatedAt time.Time
	EditedAt  *time.Time
	Context   json.RawMessage
	Wake      *ChatMessageWake
	RunNow    bool
	Automated *AutomatedRun
	Run       *ChatMessageRun
	Thread    *ChatMessageThread
	Threads   []ChatThreadRun
	Result    *threadResultRef
	Opens     *string
	Reactions []Reaction
	Question  *revisions.QuestionView
}

type ChatMessageWake struct {
	TriggerID   string `json:"trigger_id"`
	TriggerKind string `json:"trigger_kind"`
	TriggerText string `json:"trigger_text"`
	Value       string `json:"value"`
}

type ChatThreadRun struct {
	ThreadID   string
	Title      string
	Request    string
	RunID      string
	ParentID   string
	Kind       string
	State      string
	Step       string
	ResolvedAt *time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time
	CostUSD    *float64
	Result     string
}

type ChatMessageRun struct {
	ID    string
	Kind  string
	State string
}

type ChatMessageThread struct {
	Replies     int
	LastReplyAt *time.Time
	ResolvedAt  *time.Time
	Digest      *digest.Digest
	QueuedTurn  *revisions.QueuedTurn
	Question    *WaitingQuestion
}

type WaitingQuestion struct {
	Agent Responder
	Text  string
}

func (s *Service) ChatMessages(ctx context.Context, by auth.Principal, chatID pgtype.UUID, limit int, cursor string) (ChatMessagesPage, error) {
	return s.readChatMessages(ctx, by, chatID, pgtype.UUID{}, limit, cursor)
}

func (s *Service) ChatThreadMessages(ctx context.Context, by auth.Principal, chatID, threadID pgtype.UUID, limit int, cursor string) (ChatMessagesPage, error) {
	return s.readChatMessages(ctx, by, chatID, threadID, limit, cursor)
}

func (s *Service) readChatMessages(ctx context.Context, by auth.Principal, chatID, threadID pgtype.UUID, limit int, cursor string) (ChatMessagesPage, error) {
	if s.chats == nil {
		return ChatMessagesPage{}, ErrChatsUnreadable
	}
	before, ok := httpapi.DecodeTimeCursor(cursor)
	if !ok {
		return ChatMessagesPage{}, ErrInvalidCursor
	}
	access, err := s.readableChatMessages(ctx, by, chatID)
	if err != nil {
		return ChatMessagesPage{}, err
	}
	feed, err := s.feedOf(ctx, by, access, chatID, threadID)
	if err != nil {
		return ChatMessagesPage{}, err
	}
	limit = min(max(limit, 1), MaxChatMessages)
	params := dbsqlc.ListChatMessagesParams{ConversationID: chatID, FeedID: feed.ID, ThreadID: threadID, RowLimit: httpapi.Int32(limit + 1)}
	if before != nil {
		params.BeforeAt = pgtype.Timestamptz{Time: before.Time, Valid: true}
		params.BeforeID = before.ID
	}
	rows, err := s.db.Queries().ListChatMessages(ctx, params)
	if err != nil {
		return ChatMessagesPage{}, fmt.Errorf("list chat messages: %w", err)
	}
	page := ChatMessagesPage{ChatID: chatID.String(), ReadOnly: access.readOnly}
	if before == nil {
		page.Total = new(0)
		if len(rows) > 0 {
			*page.Total = int(rows[0].FirstPageTotal)
		}
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		page.NextCursor = httpapi.EncodeTimeCursor(last.CreatedAt.Time, last.ID.String())
	}
	if threadID.Valid && access.private {
		queued, err := s.queuedTurnsOf(ctx, chatID, []pgtype.UUID{threadID})
		if err != nil {
			return ChatMessagesPage{}, err
		}
		page.QueuedTurn = queued[threadID]
	}
	if page.Messages, err = s.chatMessagesOf(ctx, by, feed, rows); err != nil {
		return ChatMessagesPage{}, err
	}
	if err := s.describeChatMessages(ctx, by, chatID, access.listed(threadID), page.Messages); err != nil {
		return ChatMessagesPage{}, err
	}
	return page, nil
}

func (s *Service) describeChatMessages(ctx context.Context, by auth.Principal, chatID pgtype.UUID, listed listedChat, messages []ChatMessage) error {
	if err := s.addReactionsAndQuestions(ctx, by, messages); err != nil {
		return err
	}
	if listed.private {
		if err := s.addQueuedTurns(ctx, chatID, messages); err != nil {
			return err
		}
		if err := s.addThreadRuns(ctx, chatID, messages); err != nil {
			return err
		}
	}
	if listed.private || listed.agent.Valid {
		if err := s.addWaitingQuestions(ctx, by, listed.agent, messages); err != nil {
			return err
		}
	}
	participants, err := s.threadParticipants(ctx, messages)
	if err != nil {
		return err
	}
	authors := make([]*actor.Actor, 0, len(messages))
	for i := range messages {
		authors = append(authors, &messages[i].Author)
		if thread := messages[i].Thread; thread != nil && thread.Digest != nil {
			thread.Digest.Participants = participants[messages[i].ID]
		}
	}
	return actor.Resolve(ctx, s.db.Queries(), s.access.Sight(by), authors...)
}

func messageIDs(messages []ChatMessage) ([]pgtype.UUID, error) {
	ids := make([]pgtype.UUID, 0, len(messages))
	for _, m := range messages {
		id, err := db.ParseUUID(m.ID)
		if err != nil {
			return nil, fmt.Errorf("message id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (s *Service) addQueuedTurns(ctx context.Context, chatID pgtype.UUID, messages []ChatMessage) error {
	if len(messages) == 0 {
		return nil
	}
	ids, err := messageIDs(messages)
	if err != nil {
		return err
	}
	queued, err := s.queuedTurnsOf(ctx, chatID, ids)
	if err != nil {
		return err
	}
	for i, id := range ids {
		if messages[i].Thread != nil {
			messages[i].Thread.QueuedTurn = queued[id]
		}
	}
	return nil
}

func (s *Service) queuedTurnsOf(ctx context.Context, chatID pgtype.UUID, threads []pgtype.UUID) (map[pgtype.UUID]*revisions.QueuedTurn, error) {
	rows, err := s.db.Queries().ReadChatQueuedTurns(ctx, dbsqlc.ReadChatQueuedTurnsParams{ThreadIds: threads})
	if err != nil {
		return nil, fmt.Errorf("read queued thread turns: %w", err)
	}
	queued := make(map[pgtype.UUID]*revisions.QueuedTurn, len(rows))
	for _, row := range rows {
		if row.ChatID == chatID {
			queued[row.ThreadID] = revisions.QueuedTurnOf(row)
		}
	}
	return queued, nil
}

func (s *Service) addThreadRuns(ctx context.Context, chatID pgtype.UUID, messages []ChatMessage) error {
	if len(messages) == 0 {
		return nil
	}
	ids, err := messageIDs(messages)
	if err != nil {
		return err
	}
	rows, err := s.db.Queries().ListThreadsOfMessages(ctx, dbsqlc.ListThreadsOfMessagesParams{ConversationID: chatID, MessageIds: ids})
	if err != nil {
		return fmt.Errorf("list the threads of messages: %w", err)
	}
	of := map[pgtype.UUID][]ChatThreadRun{}
	for _, row := range rows {
		thread := ChatThreadRun{
			ThreadID: row.ThreadID.String(), Title: row.Title, Request: row.Request, RunID: row.RunID.String(), ParentID: row.ParentID.String(), Kind: row.Kind, State: row.State, Step: row.Step,
			ResolvedAt: timeOf(row.ResolvedAt), StartedAt: timeOf(row.StartedAt), FinishedAt: timeOf(row.FinishedAt), Result: row.Result,
		}
		if row.CostUsd > 0 {
			thread.CostUSD = &row.CostUsd
		}
		of[row.MessageID] = append(of[row.MessageID], thread)
	}
	for i, id := range ids {
		messages[i].Threads = of[id]
	}
	return nil
}

func (s *Service) mayAnswerWaiting(ctx context.Context, by auth.Principal, row dbsqlc.ReadWaitingQuestionsRow, sharedRun bool) (bool, error) {
	switch {
	case row.AgentKind != AgentKindA2A:
		return row.RequestedByKind == string(by.Kind) && row.RequestedByID.String() == by.ID, nil
	case sharedRun:
		return s.mayRunA2A(ctx, by, row.AgentID)
	}
	return true, nil
}

func (s *Service) addWaitingQuestions(ctx context.Context, by auth.Principal, agentChat pgtype.UUID, messages []ChatMessage) error {
	if len(messages) == 0 {
		return nil
	}
	ids, err := messageIDs(messages)
	if err != nil {
		return err
	}
	rows, err := s.db.Queries().ReadWaitingQuestions(ctx, ids)
	if err != nil {
		return fmt.Errorf("read the questions agents wait on: %w", err)
	}
	automated := make(map[pgtype.UUID]bool, len(messages))
	for i, id := range ids {
		automated[id] = messages[i].Automated != nil
	}
	asked := make(map[pgtype.UUID]*WaitingQuestion, len(rows))
	for _, row := range rows {
		may, err := s.mayAnswerWaiting(ctx, by, row, agentChat.Valid || automated[row.ThreadID])
		if err != nil {
			return err
		}
		if !may {
			continue
		}
		asked[row.ThreadID] = &WaitingQuestion{Agent: Responder{Kind: row.AgentKind, ID: row.AgentID.String(), Name: row.AgentName}, Text: row.Text}
	}
	for i, id := range ids {
		if messages[i].Thread != nil {
			messages[i].Thread.Question = asked[id]
		}
	}
	return nil
}

func (s *Service) addReactionsAndQuestions(ctx context.Context, by auth.Principal, messages []ChatMessage) error {
	ids, err := messageIDs(messages)
	if err != nil {
		return err
	}
	reactions, err := s.reactionsFor(ctx, by, ids)
	if err != nil {
		return err
	}
	questions, err := s.questionsIn(ctx, by, ids)
	if err != nil {
		return err
	}
	for i, id := range ids {
		if messages[i].hidesResult() {
			delete(reactions, id)
			delete(questions, id)
		}
		messages[i].Reactions = nonNilReactions(reactions[id])
		messages[i].Question = questions[id]
	}
	return nil
}

func (s *Service) threadParticipants(ctx context.Context, messages []ChatMessage) (map[string][]digest.Participant, error) {
	roots := map[string][]pgtype.UUID{}
	for _, m := range messages {
		if m.Thread == nil || m.Thread.Digest == nil {
			continue
		}
		id, err := db.ParseUUID(m.ID)
		if err != nil {
			return nil, fmt.Errorf("message id: %w", err)
		}
		roots[m.ChatID] = append(roots[m.ChatID], id)
	}
	out := map[string][]digest.Participant{}
	for chat, ids := range roots {
		chatID, err := db.ParseUUID(chat)
		if err != nil {
			return nil, fmt.Errorf("chat id: %w", err)
		}
		rows, err := s.db.Queries().ListThreadParticipants(ctx, dbsqlc.ListThreadParticipantsParams{ConversationID: chatID, RootIds: ids, RecentLimit: digest.ParticipantScan, RowLimit: digest.MaxParticipants})
		if err != nil {
			return nil, fmt.Errorf("list thread participants: %w", err)
		}
		for _, row := range rows {
			out[row.RootID.String()] = append(out[row.RootID.String()], digest.Participant{Kind: row.Kind, ID: optionalUUID(row.ID), Name: row.Name, AgentKind: nonEmpty(row.AgentKind), Client: nonEmpty(row.Client)})
		}
	}
	return out, nil
}

type chatAccess struct {
	readOnly bool
	private  bool
	agent    pgtype.UUID
}

type listedChat struct {
	private bool
	agent   pgtype.UUID
}

func (a chatAccess) listed(thread pgtype.UUID) listedChat {
	if thread.Valid {
		return listedChat{}
	}
	return listedChat{private: a.private, agent: a.agent}
}

func (s *Service) readableChatMessages(ctx context.Context, by auth.Principal, chatID pgtype.UUID) (chatAccess, error) {
	access, err := s.accessToChat(ctx, by, chatID)
	if err == nil && !access.private {
		s.chats.RecordSharedChatView(ctx, chatID)
	}
	return access, err
}

func (s *Service) accessToChat(ctx context.Context, by auth.Principal, chatID pgtype.UUID) (chatAccess, error) {
	readOnly, err := s.chats.ReadPrivateChat(ctx, by, chatID)
	if !errors.Is(err, revisions.ErrChatNotFound) {
		return chatAccess{readOnly: readOnly, private: err == nil}, err
	}
	return s.accessToSharedChat(ctx, by, chatID)
}

func (s *Service) SharedChatAgent(ctx context.Context, by auth.Principal, chatID pgtype.UUID) (pgtype.UUID, error) {
	access, err := s.accessToSharedChat(ctx, by, chatID)
	return access.agent, err
}

func (s *Service) accessToSharedChat(ctx context.Context, by auth.Principal, chatID pgtype.UUID) (chatAccess, error) {
	row, err := s.db.Queries().GetConversationCard(ctx, chatID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.Visibility == visibilityPrivate {
		return chatAccess{}, revisions.ErrChatNotFound
	}
	if err != nil {
		return chatAccess{}, fmt.Errorf("read a chat: %w", err)
	}
	view, err := s.subjectOf(ctx, by, row)
	if errors.Is(err, objects.ErrNotFound) {
		return chatAccess{}, revisions.ErrChatNotFound
	}
	if err != nil {
		return chatAccess{}, err
	}
	if row.SubjectKind == string(subject.Agent) {
		return chatAccess{agent: row.AgentID, readOnly: view.place.ReadOnly}, nil
	}
	return chatAccess{}, nil
}

func chatMessageOf(row dbsqlc.ListChatMessagesRow) ChatMessage {
	author := actor.Columns{Kind: row.AuthorKind, ID: row.AuthorID, Name: row.AuthorName, Origin: row.Origin, Client: row.OriginClient}
	if row.WrittenByRun {
		author.RunID = row.RunID
	}
	m := ChatMessage{
		ID:        row.ID.String(),
		ChatID:    row.ConversationID.String(),
		Kind:      row.Kind,
		Body:      row.Body,
		Author:    actor.FromColumns(author),
		CreatedAt: row.CreatedAt.Time.UTC(),
		EditedAt:  timeOf(row.EditedAt),
		Context:   contextOf(row.Refs),
		Wake:      wakeOf(row.Kind, row.Refs),
		RunNow:    runNowOf(row.Kind, row.Refs),
		Result:    resultOf(row.Refs),
		Opens:     openedThreadOf(row.Refs),
	}
	if row.RunID.Valid {
		m.Run = &ChatMessageRun{ID: row.RunID.String(), Kind: row.RunKind, State: row.RunState}
	}
	thread := ChatMessageThread{Replies: int(row.Replies), LastReplyAt: timeOf(row.LastReplyAt), ResolvedAt: timeOf(row.ResolvedAt)}
	var d digest.Digest
	if len(row.Digest) > 0 && json.Unmarshal(row.Digest, &d) == nil && d.V == digest.Version {
		thread.Digest = &d
	} else if title := threadTitleOf(row.Refs); row.Kind == "run" && title != "" {
		named := digest.Build(digest.Facts{Title: title, Root: row.Body})
		thread.Digest = &named
	}
	if thread.Replies > 0 || thread.Digest != nil || thread.ResolvedAt != nil {
		m.Thread = &thread
	}
	return m
}

func wakeOf(kind string, refs []byte) *ChatMessageWake {
	var parsed struct {
		Wake *ChatMessageWake `json:"wake"`
	}
	if kind != "wake" || json.Unmarshal(refs, &parsed) != nil || parsed.Wake == nil || parsed.Wake.TriggerID == "" {
		return nil
	}
	return parsed.Wake
}

func runNowOf(kind string, refs []byte) bool {
	var parsed struct {
		RunNow bool `json:"run_now"`
	}
	return kind == "system" && json.Unmarshal(refs, &parsed) == nil && parsed.RunNow
}

func contextOf(refs []byte) json.RawMessage {
	var parsed struct {
		Objects json.RawMessage `json:"objects"`
	}
	if json.Unmarshal(refs, &parsed) != nil {
		return json.RawMessage("[]")
	}
	return revisions.ContextBody(parsed.Objects)
}

func timeOf(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	at := t.Time.UTC()
	return &at
}

func optionalUUID(id pgtype.UUID) *string {
	if !id.Valid {
		return nil
	}
	text := id.String()
	return &text
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
