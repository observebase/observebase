package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type threadHome struct {
	conversation pgtype.UUID
	root         pgtype.UUID
}

func homeOf(ctx context.Context, q *dbsqlc.Queries, thread pgtype.UUID) (threadHome, error) {
	conversation, err := q.GetThreadConversation(ctx, thread)
	if err != nil {
		return threadHome{}, fmt.Errorf("read the conversation of thread: %w", err)
	}
	return threadHome{conversation: conversation, root: thread}, nil
}

func (sc scope) conversationSubject() (string, pgtype.UUID) {
	switch {
	case sc.target.Kind == KindAnnotation && !sc.dashboard.Valid:
		return "home", pgtype.UUID{}
	case sc.target.Kind == KindAnnotation:
		return string(KindDashboard), sc.dashboard
	}
	return string(sc.target.Kind), sc.target.ID
}

func sharedConversation(ctx context.Context, q *dbsqlc.Queries, sc scope) (pgtype.UUID, error) {
	kind, id := sc.conversationSubject()
	return subject.OpenShared(ctx, q, subject.Kind(kind), id)
}

type newThread struct {
	dashboardID      pgtype.UUID
	dashboardVersion pgtype.Int4
	panelID          pgtype.Text
	annotationID     pgtype.UUID
	observationID    pgtype.UUID
	proposalID       pgtype.UUID
	anchor           []byte
	blockID          pgtype.UUID
}

func isTopLevel(t threadRoot) bool {
	return t.Page
}

func (t newThread) onPage() bool {
	return t.observationID.Valid && t.anchor == nil && !t.blockID.Valid
}

func openThread(ctx context.Context, q *dbsqlc.Queries, sc scope, params newThread, author actor.Actor) (openedThread, error) {
	stamp, err := q.NewMessageStamp(ctx)
	if err != nil {
		return openedThread{}, fmt.Errorf("stamp thread: %w", err)
	}
	conversation, err := sharedConversation(ctx, q, sc)
	if err != nil {
		return openedThread{}, err
	}
	if params.onPage() {
		return openPage(ctx, q, conversation, stamp, author)
	}
	row := threadRoot{
		ID: stamp.ID, Status: StatusOpen, CreatedAt: stamp.At, UpdatedAt: stamp.At,
		DashboardID: params.dashboardID, DashboardVersion: params.dashboardVersion, PanelID: params.panelID, AnnotationID: params.annotationID,
		ObservationID: params.observationID, ProposalID: params.proposalID, Anchor: params.anchor, BlockID: params.blockID,
	}
	return openedThread{row: row, home: threadHome{conversation: conversation, root: row.ID}, created: true}, nil
}

func openPage(ctx context.Context, q *dbsqlc.Queries, conversation pgtype.UUID, stamp dbsqlc.NewMessageStampRow, author actor.Actor) (openedThread, error) {
	cols, err := author.Columns()
	if err != nil {
		return openedThread{}, err
	}
	inserted, err := q.InsertPageRoot(ctx, dbsqlc.InsertPageRootParams{
		ID: stamp.ID, ConversationID: conversation, AuthorKind: cols.Kind, AuthorID: cols.ID, AuthorName: cols.Name,
		Origin: cols.Origin, OriginClient: cols.Client, CreatedAt: stamp.At,
	})
	if err != nil {
		return openedThread{}, fmt.Errorf("open the page discussion: %w", err)
	}
	root, err := q.GetPageRoot(ctx, conversation)
	if err != nil {
		return openedThread{}, fmt.Errorf("read the page discussion: %w", err)
	}
	row, err := getThread(ctx, q, root)
	if err != nil {
		return openedThread{}, fmt.Errorf("read the page discussion: %w", err)
	}
	return openedThread{row: row, home: threadHome{conversation: conversation, root: root}, created: inserted == 1}, nil
}

func (o openedThread) firstMessage(m newMessage) newMessage {
	m.threadID = o.row.ID
	if !o.row.Page {
		m.id, m.createdAt, m.opening = o.row.ID, o.row.CreatedAt, &o
	}
	return m
}

type newMessage struct {
	id        pgtype.UUID
	threadID  pgtype.UUID
	body      string
	createdAt pgtype.Timestamptz
	refs      messageRefs
	clientID  pgtype.UUID
	opening   *openedThread
}

type openedThread struct {
	row     threadRoot
	home    threadHome
	created bool
}

func writeMessage(ctx context.Context, q *dbsqlc.Queries, author actor.Actor, email string, m newMessage) (threadMessage, error) {
	cols, err := author.Columns()
	if err != nil {
		return threadMessage{}, err
	}
	home, err := m.home(ctx, q)
	if err != nil {
		return threadMessage{}, err
	}
	if m, err = m.stamped(ctx, q); err != nil {
		return threadMessage{}, err
	}
	in, err := m.insertParams(cols, email, home)
	if err != nil {
		return threadMessage{}, err
	}
	if _, err = q.InsertThreadMessage(ctx, in); errors.Is(err, pgx.ErrNoRows) {
		return threadMessage{}, errReplayed
	} else if err != nil {
		return threadMessage{}, fmt.Errorf("create message: %w", err)
	}
	touch := dbsqlc.TouchThreadParams{At: m.createdAt, RootID: home.root, ConversationID: home.conversation}
	if m.opening != nil {
		touch.RootID = pgtype.UUID{}
	}
	if err := q.TouchThread(ctx, touch); err != nil {
		return threadMessage{}, fmt.Errorf("touch conversation: %w", err)
	}
	return readMessage(ctx, q, m.id)
}

func (m newMessage) stamped(ctx context.Context, q *dbsqlc.Queries) (newMessage, error) {
	if m.id.Valid && m.createdAt.Valid {
		return m, nil
	}
	stamp, err := q.NewMessageStamp(ctx)
	if err != nil {
		return newMessage{}, fmt.Errorf("stamp message: %w", err)
	}
	m.id, m.createdAt = stamp.ID, stamp.At
	return m, nil
}

func (m newMessage) insertParams(cols actor.Columns, email string, home threadHome) (dbsqlc.InsertThreadMessageParams, error) {
	refs, err := m.refsJSON()
	if err != nil {
		return dbsqlc.InsertThreadMessageParams{}, err
	}
	in := dbsqlc.InsertThreadMessageParams{
		ID: m.id, ConversationID: home.conversation, ThreadID: home.root, ReplyToID: m.refs.replyTo,
		AuthorKind: cols.Kind, AuthorID: cols.ID, AuthorName: cols.Name, AuthorEmail: pgtype.Text{String: email, Valid: email != ""},
		Origin: cols.Origin, OriginClient: cols.Client, Body: m.body, Refs: refs,
		ClientID: pgtype.Text{String: m.clientID.String(), Valid: m.clientID.Valid}, CreatedAt: m.createdAt,
	}
	if m.opening != nil {
		in.ThreadID = pgtype.UUID{}
		in.DashboardID, in.DashboardVersion = m.opening.row.DashboardID, m.opening.row.DashboardVersion
	}
	return in, nil
}

func (m newMessage) home(ctx context.Context, q *dbsqlc.Queries) (threadHome, error) {
	if m.opening != nil {
		return m.opening.home, nil
	}
	return homeOf(ctx, q, m.threadID)
}

func (m newMessage) refsJSON() ([]byte, error) {
	refs := map[string]any{}
	anchor := map[string]any{}
	if m.opening != nil {
		var err error
		if anchor, err = rootAnchor(m.opening.row); err != nil {
			return nil, err
		}
	}
	switch {
	case len(anchor) > 0:
		refs["anchor"] = anchor
	case m.refs.block.Valid:
		refs["anchor"] = map[string]any{"block_id": m.refs.block.String()}
	}
	return json.Marshal(refs)
}

func rootAnchor(t threadRoot) (map[string]any, error) {
	anchor := map[string]any{}
	if t.Anchor != nil {
		if err := json.Unmarshal(t.Anchor, &anchor); err != nil {
			return nil, fmt.Errorf("decode thread anchor: %w", err)
		}
	}
	if t.PanelID.Valid {
		anchor["panel_id"] = t.PanelID.String
	}
	if t.BlockID.Valid {
		anchor["block_id"] = t.BlockID.String()
	}
	if t.AnnotationID.Valid {
		anchor["annotation_id"] = t.AnnotationID.String()
	}
	return anchor, nil
}

type runReply struct {
	thread threadRoot
	author actor.Actor
	run    pgtype.UUID
	body   string
}

func writeRunReply(ctx context.Context, q *dbsqlc.Queries, r runReply) (threadMessage, error) {
	cols, err := r.author.Columns()
	if err != nil {
		return threadMessage{}, err
	}
	home, err := homeOf(ctx, q, r.thread.ID)
	if err != nil {
		return threadMessage{}, err
	}
	id, err := insertRunMessage(ctx, q, home, cols, r.run, r.body)
	if err != nil {
		return threadMessage{}, err
	}
	return readMessage(ctx, q, id)
}

func insertRunMessage(ctx context.Context, q *dbsqlc.Queries, home threadHome, author actor.Columns, run pgtype.UUID, body string) (pgtype.UUID, error) {
	stamp, err := q.NewMessageStamp(ctx)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("stamp message: %w", err)
	}
	at, err := q.InsertRunReplyMessage(ctx, dbsqlc.InsertRunReplyMessageParams{
		ID: stamp.ID, ConversationID: home.conversation, ThreadID: home.root, RunID: run,
		AuthorKind: author.Kind, AuthorID: author.ID, AuthorName: author.Name, Origin: author.Origin, OriginClient: author.Client, Body: body,
	})
	if err != nil {
		return pgtype.UUID{}, err
	}
	if err := q.TouchThread(ctx, dbsqlc.TouchThreadParams{At: at, RootID: home.root, ConversationID: home.conversation}); err != nil {
		return pgtype.UUID{}, fmt.Errorf("touch conversation: %w", err)
	}
	if err := notifyStored(ctx, q, home.conversation, stamp.ID, home.root); err != nil {
		return pgtype.UUID{}, err
	}
	return stamp.ID, nil
}

func writeEdit(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, body string) (threadMessage, error) {
	if err := q.EditMessageBody(ctx, dbsqlc.EditMessageBodyParams{ID: id, Body: body}); err != nil {
		return threadMessage{}, fmt.Errorf("edit message: %w", err)
	}
	return readMessage(ctx, q, id)
}

func writeAgent(ctx context.Context, q *dbsqlc.Queries, params dbsqlc.SetThreadRootAgentParams) error {
	row, err := getThread(ctx, q, params.ID)
	if err != nil {
		return err
	}
	if isTopLevel(row) && params.AgentOff {
		params = dbsqlc.SetThreadRootAgentParams{ID: params.ID}
	}
	return q.SetThreadRootAgent(ctx, params)
}

func deleteThread(ctx context.Context, q *dbsqlc.Queries, thread pgtype.UUID) error {
	return q.DeleteThreadMessages(ctx, thread)
}

type threadMessage = dbsqlc.ReadThreadMessagesRow

type listedMessage struct {
	ThreadMessage threadMessage
	Thread        threadRoot
}

func readMessages(ctx context.Context, q *dbsqlc.Queries, ids []pgtype.UUID) ([]threadMessage, error) {
	rows, err := q.ReadThreadMessages(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read messages: %w", err)
	}
	return rows, nil
}

func readMessage(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (threadMessage, error) {
	rows, err := q.ReadThreadMessages(ctx, []pgtype.UUID{id})
	if err != nil {
		return threadMessage{}, fmt.Errorf("read message: %w", err)
	}
	if len(rows) == 0 {
		return threadMessage{}, pgx.ErrNoRows
	}
	return rows[0], nil
}

func readMessageByClient(ctx context.Context, q *dbsqlc.Queries, kind string, author pgtype.UUID, client pgtype.UUID) (threadMessage, error) {
	id, err := q.ThreadMessageIDByClient(ctx, dbsqlc.ThreadMessageIDByClientParams{AuthorKind: kind, AuthorID: author, ClientID: client.String()})
	if err != nil {
		return threadMessage{}, err
	}
	return readMessage(ctx, q, id)
}

func readThreadMessages(ctx context.Context, q *dbsqlc.Queries, params dbsqlc.ListThreadMessageIDsParams) ([]listedMessage, error) {
	found, err := q.ListThreadMessageIDs(ctx, params)
	if err != nil {
		return nil, err
	}
	ids := make([]pgtype.UUID, len(found))
	threadIDs := make([]pgtype.UUID, 0, len(found))
	for i, f := range found {
		ids[i] = f.MessageID
		threadIDs = append(threadIDs, f.ThreadID)
	}
	threads, err := threadsByID(ctx, q, threadIDs)
	if err != nil {
		return nil, err
	}
	rows, err := readMessages(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[pgtype.UUID]threadMessage, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	out := make([]listedMessage, 0, len(found))
	for _, f := range found {
		row, ok := byID[f.MessageID]
		thread, found := threads[f.ThreadID]
		if ok && found {
			out = append(out, listedMessage{ThreadMessage: row, Thread: thread})
		}
	}
	return out, nil
}
