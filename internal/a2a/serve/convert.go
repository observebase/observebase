package serve

import (
	"encoding/json"
	"strings"
	"time"

	wire "github.com/a2aproject/a2a-go/v2/a2a"

	"github.com/observebase/observebase/internal/a2a"
)

const schemaKey = "schema"

var wireStates = map[a2a.State]wire.TaskState{
	a2a.StateSubmitted:     wire.TaskStateSubmitted,
	a2a.StateWorking:       wire.TaskStateWorking,
	a2a.StateInputRequired: wire.TaskStateInputRequired,
	a2a.StateAuthRequired:  wire.TaskStateAuthRequired,
	a2a.StateCompleted:     wire.TaskStateCompleted,
	a2a.StateFailed:        wire.TaskStateFailed,
	a2a.StateRejected:      wire.TaskStateRejected,
	a2a.StateCanceled:      wire.TaskStateCanceled,
}

var states = func() map[wire.TaskState]a2a.State {
	out := make(map[wire.TaskState]a2a.State, len(wireStates))
	for state, w := range wireStates {
		out[w] = state
	}
	return out
}()

func stateOf(s wire.TaskState) a2a.State {
	if got, ok := states[s]; ok {
		return got
	}
	return a2a.StateUnknown
}

func terminal(s a2a.State) bool {
	return s == a2a.StateCompleted || s == a2a.StateFailed || s == a2a.StateRejected || s == a2a.StateCanceled
}

func settled(s a2a.State) bool {
	return terminal(s) || s == a2a.StateInputRequired || s == a2a.StateAuthRequired
}

func stamp(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func statusMessage(task, context, text string) *wire.Message {
	if text == "" {
		return nil
	}
	msg := wire.NewMessage(wire.MessageRoleAgent, wire.NewTextPart(text))
	msg.TaskID = wire.TaskID(task)
	msg.ContextID = context
	return msg
}

func (p Part) wire() *wire.Part {
	switch {
	case p.Data != nil:
		part := wire.NewDataPart(p.Data.Value)
		part.MediaType = "application/json"
		if p.Data.Schema != "" {
			part.Metadata = map[string]any{schemaKey: p.Data.Schema}
		}
		return part
	case p.URL != "":
		return wire.NewFileURLPart(wire.URL(p.URL), "text/html")
	}
	return wire.NewTextPart(p.Text)
}

func (a Artifact) wire() *wire.Artifact {
	out := &wire.Artifact{ID: wire.ArtifactID(a.ID), Name: a.Name}
	for _, p := range a.Parts {
		out.Parts = append(out.Parts, p.wire())
	}
	return out
}

func (t Task) wire() *wire.Task {
	out := &wire.Task{
		ID:        wire.TaskID(t.ID),
		ContextID: t.ContextID,
		Status: wire.TaskStatus{
			State:     wireStates[t.State],
			Timestamp: stamp(t.At),
			Message:   statusMessage(t.ID, t.ContextID, t.Message),
		},
	}
	for _, a := range t.Artifacts {
		out.Artifacts = append(out.Artifacts, a.wire())
	}
	return out
}

func (e Event) wire() wire.Event {
	switch {
	case e.Task != nil:
		return e.Task.wire()
	case e.Status != nil:
		s := e.Status
		return &wire.TaskStatusUpdateEvent{
			TaskID:    wire.TaskID(s.TaskID),
			ContextID: s.ContextID,
			Status:    wire.TaskStatus{State: wireStates[s.State], Timestamp: stamp(s.At), Message: statusMessage(s.TaskID, s.ContextID, s.Message)},
		}
	case e.Artifact != nil:
		u := e.Artifact
		return &wire.TaskArtifactUpdateEvent{
			TaskID:    wire.TaskID(u.TaskID),
			ContextID: u.ContextID,
			Artifact:  u.Artifact.wire(),
			Append:    u.Append,
			LastChunk: u.Last,
		}
	}
	return nil
}

func (e Event) state() (a2a.State, bool) {
	switch {
	case e.Task != nil:
		return e.Task.State, true
	case e.Status != nil:
		return e.Status.State, true
	}
	return "", false
}

func messageOf(req *wire.SendMessageRequest) (Message, error) {
	if req.Message == nil {
		return Message{}, Invalid("message is required")
	}
	m := req.Message
	out := Message{ContextID: m.ContextID, TaskID: string(m.TaskID)}
	var texts []string
	for _, p := range m.Parts {
		if p == nil {
			continue
		}
		switch c := p.Content.(type) {
		case wire.Text:
			texts = append(texts, string(c))
		case wire.Data:
			schema, _ := p.Metadata[schemaKey].(string)
			out.Data = append(out.Data, a2a.Data{Schema: schema, Value: c.Value})
		default:
			return Message{}, Unsupported("only text and data parts are accepted")
		}
	}
	out.Text = strings.Join(texts, "\n")
	if out.Text == "" && len(out.Data) == 0 {
		return Message{}, Invalid("message has no text or data part")
	}
	if req.Config != nil && req.Config.PushConfig != nil {
		cfg, err := pushOf(req.Config.PushConfig)
		if err != nil {
			return Message{}, err
		}
		cfg.TaskID = out.TaskID
		out.Push = &cfg
	}
	return out, nil
}

func pushOf(c *wire.PushConfig) (PushConfig, error) {
	if c == nil || c.URL == "" {
		return PushConfig{}, Invalid("push notification url is required")
	}
	out := PushConfig{ID: c.ID, TaskID: string(c.TaskID), URL: c.URL, Token: c.Token}
	if c.Auth != nil {
		out.Scheme, out.Credentials = c.Auth.Scheme, c.Auth.Credentials
	}
	return out, nil
}

func (c PushConfig) wire() *wire.PushConfig {
	out := &wire.PushConfig{ID: c.ID, TaskID: wire.TaskID(c.TaskID), URL: c.URL, Token: c.Token}
	if c.Scheme != "" || c.Credentials != "" {
		out.Auth = &wire.PushAuthInfo{Scheme: c.Scheme, Credentials: c.Credentials}
	}
	return out
}

func PushBody(t Task) ([]byte, error) {
	return json.Marshal(wire.StreamResponse{Event: t.wire()})
}
