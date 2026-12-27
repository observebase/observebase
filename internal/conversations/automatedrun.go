package conversations

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

const triggerRunNow = "run_now"

type AutomatedRun struct {
	Trigger      string
	State        string
	ResultHidden bool
}

func (m ChatMessage) hidesResult() bool {
	return m.Automated != nil && m.Automated.ResultHidden
}

func (s *Service) feedOf(ctx context.Context, by auth.Principal, access chatAccess, chatID, threadID pgtype.UUID) (revisions.AgentFeed, error) {
	if !access.private || threadID.Valid {
		return revisions.AgentFeed{}, nil
	}
	return s.chats.AgentFeed(ctx, by, chatID)
}

func (s *Service) chatMessagesOf(ctx context.Context, by auth.Principal, feed revisions.AgentFeed, rows []dbsqlc.ListChatMessagesRow) ([]ChatMessage, error) {
	inFeed := func(row dbsqlc.ListChatMessagesRow) bool { return feed.ID.Valid && row.ConversationID == feed.ID }
	var runs []pgtype.UUID
	for _, row := range rows {
		if feed.ShowsResults && inFeed(row) && row.RunID.Valid {
			runs = append(runs, row.RunID)
		}
	}
	readable, err := s.chats.ReadableRuns(ctx, by, runs)
	if err != nil {
		return nil, err
	}
	messages := make([]ChatMessage, len(rows))
	for i, row := range rows {
		switch {
		case !inFeed(row):
			messages[i] = chatMessageOf(row)
		case readable[row.RunID]:
			messages[i] = chatMessageOf(row)
			messages[i].Automated = automatedRunOf(row)
		default:
			messages[i] = withoutResult(row, feed)
		}
	}
	return messages, nil
}

func automatedRunOf(row dbsqlc.ListChatMessagesRow) *AutomatedRun {
	run := AutomatedRun{Trigger: triggerRunNow, State: row.RunState}
	if wake := wakeOf(row.Kind, row.Refs); wake != nil {
		run.Trigger = wake.TriggerKind
	}
	return &run
}

func withoutResult(row dbsqlc.ListChatMessagesRow, feed revisions.AgentFeed) ChatMessage {
	automated := automatedRunOf(row)
	automated.ResultHidden = true
	return ChatMessage{
		ID:        row.ID.String(),
		ChatID:    row.ConversationID.String(),
		Kind:      row.Kind,
		Author:    actor.FromColumns(actor.Columns{Kind: "agent", ID: feed.AgentID, Name: feed.AgentName}),
		CreatedAt: row.CreatedAt.Time.UTC(),
		Context:   contextOf(nil),
		RunNow:    runNowOf(row.Kind, row.Refs),
		Automated: automated,
	}
}
