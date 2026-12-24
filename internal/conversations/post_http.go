package conversations

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/revisions"
)

type postMessageRequest struct {
	Body      string  `json:"body"`
	ThreadID  *string `json:"thread_id"`
	Kind      *string `json:"kind"`
	BlockID   *string `json:"block_id"`
	ReplyToID *string `json:"reply_to_id"`
	To        string  `json:"to"`
	ClientID  *string `json:"client_id"`
	TimeZone  *string `json:"time_zone"`
	Model     *string `json:"model"`
	Effort    *string `json:"effort"`

	Agent   *agentRefJSON          `json:"agent"`
	Context []revisions.ContextRef `json:"context"`
}

type postedJSON struct {
	ChatID         string          `json:"chat_id"`
	MessageID      string          `json:"message_id"`
	ThreadID       *string         `json:"thread_id"`
	To             string          `json:"to"`
	Run            *startedRunJSON `json:"run"`
	RunRefusal     *runRefusalJSON `json:"run_refusal"`
	Replayed       bool            `json:"replayed"`
	ContextDropped int             `json:"context_dropped,omitempty"`
	Delivery       *string         `json:"delivery"`
	Agent          *responderJSON  `json:"agent"`
}

var errInvalidPostThread = errors.New("thread_id must be a UUID")

func ParsePostThread(raw *string) (pgtype.UUID, error) {
	if raw == nil {
		return pgtype.UUID{}, nil
	}
	id, err := db.ParseUUID(*raw)
	if err != nil {
		return pgtype.UUID{}, errInvalidPostThread
	}
	return id, nil
}

func (th *Threads) postMessage(c *gin.Context) {
	chatID, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req postMessageRequest
	if !httpapi.DecodeBody(c, &req, maxCommentRequestBytes) {
		return
	}
	threadID, err := ParsePostThread(req.ThreadID)
	if err != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	to, err := ParseTo(req.To)
	if err != nil {
		th.fail(c, "post message", err)
		return
	}
	clientID, err := ParseClientID(req.ClientID)
	if err != nil {
		th.fail(c, "post message", err)
		return
	}
	agent, err := parseAgentRef(req.Agent)
	if err != nil {
		th.fail(c, "post message", err)
		return
	}
	in := PostInput{
		ChatID: chatID, ThreadID: threadID, Body: req.Body, Kind: req.Kind, BlockID: req.BlockID, ReplyToID: req.ReplyToID,
		To: to, ClientID: clientID, Model: req.Model, Effort: req.Effort, TimeZone: req.TimeZone, Context: req.Context, Agent: agent,
	}
	posted, err := th.asks.Post(c.Request.Context(), httpapi.Caller(c), in)
	if err != nil {
		th.failPost(c, err)
		return
	}
	status := http.StatusCreated
	if posted.Replayed {
		status = http.StatusOK
	}
	c.JSON(status, NewPostedJSON(posted))
}

func (th *Threads) failPost(c *gin.Context, err error) {
	if errors.Is(err, revisions.ErrAssigneeUnavailable) {
		reply, _ := revisions.ReplyFor(err)
		httpapi.AbortError(c, reply.Status, reply.Code, reply.Message)
		return
	}
	var start *StartFailure
	if errors.As(err, &start) {
		if reply := revisions.StartReplyFor(start.Err); reply.Status != http.StatusInternalServerError {
			httpapi.AbortError(c, reply.Status, reply.Code, reply.Message)
			return
		}
	}
	th.fail(c, "post message", err)
}

func NewPostedJSON(p Posted) any {
	out := postedJSON{ChatID: p.ChatID, MessageID: p.MessageID, ThreadID: httpapi.OptionalString(p.ThreadID), To: string(p.To), Replayed: p.Replayed, ContextDropped: p.ContextDropped}
	if p.Run != nil {
		out.Run = &startedRunJSON{ID: p.Run.ID, Status: p.Run.Status, AssignedKind: p.Run.AssignedKind}
	}
	if p.Refusal != nil {
		out.RunRefusal = &runRefusalJSON{Code: p.Refusal.Code, Message: p.Refusal.Message}
	}
	out.Delivery = httpapi.OptionalString(p.Delivery)
	if p.Agent != nil {
		out.Agent = &responderJSON{Kind: p.Agent.Kind, ID: p.Agent.ID, Name: p.Agent.Name}
	}
	return out
}
