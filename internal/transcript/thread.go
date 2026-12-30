package transcript

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	threaddigest "github.com/observebase/observebase/internal/conversations/digest"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/runresults"
)

const (
	threadMessages = 200
	chatDigests    = 10
	chatMessages   = 6
	chatPromptCut  = 600
	chatAnswerCut  = 1200
	lastAnswerCut  = 4000
	lastTurnAuthor = "Observer"
)

type ThreadReads interface {
	ListThreadLayerMessages(ctx context.Context, arg dbsqlc.ListThreadLayerMessagesParams) ([]dbsqlc.ListThreadLayerMessagesRow, error)
	GetChatLayerRoot(ctx context.Context, arg dbsqlc.GetChatLayerRootParams) (dbsqlc.GetChatLayerRootRow, error)
	ListChatLayerDigests(ctx context.Context, arg dbsqlc.ListChatLayerDigestsParams) ([]dbsqlc.ListChatLayerDigestsRow, error)
	ListChatLayerMessages(ctx context.Context, arg dbsqlc.ListChatLayerMessagesParams) ([]dbsqlc.ListChatLayerMessagesRow, error)
	ListPrivateChatThreads(ctx context.Context, arg dbsqlc.ListPrivateChatThreadsParams) ([]dbsqlc.ListPrivateChatThreadsRow, error)
	GetChatLayerResult(ctx context.Context, arg dbsqlc.GetChatLayerResultParams) (dbsqlc.GetChatLayerResultRow, error)
	GetLastInlineTurn(ctx context.Context, arg dbsqlc.GetLastInlineTurnParams) (dbsqlc.GetLastInlineTurnRow, error)
	GetLastShownCards(ctx context.Context, arg dbsqlc.GetLastShownCardsParams) (dbsqlc.GetLastShownCardsRow, error)
}

type PlaceRequest struct {
	ConversationID pgtype.UUID
	ThreadID       pgtype.UUID
	CauseID        pgtype.UUID
	Before         time.Time
}

type layerRow struct {
	ID         pgtype.UUID
	Kind       string
	AuthorName string
	CreatedAt  pgtype.Timestamptz
	Body       string
	Reactions  string
	Answer     string
}

func (row layerRow) text(mostBody, mostAnswer int) string {
	if row.Answer != "" {
		return objects.Cut(row.Answer, mostAnswer)
	}
	if mostBody > 0 {
		return cutKeepingAnswer(row.Body, mostBody)
	}
	return row.Body
}

var ErrNoCutoff = errors.New("a run's place needs the time its cause was written")

func ReadThread(ctx context.Context, q ThreadReads, in PlaceRequest) ([]Message, int, error) {
	if !in.ThreadID.Valid || !in.ConversationID.Valid {
		return []Message{}, 0, nil
	}
	if in.Before.IsZero() {
		return nil, 0, ErrNoCutoff
	}
	rows, err := q.ListThreadLayerMessages(ctx, dbsqlc.ListThreadLayerMessagesParams{
		ConversationID: in.ConversationID, ThreadID: in.ThreadID, CauseID: in.CauseID, Before: timestamp(in.Before), Most: threadMessages,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("read the run's thread: %w", err)
	}
	leftOut := 0
	if len(rows) > 0 {
		leftOut = int(rows[0].Total) - len(rows)
	}
	out := make([]Message, len(rows))
	for i, row := range rows {
		m := messageOf(layerRow{ID: row.ID, Kind: row.Kind, AuthorName: row.AuthorName, CreatedAt: row.CreatedAt, Body: row.Body, Reactions: row.Reactions, Answer: row.Answer}, 0, chatAnswerCut)
		if len(m.Body) > threaddigest.MaxText {
			m.Digest = cutKeepingAnswer(m.Body, threaddigest.MaxText)
		}
		out[len(rows)-1-i] = m
	}
	return out, leftOut, nil
}

func ReadChat(ctx context.Context, q ThreadReads, in PlaceRequest) (Chat, error) {
	if !in.ConversationID.Valid {
		return Chat{Digests: []Digest{}, Messages: []Message{}}, nil
	}
	if in.Before.IsZero() {
		return Chat{}, ErrNoCutoff
	}
	read := readMainChat
	if in.ThreadID.Valid {
		read = readThreadChat
	}
	chat, err := read(ctx, q, in)
	if err != nil {
		return Chat{}, err
	}
	chat.Messages, err = withShownCards(ctx, q, in, chat.Messages)
	return chat, err
}

func readMainChat(ctx context.Context, q ThreadReads, in PlaceRequest) (Chat, error) {
	rows, err := q.ListChatLayerMessages(ctx, dbsqlc.ListChatLayerMessagesParams{
		ConversationID: in.ConversationID, CauseID: in.CauseID, Before: timestamp(in.Before), Most: chatMessages,
	})
	if err != nil {
		return Chat{}, fmt.Errorf("read the run's chat: %w", err)
	}
	messages := make([]Message, len(rows))
	for i, row := range rows {
		most := chatPromptCut
		if row.Kind == "run" {
			most = chatAnswerCut
		}
		messages[len(rows)-1-i] = messageOf(layerRow(row), most, chatAnswerCut)
	}
	last, err := q.GetLastInlineTurn(ctx, dbsqlc.GetLastInlineTurnParams{ConversationID: in.ConversationID, CauseID: in.CauseID, Before: timestamp(in.Before)})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return Chat{}, fmt.Errorf("read the last turn of the run's chat: %w", err)
	default:
		body, err := lastTurnAnswer(ctx, q, in.ConversationID, last.RunID)
		if err != nil {
			return Chat{}, err
		}
		messages = withLastAnswer(messages, last, body)
	}
	threads, err := readOwnThreads(ctx, q, in)
	return Chat{Digests: threads, Messages: messages}, err
}

func readOwnThreads(ctx context.Context, q ThreadReads, in PlaceRequest) ([]Digest, error) {
	rows, err := q.ListPrivateChatThreads(ctx, dbsqlc.ListPrivateChatThreadsParams{
		ConversationID: in.ConversationID, CauseID: in.CauseID, Before: timestamp(in.Before), Most: chatDigests,
	})
	if err != nil {
		return nil, fmt.Errorf("read the threads of the run's chat: %w", err)
	}
	out := make([]Digest, 0, len(rows))
	for _, row := range slices.Backward(rows) {
		var d threaddigest.Digest
		if len(row.Digest) == 0 || json.Unmarshal(row.Digest, &d) != nil || d.V != threaddigest.Version {
			d = threaddigest.Digest{V: threaddigest.Version, Title: row.Title, Root: objects.Cut(row.Body, threaddigest.MaxText)}
		}
		thread := digestOf(uuidText(row.ID), d)
		thread.RunID, thread.State, thread.Step = uuidText(row.RunID), row.State, objects.Cut(row.Step, threaddigest.MaxText)
		out = append(out, thread)
	}
	return out, nil
}

func readThreadChat(ctx context.Context, q ThreadReads, in PlaceRequest) (Chat, error) {
	chat := Chat{Digests: []Digest{}, Messages: []Message{}}
	if in.ThreadID != in.CauseID {
		row, err := q.GetChatLayerRoot(ctx, dbsqlc.GetChatLayerRootParams{ConversationID: in.ConversationID, ID: in.ThreadID})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return Chat{}, fmt.Errorf("read the root of the run's thread: %w", err)
		default:
			root := messageOf(layerRow(row), chatPromptCut, lastAnswerCut)
			chat.Root = &root
		}
	}
	rows, err := q.ListChatLayerDigests(ctx, dbsqlc.ListChatLayerDigestsParams{
		ConversationID: in.ConversationID, ThreadID: in.ThreadID, Before: timestamp(in.Before), Most: chatDigests,
	})
	if err != nil {
		return Chat{}, fmt.Errorf("read the digests of the run's chat: %w", err)
	}
	answered := false
	for _, row := range rows {
		d, ok := layerDigest(row)
		if !ok {
			continue
		}
		if !answered && in.ThreadID == in.CauseID && d.Run != nil && d.Run.State == "succeeded" {
			answered = true
			if run, err := db.ParseUUID(d.Run.ID); err == nil {
				body, err := lastTurnAnswer(ctx, q, in.ConversationID, run)
				if err != nil {
					return Chat{}, err
				}
				if body != "" {
					chat.Messages = append(chat.Messages, Message{ID: uuidText(row.ID), Author: lastTurnAuthor, Kind: "run", CreatedAt: row.CreatedAt.Time, Body: body})
				}
			}
		}
		chat.Digests = append(chat.Digests, digestOf(uuidText(row.ID), d))
	}
	slices.Reverse(chat.Digests)
	return chat, nil
}

func layerDigest(row dbsqlc.ListChatLayerDigestsRow) (threaddigest.Digest, bool) {
	if len(row.Digest) == 0 {
		return threaddigest.Digest{Root: objects.Cut(row.Body, threaddigest.MaxText)}, true
	}
	var d threaddigest.Digest
	err := json.Unmarshal(row.Digest, &d)
	return d, err == nil && d.V == threaddigest.Version
}

func lastTurnAnswer(ctx context.Context, q ThreadReads, conversation, run pgtype.UUID) (string, error) {
	result, err := q.GetChatLayerResult(ctx, dbsqlc.GetChatLayerResultParams{RunID: run, ConversationID: conversation})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("read the result of the run's last turn: %w", err)
	}
	body := lastTurnResult(result)
	if result.KeptWithAdmins {
		return "", nil
	}
	if len(body) <= lastAnswerCut {
		return body, nil
	}
	return objects.Cut(body, lastAnswerCut) + "\n(Shortened. Read the rest with get_run and the id " + uuidText(run) + ".)", nil
}

func withLastAnswer(messages []Message, last dbsqlc.GetLastInlineTurnRow, body string) []Message {
	if body == "" {
		return messages
	}
	if at := slices.IndexFunc(messages, func(m Message) bool { return last.RunMessageID.Valid && m.ID == uuidText(last.RunMessageID) }); at >= 0 {
		messages[at].Body = body
		return messages
	}
	return append(messages, Message{ID: uuidText(last.RunID), Author: lastTurnAuthor, Kind: "run", CreatedAt: last.FinishedAt.Time, Body: body})
}

func withShownCards(ctx context.Context, q ThreadReads, in PlaceRequest, messages []Message) ([]Message, error) {
	last, err := q.GetLastShownCards(ctx, dbsqlc.GetLastShownCardsParams{ConversationID: in.ConversationID, ThreadID: in.ThreadID, CauseID: in.CauseID, Before: timestamp(in.Before)})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return messages, nil
	case err != nil:
		return nil, fmt.Errorf("read the result cards of the run's chat: %w", err)
	case last.KeptWithAdmins:
		return messages, nil
	}
	var cards []runresults.Body
	if err := json.Unmarshal(last.Cards, &cards); err != nil {
		return nil, fmt.Errorf("decode the result cards of the run's chat: %w", err)
	}
	shown := Message{ID: uuidText(last.RunID), Author: lastTurnAuthor, Kind: "run", CreatedAt: last.FinishedAt.Time, Body: cardsText(cards)}
	at := slices.IndexFunc(messages, func(m Message) bool { return m.CreatedAt.After(shown.CreatedAt) })
	if at < 0 {
		at = len(messages)
	}
	return slices.Insert(messages, at, shown), nil
}

func cardsText(cards []runresults.Body) string {
	lines := []string{"Showed the user these result cards, which is what \"this\", \"these\" or \"only ...\" in the request means:"}
	for _, c := range cards {
		lines = append(lines, fmt.Sprintf("- %s from %s, %s to %s (%s)\n  %s: %s", c.Signal, c.DatasourceUID, c.From, c.To, c.Summary, c.Language, c.Query))
	}
	return objects.Cut(strings.Join(lines, "\n"), lastAnswerCut)
}

func lastTurnResult(r dbsqlc.GetChatLayerResultRow) string {
	switch {
	case r.Answer.Valid && r.Answer.String != "":
		return r.Answer.String
	case r.ResultVersion.Valid && r.VersionSummary != "":
		return fmt.Sprintf("Saved version %d of the dashboard: %s", r.ResultVersion.Int32, r.VersionSummary)
	case r.ResultVersion.Valid:
		return fmt.Sprintf("Saved version %d of the dashboard.", r.ResultVersion.Int32)
	}
	return ""
}

func digestOf(threadID string, d threaddigest.Digest) Digest {
	out := Digest{ThreadID: threadID, Text: d.Root}
	if d.Run != nil {
		out.RunID, out.State, out.ResultKind = d.Run.ID, d.Run.State, d.Run.ResultKind
	}
	switch {
	case d.Answer != nil:
		out.Title, out.LeadingCause, out.FirstLine = d.Answer.Title, d.Answer.LeadingCause, d.Answer.FirstLine
	case d.Proposal != nil:
		out.Title = d.Proposal.Title
	}
	if d.Title != "" {
		out.Title = d.Title
	}
	return out
}

func cutKeepingAnswer(body string, most int) string {
	at := strings.LastIndex(body, "\n\n")
	if len(body) <= most || at < 0 {
		return objects.Cut(body, most)
	}
	answer := body[at:]
	if _, quoted, found := strings.Cut(answer[2:], "\n"); !found || !strings.HasPrefix(quoted, "> ") {
		return objects.Cut(body, most)
	}
	if len(answer) >= most {
		return objects.Cut(answer[2:], most)
	}
	return objects.Cut(body[:at], most-len(answer)) + answer
}

func messageOf(row layerRow, mostBody, mostAnswer int) Message {
	return Message{
		ID: uuidText(row.ID), Author: row.AuthorName, Kind: row.Kind, CreatedAt: row.CreatedAt.Time,
		Body: row.text(mostBody, mostAnswer), Reactions: row.Reactions,
	}
}

func timestamp(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: true}
}
