package revisions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const CodeUserSessionRequired = "user_session_required"

var ErrChatStateNeedsUser = errors.New("this part of a chat's state is a signed-in user's own choice; a service-account key can only pin or archive the chats it owns")

type ChatStateInput struct {
	Pinned   *bool
	Archived *bool
	Read     *bool
	Muted    *bool
}

type ChatState struct {
	ID         pgtype.UUID
	PinnedAt   *time.Time
	ArchivedAt *time.Time
	ReadAt     *time.Time
	Muted      bool
}

func (in ChatStateInput) check() error {
	if in.Pinned == nil && in.Archived == nil && in.Read == nil && in.Muted == nil {
		return refused("send pinned, archived, read or muted")
	}
	return nil
}

func (in ChatStateInput) needsUser(shared bool) bool {
	return shared || in.Read != nil || in.Muted != nil
}

func (in ChatStateInput) archivesPrivate(chat dbsqlc.ChatForStateRow) bool {
	return in.Archived != nil && *in.Archived && chat.Visibility != ChatShared
}

func (s *Service) SetChatState(ctx context.Context, by auth.Principal, id pgtype.UUID, in ChatStateInput) (ChatState, error) {
	if err := in.check(); err != nil {
		return ChatState{}, err
	}
	reader, err := readerOf(by)
	if err != nil {
		return ChatState{}, err
	}
	columns, err := actor.In(ctx, by, "").Columns()
	if err != nil {
		return ChatState{}, fmt.Errorf("chat owner: %w", err)
	}
	visible, err := s.visibleFolders(ctx, by)
	if err != nil {
		return ChatState{}, err
	}
	var state ChatState
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		target, err := q.ChatForState(ctx, dbsqlc.ChatForStateParams{ID: id, ReaderKind: reader.kind, ReaderID: reader.id, ReaderAdmin: reader.admin, Folders: visible})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return chatRefusal(ctx, q, by, id)
		case err != nil:
			return fmt.Errorf("get chat to set its state: %w", err)
		case in.needsUser(target.Visibility == ChatShared) && reader.kind != string(auth.KindUser):
			return ErrChatStateNeedsUser
		}
		if err := applyChatState(ctx, q, by, reader, columns, target, in); err != nil {
			return err
		}
		if !in.archivesPrivate(target) {
			if err := audit.RecordCall(ctx, q, audit.Event{Chat: nullUUID(target.ID)}); err != nil {
				return err
			}
		}
		row, err := q.ChatStateOf(ctx, dbsqlc.ChatStateOfParams{ReaderID: reader.id, ID: id})
		if err != nil {
			return fmt.Errorf("read the chat state: %w", err)
		}
		state = ChatState{ID: row.ID, PinnedAt: optionalTime(row.PinnedAt), ArchivedAt: optionalTime(row.ArchivedAt), ReadAt: optionalTime(row.ReadAt), Muted: row.Muted}
		return nil
	})
	return state, err
}

func applyChatState(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, reader chatReader, columns actor.Columns, target dbsqlc.ChatForStateRow, in ChatStateInput) error {
	id := target.ID
	if in.Pinned != nil {
		var err error
		if reader.kind == string(auth.KindUser) {
			err = q.SetChatPinForUser(ctx, dbsqlc.SetChatPinForUserParams{Pinned: *in.Pinned, UserID: reader.id, ID: id})
		} else {
			err = q.SetChatPinForAgent(ctx, dbsqlc.SetChatPinForAgentParams{Pinned: *in.Pinned, ID: id})
		}
		if err != nil {
			return fmt.Errorf("set chat pin: %w", err)
		}
	}
	if in.Read != nil {
		if err := q.SetChatReadForUser(ctx, dbsqlc.SetChatReadForUserParams{Read: *in.Read, UserID: reader.id, ID: id}); err != nil {
			return fmt.Errorf("set chat read: %w", err)
		}
	}
	if in.Muted != nil {
		if err := q.SetChatMuteForUser(ctx, dbsqlc.SetChatMuteForUserParams{Muted: *in.Muted, UserID: reader.id, ID: id}); err != nil {
			return fmt.Errorf("set chat mute: %w", err)
		}
	}
	if in.Archived == nil {
		return nil
	}
	return applyChatArchive(ctx, q, by, reader, columns, target, *in.Archived)
}

func applyChatArchive(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, reader chatReader, columns actor.Columns, target dbsqlc.ChatForStateRow, archived bool) error {
	switch {
	case target.Visibility == ChatShared:
		if err := q.SetSharedChatArchiveForUser(ctx, dbsqlc.SetSharedChatArchiveForUserParams{Archived: archived, UserID: reader.id, ID: target.ID}); err != nil {
			return fmt.Errorf("set shared chat archive: %w", err)
		}
		return nil
	case archived:
		return archiveChatIn(ctx, q, by, reader, columns, target.ID)
	}
	if _, err := q.UnarchiveChat(ctx, dbsqlc.UnarchiveChatParams{ID: target.ID, OwnerKind: reader.kind, OwnerID: reader.id}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("unarchive chat: %w", err)
	}
	return nil
}
