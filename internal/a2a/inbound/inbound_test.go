package inbound_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	wire "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/inbound"
	"github.com/observebase/observebase/internal/a2a/serve"
)

type fakeRuns struct {
	mu      sync.Mutex
	runs    map[string]*inbound.Run
	order   []string
	starts  []inbound.Start
	queries []inbound.Query
	wakes   chan struct{}
	results []bool
	replies []string
	pushes  map[string]serve.PushConfig
}

func newRuns() *fakeRuns {
	return &fakeRuns{runs: map[string]*inbound.Run{}, wakes: make(chan struct{}, 8), pushes: map[string]serve.PushConfig{}}
}

func (f *fakeRuns) SetPush(_ context.Context, cfg serve.PushConfig) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.runs[cfg.TaskID]; !ok {
		return a2a.ErrTaskNotFound
	}
	f.pushes[cfg.TaskID] = cfg
	return nil
}

func (f *fakeRuns) Push(_ context.Context, taskID string) (serve.PushConfig, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.runs[taskID]; !ok {
		return serve.PushConfig{}, false, a2a.ErrTaskNotFound
	}
	cfg, ok := f.pushes[taskID]
	return cfg, ok, nil
}

func (f *fakeRuns) DeletePush(_ context.Context, taskID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.pushes, taskID)
	return nil
}

func (f *fakeRuns) Start(_ context.Context, s inbound.Start) (inbound.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s.Prompt == "refuse" {
		return inbound.Run{}, serve.Forbidden("no")
	}
	f.starts = append(f.starts, s)
	id := fmt.Sprintf("run-%d", len(f.order)+1)
	thread := s.ThreadID
	if thread == "" {
		thread = "thread-" + id
	}
	run := &inbound.Run{ID: id, ThreadID: thread, State: inbound.RunQueued, At: time.Unix(100, 0).UTC()}
	f.runs[id] = run
	f.order = append(f.order, id)
	return *run, nil
}

func (f *fakeRuns) Get(_ context.Context, id string, results bool) (inbound.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results = append(f.results, results)
	run, ok := f.runs[id]
	if !ok {
		return inbound.Run{}, a2a.ErrTaskNotFound
	}
	out := *run
	if !results {
		out.Answer, out.Links = nil, nil
	}
	return out, nil
}

func (f *fakeRuns) List(_ context.Context, q inbound.Query) (inbound.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	var page inbound.Page
	for _, id := range f.order {
		run := f.runs[id]
		if q.ThreadID != "" && run.ThreadID != q.ThreadID || len(q.States) > 0 && !slices.Contains(q.States, run.State) {
			continue
		}
		page.Runs = append(page.Runs, *run)
	}
	page.Total, page.Next = len(page.Runs), "next"
	return page, nil
}

func (f *fakeRuns) Cancel(_ context.Context, id string) (inbound.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	run, ok := f.runs[id]
	switch {
	case !ok:
		return inbound.Run{}, a2a.ErrTaskNotFound
	case run.State == inbound.RunSucceeded:
		return inbound.Run{}, a2a.ErrNotCancelable
	}
	run.State = inbound.RunCanceling
	return *run, nil
}

func (f *fakeRuns) Reply(_ context.Context, id, text string) (inbound.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	run := f.runs[id]
	f.replies = append(f.replies, text)
	run.State, run.Question = inbound.RunQueued, ""
	return *run, nil
}

func (f *fakeRuns) Changes(context.Context) (<-chan struct{}, func(), error) {
	return f.wakes, func() {}, nil
}

func (f *fakeRuns) move(id, state string, change func(*inbound.Run)) {
	f.mu.Lock()
	run := f.runs[id]
	run.State = state
	if change != nil {
		change(run)
	}
	f.mu.Unlock()
	f.wakes <- struct{}{}
}

func (f *fakeRuns) finish(id string) {
	f.move(id, inbound.RunRunning, nil)
	f.move(id, inbound.RunSucceeded, func(r *inbound.Run) {
		r.Answer = &inbound.Answer{Title: "Checkout p99", Markdown: "p99 is **410 ms**.", JSON: json.RawMessage(`{"title":"Checkout p99"}`)}
		r.Links = []inbound.Link{{Name: "Answer", URL: "https://observer.example/o/1"}}
	})
}

func (f *fakeRuns) startsSeen() []inbound.Start {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.starts)
}

func (f *fakeRuns) waitFor(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(f.startsSeen()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("%d starts, want %d", len(f.startsSeen()), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

var bindings = []wire.TransportProtocol{wire.TransportProtocolJSONRPC, wire.TransportProtocolHTTPJSON}

func eachBinding(t *testing.T, f func(t *testing.T, runs *fakeRuns, c *a2aclient.Client)) {
	t.Helper()
	for _, binding := range bindings {
		t.Run(string(binding), func(t *testing.T) {
			t.Parallel()
			runs := newRuns()
			h := serve.New(inbound.New(runs, inbound.WithPoll(time.Hour)), slog.New(slog.DiscardHandler))
			mux := http.NewServeMux()
			mux.Handle(serve.JSONRPCPath, h.JSONRPC)
			mux.Handle(serve.RESTPath+"/", h.REST)
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			path := serve.JSONRPCPath
			if binding == wire.TransportProtocolHTTPJSON {
				path = serve.RESTPath
			}
			c, err := a2aclient.NewFromEndpoints(t.Context(), []*wire.AgentInterface{wire.NewAgentInterface(srv.URL+path, binding)})
			if err != nil {
				t.Fatal(err)
			}
			f(t, runs, c)
		})
	}
}

func message(contextID, taskID string, parts ...*wire.Part) *wire.SendMessageRequest {
	m := wire.NewMessage(wire.MessageRoleUser, parts...)
	m.ContextID, m.TaskID = contextID, wire.TaskID(taskID)
	return &wire.SendMessageRequest{Message: m, Config: &wire.SendMessageConfig{ReturnImmediately: true}}
}

func taskPart(value map[string]any) *wire.Part {
	p := wire.NewDataPart(value)
	p.Metadata = map[string]any{"schema": inbound.SchemaTask}
	return p
}

func sent(t *testing.T, c *a2aclient.Client, req *wire.SendMessageRequest) *wire.Task {
	t.Helper()
	res, err := c.SendMessage(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	task, ok := res.(*wire.Task)
	if !ok {
		t.Fatalf("result %T", res)
	}
	return task
}

func refusal(t *testing.T, c *a2aclient.Client, req *wire.SendMessageRequest) error {
	t.Helper()
	_, err := c.SendMessage(t.Context(), req)
	if err == nil {
		t.Fatal("sent")
	}
	return err
}

func TestAMessageWaitsForItsRunAndReturnsTheAnswer(t *testing.T) {
	eachBinding(t, func(t *testing.T, runs *fakeRuns, c *a2aclient.Client) {
		req := message("", "", wire.NewTextPart("What is the p99 of checkout?"))
		req.Config = nil
		done := make(chan *wire.Task, 1)
		go func() {
			res, err := c.SendMessage(context.Background(), req)
			if err != nil {
				done <- nil
				return
			}
			task, _ := res.(*wire.Task)
			done <- task
		}()
		runs.waitFor(t, 1)
		runs.finish("run-1")
		task := <-done
		if task == nil || task.ID != "run-1" || task.ContextID != "thread-run-1" || task.Status.State != wire.TaskStateCompleted {
			t.Fatalf("task %+v", task)
		}
		if task.Status.Message == nil || task.Status.Message.Parts[0].Text() != "Checkout p99" {
			t.Fatalf("status %+v", task.Status)
		}
		if len(task.Artifacts) != 2 || task.Artifacts[0].ID != "answer" || task.Artifacts[0].Parts[0].Text() != "p99 is **410 ms**." || task.Artifacts[1].ID != "links" {
			t.Fatalf("artifacts %+v", task.Artifacts)
		}
		data, ok := task.Artifacts[0].Parts[1].Content.(wire.Data)
		if !ok || task.Artifacts[0].Parts[1].Metadata["schema"] != inbound.SchemaAnswer || data.Value == nil {
			t.Fatalf("answer data %+v", task.Artifacts[0].Parts[1])
		}
		if s := runs.startsSeen()[0]; s.Prompt != "What is the p99 of checkout?" || s.Skill != inbound.SkillAsk || s.ThreadID != "" {
			t.Fatalf("start %+v", s)
		}
	})
}

func TestAStreamSendsEachStateThenTheArtifactsBeforeTheEnd(t *testing.T) {
	eachBinding(t, func(t *testing.T, runs *fakeRuns, c *a2aclient.Client) {
		req := message("", "", wire.NewTextPart("Why did payments fail?"), taskPart(map[string]any{"skill": "investigate", "dashboard_id": "d1"}))
		var got []string
		started := false
		for ev, err := range c.SendStreamingMessage(t.Context(), req) {
			if err != nil {
				t.Fatal(err)
			}
			switch e := ev.(type) {
			case *wire.Task:
				got = append(got, "task:"+string(e.Status.State))
			case *wire.TaskStatusUpdateEvent:
				got = append(got, "status:"+string(e.Status.State))
			case *wire.TaskArtifactUpdateEvent:
				got = append(got, "artifact:"+string(e.Artifact.ID))
			}
			if !started {
				started = true
				go runs.finish("run-1")
			}
		}
		got = slices.DeleteFunc(got, func(e string) bool { return e == "status:"+string(wire.TaskStateWorking) })
		want := []string{"task:" + string(wire.TaskStateSubmitted), "artifact:answer", "artifact:links", "status:" + string(wire.TaskStateCompleted)}
		if !slices.Equal(got, want) {
			t.Fatalf("events %v, want %v", got, want)
		}
		if s := runs.startsSeen()[0]; s.Skill != inbound.SkillInvestigate || s.DashboardID != "d1" {
			t.Fatalf("start %+v", s)
		}
	})
}

func TestTheContextIsTheThreadAndATaskIDStartsAFollowUpInIt(t *testing.T) {
	eachBinding(t, func(t *testing.T, runs *fakeRuns, c *a2aclient.Client) {
		first := sent(t, c, message("thread-7", "", wire.NewTextPart("first")))
		if first.ContextID != "thread-7" || runs.startsSeen()[0].ThreadID != "thread-7" {
			t.Fatalf("first %+v", first)
		}
		next := sent(t, c, message("", string(first.ID), wire.NewTextPart("and now?")))
		if next.ID == first.ID || next.ContextID != "thread-7" || runs.startsSeen()[1].ThreadID != "thread-7" {
			t.Fatalf("follow-up %+v", next)
		}
		if err := refusal(t, c, message("thread-8", string(first.ID), wire.NewTextPart("elsewhere"))); !errors.Is(err, wire.ErrInvalidParams) {
			t.Fatal(err)
		}
		if err := refusal(t, c, message("", "missing", wire.NewTextPart("x"))); !errors.Is(err, wire.ErrTaskNotFound) {
			t.Fatal(err)
		}
	})
}

func TestMessagesTheTasksCannotTakeAreRefused(t *testing.T) {
	eachBinding(t, func(t *testing.T, runs *fakeRuns, c *a2aclient.Client) {
		other := wire.NewDataPart(map[string]any{"x": 1})
		other.Metadata = map[string]any{"schema": "run_input.v1"}
		cases := []struct {
			req  *wire.SendMessageRequest
			want error
		}{
			{message("", "", taskPart(map[string]any{"skill": "ask"})), wire.ErrInvalidParams},
			{message("", "", wire.NewTextPart("x"), other), wire.ErrUnsupportedContentType},
			{message("", "", wire.NewTextPart("x"), taskPart(map[string]any{"skill": "deploy"})), wire.ErrInvalidParams},
			{message("", "", wire.NewTextPart("x"), taskPart(map[string]any{"skill": "build-dashboard", "dashboard_id": "d1"})), wire.ErrInvalidParams},
			{message("", "", wire.NewTextPart("x"), taskPart(map[string]any{"dashboard_id": "d1", "observation_id": "o1"})), wire.ErrInvalidParams},
			{message("", "", wire.NewTextPart("x"), taskPart(map[string]any{"skill": 3})), wire.ErrInvalidParams},
			{message("", "", wire.NewTextPart("refuse")), wire.ErrUnauthorized},
		}
		for i, tc := range cases {
			if err := refusal(t, c, tc.req); !errors.Is(err, tc.want) {
				t.Fatalf("case %d: %v, want %v", i, err, tc.want)
			}
		}
		if n := len(runs.startsSeen()); n != 0 {
			t.Fatalf("%d runs started", n)
		}
	})
}

func TestBuildADashboardTakesNoSubject(t *testing.T) {
	eachBinding(t, func(t *testing.T, runs *fakeRuns, c *a2aclient.Client) {
		sent(t, c, message("", "", wire.NewTextPart("Build a dashboard for cart."), taskPart(map[string]any{"skill": "build-dashboard"})))
		if s := runs.startsSeen()[0]; s.Skill != inbound.SkillBuild || s.DashboardID != "" {
			t.Fatalf("start %+v", s)
		}
	})
}

func TestGetListAndCancelReadTheRuns(t *testing.T) {
	eachBinding(t, func(t *testing.T, runs *fakeRuns, c *a2aclient.Client) {
		sent(t, c, message("", "", wire.NewTextPart("one")))
		sent(t, c, message("", "", wire.NewTextPart("two")))
		runs.finish("run-1")
		got, err := c.GetTask(t.Context(), &wire.GetTaskRequest{ID: "run-1"})
		if err != nil || got.Status.State != wire.TaskStateCompleted || len(got.Artifacts) != 2 {
			t.Fatalf("get %+v %v", got, err)
		}
		if _, err := c.GetTask(t.Context(), &wire.GetTaskRequest{ID: "run-9"}); !errors.Is(err, wire.ErrTaskNotFound) {
			t.Fatal(err)
		}
		page, err := c.ListTasks(t.Context(), &wire.ListTasksRequest{Status: wire.TaskStateWorking})
		if err != nil || len(page.Tasks) != 0 {
			t.Fatalf("working %+v %v", page, err)
		}
		page, err = c.ListTasks(t.Context(), &wire.ListTasksRequest{Status: wire.TaskStateSubmitted, ContextID: "thread-run-2", PageToken: "p"})
		if err != nil || len(page.Tasks) != 1 || page.Tasks[0].ID != "run-2" || page.NextPageToken != "next" {
			t.Fatalf("submitted %+v %v", page, err)
		}
		q := runs.queries[len(runs.queries)-1]
		if !slices.Equal(q.States, []string{inbound.RunQueued}) || q.ThreadID != "thread-run-2" || q.Cursor != "p" || q.Limit != 50 {
			t.Fatalf("query %+v", q)
		}
		page, err = c.ListTasks(t.Context(), &wire.ListTasksRequest{Status: wire.TaskStateAuthRequired})
		if err != nil || len(page.Tasks) != 0 || len(runs.queries) != 2 {
			t.Fatalf("auth required %+v %v %d", page, err, len(runs.queries))
		}
		canceled, err := c.CancelTask(t.Context(), &wire.CancelTaskRequest{ID: "run-2"})
		if err != nil || canceled.Status.State != wire.TaskStateWorking {
			t.Fatalf("cancel %+v %v", canceled, err)
		}
		if _, err := c.CancelTask(t.Context(), &wire.CancelTaskRequest{ID: "run-1"}); !errors.Is(err, wire.ErrTaskNotCancelable) {
			t.Fatal(err)
		}
	})
}

func TestAFailedRunCarriesItsError(t *testing.T) {
	eachBinding(t, func(t *testing.T, runs *fakeRuns, c *a2aclient.Client) {
		sent(t, c, message("", "", wire.NewTextPart("one")))
		runs.move("run-1", inbound.RunFailed, func(r *inbound.Run) { r.Error = "the daily spending limit is reached" })
		got, err := c.GetTask(t.Context(), &wire.GetTaskRequest{ID: "run-1"})
		if err != nil || got.Status.State != wire.TaskStateFailed || got.Status.Message.Parts[0].Text() != "the daily spending limit is reached" {
			t.Fatalf("get %+v %v", got, err)
		}
	})
}

func TestTheOutboundClientDrivesATaskToAnAnswer(t *testing.T) {
	t.Parallel()
	runs := newRuns()
	h := serve.New(inbound.New(runs, inbound.WithPoll(10*time.Millisecond)), slog.New(slog.DiscardHandler))
	mux := http.NewServeMux()
	mux.Handle(serve.JSONRPCPath, h.JSONRPC)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := a2aclient.NewFromEndpoints(t.Context(), []*wire.AgentInterface{wire.NewAgentInterface(srv.URL+serve.JSONRPCPath, wire.TransportProtocolJSONRPC)})
	if err != nil {
		t.Fatal(err)
	}
	task := sent(t, c, message("", "", wire.NewTextPart("q")))
	runs.mu.Lock()
	runs.runs[string(task.ID)].State = inbound.RunSucceeded
	runs.mu.Unlock()
	var last wire.TaskState
	for ev, err := range c.SubscribeToTask(t.Context(), &wire.SubscribeToTaskRequest{ID: task.ID}) {
		if err != nil && !errors.Is(err, wire.ErrUnsupportedOperation) {
			t.Fatal(err)
		}
		if s, ok := ev.(*wire.TaskStatusUpdateEvent); ok {
			last = s.Status.State
		}
	}
	got, err := c.GetTask(t.Context(), &wire.GetTaskRequest{ID: task.ID})
	if err != nil || got.Status.State != wire.TaskStateCompleted {
		t.Fatalf("get %+v %v last %s", got, err, last)
	}
}

func TestSubscribingToARunningTaskFollowsItToTheEnd(t *testing.T) {
	eachBinding(t, func(t *testing.T, runs *fakeRuns, c *a2aclient.Client) {
		task := sent(t, c, message("", "", wire.NewTextPart("Why did payments fail?")))
		runs.move(string(task.ID), inbound.RunRunning, nil)
		var got []string
		for ev, err := range c.SubscribeToTask(t.Context(), &wire.SubscribeToTaskRequest{ID: task.ID}) {
			if err != nil {
				t.Fatal(err)
			}
			switch e := ev.(type) {
			case *wire.Task:
				got = append(got, "task:"+string(e.Status.State))
				go func() {
					runs.move(string(task.ID), inbound.RunCanceling, nil)
					runs.finish(string(task.ID))
				}()
			case *wire.TaskStatusUpdateEvent:
				got = append(got, "status:"+string(e.Status.State))
			case *wire.TaskArtifactUpdateEvent:
				got = append(got, "artifact:"+string(e.Artifact.ID))
			}
		}
		want := []string{"task:" + string(wire.TaskStateWorking), "artifact:answer", "artifact:links", "status:" + string(wire.TaskStateCompleted)}
		if !slices.Equal(got, want) {
			t.Fatalf("events %v, want %v", got, want)
		}
	})
}

func TestAMessageCanCarryThePushConfigOfItsTask(t *testing.T) {
	eachBinding(t, func(t *testing.T, runs *fakeRuns, c *a2aclient.Client) {
		req := message("", "", wire.NewTextPart("q"))
		req.Config.PushConfig = &wire.PushConfig{URL: "https://hooks.example/a", Token: "tok"}
		sent(t, c, req)
		if push := runs.startsSeen()[0].Push; push == nil || push.ID != "default" || push.URL != "https://hooks.example/a" || push.Token != "tok" {
			t.Errorf("start push %+v", push)
		}
		req = message("", "", wire.NewTextPart("q"))
		req.Config.PushConfig = &wire.PushConfig{URL: "http://hooks.example/a"}
		if err := refusal(t, c, req); !errors.Is(err, wire.ErrInvalidParams) {
			t.Errorf("plain http: %v", err)
		}
	})
}

func TestATaskKeepsOnePushConfigThatCanBeReplacedReadAndDeleted(t *testing.T) {
	eachBinding(t, func(t *testing.T, runs *fakeRuns, c *a2aclient.Client) {
		task := sent(t, c, message("", "", wire.NewTextPart("q")))
		if got, err := c.ListTaskPushConfigs(t.Context(), &wire.ListTaskPushConfigRequest{TaskID: task.ID}); err != nil || len(got) != 0 {
			t.Fatalf("none yet: %v %v", got, err)
		}
		for _, url := range []string{"https://hooks.example/a", "https://hooks.example/b"} {
			set, err := c.CreateTaskPushConfig(t.Context(), &wire.PushConfig{TaskID: task.ID, ID: "p", URL: url, Auth: &wire.PushAuthInfo{Scheme: "Bearer", Credentials: "c"}})
			if err != nil || set.URL != url || set.ID != "p" {
				t.Fatalf("set %s: %+v %v", url, set, err)
			}
		}
		got, err := c.GetTaskPushConfig(t.Context(), &wire.GetTaskPushConfigRequest{TaskID: task.ID, ID: "p"})
		if err != nil || got.URL != "https://hooks.example/b" || got.Auth == nil || got.Auth.Credentials != "c" {
			t.Errorf("get: %+v %v", got, err)
		}
		if _, err := c.GetTaskPushConfig(t.Context(), &wire.GetTaskPushConfigRequest{TaskID: task.ID, ID: "other"}); !errors.Is(err, wire.ErrInvalidParams) {
			t.Errorf("get another id: %v", err)
		}
		if list, err := c.ListTaskPushConfigs(t.Context(), &wire.ListTaskPushConfigRequest{TaskID: task.ID}); err != nil || len(list) != 1 {
			t.Errorf("list: %v %v", list, err)
		}
		if err := c.DeleteTaskPushConfig(t.Context(), &wire.DeleteTaskPushConfigRequest{TaskID: task.ID, ID: "other"}); err != nil {
			t.Errorf("delete another id: %v", err)
		}
		if err := c.DeleteTaskPushConfig(t.Context(), &wire.DeleteTaskPushConfigRequest{TaskID: task.ID, ID: "p"}); err != nil {
			t.Errorf("delete: %v", err)
		}
		if list, err := c.ListTaskPushConfigs(t.Context(), &wire.ListTaskPushConfigRequest{TaskID: task.ID}); err != nil || len(list) != 0 {
			t.Errorf("list after delete: %v %v", list, err)
		}
		if _, err := c.CreateTaskPushConfig(t.Context(), &wire.PushConfig{TaskID: task.ID, URL: "https://ops@hooks.example/a"}); !errors.Is(err, wire.ErrInvalidParams) {
			t.Errorf("user info: %v", err)
		}
		if _, err := c.CreateTaskPushConfig(t.Context(), &wire.PushConfig{TaskID: task.ID, URL: "https://hooks.example/a", Auth: &wire.PushAuthInfo{Credentials: "c"}}); !errors.Is(err, wire.ErrInvalidParams) {
			t.Errorf("credentials without a scheme: %v", err)
		}
		if _, err := c.CreateTaskPushConfig(t.Context(), &wire.PushConfig{TaskID: "missing", URL: "https://hooks.example/a"}); !errors.Is(err, wire.ErrTaskNotFound) {
			t.Errorf("another task: %v", err)
		}
	})
}
