package serve_test

import (
	"context"
	"iter"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/serve"
)

type call struct {
	Method  string
	Message *serve.Message
	TaskID  string
	Query   serve.ListQuery
	Push    serve.PushConfig
	PushID  string
}

type fakeTasks struct {
	mu    sync.Mutex
	calls []call

	err          error
	subscribeErr error
	hold         bool
	panicWith    any
	task         serve.Task
	events       []serve.Event
	page         serve.TaskPage
	pushes       []serve.PushConfig
}

func (f *fakeTasks) record(c call) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	return f.err
}

func (f *fakeTasks) Calls() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeTasks) methods() []string {
	var out []string
	for _, c := range f.Calls() {
		out = append(out, c.Method)
	}
	return out
}

func (f *fakeTasks) taskFor(id, contextID string) serve.Task {
	t := f.task
	if t.ID == "" {
		t.ID = "task-1"
	}
	if id != "" {
		t.ID = id
	}
	if contextID != "" {
		t.ContextID = contextID
	}
	if t.ContextID == "" {
		t.ContextID = "assigned-context"
	}
	if t.State == "" {
		t.State = a2a.StateWorking
	}
	return t
}

func (f *fakeTasks) Start(_ context.Context, m serve.Message) (serve.Task, error) {
	if err := f.record(call{Method: "Start", Message: &m}); err != nil {
		return serve.Task{}, err
	}
	return f.taskFor("", m.ContextID), nil
}

func (f *fakeTasks) Continue(_ context.Context, m serve.Message) (serve.Task, error) {
	if err := f.record(call{Method: "Continue", Message: &m}); err != nil {
		return serve.Task{}, err
	}
	return f.taskFor(m.TaskID, m.ContextID), nil
}

func (f *fakeTasks) Get(_ context.Context, id string) (serve.Task, error) {
	if err := f.record(call{Method: "Get", TaskID: id}); err != nil {
		return serve.Task{}, err
	}
	return f.taskFor(id, ""), nil
}

func (f *fakeTasks) List(_ context.Context, q serve.ListQuery) (serve.TaskPage, error) {
	if err := f.record(call{Method: "List", Query: q}); err != nil {
		return serve.TaskPage{}, err
	}
	return f.page, nil
}

func (f *fakeTasks) Cancel(_ context.Context, id string) (serve.Task, error) {
	if err := f.record(call{Method: "Cancel", TaskID: id}); err != nil {
		return serve.Task{}, err
	}
	t := f.taskFor(id, "")
	t.State = a2a.StateCanceled
	return t, nil
}

func (f *fakeTasks) Subscribe(ctx context.Context, id string) iter.Seq2[serve.Event, error] {
	return func(yield func(serve.Event, error) bool) {
		if err := f.record(call{Method: "Subscribe", TaskID: id}); err != nil {
			yield(serve.Event{}, err)
			return
		}
		if f.subscribeErr != nil {
			yield(serve.Event{}, f.subscribeErr)
			return
		}
		if f.panicWith != nil {
			panic(f.panicWith)
		}
		for _, ev := range f.events {
			if !yield(ev, nil) {
				return
			}
		}
		if f.hold {
			<-ctx.Done()
		}
	}
}

func (f *fakeTasks) SetPush(_ context.Context, cfg serve.PushConfig) (serve.PushConfig, error) {
	if err := f.record(call{Method: "SetPush", Push: cfg}); err != nil {
		return serve.PushConfig{}, err
	}
	cfg.ID = "push-1"
	f.pushes = append(f.pushes, cfg)
	return cfg, nil
}

func (f *fakeTasks) GetPush(_ context.Context, taskID, id string) (serve.PushConfig, error) {
	if err := f.record(call{Method: "GetPush", TaskID: taskID, PushID: id}); err != nil {
		return serve.PushConfig{}, err
	}
	return serve.PushConfig{ID: id, TaskID: taskID, URL: "https://hooks.example/a"}, nil
}

func (f *fakeTasks) ListPush(_ context.Context, taskID string) ([]serve.PushConfig, error) {
	if err := f.record(call{Method: "ListPush", TaskID: taskID}); err != nil {
		return nil, err
	}
	return f.pushes, nil
}

func (f *fakeTasks) DeletePush(_ context.Context, taskID, id string) error {
	return f.record(call{Method: "DeletePush", TaskID: taskID, PushID: id})
}

func mount(tasks serve.Tasks, card serve.CardConfig, logger *slog.Logger) http.Handler {
	h := serve.New(tasks, logger)
	mux := http.NewServeMux()
	mux.Handle(serve.JSONRPCPath, h.JSONRPC)
	mux.Handle(serve.RESTPath+"/", h.REST)
	mux.Handle(a2a.CardPath, serve.CardHandler(card))
	return mux
}

func start(t *testing.T, tasks serve.Tasks) *httptest.Server {
	t.Helper()
	return startLogging(t, tasks, slog.New(slog.DiscardHandler))
}

func startLogging(t *testing.T, tasks serve.Tasks, logger *slog.Logger) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = mount(tasks, serve.CardConfig{PublicURL: "http://" + srv.Listener.Addr().String()}, logger)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}
