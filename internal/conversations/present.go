package conversations

import (
	"cmp"
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func authorsOf(messages ...*Message) []*actor.Actor {
	authors := make([]*actor.Actor, 0, 2*len(messages))
	for _, m := range messages {
		authors = append(authors, &m.Author)
		if m.ReplyTo != nil {
			authors = append(authors, &m.ReplyTo.Author)
		}
	}
	return authors
}

func resolversOf(threads ...*Thread) []*actor.Actor {
	var resolvers []*actor.Actor
	for _, t := range threads {
		if t.ResolvedBy != nil {
			resolvers = append(resolvers, t.ResolvedBy)
		}
	}
	return resolvers
}

func (s *Service) withAgents(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, actors ...*actor.Actor) error {
	return actor.Resolve(ctx, q, s.access.Sight(by), actors...)
}

func (s *Service) Get(ctx context.Context, by auth.Principal, id pgtype.UUID) (Message, error) {
	row, err := readMessage(ctx, s.db.Queries(), id)
	if err != nil {
		return Message{}, threadLookup(err)
	}
	_, sc, err := s.threadAndScope(ctx, by, row.ThreadID)
	if err != nil {
		return Message{}, err
	}
	mentions, err := s.mentionsOf(ctx, s.db.Queries(), row.ID)
	if err != nil {
		return Message{}, err
	}
	message, err := s.presentMessage(ctx, row, mentions, by, sc)
	if err != nil {
		return Message{}, err
	}
	runs, err := runsOf(ctx, s.db.Queries(), []pgtype.UUID{row.ID})
	message.Run = runs[row.ID]
	return message, err
}

func runsOf(ctx context.Context, q *dbsqlc.Queries, messageIDs []pgtype.UUID) (map[pgtype.UUID]*StartedRun, error) {
	rows, err := q.RunsOfMessages(ctx, messageIDs)
	if err != nil {
		return nil, fmt.Errorf("list the runs of messages: %w", err)
	}
	runs := make(map[pgtype.UUID]*StartedRun, len(rows))
	for _, r := range rows {
		runs[r.ThreadMessageID] = &StartedRun{ID: r.ID.String(), Status: r.Status, AssignedKind: r.AssignedKind}
	}
	return runs, nil
}

func (s *Service) presentMessage(ctx context.Context, row threadMessage, mentions []Mention, reader auth.Principal, sc scope) (Message, error) {
	quotes, err := quotesOf(ctx, s.db.Queries(), []threadMessage{row})
	if err != nil {
		return Message{}, err
	}
	message := messageOf(row, mentions, reader, sc.abilities.Comment)
	message.ReplyTo = quotes[row.ID]
	if message.CanDelete, err = s.canDeleteOne(ctx, s.db.Queries(), row, reader, sc); err != nil {
		return Message{}, err
	}
	reactions, err := s.reactionsFor(ctx, reader, []pgtype.UUID{row.ID})
	if err != nil {
		return Message{}, err
	}
	message.Reactions = reactions[row.ID]
	questions, err := s.questionsIn(ctx, reader, []pgtype.UUID{row.ID})
	if err != nil {
		return Message{}, err
	}
	message.Question = questions[row.ID]
	err = s.withAgents(ctx, s.db.Queries(), reader, authorsOf(&message)...)
	return message, err
}

func quotesOf(ctx context.Context, q *dbsqlc.Queries, rows []threadMessage) (map[pgtype.UUID]*ReplyTo, error) {
	var ids []pgtype.UUID
	for _, r := range rows {
		if r.ReplyToID.Valid {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	quoted, err := q.ListReplyQuotes(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list reply quotes: %w", err)
	}
	quotes := make(map[pgtype.UUID]*ReplyTo, len(quoted))
	for _, r := range quoted {
		quotes[r.MessageID] = replyToOf(r)
	}
	return quotes, nil
}

func (s *Service) askingAmong(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, threadIDs []pgtype.UUID) (map[pgtype.UUID]bool, error) {
	if len(threadIDs) == 0 {
		return nil, nil
	}
	found, err := q.ThreadsWithAWaitingRun(ctx, threadIDs)
	if err != nil {
		return nil, fmt.Errorf("list the threads whose agent waits for an answer: %w", err)
	}
	asking := make(map[pgtype.UUID]bool, len(found))
	for _, f := range found {
		may := f.AsksRequester && f.RequestedByKind == string(by.Kind) && f.RequestedByID.String() == by.ID
		if !f.AsksRequester {
			if may, err = s.mayAnswerAgent(ctx, by, f.AgentID); err != nil {
				return nil, err
			}
		}
		asking[f.ThreadID] = asking[f.ThreadID] || may
	}
	return asking, nil
}

func (s *Service) startedBy(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, threadID pgtype.UUID) (bool, error) {
	firsts, err := threadStarters(ctx, q, []pgtype.UUID{threadID})
	if err != nil {
		return false, err
	}
	first, ok := firsts[threadID]
	if !ok {
		return false, threadLookup(pgx.ErrNoRows)
	}
	return startedByRow(first, by), nil
}

func threadStarters(ctx context.Context, q *dbsqlc.Queries, threads []pgtype.UUID) (map[pgtype.UUID]dbsqlc.ListThreadStartersRow, error) {
	starters, err := q.ListThreadStarters(ctx, threads)
	if err != nil {
		return nil, fmt.Errorf("list the starters of threads: %w", err)
	}
	byThread := make(map[pgtype.UUID]dbsqlc.ListThreadStartersRow, len(starters))
	for _, starter := range starters {
		byThread[starter.ThreadID] = starter
	}
	return byThread, nil
}

func (s *Service) present(ctx context.Context, row threadRoot, by auth.Principal, sc scope) (Thread, error) {
	started, err := s.startedBy(ctx, s.db.Queries(), by, row.ID)
	if err != nil {
		return Thread{}, err
	}
	unread, err := s.unreadAmong(ctx, s.db.Queries(), by, []pgtype.UUID{row.ID})
	if err != nil {
		return Thread{}, err
	}
	asking, err := s.askingAmong(ctx, s.db.Queries(), by, []pgtype.UUID{row.ID})
	if err != nil {
		return Thread{}, err
	}
	thread, err := s.presentWithPanels(ctx, row, sc.rights(started))
	thread.Unread, thread.Asking = unread[row.ID], asking[row.ID]
	err = cmp.Or(err, s.withAgents(ctx, s.db.Queries(), by, resolversOf(&thread)...))
	return thread, err
}

func (s *Service) presentWithPanels(ctx context.Context, row threadRoot, r rights) (Thread, error) {
	if !row.PanelID.Valid {
		return threadOf(row, nil, r), nil
	}
	latest, err := s.dashboards.LatestVersion(ctx, row.DashboardID)
	if err != nil {
		return Thread{}, err
	}
	panels, err := s.panels(ctx, row.DashboardID, latest)
	if err != nil {
		return Thread{}, err
	}
	return threadOf(row, panels, r), nil
}
