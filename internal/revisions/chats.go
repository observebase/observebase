package revisions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
)

type Chat struct {
	ID             pgtype.UUID
	Title          string
	Visibility     string
	Subject        ChatSubject
	SubjectTitle   *string
	DashboardID    pgtype.UUID
	DashboardTitle *string
	ObservationID  pgtype.UUID
	PinnedAt       *time.Time
	CreatedAt      time.Time
	LastTurnAt     time.Time
	Turns          int
	LastTurn       *ChatTurn
	Owner          ChatOwner
	ReadOnly       bool
	Archived       bool
	Scope          []byte
	QueuedTurn     *QueuedTurn
	ChatActivity
}

type ChatActivity struct {
	Threads      ChatThreads
	Participants []ChatParticipant
}

type ChatThreads struct {
	Total    int
	Running  int
	Open     int
	Resolved int
}

type ChatParticipant struct {
	Kind      string
	ID        pgtype.UUID
	Name      string
	AgentKind string
	Client    string
}

const (
	maxChatParticipants   = 5
	chatParticipantWindow = 200
	everyTurn             = 0
)

type ChatSubject struct {
	Kind string
	ID   pgtype.UUID
}

type ChatOwner struct {
	Kind string
	ID   pgtype.UUID
	Name string
}

type ChatTurn struct {
	ID            pgtype.UUID
	State         State
	Prompt        string
	Investigation bool
	Subject       pgtype.UUID
	Anchor        *anchor.Anchor
	BlockID       *string
}

type ChatFilter struct {
	DashboardID   pgtype.UUID
	ObservationID pgtype.UUID
	Subject       *ChatSubject
	Visibility    string
	Mine          *bool
	CustomAgent   pgtype.UUID
	Pinned        *bool
	Archived      bool
	StartedAtHome bool
	Query         string
	Everyone      bool
}

func (f ChatFilter) scope() ListScope {
	if f.Everyone {
		return ScopeAll
	}
	return ScopeMine
}

type chatReader struct {
	kind     string
	id       pgtype.UUID
	admin    bool
	readsAll bool
}

func (s *Service) visibleFolders(ctx context.Context, by auth.Principal) ([]pgtype.UUID, error) {
	levels, err := s.access.Levels(ctx, by)
	switch {
	case errors.Is(err, folders.ErrForbidden):
		return nil, ErrForbidden
	case err != nil:
		return nil, fmt.Errorf("chat folders: %w", err)
	}
	return levels.Visible(), nil
}

func readerOf(by auth.Principal) (chatReader, error) {
	id, err := db.ParseUUID(by.ID)
	if err != nil {
		return chatReader{}, fmt.Errorf("chat owner id: %w", err)
	}
	return chatReader{kind: string(by.Kind), id: id, admin: by.Role.AtLeast(auth.RoleAdmin), readsAll: by.Superuser()}, nil
}

func (r chatReader) only(owned bool) (pgtype.Text, pgtype.UUID) {
	if !owned {
		return pgtype.Text{}, pgtype.UUID{}
	}
	return pgtype.Text{String: r.kind, Valid: true}, r.id
}

func (r chatReader) owns(kind string, id pgtype.UUID) bool {
	return kind == r.kind && id == r.id
}

func chatTitle(visibility string, title pgtype.Text, firstPrompt, subjectTitle string) string {
	switch {
	case title.Valid:
		return title.String
	case visibility == ChatShared:
		return subjectTitle
	case firstPrompt != "":
		return DefaultTitle(firstPrompt)
	}
	return subjectTitle
}

func chatSubjectOf(kind string, dashboard, observation, proposal, agent pgtype.UUID) ChatSubject {
	switch kind {
	case ChatSubjectDashboard:
		return ChatSubject{Kind: kind, ID: dashboard}
	case ChatSubjectObservation:
		return ChatSubject{Kind: kind, ID: observation}
	case ChatSubjectProposal:
		return ChatSubject{Kind: kind, ID: proposal}
	case ChatSubjectAgent:
		return ChatSubject{Kind: kind, ID: agent}
	}
	return ChatSubject{Kind: ChatSubjectHome}
}

func chatOwnerOf(visibility, kind string, id pgtype.UUID, name string) ChatOwner {
	if visibility == ChatShared {
		return ChatOwner{Kind: ChatOwnerWorkspace}
	}
	return ChatOwner{Kind: kind, ID: id, Name: name}
}

type ChatListing struct {
	Chats      []Chat
	NextCursor string
	Total      int
}

func chatListParams(reader chatReader, f ChatFilter, visible []pgtype.UUID, page httpapi.PageRequest, afterPinned bool, after *httpapi.TimeCursor) dbsqlc.ListChatsParams {
	pinnedFirst := !f.Everyone
	ownerKind, ownerID := reader.only(!f.Everyone)
	params := dbsqlc.ListChatsParams{
		Folders:       visible,
		OwnerKind:     ownerKind,
		OwnerID:       ownerID,
		ReaderKind:    reader.kind,
		ReaderID:      reader.id,
		ReaderAdmin:   reader.admin,
		DashboardID:   f.DashboardID,
		ObservationID: f.ObservationID,
		CustomAgent:   f.CustomAgent,
		Pattern:       pgtype.Text{String: "%" + escapeLike(f.Query) + "%", Valid: f.Query != ""},
		Archived:      f.Archived,
		StartedAtHome: f.StartedAtHome,
		PinnedFirst:   pinnedFirst,
		CursorPinned:  pinnedFirst && afterPinned,
		RowLimit:      httpapi.Int32(page.Limit + 1),
		RowOffset:     httpapi.Int32(page.Offset),
	}
	if f.Pinned != nil {
		params.Pinned = pgtype.Bool{Bool: *f.Pinned, Valid: true}
	}
	if f.Mine != nil {
		params.Mine = pgtype.Bool{Bool: *f.Mine, Valid: true}
	}
	if f.Visibility != "" {
		params.Visibility = pgtype.Text{String: f.Visibility, Valid: true}
	}
	if f.Subject != nil {
		params.SubjectKind = pgtype.Text{String: f.Subject.Kind, Valid: true}
		params.SubjectID = f.Subject.ID
	}
	if after != nil {
		params.CursorAt = pgtype.Timestamptz{Time: after.Time, Valid: true}
		params.CursorID = after.ID
	}
	return params
}

func (s *Service) Chats(ctx context.Context, by auth.Principal, f ChatFilter, page httpapi.PageRequest) (ChatListing, error) {
	reader, err := readerOf(by)
	if err != nil {
		return ChatListing{}, err
	}
	if f.Everyone && !reader.readsAll {
		return ChatListing{}, ErrForbidden
	}
	afterPinned, after, ok := decodeListCursor(page.Cursor)
	if !ok {
		return ChatListing{}, ErrInvalidCursor
	}
	visible, err := s.visibleFolders(ctx, by)
	if err != nil {
		return ChatListing{}, err
	}
	pinnedFirst := !f.Everyone
	params := chatListParams(reader, f, visible, page, afterPinned, after)
	rows, err := s.db.Queries().ListChats(ctx, params)
	if err != nil {
		return ChatListing{}, fmt.Errorf("list chats: %w", err)
	}
	total, err := s.countChats(ctx, params)
	if err != nil {
		return ChatListing{}, err
	}
	next := ""
	if len(rows) > page.Limit {
		rows = rows[:page.Limit]
		last := rows[page.Limit-1]
		next = encodeListCursor(pinnedFirst && last.PinnedAt.Valid, last.LastTurnAt.Time, last.ID.String())
	}
	queued, err := s.queuedTurnsOfChats(ctx, rows)
	if err != nil {
		return ChatListing{}, err
	}
	chats := make([]Chat, len(rows))
	for i, row := range rows {
		chats[i] = chatOfListRow(row, reader, by, queued[row.ID])
	}
	activity, err := s.chatActivity(ctx, idsOfChatRows(rows))
	if err != nil {
		return ChatListing{}, err
	}
	for i := range chats {
		chats[i].ChatActivity = activity[chats[i].ID]
	}
	s.recordList(ctx, actionChatList, f.scope())
	return ChatListing{Chats: chats, NextCursor: next, Total: int(total)}, nil
}

func chatOfListRow(row dbsqlc.ListChatsRow, reader chatReader, by auth.Principal, queued *QueuedTurn) Chat {
	chat := Chat{
		ID:             row.ID,
		Title:          chatTitle(row.Visibility, row.Title, row.FirstPrompt, row.SubjectTitle),
		SubjectTitle:   optionalText(pgtype.Text{String: row.SubjectTitle, Valid: row.SubjectTitle != ""}),
		Visibility:     row.Visibility,
		Subject:        chatSubjectOf(row.SubjectKind, row.DashboardID, row.ObservationID, row.ProposalID, row.AgentID),
		DashboardID:    row.DashboardID,
		DashboardTitle: optionalText(row.DashboardTitle),
		ObservationID:  row.ObservationID,
		PinnedAt:       optionalTime(row.PinnedAt),
		CreatedAt:      row.CreatedAt.Time.UTC(),
		LastTurnAt:     row.LastTurnAt.Time.UTC(),
		Turns:          int(row.Turns),
		Owner:          chatOwnerOf(row.Visibility, row.OwnerKind, row.OwnerID, row.OwnerName),
		ReadOnly:       row.Visibility == ChatPrivate && !reader.owns(row.OwnerKind, row.OwnerID),
		Scope:          row.Scope,
		QueuedTurn:     queued,
	}
	if row.LastTurnID.Valid {
		chat.LastTurn = &ChatTurn{ID: row.LastTurnID, State: State(row.LastTurnState), Prompt: row.LastTurnPrompt, Investigation: row.LastTurnInvestigation, Subject: row.LastTurnSubjectObservationID}
		chat.LastTurn.Anchor, chat.LastTurn.BlockID = pointShownTo(row.OwnerKind, row.OwnerID, row.LastTurnAnchor, row.LastTurnBlockID, by)
	}
	return chat
}

func (s *Service) countChats(ctx context.Context, params dbsqlc.ListChatsParams) (int64, error) {
	total, err := s.db.Queries().CountChats(ctx, dbsqlc.CountChatsParams{
		Folders:       params.Folders,
		OwnerKind:     params.OwnerKind,
		OwnerID:       params.OwnerID,
		ReaderKind:    params.ReaderKind,
		ReaderID:      params.ReaderID,
		DashboardID:   params.DashboardID,
		ObservationID: params.ObservationID,
		SubjectKind:   params.SubjectKind,
		SubjectID:     params.SubjectID,
		Visibility:    params.Visibility,
		Mine:          params.Mine,
		CustomAgent:   params.CustomAgent,
		Pinned:        params.Pinned,
		Archived:      params.Archived,
		StartedAtHome: params.StartedAtHome,
		Pattern:       params.Pattern,
	})
	if err != nil {
		return 0, fmt.Errorf("count chats: %w", err)
	}
	return total, nil
}

func idsOfChatRows(rows []dbsqlc.ListChatsRow) []pgtype.UUID {
	ids := make([]pgtype.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids
}

func (s *Service) chatActivity(ctx context.Context, ids []pgtype.UUID) (map[pgtype.UUID]ChatActivity, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.db.Queries().ListChatActivity(ctx, dbsqlc.ListChatActivityParams{ChatIds: ids, ParticipantLimit: maxChatParticipants, RecentMessages: chatParticipantWindow})
	if err != nil {
		return nil, fmt.Errorf("list chat activity: %w", err)
	}
	out := make(map[pgtype.UUID]ChatActivity, len(rows))
	for _, row := range rows {
		participants := make([]ChatParticipant, len(row.Ids))
		for i, id := range row.Ids {
			participants[i] = ChatParticipant{Kind: row.Kinds[i], ID: id, Name: row.Names[i], AgentKind: row.AgentKinds[i], Client: row.Clients[i]}
		}
		out[row.ChatID] = ChatActivity{
			Threads:      ChatThreads{Total: int(row.Total), Running: int(row.Running), Open: int(row.Open), Resolved: int(row.Resolved)},
			Participants: participants,
		}
	}
	return out, nil
}

func (s *Service) readableChat(ctx context.Context, by auth.Principal, id pgtype.UUID) (dbsqlc.GetChatRow, chatReader, error) {
	reader, err := readerOf(by)
	if err != nil {
		return dbsqlc.GetChatRow{}, chatReader{}, err
	}
	visible, err := s.visibleFolders(ctx, by)
	if err != nil {
		return dbsqlc.GetChatRow{}, chatReader{}, err
	}
	ownerKind, ownerID := reader.only(!reader.readsAll)
	row, err := s.db.Queries().GetChat(ctx, dbsqlc.GetChatParams{ID: id, OwnerKind: ownerKind, OwnerID: ownerID, Folders: visible})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return dbsqlc.GetChatRow{}, chatReader{}, ErrChatNotFound
	case err != nil:
		return dbsqlc.GetChatRow{}, chatReader{}, fmt.Errorf("get chat: %w", err)
	case row.ArchivedAt.Valid && !reader.owns(row.OwnerKind, row.OwnerID):
		return dbsqlc.GetChatRow{}, chatReader{}, ErrChatNotFound
	}
	return row, reader, nil
}

func (s *Service) CanReadChat(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	_, _, err := s.readableChat(ctx, by, id)
	return err
}

func (s *Service) ReadPrivateChat(ctx context.Context, by auth.Principal, id pgtype.UUID) (readOnly bool, err error) {
	row, reader, err := s.readableChat(ctx, by, id)
	if err != nil {
		return false, err
	}
	chat := chatOfRow(row, reader)
	s.recordChatView(ctx, chat)
	return chat.ReadOnly || chat.Archived, nil
}

func (s *Service) Chat(ctx context.Context, by auth.Principal, id pgtype.UUID) (Chat, error) {
	chat, _, err := s.ChatWithTurns(ctx, by, id, 1)
	return chat, err
}

func (s *Service) ChatWithTurns(ctx context.Context, by auth.Principal, id pgtype.UUID, newest int) (Chat, []Run, error) {
	row, reader, err := s.readableChat(ctx, by, id)
	if err != nil {
		return Chat{}, nil, err
	}
	q := s.db.Queries()
	counted, err := q.CountChatTurns(ctx, id)
	if err != nil {
		return Chat{}, nil, fmt.Errorf("count chat turns: %w", err)
	}
	ids, err := q.ListChatRequests(ctx, dbsqlc.ListChatRequestsParams{
		ChatID: id, Newest: pgtype.Int4{Int32: httpapi.Int32(newest), Valid: newest != everyTurn}, EndedStates: EndedStates(),
	})
	turns, err := LoadRunsOf(ctx, q, ids, err)
	if err != nil {
		return Chat{}, nil, fmt.Errorf("list chat turns: %w", err)
	}
	queued, err := s.queuedTurnIn(ctx, id, pgtype.UUID{})
	if err != nil {
		return Chat{}, nil, err
	}
	chat := chatOfRow(row, reader)
	chat.Turns = int(counted.Turns)
	chat.QueuedTurn = queued
	if len(turns) > 0 {
		last := turns[len(turns)-1]
		chat.LastTurn = &ChatTurn{ID: last.ID, State: State(last.State), Prompt: last.Input.Prompt, Investigation: last.Investigation, Subject: last.Input.SubjectObservationID}
		chat.LastTurn.Anchor, chat.LastTurn.BlockID = pointShownTo(last.RequestedByKind, last.RequestedByID, last.Input.Anchor, last.Input.BlockID, by)
	}
	chat.Title = chatTitle(row.Visibility, row.Title, counted.FirstPrompt, "")
	activity, err := s.chatActivity(ctx, []pgtype.UUID{id})
	if err != nil {
		return Chat{}, nil, err
	}
	chat.ChatActivity = activity[id]
	s.recordChatView(ctx, chat)
	return chat, turns, nil
}

func EndedStates() []string {
	names := make([]string, len(RunMachine.Terminal))
	for i, state := range RunMachine.Terminal {
		names[i] = string(state)
	}
	return names
}

func chatOfRow(row dbsqlc.GetChatRow, reader chatReader) Chat {
	return Chat{
		ID:             row.ID,
		Visibility:     row.Visibility,
		Subject:        chatSubjectOf(row.SubjectKind, row.DashboardID, row.ObservationID, row.ProposalID, row.AgentID),
		DashboardID:    row.DashboardID,
		DashboardTitle: optionalText(row.DashboardTitle),
		ObservationID:  row.ObservationID,
		PinnedAt:       optionalTime(row.PinnedAt),
		CreatedAt:      row.CreatedAt.Time.UTC(),
		LastTurnAt:     row.LastTurnAt.Time.UTC(),
		Owner:          chatOwnerOf(row.Visibility, row.OwnerKind, row.OwnerID, row.OwnerName),
		ReadOnly:       !reader.owns(row.OwnerKind, row.OwnerID),
		Archived:       row.ArchivedAt.Valid && !row.AgentID.Valid,
		Scope:          row.Scope,
	}
}

func chatRefusal(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, id pgtype.UUID) error {
	if !by.Superuser() {
		return ErrChatNotFound
	}
	row, err := q.GetChat(ctx, dbsqlc.GetChatParams{ID: id})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrChatNotFound
	case err != nil:
		return fmt.Errorf("get chat: %w", err)
	case row.ArchivedAt.Valid:
		return ErrChatNotFound
	}
	return ErrChatReadOnly
}

func (s *Service) ArchiveChat(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	reader, err := readerOf(by)
	if err != nil {
		return err
	}
	columns, err := actor.In(ctx, by, "").Columns()
	if err != nil {
		return fmt.Errorf("chat owner: %w", err)
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		return archiveChatIn(ctx, q, by, reader, columns, id)
	})
}

func archiveChatIn(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, reader chatReader, columns actor.Columns, id pgtype.UUID) error {
	row, err := q.ArchiveChat(ctx, dbsqlc.ArchiveChatParams{ID: id, OwnerKind: reader.kind, OwnerID: reader.id})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return chatRefusal(ctx, q, by, id)
	case err != nil:
		return fmt.Errorf("archive chat: %w", err)
	}
	target := audit.Target{Kind: "chat", ID: row.ID.String(), DashboardID: nullUUID(row.DashboardID), ObservationID: nullUUID(row.ObservationID)}
	return audit.Record(ctx, q, audit.Event{Action: actionChatArchive, Target: target, Chat: uuid.NullUUID{UUID: row.ID.Bytes, Valid: true}, By: columns.AuditBy()})
}
