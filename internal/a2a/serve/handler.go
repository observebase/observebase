package serve

import (
	"context"
	"errors"
	"iter"

	wire "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"

	"github.com/observebase/observebase/internal/a2a"
)

type requestHandler struct {
	tasks Tasks
}

var _ a2asrv.RequestHandler = (*requestHandler)(nil)

var refusalErrors = map[RefusalKind]error{
	KindInvalid:            wire.ErrInvalidParams,
	KindForbidden:          wire.ErrUnauthorized,
	KindUnsupportedContent: wire.ErrUnsupportedContentType,
	KindUnavailable:        wire.ErrUnsupportedOperation,
}

var portErrors = []struct{ from, to error }{
	{a2a.ErrTaskNotFound, wire.ErrTaskNotFound},
	{a2a.ErrNotCancelable, wire.ErrTaskNotCancelable},
	{a2a.ErrPushNotSupported, wire.ErrPushNotificationNotSupported},
	{a2a.ErrUnsupported, wire.ErrUnsupportedOperation},
	{a2a.ErrUnauthenticated, wire.ErrUnauthenticated},
}

func wireError(err error) error {
	if err == nil {
		return nil
	}
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return wire.NewError(refusalErrors[refusal.Kind], refusal.Public)
	}
	for _, m := range portErrors {
		if errors.Is(err, m.from) {
			return m.to
		}
	}
	return err
}

func failed[T any](err error) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) { yield(*new(T), wireError(err)) }
}

func (h *requestHandler) start(ctx context.Context, m Message) (Task, error) {
	if m.TaskID != "" {
		return h.tasks.Continue(ctx, m)
	}
	return h.tasks.Start(ctx, m)
}

func (h *requestHandler) settle(ctx context.Context, task Task) (Task, error) {
	if settled(task.State) {
		return task, nil
	}
	for ev, err := range h.tasks.Subscribe(ctx, task.ID) {
		if err != nil {
			return Task{}, err
		}
		if state, ok := ev.state(); ok && settled(state) {
			break
		}
	}
	return h.tasks.Get(ctx, task.ID)
}

func (h *requestHandler) SendMessage(ctx context.Context, req *wire.SendMessageRequest) (wire.SendMessageResult, error) {
	m, err := messageOf(req)
	if err != nil {
		return nil, wireError(err)
	}
	task, err := h.start(ctx, m)
	if err == nil && (req.Config == nil || !req.Config.ReturnImmediately) {
		task, err = h.settle(ctx, task)
	}
	if err != nil {
		return nil, wireError(err)
	}
	return task.wire(), nil
}

func (h *requestHandler) SendStreamingMessage(ctx context.Context, req *wire.SendMessageRequest) iter.Seq2[wire.Event, error] {
	m, err := messageOf(req)
	if err != nil {
		return failed[wire.Event](err)
	}
	task, err := h.start(ctx, m)
	if err != nil {
		return failed[wire.Event](err)
	}
	return h.stream(ctx, task.ID)
}

func (h *requestHandler) SubscribeToTask(ctx context.Context, req *wire.SubscribeToTaskRequest) iter.Seq2[wire.Event, error] {
	task, err := h.tasks.Get(ctx, string(req.ID))
	if err != nil {
		return failed[wire.Event](err)
	}
	if terminal(task.State) {
		return failed[wire.Event](a2a.ErrUnsupported)
	}
	return h.stream(ctx, task.ID)
}

func (h *requestHandler) stream(ctx context.Context, taskID string) iter.Seq2[wire.Event, error] {
	return func(yield func(wire.Event, error) bool) {
		for ev, err := range h.tasks.Subscribe(ctx, taskID) {
			if err != nil {
				yield(nil, wireError(err))
				return
			}
			out := ev.wire()
			if out == nil {
				continue
			}
			if !yield(out, nil) {
				return
			}
			if state, ok := ev.state(); ok && settled(state) {
				return
			}
		}
	}
}

func (h *requestHandler) GetTask(ctx context.Context, req *wire.GetTaskRequest) (*wire.Task, error) {
	task, err := h.tasks.Get(ctx, string(req.ID))
	if err != nil {
		return nil, wireError(err)
	}
	return task.wire(), nil
}

func (h *requestHandler) ListTasks(ctx context.Context, req *wire.ListTasksRequest) (*wire.ListTasksResponse, error) {
	q := ListQuery{
		ContextID:        req.ContextID,
		PageSize:         min(req.PageSize, maxPageSize),
		PageToken:        req.PageToken,
		IncludeArtifacts: req.IncludeArtifacts,
	}
	if req.Status != wire.TaskStateUnspecified {
		q.State = stateOf(req.Status)
	}
	if req.StatusTimestampAfter != nil {
		q.After = *req.StatusTimestampAfter
	}
	page, err := h.tasks.List(ctx, q)
	if err != nil {
		return nil, wireError(err)
	}
	out := &wire.ListTasksResponse{Tasks: make([]*wire.Task, 0, len(page.Tasks)), TotalSize: page.Total, PageSize: len(page.Tasks), NextPageToken: page.NextPageToken}
	for _, t := range page.Tasks {
		out.Tasks = append(out.Tasks, t.wire())
	}
	return out, nil
}

func (h *requestHandler) CancelTask(ctx context.Context, req *wire.CancelTaskRequest) (*wire.Task, error) {
	task, err := h.tasks.Cancel(ctx, string(req.ID))
	if err != nil {
		return nil, wireError(err)
	}
	return task.wire(), nil
}

func (h *requestHandler) CreateTaskPushConfig(ctx context.Context, req *wire.PushConfig) (*wire.PushConfig, error) {
	cfg, err := pushOf(req)
	if err == nil && cfg.TaskID == "" {
		err = Invalid("task id is required")
	}
	if err != nil {
		return nil, wireError(err)
	}
	saved, err := h.tasks.SetPush(ctx, cfg)
	if err != nil {
		return nil, wireError(err)
	}
	return saved.wire(), nil
}

func (h *requestHandler) GetTaskPushConfig(ctx context.Context, req *wire.GetTaskPushConfigRequest) (*wire.PushConfig, error) {
	cfg, err := h.tasks.GetPush(ctx, string(req.TaskID), req.ID)
	if err != nil {
		return nil, wireError(err)
	}
	return cfg.wire(), nil
}

func (h *requestHandler) ListTaskPushConfigs(ctx context.Context, req *wire.ListTaskPushConfigRequest) (*wire.ListTaskPushConfigResponse, error) {
	cfgs, err := h.tasks.ListPush(ctx, string(req.TaskID))
	if err != nil {
		return nil, wireError(err)
	}
	out := &wire.ListTaskPushConfigResponse{Configs: make([]*wire.PushConfig, 0, len(cfgs))}
	for _, c := range cfgs {
		out.Configs = append(out.Configs, c.wire())
	}
	return out, nil
}

func (h *requestHandler) DeleteTaskPushConfig(ctx context.Context, req *wire.DeleteTaskPushConfigRequest) error {
	return wireError(h.tasks.DeletePush(ctx, string(req.TaskID), req.ID))
}

func (h *requestHandler) GetExtendedAgentCard(context.Context, *wire.GetExtendedAgentCardRequest) (*wire.AgentCard, error) {
	return nil, wire.ErrUnsupportedOperation
}
