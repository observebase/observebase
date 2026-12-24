package a2a

import (
	"encoding/json"
	"time"
)

const (
	SchemaRunInput   = "run_input.v1"
	SchemaMCPSession = "mcp_session.v1"
)

type Session struct {
	URL       string    `json:"url"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Handoff struct {
	ThreadID string
	Cause    string
	RunInput json.RawMessage
	Session  Session
	Push     *Push
}

func (h Handoff) Message() Message {
	return Message{
		ContextID: h.ThreadID,
		Text:      h.Cause,
		Data: []Data{
			{Schema: SchemaRunInput, Value: h.RunInput},
			{Schema: SchemaMCPSession, Value: Session{URL: h.Session.URL, Token: h.Session.Token, ExpiresAt: h.Session.ExpiresAt.UTC()}},
		},
		Push: h.Push,
	}
}
