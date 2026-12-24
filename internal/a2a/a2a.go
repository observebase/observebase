package a2a

import (
	"context"
	"errors"
	"iter"
	"time"
)

type State string

const (
	StateSubmitted     State = "submitted"
	StateWorking       State = "working"
	StateInputRequired State = "input_required"
	StateAuthRequired  State = "auth_required"
	StateCompleted     State = "completed"
	StateFailed        State = "failed"
	StateRejected      State = "rejected"
	StateCanceled      State = "canceled"
	StateUnknown       State = "unknown"
)

type Task struct {
	ID        string
	ContextID string
	State     State
	At        time.Time
	Message   string
	Artifacts []string
}

type Event struct {
	TaskID     string
	ContextID  string
	State      State
	At         time.Time
	Message    string
	ArtifactID string
	Artifact   string
}

type Message struct {
	ContextID string
	TaskID    string
	Text      string
	Data      []Data
	Push      *Push
}

type Data struct {
	Schema string
	Value  any
}

type Push struct {
	URL   string
	Token string
}

type Agent interface {
	Send(ctx context.Context, m Message) (Task, error)
	Stream(ctx context.Context, m Message) iter.Seq2[Event, error]
	Get(ctx context.Context, taskID string) (Task, error)
	Cancel(ctx context.Context, taskID string) (Task, error)
	SetPush(ctx context.Context, taskID string, p Push) error
}

var (
	ErrInvalidCard        = errors.New("a2a: invalid agent card")
	ErrNoSupportedBinding = errors.New("a2a: card has no JSON-RPC or HTTP+JSON interface for A2A 1.0")
	ErrNoAuthScheme       = errors.New("a2a: card declares no scheme for this auth kind")
	ErrUnauthenticated    = errors.New("a2a: agent refused the credentials")
	ErrTaskNotFound       = errors.New("a2a: task not found")
	ErrNotCancelable      = errors.New("a2a: task cannot be canceled")
	ErrPushNotSupported   = errors.New("a2a: agent does not support push notifications")
	ErrUnsupported        = errors.New("a2a: operation not supported by the agent")
	ErrUnreachable        = errors.New("a2a: agent unreachable")
	ErrNotSent            = errors.New("a2a: request not sent")
	ErrFailed             = errors.New("a2a: agent call failed")
	ErrInvalidPush        = errors.New("a2a: invalid push delivery")
	ErrInsecureURL        = errors.New("a2a: credentials go over https unless the agent allows private addresses")
	ErrTooLarge           = errors.New("a2a: agent response too large")
)
