package conversations

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (s *Service) recordMentions(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, on Target, messageID pgtype.UUID, parsed, already []Mention, runnable runnableAgents) ([]Mention, error) {
	agents, err := s.agentRowsOf(ctx, q, parsed)
	if err != nil {
		return nil, err
	}
	parsed = agents.resolve(parsed)
	names, err := s.viewableUserNames(ctx, q, on, parsed)
	if err != nil {
		return nil, err
	}
	recorded := make([]Mention, 0, len(parsed))
	rows := make([]mentionRow, 0, len(parsed))
	for _, m := range parsed {
		params := mentionRow{Name: m.Name}
		switch m.Kind() {
		case mentionAgent:
			params.Agent = pgtype.Text{String: m.Agent, Valid: true}
		case mentionMCP, mentionServiceAccount, mentionA2A, mentionCustom:
			agent, err := agentMentionParams(ctx, q, by, m, &params, runnable)
			if err != nil {
				return nil, err
			}
			m = agent
		default:
			name, ok := names[m.UserID]
			if !ok {
				name, ok = nameAmong(already, m.UserID)
			}
			if !ok {
				return nil, errInvalidUser
			}
			m.Name = name
			params.UserID, params.Name = m.UserID, name
		}
		rows = append(rows, params)
		recorded = append(recorded, m)
	}
	encoded, err := json.Marshal(rows)
	if err != nil {
		return nil, fmt.Errorf("encode mentions: %w", err)
	}
	if err := q.SetMessageMentions(ctx, dbsqlc.SetMessageMentionsParams{ID: messageID, Mentions: encoded}); err != nil {
		return nil, fmt.Errorf("record mentions: %w", err)
	}
	sortMentions(recorded)
	return recorded, nil
}

type mentionRow struct {
	UserID           pgtype.UUID `json:"user_id"`
	Agent            pgtype.Text `json:"agent"`
	GrantID          pgtype.UUID `json:"grant_id"`
	ServiceAccountID pgtype.UUID `json:"service_account_id"`
	A2AAgentID       pgtype.UUID `json:"a2a_agent_id"`
	CustomAgentID    pgtype.UUID `json:"custom_agent_id"`
	Name             string      `json:"name"`
}

func agentMentionParams(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, m Mention, params *mentionRow, runnable runnableAgents) (Mention, error) {
	switch m.Kind() {
	case mentionMCP:
		name, err := mentionableGrant(ctx, q, by, m)
		if err != nil {
			return m, err
		}
		m.Name = cmp.Or(capName(name), m.Name)
		params.GrantID, params.Name = m.GrantID, m.Name
		return m, mentionedAgent(ctx, q, revisions.AssignMCP, m.GrantID)
	case mentionServiceAccount:
		name, err := q.MentionableServiceAccount(ctx, m.ServiceAccountID)
		if errors.Is(err, pgx.ErrNoRows) {
			return m, errInvalidMention
		}
		if err != nil {
			return m, fmt.Errorf("read mentioned service account: %w", err)
		}
		m.Name = capName(name)
		params.ServiceAccountID, params.Name = m.ServiceAccountID, m.Name
		return m, mentionedAgent(ctx, q, revisions.AssignServiceAccount, m.ServiceAccountID)
	}
	if !runnable[assigneeOf(m)] {
		return m, errInvalidMention
	}
	if m.Kind() == mentionCustom {
		name, err := mentionableSaved(ctx, q, m)
		if err != nil {
			return m, err
		}
		m.Name = cmp.Or(capName(name), m.Name)
		params.CustomAgentID, params.Name = m.CustomAgentID, m.Name
		return m, nil
	}
	name, err := mentionableA2A(ctx, q, m, true)
	if err != nil {
		return m, err
	}
	m.Name = cmp.Or(capName(name), m.Name)
	params.A2AAgentID, params.Name = m.A2AAgentID, m.Name
	return m, nil
}

func mentionedAgent(ctx context.Context, q *dbsqlc.Queries, kind revisions.AssigneeKind, id pgtype.UUID) error {
	if _, err := revisions.AgentOf(ctx, q, revisions.Assignee{Kind: kind, ID: id}); err != nil {
		return fmt.Errorf("give the mentioned agent a row: %w", err)
	}
	return nil
}

func nameAmong(mentions []Mention, user pgtype.UUID) (string, bool) {
	for _, m := range mentions {
		if m.Kind() == mentionUser && m.UserID == user {
			return m.Name, true
		}
	}
	return "", false
}

func (s *Service) viewableUserNames(ctx context.Context, q *dbsqlc.Queries, on Target, parsed []Mention) (map[pgtype.UUID]string, error) {
	var userIDs []pgtype.UUID
	for _, m := range parsed {
		if m.Kind() == mentionUser {
			userIDs = append(userIDs, m.UserID)
		}
	}
	names := map[pgtype.UUID]string{}
	if len(userIDs) > 0 {
		users, err := q.UserMentionNames(ctx, userIDs)
		if err != nil {
			return nil, fmt.Errorf("read mentioned users: %w", err)
		}
		for _, u := range users {
			visible, err := s.canView(ctx, userPrincipal(u.ID, u.Name, u.Email, u.Role, u.Groups), on)
			if err != nil {
				return nil, err
			}
			if visible {
				names[u.ID] = capName(cmp.Or(u.Name, u.Email))
			}
		}
	}
	return names, nil
}

func mentionableGrant(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, m Mention) (string, error) {
	if by.Kind != auth.KindUser {
		return "", errInvalidMention
	}
	userID, err := db.ParseUUID(by.ID)
	if err != nil {
		return "", fmt.Errorf("author id: %w", err)
	}
	name, err := q.MentionableGrant(ctx, dbsqlc.MentionableGrantParams{ID: m.GrantID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errInvalidMention
	}
	if err != nil {
		return "", fmt.Errorf("read mentioned grant: %w", err)
	}
	return name, nil
}

func (s *Service) mentionsOf(ctx context.Context, q *dbsqlc.Queries, messageID pgtype.UUID) ([]Mention, error) {
	byMessage, err := s.mentionsByMessage(ctx, q, []pgtype.UUID{messageID})
	return byMessage[messageID], err
}

func (s *Service) mentionsByMessage(ctx context.Context, q *dbsqlc.Queries, messageIDs []pgtype.UUID) (map[pgtype.UUID][]Mention, error) {
	rows, err := q.ListMentions(ctx, messageIDs)
	if err != nil {
		return nil, fmt.Errorf("list mentions: %w", err)
	}
	byMessage := make(map[pgtype.UUID][]Mention, len(messageIDs))
	for _, r := range rows {
		byMessage[r.MessageID] = append(byMessage[r.MessageID], Mention{UserID: r.UserID, Agent: r.Agent, GrantID: r.AgentGrantID, ServiceAccountID: r.AgentServiceAccountID, A2AAgentID: r.A2aAgentID, CustomAgentID: r.CustomAgentID, Name: r.Name})
	}
	for _, mentions := range byMessage {
		sortMentions(mentions)
	}
	return byMessage, nil
}

func sortMentions(mentions []Mention) {
	slices.SortFunc(mentions, func(a, b Mention) int {
		return cmp.Or(
			cmp.Compare(a.Kind(), b.Kind())*-1,
			cmp.Compare(a.Name, b.Name),
			cmp.Compare(a.RefID(), b.RefID()),
		)
	})
}
