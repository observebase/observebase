package conversations

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/revisions"
)

type ListQuery struct {
	Target  Target
	Status  string
	PanelID string
	Limit   int
	Cursor  string

	WithAnswers bool
}

type Page struct {
	Threads    []Thread
	Messages   []Message
	Next       string
	CanComment bool
}

func listParams(in ListQuery) (dbsqlc.ListThreadMessageIDsParams, error) {
	params := dbsqlc.ListThreadMessageIDsParams{RowLimit: httpapi.Int32(in.Limit + 1)}
	switch in.Target.Kind {
	case KindDashboard:
		params.DashboardID = in.Target.ID
	case KindAnnotation:
		params.AnnotationID = in.Target.ID
	case KindObservation:
		params.ObservationID = in.Target.ID
	case KindProposal:
		params.ProposalID = in.Target.ID
	}
	switch in.Status {
	case StatusOpen, StatusResolved:
		params.Status = pgtype.Text{String: in.Status, Valid: true}
	case StatusAll, "":
	default:
		return params, &InvalidInputError{Code: CodeInvalidStatus, Message: "status must be open, resolved or all"}
	}
	if in.PanelID != "" {
		if err := checkPanelID(in.PanelID); err != nil {
			return params, err
		}
		params.PanelID = pgtype.Text{String: in.PanelID, Valid: true}
	}
	after, ok := httpapi.DecodeTimeCursor(in.Cursor)
	if !ok {
		return params, dashboards.ErrInvalidCursor
	}
	if after != nil {
		params.CursorCreatedAt = pgtype.Timestamptz{Time: after.Time, Valid: true}
		params.CursorID = after.ID
	}
	return params, nil
}

func (s *Service) List(ctx context.Context, by auth.Principal, in ListQuery) (Page, error) {
	sc, err := s.scopeOf(ctx, by, in.Target)
	if err != nil {
		return Page{}, err
	}
	in.Target = sc.target
	params, err := listParams(in)
	if err != nil {
		return Page{}, err
	}
	rows, err := readThreadMessages(ctx, s.db.Queries(), params)
	if err != nil {
		return Page{}, fmt.Errorf("list thread messages: %w", err)
	}
	page := Page{CanComment: sc.abilities.Comment, Threads: []Thread{}, Messages: []Message{}}
	if len(rows) > in.Limit {
		rows = rows[:in.Limit]
		last := rows[in.Limit-1].ThreadMessage
		page.Next = httpapi.EncodeTimeCursor(last.CreatedAt.Time, last.ID.String())
	}
	return s.presentPage(ctx, by, sc, rows, in.WithAnswers, page)
}

func (s *Service) presentPage(ctx context.Context, by auth.Principal, sc scope, rows []listedMessage, withAnswers bool, page Page) (Page, error) {
	if len(rows) == 0 {
		return page, nil
	}
	latestPanels, err := s.latestPanels(ctx, sc)
	if err != nil {
		return Page{}, err
	}
	pd, err := s.pageDataOf(ctx, by, sc, rows)
	if err != nil {
		return Page{}, err
	}
	if withAnswers {
		if pd.answers, err = s.answersOf(ctx, by, messagesOf(rows)); err != nil {
			return Page{}, fmt.Errorf("read the answers of the page's runs: %w", err)
		}
	}
	seen := map[pgtype.UUID]bool{}
	for _, r := range rows {
		if !seen[r.Thread.ID] {
			seen[r.Thread.ID] = true
			thread := threadOf(r.Thread, latestPanels, sc.rights(pd.started[r.Thread.ID]))
			thread.Unread, thread.Asking = pd.unread[r.Thread.ID], pd.asking[r.Thread.ID]
			page.Threads = append(page.Threads, thread)
		}
		message := messageOf(r.ThreadMessage, pd.mentions[r.ThreadMessage.ID], by, sc.abilities.Comment)
		message.CanDelete = mayDelete(r.ThreadMessage, by, sc, r.ThreadMessage.IsRoot && pd.others[r.Thread.ID])
		message.ReplyTo = pd.quotes[r.ThreadMessage.ID]
		message.Run = pd.runs[r.ThreadMessage.ID]
		message.Answer = answerOf(pd.answers, r.ThreadMessage)
		message.Reactions = pd.reactions[r.ThreadMessage.ID]
		message.Question = pd.questions[r.ThreadMessage.ID]
		page.Messages = append(page.Messages, message)
	}
	return page, s.withAgents(ctx, s.db.Queries(), by, append(authorsOf(pointers(page.Messages)...), resolversOf(pointers(page.Threads)...)...)...)
}

func pointers[T any](items []T) []*T {
	out := make([]*T, len(items))
	for i := range items {
		out[i] = &items[i]
	}
	return out
}

type pageData struct {
	mentions  map[pgtype.UUID][]Mention
	quotes    map[pgtype.UUID]*ReplyTo
	others    map[pgtype.UUID]bool
	runs      map[pgtype.UUID]*StartedRun
	started   map[pgtype.UUID]bool
	unread    map[pgtype.UUID]bool
	asking    map[pgtype.UUID]bool
	answers   map[pgtype.UUID]Answer
	reactions map[pgtype.UUID][]Reaction
	questions map[pgtype.UUID]*revisions.QuestionView
}

func (s *Service) pageDataOf(ctx context.Context, by auth.Principal, sc scope, rows []listedMessage) (pageData, error) {
	ids := make([]pgtype.UUID, len(rows))
	messageRows := make([]threadMessage, len(rows))
	for i, r := range rows {
		ids[i] = r.ThreadMessage.ID
		messageRows[i] = r.ThreadMessage
	}
	var pd pageData
	var err error
	if pd.mentions, err = s.mentionsByMessage(ctx, s.db.Queries(), ids); err != nil {
		return pageData{}, err
	}
	if pd.quotes, err = quotesOf(ctx, s.db.Queries(), messageRows); err != nil {
		return pageData{}, err
	}
	if pd.others, err = s.otherAuthorsOnPage(ctx, by, sc, rows); err != nil {
		return pageData{}, err
	}
	if pd.runs, err = runsOf(ctx, s.db.Queries(), ids); err != nil {
		return pageData{}, err
	}
	if pd.started, err = s.startedAmong(ctx, s.db.Queries(), by, rows); err != nil {
		return pageData{}, err
	}
	if pd.unread, err = s.unreadAmong(ctx, s.db.Queries(), by, threadIDsOf(rows)); err != nil {
		return pageData{}, err
	}
	if pd.asking, err = s.askingAmong(ctx, s.db.Queries(), by, threadIDsOf(rows)); err != nil {
		return pageData{}, err
	}
	if pd.reactions, err = s.reactionsFor(ctx, by, ids); err != nil {
		return pageData{}, err
	}
	if pd.questions, err = s.questionsIn(ctx, by, ids); err != nil {
		return pageData{}, err
	}
	return pd, nil
}

type CommentRevision struct {
	ID     string
	Status string
}

func (s *Service) latestRevisions(ctx context.Context, commentIDs []string) (map[string]*CommentRevision, error) {
	if len(commentIDs) == 0 {
		return nil, nil
	}
	ids := make([]pgtype.UUID, len(commentIDs))
	for i, raw := range commentIDs {
		id, err := db.ParseUUID(raw)
		if err != nil {
			return nil, fmt.Errorf("comment id: %w", err)
		}
		ids[i] = id
	}
	rows, err := s.db.Queries().LatestRunsForComments(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("latest agent requests for comments: %w", err)
	}
	byComment := make(map[string]*CommentRevision, len(rows))
	for _, r := range rows {
		byComment[r.CommentID.String()] = &CommentRevision{ID: r.ID.String(), Status: r.Status}
	}
	return byComment, nil
}

func threadIDsOf(rows []listedMessage) []pgtype.UUID {
	ids := make([]pgtype.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.Thread.ID)
	}
	return ids
}

func (s *Service) startedAmong(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, rows []listedMessage) (map[pgtype.UUID]bool, error) {
	firsts, err := threadStarters(ctx, q, threadIDsOf(rows))
	if err != nil {
		return nil, fmt.Errorf("list the first messages of threads: %w", err)
	}
	started := make(map[pgtype.UUID]bool, len(firsts))
	for thread, first := range firsts {
		started[thread] = startedByRow(first, by)
	}
	return started, nil
}
