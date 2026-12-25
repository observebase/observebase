package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (s *Service) conversationOf(ctx context.Context, agentID pgtype.UUID) (pgtype.UUID, error) {
	var id pgtype.UUID
	err := s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if _, err := q.LockCustomAgent(ctx, agentID); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if err := q.AddAgentConversation(ctx, agentID); err != nil {
			return err
		}
		var err error
		id, err = q.GetAgentConversation(ctx, agentID)
		return err
	})
	switch {
	case errors.Is(err, ErrNotFound):
		return pgtype.UUID{}, err
	case err != nil:
		return pgtype.UUID{}, fmt.Errorf("open the custom agent's conversation: %w", err)
	}
	return id, nil
}

func postFor(conversation pgtype.UUID, row dbsqlc.Agent, via runVia) (revisions.Post, error) {
	if via.triggerID == "" {
		return revisions.Post{
			ConversationID: conversation, Kind: revisions.PostSystem,
			AuthorKind: string(via.by.Kind), AuthorID: principalID(via.by), AuthorName: via.by.Name,
			Body: shorten("Run now by "+via.by.Name, maxSummaryRunes), Refs: []byte(`{"run_now":true}`),
		}, nil
	}
	body := via.summary
	if body == "" {
		body = "Woken by its " + via.triggerKind + " trigger"
	}
	fields := map[string]any{"wake": map[string]any{"trigger_id": via.triggerID, "trigger_kind": via.triggerKind, "trigger_text": via.triggerText, "value": via.value, "hop": via.hop}}
	if via.about != nil {
		fields["objects"] = []revisions.ContextRef{*via.about}
	}
	refs, err := json.Marshal(fields)
	if err != nil {
		return revisions.Post{}, fmt.Errorf("encode the wake's references: %w", err)
	}
	return revisions.Post{
		ConversationID: conversation, Kind: revisions.PostWake,
		AuthorKind: "agent", AuthorID: row.ID, AuthorName: row.Name,
		Body: shorten(body, maxSummaryRunes), Refs: refs,
	}, nil
}

func principalID(p auth.Principal) pgtype.UUID {
	var id pgtype.UUID
	_ = id.Scan(p.ID)
	return id
}
