package conversations

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	CodeInvalidEmoji     = "invalid_emoji"
	CodeTooManyReactions = "too_many_reactions"
	CodeOutsideRun       = "outside_run"
)

const (
	ReactorUser      = "user"
	ReactorAgent     = "agent"
	maxMessageEmojis = 20
)

var (
	errInvalidEmoji  = &InvalidInputError{Code: CodeInvalidEmoji, Message: "a reaction is one emoji"}
	errTooManyEmojis = &InvalidInputError{Code: CodeTooManyReactions, Message: "a message has at most 20 different reactions; add yours to one it already has"}
	errOutsideRun    = &InvalidInputError{Code: CodeOutsideRun, Message: "in a run, an agent reacts only to messages in the run's own conversation"}
)

type Reactor struct {
	Agent revisions.Assignee
	RunID pgtype.UUID
}

type MessageReactions struct {
	MessageID pgtype.UUID
	Reactions []Reaction
	Changed   bool
}

type Reaction struct {
	Emoji  string
	Count  int
	Mine   bool
	Actors []ReactionActor
}

type ReactionActor struct {
	Kind string
	ID   string
	Name string
}

type reacting struct {
	kind string
	id   pgtype.UUID
	name string
	in   pgtype.UUID
}

func (s *Service) React(ctx context.Context, by auth.Principal, as Reactor, messageID pgtype.UUID, emoji string) (MessageReactions, error) {
	return s.toggleReaction(ctx, by, as, messageID, emoji, true)
}

func (s *Service) Unreact(ctx context.Context, by auth.Principal, as Reactor, messageID pgtype.UUID, emoji string) (MessageReactions, error) {
	return s.toggleReaction(ctx, by, as, messageID, emoji, false)
}

func (s *Service) toggleReaction(ctx context.Context, by auth.Principal, as Reactor, messageID pgtype.UUID, emoji string, on bool) (MessageReactions, error) {
	emoji, ok := CanonicalEmoji(emoji)
	if !ok {
		return MessageReactions{}, errInvalidEmoji
	}
	if !messageID.Valid {
		asked, err := s.askedMessage(ctx, as)
		if err != nil {
			return MessageReactions{}, err
		}
		messageID = asked
	}
	live, err := s.reactionTarget(ctx, by, messageID)
	if err != nil {
		return MessageReactions{}, err
	}
	var out []Reaction
	var changed bool
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		who, err := reactorOf(ctx, q, by, as)
		if err != nil {
			return err
		}
		if err := lockReacted(ctx, q, who, messageID); err != nil {
			return err
		}
		changed, err = applyReaction(ctx, q, who, messageID, emoji, on)
		if err != nil {
			return err
		}
		if changed && live != nil {
			author := actorOf(ctx, by)
			live.Author = events.NewAuthor(string(author.Kind), author.ID, author.Name)
			if err := events.Notify(ctx, q, 0, live); err != nil {
				return err
			}
		}
		reactions, err := reactionsOf(ctx, q, viewer{kind: who.kind, id: who.id}, []pgtype.UUID{messageID})
		if err != nil {
			return err
		}
		out = reactions[messageID]
		return audit.RecordCall(ctx, q, audit.Event{})
	})
	if err != nil {
		return MessageReactions{}, err
	}
	return MessageReactions{MessageID: messageID, Reactions: nonNilReactions(out), Changed: changed}, nil
}

func lockReacted(ctx context.Context, q *dbsqlc.Queries, who reacting, messageID pgtype.UUID) error {
	if who.in.Valid {
		row, err := q.GetMessageForReaction(ctx, messageID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read the reacted message: %w", err)
		}
		if row.ConversationID != who.in {
			return errOutsideRun
		}
	}
	if _, err := q.LockReactedMessage(ctx, messageID); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return fmt.Errorf("lock the reacted message: %w", err)
	}
	return nil
}

func (s *Service) askedMessage(ctx context.Context, as Reactor) (pgtype.UUID, error) {
	if !as.RunID.Valid {
		return pgtype.UUID{}, ErrNotFound
	}
	row, err := s.db.Queries().ReactingAgentOfRun(ctx, as.RunID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !row.AskedMessageID.Valid {
		return pgtype.UUID{}, ErrNotFound
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("read the run's asking message: %w", err)
	}
	return row.AskedMessageID, nil
}

func applyReaction(ctx context.Context, q *dbsqlc.Queries, who reacting, messageID pgtype.UUID, emoji string, on bool) (bool, error) {
	key := dbsqlc.DeleteReactionParams{MessageID: messageID, ActorKind: who.kind, ActorID: who.id, Emoji: emoji}
	if !on {
		n, err := q.DeleteReaction(ctx, key)
		if err != nil {
			return false, fmt.Errorf("remove the reaction: %w", err)
		}
		return n > 0, nil
	}
	emojis, err := q.MessageEmojis(ctx, messageID)
	if err != nil {
		return false, fmt.Errorf("read the message's reactions: %w", err)
	}
	if !slices.Contains(emojis, emoji) && len(emojis) >= maxMessageEmojis {
		return false, errTooManyEmojis
	}
	n, err := q.InsertReaction(ctx, dbsqlc.InsertReactionParams{MessageID: messageID, ActorKind: who.kind, ActorID: who.id, ActorName: who.name, Emoji: emoji})
	if err != nil {
		return false, fmt.Errorf("add the reaction: %w", err)
	}
	return n > 0, nil
}

func (s *Service) reactionTarget(ctx context.Context, by auth.Principal, messageID pgtype.UUID) (*events.Event, error) {
	q := s.db.Queries()
	row, err := q.GetMessageForReaction(ctx, messageID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read the reacted message: %w", err)
	}
	if row.InAgentChat {
		return nil, s.readsAgentChat(ctx, by, row)
	}
	if !row.InThread {
		if !row.OpenChat || !by.Superuser() && !ownsChat(by, row) {
			return nil, ErrNotFound
		}
		return nil, nil
	}
	thread, err := getThreadOfMessage(ctx, q, messageID)
	if err != nil {
		return nil, threadLookup(err)
	}
	sc, err := s.scopeOfThread(ctx, by, thread)
	if err != nil {
		return nil, err
	}
	if sc.target.Kind != KindDashboard {
		return nil, nil
	}
	live := &events.Event{
		Type:        events.TypeCommentUpdated,
		DashboardID: thread.DashboardID.String(),
		CommentID:   messageID.String(),
		PanelID:     thread.PanelID.String,
		Status:      thread.Status,
	}
	if !row.IsRoot {
		live.ParentID = thread.ID.String()
	}
	return live, nil
}

func (s *Service) readsAgentChat(ctx context.Context, by auth.Principal, row dbsqlc.GetMessageForReactionRow) error {
	if by.Role.AtLeast(auth.RoleAdmin) || row.AgentOwnerKind.String == string(by.Kind) && row.AgentOwnerID.String() == by.ID {
		return nil
	}
	if !row.AgentObservationID.Valid {
		return ErrNotFound
	}
	if _, err := s.scopeOf(ctx, by, Target{Kind: KindObservation, ID: row.AgentObservationID}); errors.Is(err, ErrTargetNotFound) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	return nil
}

func ownsChat(by auth.Principal, row dbsqlc.GetMessageForReactionRow) bool {
	id, err := db.ParseUUID(by.ID)
	return err == nil && row.ChatOwnerKind == string(by.Kind) && row.ChatOwnerID == id
}

func reactorOf(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, as Reactor) (reacting, error) {
	switch {
	case as.RunID.Valid:
		row, err := q.ReactingAgentOfRun(ctx, as.RunID)
		if errors.Is(err, pgx.ErrNoRows) {
			return reacting{}, ErrNotFound
		}
		if err != nil {
			return reacting{}, fmt.Errorf("read the agent of the run: %w", err)
		}
		if !row.ConversationID.Valid {
			return reacting{}, errOutsideRun
		}
		return reacting{kind: ReactorAgent, id: row.ID, name: row.Name, in: row.ConversationID}, nil
	case as.Agent.Kind == revisions.AssignMCP || as.Agent.Kind == revisions.AssignServiceAccount:
		return agentReactor(ctx, q, as.Agent)
	case by.Kind == auth.KindServiceAccount:
		id, err := db.ParseUUID(by.ID)
		if err != nil {
			return reacting{}, fmt.Errorf("service account id: %w", err)
		}
		return agentReactor(ctx, q, revisions.Assignee{Kind: revisions.AssignServiceAccount, ID: id})
	}
	id, err := db.ParseUUID(by.ID)
	if err != nil {
		return reacting{}, fmt.Errorf("reacting user id: %w", err)
	}
	return reacting{kind: ReactorUser, id: id, name: cmp.Or(by.Name, by.Email)}, nil
}

func agentReactor(ctx context.Context, q *dbsqlc.Queries, assignee revisions.Assignee) (reacting, error) {
	id, err := revisions.AgentOf(ctx, q, assignee)
	if err != nil {
		return reacting{}, err
	}
	name, err := q.AgentName(ctx, id)
	if err != nil {
		return reacting{}, fmt.Errorf("read the reacting agent's name: %w", err)
	}
	return reacting{kind: ReactorAgent, id: id, name: name}, nil
}

type viewer struct {
	kind string
	id   pgtype.UUID
}

func viewerOf(ctx context.Context, q *dbsqlc.Queries, by auth.Principal) (viewer, error) {
	id, err := db.ParseUUID(by.ID)
	if err != nil {
		return viewer{}, fmt.Errorf("reader id: %w", err)
	}
	if by.Kind != auth.KindServiceAccount {
		return viewer{kind: ReactorUser, id: id}, nil
	}
	agent, err := q.AgentOfAssignee(ctx, dbsqlc.AgentOfAssigneeParams{Kind: string(revisions.AssignServiceAccount), ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return viewer{}, nil
	}
	if err != nil {
		return viewer{}, fmt.Errorf("read the reader's agent: %w", err)
	}
	return viewer{kind: ReactorAgent, id: agent}, nil
}

func (s *Service) reactionsFor(ctx context.Context, by auth.Principal, ids []pgtype.UUID) (map[pgtype.UUID][]Reaction, error) {
	q := s.db.Queries()
	v, err := viewerOf(ctx, q, by)
	if err != nil {
		return nil, err
	}
	return reactionsOf(ctx, q, v, ids)
}

func reactionsOf(ctx context.Context, q *dbsqlc.Queries, v viewer, ids []pgtype.UUID) (map[pgtype.UUID][]Reaction, error) {
	rows, err := q.ListReactions(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list reactions: %w", err)
	}
	out := map[pgtype.UUID][]Reaction{}
	for _, r := range rows {
		list := out[r.MessageID]
		i := slices.IndexFunc(list, func(x Reaction) bool { return x.Emoji == r.Emoji })
		if i < 0 {
			list = append(list, Reaction{Emoji: r.Emoji})
			i = len(list) - 1
		}
		list[i].Count++
		list[i].Actors = append(list[i].Actors, ReactionActor{Kind: r.ActorKind, ID: r.ActorID.String(), Name: r.ActorName})
		if v.id.Valid && r.ActorKind == v.kind && r.ActorID == v.id {
			list[i].Mine = true
		}
		out[r.MessageID] = list
	}
	return out, nil
}

func nonNilReactions(list []Reaction) []Reaction {
	if list == nil {
		return []Reaction{}
	}
	return list
}
