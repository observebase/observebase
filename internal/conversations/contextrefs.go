package conversations

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/revisions"
)

func (s *Service) ReadableUser(ctx context.Context, by auth.Principal, user pgtype.UUID, on revisions.ContextSubject) (string, bool, error) {
	target := Target{Kind: Kind(on.Kind), ID: on.ID}
	if seen, err := s.canView(ctx, by, target); err != nil || !seen {
		return "", false, err
	}
	names, err := s.viewableUserNames(ctx, s.db.Queries(), target, []Mention{{UserID: user}})
	name, ok := names[user]
	return name, ok, err
}

func (s *Service) ReadableAgent(ctx context.Context, by auth.Principal, id string) (string, bool, error) {
	if id == AgentObserver {
		return actor.ObserverName, true, nil
	}
	uuid, err := db.ParseUUID(id)
	if err != nil {
		return "", false, nil
	}
	if name, err := mentionableGrant(ctx, s.db.Queries(), by, Mention{GrantID: uuid}); err == nil {
		return capName(name), true, nil
	} else if !errors.Is(err, errInvalidMention) {
		return "", false, err
	}
	name, err := s.db.Queries().MentionableServiceAccount(ctx, uuid)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.readableA2A(ctx, by, uuid)
	}
	if err != nil {
		return "", false, fmt.Errorf("read the service account of a context reference: %w", err)
	}
	return capName(name), true, nil
}

func (s *Service) readableA2A(ctx context.Context, by auth.Principal, id pgtype.UUID) (string, bool, error) {
	if may, err := s.mayRunA2A(ctx, by, id); err != nil || !may {
		return "", false, err
	}
	name, err := mentionableA2A(ctx, s.db.Queries(), Mention{A2AAgentID: id}, false)
	if errors.Is(err, errInvalidMention) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return capName(name), true, nil
}

func (s *Service) TargetOf(ctx context.Context, by auth.Principal, threadID pgtype.UUID) (string, pgtype.UUID, error) {
	_, sc, err := s.threadAndScope(ctx, by, threadID)
	if err != nil {
		return "", pgtype.UUID{}, err
	}
	return string(sc.target.Kind), sc.target.ID, nil
}
