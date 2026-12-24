package conversations

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/revisions"
)

type agentRefJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type responderJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type chatResponderJSON struct {
	ChatID    string         `json:"chat_id"`
	ReadOnly  bool           `json:"read_only"`
	Responder *responderJSON `json:"responder"`
}

type setResponderRequest struct {
	Responder json.RawMessage `json:"responder"`
}

func responderOf(raw json.RawMessage) (*AgentRef, error) {
	if len(raw) == 0 {
		return nil, errInvalidResponder
	}
	var ref *agentRefJSON
	if err := json.Unmarshal(raw, &ref); err != nil {
		return nil, errInvalidResponder
	}
	return parseAgentRef(ref)
}

func parseAgentRef(raw *agentRefJSON) (*AgentRef, error) {
	if raw == nil {
		return nil, nil
	}
	id, err := db.ParseUUID(raw.ID)
	if err != nil {
		return nil, errInvalidResponder
	}
	return &AgentRef{Kind: raw.Kind, ID: id}, nil
}

func newChatResponderJSON(r ChatResponder) chatResponderJSON {
	out := chatResponderJSON{ChatID: r.ChatID, ReadOnly: r.ReadOnly}
	if r.Responder != nil {
		out.Responder = &responderJSON{Kind: r.Responder.Kind, ID: r.Responder.ID, Name: r.Responder.Name}
	}
	return out
}

func (th *Threads) chatResponder(c *gin.Context) {
	got, err := th.service.ChatResponder(c.Request.Context(), httpapi.Caller(c), c.Param("id"))
	if err != nil {
		th.failResponder(c, "read chat responder", err)
		return
	}
	c.JSON(http.StatusOK, newChatResponderJSON(got))
}

func (th *Threads) setChatResponder(c *gin.Context) {
	var req setResponderRequest
	if !httpapi.DecodeBody(c, &req, maxCommentRequestBytes) {
		return
	}
	ref, err := responderOf(req.Responder)
	if err != nil {
		th.failResponder(c, "set chat responder", err)
		return
	}
	got, err := th.service.SetChatResponder(c.Request.Context(), httpapi.Caller(c), c.Param("id"), ref)
	if err != nil {
		th.failResponder(c, "set chat responder", err)
		return
	}
	c.JSON(http.StatusOK, newChatResponderJSON(got))
}

func (th *Threads) failResponder(c *gin.Context, action string, err error) {
	if errors.Is(err, objects.ErrNotFound) {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", revisions.ErrChatNotFound.Error())
		return
	}
	if reply, known := revisions.ReplyFor(err); known {
		httpapi.AbortError(c, reply.Status, reply.Code, reply.Message)
		return
	}
	th.fail(c, action, err)
}
