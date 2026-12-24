package a2a

import (
	"strings"
	"time"

	wire "github.com/a2aproject/a2a-go/v2/a2a"
)

const schemaKey = "schema"

var states = map[wire.TaskState]State{
	wire.TaskStateSubmitted:     StateSubmitted,
	wire.TaskStateWorking:       StateWorking,
	wire.TaskStateInputRequired: StateInputRequired,
	wire.TaskStateAuthRequired:  StateAuthRequired,
	wire.TaskStateCompleted:     StateCompleted,
	wire.TaskStateFailed:        StateFailed,
	wire.TaskStateRejected:      StateRejected,
	wire.TaskStateCanceled:      StateCanceled,
}

func stateOf(s wire.TaskState) State {
	if got, ok := states[s]; ok {
		return got
	}
	return StateUnknown
}

func timeOf(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}

func textOf(parts wire.ContentParts) string {
	var texts []string
	for _, p := range parts {
		if p == nil {
			continue
		}
		if text, ok := p.Content.(wire.Text); ok {
			texts = append(texts, string(text))
		}
	}
	return strings.Join(texts, "\n")
}

func messageText(m *wire.Message) string {
	if m == nil {
		return ""
	}
	return textOf(m.Parts)
}

func taskOf(t *wire.Task) Task {
	task := Task{
		ID:        string(t.ID),
		ContextID: t.ContextID,
		State:     stateOf(t.Status.State),
		At:        timeOf(t.Status.Timestamp),
		Message:   messageText(t.Status.Message),
	}
	for _, a := range t.Artifacts {
		if a == nil {
			continue
		}
		if text := textOf(a.Parts); text != "" {
			task.Artifacts = append(task.Artifacts, text)
		}
	}
	return task
}

func replyTask(m *wire.Message) Task {
	return Task{ID: string(m.TaskID), ContextID: m.ContextID, State: StateCompleted, Message: messageText(m)}
}

func eventOf(e wire.Event) Event {
	switch v := e.(type) {
	case *wire.Task:
		t := taskOf(v)
		return Event{TaskID: t.ID, ContextID: t.ContextID, State: t.State, At: t.At, Message: t.Message}
	case *wire.TaskStatusUpdateEvent:
		return Event{
			TaskID:    string(v.TaskID),
			ContextID: v.ContextID,
			State:     stateOf(v.Status.State),
			At:        timeOf(v.Status.Timestamp),
			Message:   messageText(v.Status.Message),
		}
	case *wire.TaskArtifactUpdateEvent:
		ev := Event{TaskID: string(v.TaskID), ContextID: v.ContextID}
		if v.Artifact != nil {
			ev.ArtifactID = string(v.Artifact.ID)
			ev.Artifact = textOf(v.Artifact.Parts)
		}
		return ev
	case *wire.Message:
		t := replyTask(v)
		return Event{TaskID: t.ID, ContextID: t.ContextID, State: t.State, Message: t.Message}
	}
	return Event{State: StateUnknown}
}

func (m Message) wire() *wire.Message {
	msg := wire.NewMessage(wire.MessageRoleUser)
	msg.ContextID = m.ContextID
	msg.TaskID = wire.TaskID(m.TaskID)
	if m.Text != "" {
		msg.Parts = append(msg.Parts, wire.NewTextPart(m.Text))
	}
	for _, d := range m.Data {
		part := wire.NewDataPart(d.Value)
		part.MediaType = "application/json"
		part.Metadata = map[string]any{schemaKey: d.Schema}
		msg.Parts = append(msg.Parts, part)
	}
	return msg
}

func (p Push) wire(taskID string) *wire.PushConfig {
	return &wire.PushConfig{
		TaskID: wire.TaskID(taskID),
		URL:    p.URL,
		Auth:   &wire.PushAuthInfo{Scheme: "Bearer", Credentials: p.Token},
	}
}
