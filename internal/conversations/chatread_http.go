package conversations

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/conversations/digest"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/revisions"
)

type chatMessagesJSON struct {
	ChatID     string            `json:"chat_id"`
	ReadOnly   bool              `json:"read_only"`
	Messages   []chatMessageJSON `json:"messages"`
	NextCursor *string           `json:"next_cursor"`
	TotalCount *int              `json:"total_count"`
	QueuedTurn any               `json:"queued_turn"`
}

type chatMessageJSON struct {
	ID        string                  `json:"id"`
	ChatID    string                  `json:"chat_id"`
	Kind      string                  `json:"kind"`
	Body      string                  `json:"body"`
	Actor     actor.JSON              `json:"actor"`
	CreatedAt string                  `json:"created_at"`
	EditedAt  *string                 `json:"edited_at"`
	Context   any                     `json:"context"`
	Wake      *ChatMessageWake        `json:"wake"`
	RunNow    bool                    `json:"run_now"`
	Automated *automatedRunJSON       `json:"automated"`
	Run       *chatMessageRunJSON     `json:"run"`
	Thread    *chatMessageThreadJSON  `json:"thread"`
	Threads   []chatThreadRunJSON     `json:"threads"`
	Result    *threadResultRef        `json:"result"`
	Opens     *string                 `json:"opens_thread"`
	Reactions []reactionJSON          `json:"reactions"`
	Question  *revisions.QuestionView `json:"question"`
}

type chatThreadRunJSON struct {
	ThreadID   string   `json:"thread_id"`
	Title      *string  `json:"title"`
	Request    string   `json:"request"`
	RunID      string   `json:"run_id"`
	ParentID   *string  `json:"parent_id"`
	Kind       string   `json:"kind"`
	State      string   `json:"state"`
	Step       *string  `json:"step"`
	ResolvedAt *string  `json:"resolved_at"`
	StartedAt  *string  `json:"started_at"`
	FinishedAt *string  `json:"finished_at"`
	CostUSD    *float64 `json:"cost_usd"`
	Result     *string  `json:"result"`
}

type automatedRunJSON struct {
	Trigger      string  `json:"trigger"`
	State        *string `json:"state"`
	ResultHidden bool    `json:"result_hidden"`
}

type chatMessageRunJSON struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	State string `json:"state"`
}

type chatMessageThreadJSON struct {
	Replies     int            `json:"replies"`
	LastReplyAt *string        `json:"last_reply_at"`
	ResolvedAt  *string        `json:"resolved_at"`
	Digest      *digest.Digest `json:"digest"`
	QueuedTurn  any            `json:"queued_turn"`
	Question    *questionJSON  `json:"question"`
}

type questionJSON struct {
	Agent responderJSON `json:"agent"`
	Text  string        `json:"text"`
}

func (th *Threads) chatMessages(c *gin.Context) {
	id, err := db.ParseUUID(c.Param("id"))
	if err != nil {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", revisions.ErrChatNotFound.Error())
		return
	}
	page, ok := httpapi.PageParamsUpTo(c, DefaultChatMessages, MaxChatMessages)
	if !ok {
		return
	}
	thread, ok := optionalThreadParam(c)
	if !ok {
		return
	}
	read, err := th.service.ChatThreadMessages(c.Request.Context(), httpapi.Caller(c), id, thread, page.Limit, page.Cursor)
	switch {
	case errors.Is(err, revisions.ErrChatNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", err.Error())
		return
	case errors.Is(err, ErrInvalidCursor):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return
	case err != nil:
		th.fail(c, "read chat messages", err)
		return
	}
	c.JSON(http.StatusOK, NewChatMessagesJSON(read))
}

func optionalThreadParam(c *gin.Context) (pgtype.UUID, bool) {
	raw, present := c.GetQuery("thread_id")
	if !present {
		return pgtype.UUID{}, true
	}
	thread, err := db.ParseUUID(raw)
	if err != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "thread_id must be a UUID")
		return pgtype.UUID{}, false
	}
	return thread, true
}

func NewChatMessagesJSON(p ChatMessagesPage) any {
	out := chatMessagesJSON{ChatID: p.ChatID, ReadOnly: p.ReadOnly, Messages: make([]chatMessageJSON, 0, len(p.Messages)), NextCursor: httpapi.OptionalString(p.NextCursor), TotalCount: p.Total}
	if p.QueuedTurn != nil {
		out.QueuedTurn = p.QueuedTurn.JSON()
	}
	for _, m := range p.Messages {
		j := chatMessageJSON{
			ID: m.ID, ChatID: m.ChatID, Kind: m.Kind, Body: m.Body, Actor: m.Author.JSON(), CreatedAt: httpapi.FormatTime(m.CreatedAt),
			EditedAt: formatOptional(m.EditedAt), Context: m.Context, Wake: m.Wake, RunNow: m.RunNow, Threads: threadRunsJSON(m.Threads), Result: m.Result, Opens: m.Opens, Reactions: newReactionsJSON(m.Reactions), Question: m.Question,
		}
		if a := m.Automated; a != nil {
			j.Automated = &automatedRunJSON{Trigger: a.Trigger, State: httpapi.OptionalString(a.State), ResultHidden: a.ResultHidden}
		}
		if m.Run != nil {
			j.Run = &chatMessageRunJSON{ID: m.Run.ID, Kind: m.Run.Kind, State: m.Run.State}
		}
		if m.Thread != nil {
			j.Thread = &chatMessageThreadJSON{
				Replies: m.Thread.Replies, LastReplyAt: formatOptional(m.Thread.LastReplyAt), ResolvedAt: formatOptional(m.Thread.ResolvedAt), Digest: m.Thread.Digest,
			}
			if m.Thread.QueuedTurn != nil {
				j.Thread.QueuedTurn = m.Thread.QueuedTurn.JSON()
			}
			if q := m.Thread.Question; q != nil {
				j.Thread.Question = &questionJSON{Agent: responderJSON{Kind: q.Agent.Kind, ID: q.Agent.ID, Name: q.Agent.Name}, Text: q.Text}
			}
		}
		out.Messages = append(out.Messages, j)
	}
	return out
}

func threadRunsJSON(threads []ChatThreadRun) []chatThreadRunJSON {
	out := make([]chatThreadRunJSON, len(threads))
	for i, t := range threads {
		out[i] = chatThreadRunJSON{
			ThreadID: t.ThreadID, Title: httpapi.OptionalString(t.Title), Request: t.Request, RunID: t.RunID, ParentID: httpapi.OptionalString(t.ParentID), Kind: t.Kind, State: t.State, Step: httpapi.OptionalString(t.Step),
			ResolvedAt: formatOptional(t.ResolvedAt), StartedAt: formatOptional(t.StartedAt), FinishedAt: formatOptional(t.FinishedAt), CostUSD: t.CostUSD, Result: httpapi.OptionalString(t.Result),
		}
	}
	return out
}

func formatOptional(t *time.Time) *string {
	if t == nil {
		return nil
	}
	at := httpapi.FormatTime(*t)
	return &at
}
