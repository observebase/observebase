package revisions

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	actionChatCreate  audit.Action = "chat.create"
	actionChatTurn    audit.Action = "chat.turn"
	actionChatArchive audit.Action = "chat.archive"
	actionChatScope   audit.Action = "chat.scope"
)

const maxChatTurns = 6

type chatMode int

const (
	noChat chatMode = iota
	newChat
	givenChat
	sameChat
	dashboardChat
)

type chatChoice struct {
	mode chatMode
	id   pgtype.UUID
}

func chatNamed(id pgtype.UUID) chatChoice {
	if !id.Valid {
		return chatChoice{mode: newChat}
	}
	return chatChoice{mode: givenChat, id: id}
}

type chatSubject struct {
	dashboard, observation pgtype.UUID
}

func (c chatSubject) of(dashboard, observation pgtype.UUID) bool {
	return dashboard == c.dashboard && observation == c.observation
}

type chatSlot struct {
	chat, turn pgtype.UUID
	created    bool
	subject    chatSubject
}

func lockChatSubject(ctx context.Context, q *dbsqlc.Queries, chat chatSubject) error {
	place, mode := subject.Place{}, subject.Shared
	switch {
	case chat.observation.Valid:
		place.Kind, place.ID, mode = subject.Observation, chat.observation, subject.Run
	case chat.dashboard.Valid:
		place.Kind, place.ID = subject.Dashboard, chat.dashboard
	}
	if _, err := subject.Lock(ctx, q, place, mode); err != nil && !errors.Is(err, subject.ErrNotFound) {
		return fmt.Errorf("lock the chat subject: %w", err)
	}
	return nil
}

func WriteInChat(ctx context.Context, q *dbsqlc.Queries, chat dbsqlc.TouchChatParams) (dbsqlc.TouchChatRow, error) {
	row, err := q.TouchChat(ctx, chat)
	if err != nil || !row.Archived {
		return row, err
	}
	return row, bringBackChat(ctx, q, dbsqlc.UnarchiveChatParams(chat))
}

func bringBackChat(ctx context.Context, q *dbsqlc.Queries, chat dbsqlc.UnarchiveChatParams) error {
	if _, err := q.UnarchiveChat(ctx, chat); err != nil {
		return fmt.Errorf("take the chat out of the archive: %w", err)
	}
	return nil
}

func takeChat(ctx context.Context, conversations Conversations, q *dbsqlc.Queries, by auth.Principal, choice chatChoice, subject chatSubject) (chatSlot, error) {
	if choice.mode == noChat {
		return chatSlot{}, nil
	}
	ownerID, err := db.ParseUUID(by.ID)
	if err != nil {
		return chatSlot{}, fmt.Errorf("chat owner id: %w", err)
	}
	if err := lockChatSubject(ctx, q, subject); err != nil {
		return chatSlot{}, err
	}
	owner := string(by.Kind)
	switch choice.mode {
	case givenChat, sameChat:
		row, err := WriteInChat(ctx, q, dbsqlc.TouchChatParams{ID: choice.id, OwnerKind: owner, OwnerID: ownerID})
		switch {
		case err == nil && (choice.mode == sameChat || subject.of(row.DashboardID, row.ObservationID)):
			return chatSlot{chat: row.ID, subject: subject}, nil
		case err == nil:
			return chatSlot{}, refused("chat_id names a chat about another dashboard or observation")
		case !errors.Is(err, pgx.ErrNoRows):
			return chatSlot{}, fmt.Errorf("touch chat: %w", err)
		case choice.mode == givenChat:
			return chatSlot{}, chatRefusal(ctx, q, by, choice.id)
		}
	case dashboardChat:
		row, err := q.TouchLatestDashboardChat(ctx, dbsqlc.TouchLatestDashboardChatParams{OwnerKind: owner, OwnerID: ownerID, DashboardID: subject.dashboard})
		switch {
		case err == nil:
			return chatSlot{chat: row.ID, subject: subject}, nil
		case !errors.Is(err, pgx.ErrNoRows):
			return chatSlot{}, fmt.Errorf("touch the latest chat on the dashboard: %w", err)
		}
	}
	return openNewChat(ctx, conversations, q, owner, ownerID, subject)
}

func openNewChat(ctx context.Context, conversations Conversations, q *dbsqlc.Queries, owner string, ownerID pgtype.UUID, subject chatSubject) (chatSlot, error) {
	id := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	opening := ChatOpening{ID: id, OwnerKind: owner, OwnerID: ownerID, DashboardID: subject.dashboard, ObservationID: subject.observation, Scope: chatScopeColumn(ctx)}
	if err := conversations.OpenChat(ctx, q, opening); err != nil {
		return chatSlot{}, fmt.Errorf("create chat: %w", err)
	}
	if err := rememberNewChatResponder(ctx, q, id); err != nil {
		return chatSlot{}, err
	}
	return chatSlot{chat: id, turn: id, created: true, subject: subject}, nil
}

func recordChatTurn(ctx context.Context, q *dbsqlc.Queries, slot chatSlot, row Run) error {
	if !slot.chat.Valid {
		return nil
	}
	chat := uuid.NullUUID{UUID: slot.chat.Bytes, Valid: true}
	target := audit.Target{Kind: "chat", ID: slot.chat.String(), DashboardID: nullUUID(slot.subject.dashboard), ObservationID: nullUUID(slot.subject.observation)}
	by := requesterColumns(row).AuditBy()
	if slot.created {
		if err := audit.Record(ctx, q, audit.Event{Action: actionChatCreate, Target: target, Chat: chat, By: by}); err != nil {
			return err
		}
	}
	sent := audit.MessageData(row.Input.Prompt, string(anchor.KindOf(row.Input.Anchor)))
	return audit.Record(ctx, q, audit.Event{Action: actionChatTurn, Target: target, Chat: chat, By: by, Data: sent})
}

func nullUUID(id pgtype.UUID) uuid.NullUUID {
	return uuid.NullUUID{UUID: id.Bytes, Valid: id.Valid}
}

func againChat(row Run, by auth.Principal) chatChoice {
	switch {
	case !row.ChatID.Valid:
		return chatChoice{}
	case sameActor(requesterOf(row), by):
		return chatChoice{mode: sameChat, id: row.ChatID}
	case SourceOf(row) == SourcePrompt:
		return chatChoice{mode: dashboardChat}
	}
	return chatChoice{mode: newChat}
}

func markChatTurnsKeptWithAdmins(ctx context.Context, q *dbsqlc.Queries, row Run) (Run, error) {
	if !row.ChatID.Valid || row.ThreadMessageID.Valid {
		return row, nil
	}
	turns, err := q.ChatTurnsBefore(ctx, dbsqlc.ChatTurnsBeforeParams{ChatID: row.ChatID, BeforeID: row.ID, RowLimit: maxChatTurns})
	if err != nil {
		return row, fmt.Errorf("read the earlier turns of the chat: %w", err)
	}
	ids := make([]pgtype.UUID, len(turns))
	for i, turn := range turns {
		ids[i] = turn.ID
	}
	return markIfTurnsKeptWithAdmins(ctx, q, row, ids)
}

func markIfTurnsKeptWithAdmins(ctx context.Context, q *dbsqlc.Queries, row Run, turns []pgtype.UUID) (Run, error) {
	if row.ReadRestricted {
		return row, nil
	}
	kept, err := q.TurnsKeptWithAdminsFrom(ctx, dbsqlc.TurnsKeptWithAdminsFromParams{ID: row.ID, TurnIds: turns})
	if err != nil {
		return row, fmt.Errorf("read whether an earlier turn's answer stays where only Admins read: %w", err)
	}
	if !kept {
		return row, nil
	}
	if _, err := q.MarkRunReadRestricted(ctx, row.ID); err != nil {
		return row, fmt.Errorf("mark a turn that carries an answer kept where only Admins read: %w", err)
	}
	row.ReadRestricted = true
	return row, nil
}
