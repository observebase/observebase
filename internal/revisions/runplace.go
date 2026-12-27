package revisions

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations/place"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type runPlace struct {
	conversation, message, thread pgtype.UUID
}

func placeRun(ctx context.Context, q *dbsqlc.Queries, p newRun, id, requesterID pgtype.UUID, origin string) (runPlace, error) {
	switch post, posted := postFrom(ctx); {
	case p.chat.Valid:
		if question, ok, err := rerunQuestion(ctx, q, p); err != nil || ok {
			return runPlace{conversation: p.chat, message: question}, err
		}
		message, err := insertChatTurn(ctx, q, id, p, requesterID)
		if err != nil {
			return runPlace{}, err
		}
		thread, err := placeChatTurn(ctx, q, p, origin, message)
		return runPlace{conversation: p.chat, message: message, thread: thread}, err
	case posted:
		message, thread, err := insertPost(ctx, q, post, p, origin)
		return runPlace{conversation: post.ConversationID, message: message, thread: thread}, err
	case p.thread.conversation.Valid:
		return runPlace{conversation: p.thread.conversation, message: p.thread.message, thread: p.thread.id}, nil
	}
	return runPlace{}, nil
}

func rerunQuestion(ctx context.Context, q *dbsqlc.Queries, p newRun) (pgtype.UUID, bool, error) {
	root := rerunOf(ctx)
	if !root.Valid || p.retries.Valid || p.thread.id.Valid || namedThread(ctx).id.Valid {
		return pgtype.UUID{}, false, nil
	}
	first, err := LoadRun(ctx, q, root)
	if err != nil {
		return pgtype.UUID{}, false, fmt.Errorf("read the run a re-run repeats: %w", err)
	}
	if first.ConversationID != p.chat || !first.MessageID.Valid || first.ThreadID.Valid {
		return pgtype.UUID{}, false, nil
	}
	return first.MessageID, true, nil
}

func placedKind(p newRun) place.Kind {
	if p.kind == runKindBuild && !p.input.BuildNew && !p.continues.Valid {
		return place.KindAsk
	}
	return place.Kind(p.kind)
}

func placeChatTurn(ctx context.Context, q *dbsqlc.Queries, p newRun, origin string, message pgtype.UUID) (pgtype.UUID, error) {
	if p.started != nil {
		return message, nil
	}
	req := place.Request{
		Kind:       placedKind(p),
		Intent:     place.Intent(p.intent),
		Origin:     place.Origin(origin),
		Visibility: place.Private,
		ChatID:     p.chat.String(),
		MessageID:  message.String(),
	}
	thread := p.thread
	if !thread.id.Valid {
		thread = namedThread(ctx)
	}
	if thread.id.Valid && thread.chat == p.chat {
		req.ThreadID, req.ThreadChatID = thread.id.String(), thread.chat.String()
	}
	at, err := place.For(req)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("place the run: %w", err)
	}
	if at.Inline() {
		return pgtype.UUID{}, nil
	}
	root, err := uuid.Parse(at.Root)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("thread root id: %w", err)
	}
	rooted := pgtype.UUID{Bytes: root, Valid: true}
	if rooted == message {
		return rooted, nil
	}
	if err := q.PutChatTurnInThread(ctx, dbsqlc.PutChatTurnInThreadParams{ID: message, ThreadID: rooted}); err != nil {
		return pgtype.UUID{}, fmt.Errorf("put the chat turn in its thread: %w", err)
	}
	return rooted, nil
}

type ThreadPlace struct {
	Conversation, Message, Thread pgtype.UUID
}

func (p InvestigateParams) threadOf() priorThread {
	if p.Place.Conversation.Valid {
		return priorThread{id: p.Place.Thread, conversation: p.Place.Conversation, message: p.Place.Message}
	}
	return p.thread
}

type priorThread struct {
	id, chat              pgtype.UUID
	conversation, message pgtype.UUID
}

func (s *Service) againThreadOf(ctx context.Context, q *dbsqlc.Queries, row Run, by auth.Principal) (priorThread, error) {
	prior := againThread(row, by)
	if prior.id.Valid || !prior.chat.Valid || !row.MessageID.Valid {
		return prior, nil
	}
	replied, err := q.ChatMessageHasReplies(ctx, dbsqlc.ChatMessageHasRepliesParams{ConversationID: row.ChatID, MessageID: row.MessageID})
	if err != nil {
		return priorThread{}, fmt.Errorf("read whether the message of the run has replies: %w", err)
	}
	if replied {
		prior.id = row.MessageID
	}
	return prior, nil
}

func againThread(row Run, by auth.Principal) priorThread {
	switch {
	case againChat(row, by).mode == sameChat:
		return priorThread{id: row.ThreadID, chat: row.ChatID}
	case !row.ChatID.Valid && row.ConversationID.Valid && row.ThreadID.Valid && row.MessageID.Valid:
		return priorThread{id: row.ThreadID, conversation: row.ConversationID, message: row.MessageID}
	}
	return priorThread{}
}
