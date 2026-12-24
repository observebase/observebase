package serve_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/serve"
)

var bindings = []wire.TransportProtocol{wire.TransportProtocolJSONRPC, wire.TransportProtocolHTTPJSON}

func eachBinding(t *testing.T, f func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client)) {
	t.Helper()
	for _, binding := range bindings {
		t.Run(string(binding), func(t *testing.T) {
			t.Parallel()
			tasks := &fakeTasks{}
			srv := start(t, tasks)
			path := serve.JSONRPCPath
			if binding == wire.TransportProtocolHTTPJSON {
				path = serve.RESTPath
			}
			c, err := a2aclient.NewFromEndpoints(t.Context(), []*wire.AgentInterface{wire.NewAgentInterface(srv.URL+path, binding)})
			if err != nil {
				t.Fatal(err)
			}
			f(t, tasks, c)
		})
	}
}

func userMessage(contextID, taskID string, parts ...*wire.Part) *wire.SendMessageRequest {
	m := wire.NewMessage(wire.MessageRoleUser, parts...)
	m.ContextID, m.TaskID = contextID, wire.TaskID(taskID)
	return &wire.SendMessageRequest{Message: m, Config: &wire.SendMessageConfig{ReturnImmediately: true}}
}

func dataPart(schema string, value any) *wire.Part {
	p := wire.NewDataPart(value)
	p.Metadata = map[string]any{"schema": schema}
	return p
}

func send(t *testing.T, c *a2aclient.Client, req *wire.SendMessageRequest) *wire.Task {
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

func sendErr(t *testing.T, c *a2aclient.Client, req *wire.SendMessageRequest) error {
	t.Helper()
	_, err := c.SendMessage(t.Context(), req)
	return err
}

func TestAMessageWithoutAContextOrTaskStartsATask(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		req := userMessage("", "", wire.NewTextPart("why is checkout slow"), wire.NewTextPart("since noon"), dataPart("subject.v1", map[string]any{"kind": "service", "id": "checkout"}))
		got := send(t, c, req)
		calls := tasks.Calls()
		if len(calls) != 1 || calls[0].Method != "Start" {
			t.Fatalf("calls %+v", calls)
		}
		m := calls[0].Message
		if m.ContextID != "" || m.TaskID != "" || m.Text != "why is checkout slow\nsince noon" {
			t.Fatalf("message %+v", m)
		}
		if len(m.Data) != 1 || m.Data[0].Schema != "subject.v1" || m.Data[0].Value.(map[string]any)["id"] != "checkout" {
			t.Fatalf("data %+v", m.Data)
		}
		if got.ID != "task-1" || got.ContextID != "assigned-context" || got.Status.State != wire.TaskStateWorking {
			t.Fatalf("task %+v", got)
		}
	})
}

func TestAContextIdIsPassedThroughUnchanged(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		got := send(t, c, userMessage("thread-9", "", wire.NewTextPart("hi")))
		calls := tasks.Calls()
		if len(calls) != 1 || calls[0].Method != "Start" || calls[0].Message.ContextID != "thread-9" || calls[0].Message.TaskID != "" {
			t.Fatalf("calls %+v", calls)
		}
		if got.ContextID != "thread-9" {
			t.Fatalf("task %+v", got)
		}
	})
}

func TestATaskIdContinuesTheTask(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		got := send(t, c, userMessage("thread-9", "run-4", wire.NewTextPart("and the db?")))
		calls := tasks.Calls()
		if len(calls) != 1 || calls[0].Method != "Continue" || calls[0].Message.TaskID != "run-4" || calls[0].Message.ContextID != "thread-9" {
			t.Fatalf("calls %+v", calls)
		}
		if got.ID != "run-4" {
			t.Fatalf("task %+v", got)
		}
	})
}

func TestAPushConfigOnTheMessageReachesTheStartCall(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		req := userMessage("", "", wire.NewTextPart("hi"))
		req.Config.PushConfig = &wire.PushConfig{URL: "https://hooks.example/p", Token: "tok", Auth: &wire.PushAuthInfo{Scheme: "Bearer", Credentials: "secret"}}
		send(t, c, req)
		push := tasks.Calls()[0].Message.Push
		if push == nil || push.URL != "https://hooks.example/p" || push.Token != "tok" || push.Scheme != "Bearer" || push.Credentials != "secret" {
			t.Fatalf("push %+v", push)
		}
	})
}

func TestABlockingSendWaitsUntilTheTaskSettles(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		tasks.events = []serve.Event{
			{Status: &serve.StatusUpdate{TaskID: "task-1", State: a2a.StateWorking}},
			{Artifact: &serve.ArtifactUpdate{TaskID: "task-1", Artifact: serve.Artifact{ID: "a"}}},
			{Status: &serve.StatusUpdate{TaskID: "task-1", State: a2a.StateCompleted}},
		}
		req := userMessage("", "", wire.NewTextPart("hi"))
		req.Config.ReturnImmediately = false
		send(t, c, req)
		if got := strings.Join(tasks.methods(), ","); got != "Start,Subscribe,Get" {
			t.Fatalf("calls %s", got)
		}
	})
}

func TestABlockingSendReturnsAtOnceWhenTheTaskIsAlreadySettled(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		tasks.task = serve.Task{State: a2a.StateInputRequired, Message: "which service?"}
		req := userMessage("", "", wire.NewTextPart("hi"))
		req.Config.ReturnImmediately = false
		got := send(t, c, req)
		if strings.Join(tasks.methods(), ",") != "Start" || got.Status.State != wire.TaskStateInputRequired {
			t.Fatalf("calls %v task %+v", tasks.methods(), got)
		}
		if text := got.Status.Message.Parts[0].Content.(wire.Text); text != "which service?" {
			t.Fatalf("message %q", text)
		}
	})
}

func TestStreamingASendYieldsTheSnapshotThenEveryUpdate(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
		answer := serve.Artifact{ID: "answer", Name: "Answer", Parts: []serve.Part{
			{Text: "p99 is 410 ms"},
			{Data: &a2a.Data{Schema: "finding.v1", Value: map[string]any{"n": 1}}},
			{URL: "https://observebase.example/d/1"},
		}}
		tasks.events = []serve.Event{
			{Task: &serve.Task{ID: "task-1", ContextID: "ctx", State: a2a.StateWorking, At: at}},
			{Artifact: &serve.ArtifactUpdate{TaskID: "task-1", ContextID: "ctx", Artifact: answer, Last: true}},
			{},
			{Status: &serve.StatusUpdate{TaskID: "task-1", ContextID: "ctx", State: a2a.StateCompleted, At: at, Message: "done"}},
		}
		var seen []string
		for ev, err := range c.SendStreamingMessage(t.Context(), userMessage("ctx", "", wire.NewTextPart("hi"))) {
			if err != nil {
				t.Fatal(err)
			}
			switch v := ev.(type) {
			case *wire.Task:
				seen = append(seen, "task:"+string(v.Status.State))
			case *wire.TaskArtifactUpdateEvent:
				if len(v.Artifact.Parts) != 3 || !v.LastChunk || v.Artifact.Name != "Answer" {
					t.Fatalf("artifact %+v", v)
				}
				if data, ok := v.Artifact.Parts[1].Content.(wire.Data); !ok || v.Artifact.Parts[1].Metadata["schema"] != "finding.v1" || data.Value.(map[string]any)["n"] != float64(1) {
					t.Fatalf("data part %+v", v.Artifact.Parts[1])
				}
				if url, ok := v.Artifact.Parts[2].Content.(wire.URL); !ok || url != "https://observebase.example/d/1" {
					t.Fatalf("url part %+v", v.Artifact.Parts[2])
				}
				seen = append(seen, "artifact")
			case *wire.TaskStatusUpdateEvent:
				seen = append(seen, "status:"+string(v.Status.State))
			}
		}
		if got := strings.Join(seen, ","); got != "task:TASK_STATE_WORKING,artifact,status:TASK_STATE_COMPLETED" {
			t.Fatalf("seen %s", got)
		}
		if got := strings.Join(tasks.methods(), ","); got != "Start,Subscribe" {
			t.Fatalf("calls %s", got)
		}
	})
}

func TestSubscribingToARunningTaskStreamsItsUpdates(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		tasks.events = []serve.Event{
			{Task: &serve.Task{ID: "run-2", ContextID: "ctx", State: a2a.StateWorking}},
			{Status: &serve.StatusUpdate{TaskID: "run-2", ContextID: "ctx", State: a2a.StateFailed}},
		}
		var n int
		for _, err := range c.SubscribeToTask(t.Context(), &wire.SubscribeToTaskRequest{ID: "run-2"}) {
			if err != nil {
				t.Fatal(err)
			}
			n++
		}
		calls := tasks.Calls()
		if n != 2 || len(calls) != 2 || calls[0] != (call{Method: "Get", TaskID: "run-2"}) || calls[1] != (call{Method: "Subscribe", TaskID: "run-2"}) {
			t.Fatalf("n %d calls %+v", n, calls)
		}
	})
}

func TestSubscribingToAFinishedTaskIsUnsupported(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		tasks.task = serve.Task{State: a2a.StateCompleted}
		for _, err := range c.SubscribeToTask(t.Context(), &wire.SubscribeToTaskRequest{ID: "run-2"}) {
			if !errors.Is(err, wire.ErrUnsupportedOperation) {
				t.Fatalf("err %v", err)
			}
		}
		if got := strings.Join(tasks.methods(), ","); got != "Get" {
			t.Fatalf("calls %s", got)
		}
	})
}

func TestGetAndCancelCarryTheTaskId(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		got, err := c.GetTask(t.Context(), &wire.GetTaskRequest{ID: "run-3"})
		if err != nil || got.ID != "run-3" {
			t.Fatalf("get %+v %v", got, err)
		}
		canceled, err := c.CancelTask(t.Context(), &wire.CancelTaskRequest{ID: "run-3"})
		if err != nil || canceled.Status.State != wire.TaskStateCanceled {
			t.Fatalf("cancel %+v %v", canceled, err)
		}
		calls := tasks.Calls()
		if len(calls) != 2 || calls[0] != (call{Method: "Get", TaskID: "run-3"}) || calls[1] != (call{Method: "Cancel", TaskID: "run-3"}) {
			t.Fatalf("calls %+v", calls)
		}
	})
}

func TestListTasksPassesTheQueryAndReturnsThePage(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		after := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		tasks.page = serve.TaskPage{Tasks: []serve.Task{{ID: "a", ContextID: "c", State: a2a.StateCompleted}, {ID: "b", ContextID: "c", State: a2a.StateCompleted}}, Total: 7, NextPageToken: "next"}
		got, err := c.ListTasks(t.Context(), &wire.ListTasksRequest{ContextID: "c", Status: wire.TaskStateCompleted, PageSize: 2, PageToken: "p1", StatusTimestampAfter: &after, IncludeArtifacts: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Tasks) != 2 || got.TotalSize != 7 || got.NextPageToken != "next" || got.PageSize != 2 {
			t.Fatalf("page %+v", got)
		}
		q := tasks.Calls()[0].Query
		if q.ContextID != "c" || q.State != a2a.StateCompleted || q.PageSize != 2 || q.PageToken != "p1" || !q.After.Equal(after) || !q.IncludeArtifacts {
			t.Fatalf("query %+v", q)
		}
	})
}

func TestAnEmptyListIsAnEmptyArray(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		got, err := c.ListTasks(t.Context(), &wire.ListTasksRequest{})
		if err != nil || got.Tasks == nil || len(got.Tasks) != 0 {
			t.Fatalf("page %+v %v", got, err)
		}
		if q := tasks.Calls()[0].Query; q.State != "" {
			t.Fatalf("query %+v", q)
		}
	})
}

func TestPushConfigMethodsReachThePort(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		created, err := c.CreateTaskPushConfig(t.Context(), &wire.PushConfig{TaskID: "run-5", URL: "https://hooks.example/p", Token: "tok"})
		if err != nil || created.ID != "push-1" || created.TaskID != "run-5" {
			t.Fatalf("create %+v %v", created, err)
		}
		got, err := c.GetTaskPushConfig(t.Context(), &wire.GetTaskPushConfigRequest{TaskID: "run-5", ID: "push-1"})
		if err != nil || got.ID != "push-1" || got.URL != "https://hooks.example/a" {
			t.Fatalf("get %+v %v", got, err)
		}
		list, err := c.ListTaskPushConfigs(t.Context(), &wire.ListTaskPushConfigRequest{TaskID: "run-5"})
		if err != nil || len(list) != 1 || list[0].ID != "push-1" {
			t.Fatalf("list %+v %v", list, err)
		}
		if err := c.DeleteTaskPushConfig(t.Context(), &wire.DeleteTaskPushConfigRequest{TaskID: "run-5", ID: "push-1"}); err != nil {
			t.Fatal(err)
		}
		calls := tasks.Calls()
		if len(calls) != 4 || calls[0].Push.TaskID != "run-5" || calls[0].Push.Token != "tok" ||
			calls[1] != (call{Method: "GetPush", TaskID: "run-5", PushID: "push-1"}) ||
			calls[2] != (call{Method: "ListPush", TaskID: "run-5"}) ||
			calls[3] != (call{Method: "DeletePush", TaskID: "run-5", PushID: "push-1"}) {
			t.Fatalf("calls %+v", calls)
		}
	})
}

func TestAPushConfigNeedsAUrl(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		if _, err := c.CreateTaskPushConfig(t.Context(), &wire.PushConfig{TaskID: "run-5"}); !errors.Is(err, wire.ErrInvalidParams) {
			t.Fatal(err)
		}
		if len(tasks.Calls()) != 0 {
			t.Fatalf("calls %+v", tasks.Calls())
		}
	})
}

func TestTheExtendedCardIsUnsupported(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		if _, err := c.GetExtendedAgentCard(t.Context(), &wire.GetExtendedAgentCardRequest{}); !errors.Is(err, wire.ErrUnsupportedOperation) {
			t.Fatalf("err %v", err)
		}
	})
}

func TestPortErrorsBecomeA2AErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
		text string
	}{
		{"not found", a2a.ErrTaskNotFound, wire.ErrTaskNotFound, ""},
		{"not cancelable", a2a.ErrNotCancelable, wire.ErrTaskNotCancelable, ""},
		{"push unsupported", a2a.ErrPushNotSupported, wire.ErrPushNotificationNotSupported, ""},
		{"unsupported", a2a.ErrUnsupported, wire.ErrUnsupportedOperation, ""},
		{"unauthenticated", a2a.ErrUnauthenticated, wire.ErrUnauthenticated, ""},
		{"invalid", fmt.Errorf("pg: dsn=postgres://u:pw@10.0.0.7: %w", serve.Invalid("subject is not a service")), wire.ErrInvalidParams, "subject is not a service"},
		{"forbidden", fmt.Errorf("pg: dsn=postgres://u:pw@10.0.0.7: %w", serve.Forbidden("daily cap reached")), wire.ErrUnauthorized, "daily cap reached"},
		{"content", fmt.Errorf("pg: dsn=postgres://u:pw@10.0.0.7: %w", serve.Unsupported("no images")), wire.ErrUnsupportedContentType, "no images"},
		{"unavailable", fmt.Errorf("pg: dsn=postgres://u:pw@10.0.0.7: %w", serve.Unavailable("no agent is configured")), wire.ErrUnsupportedOperation, "no agent is configured"},
		{"other", errors.New("pq: connection refused at 10.0.0.7"), wire.ErrInternalError, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
				tasks.err = tc.err
				_, err := c.GetTask(t.Context(), &wire.GetTaskRequest{ID: "x"})
				if !errors.Is(err, tc.want) {
					t.Fatalf("get: %v", err)
				}
				if tc.text != "" && !strings.Contains(err.Error(), tc.text) {
					t.Fatalf("message lost: %v", err)
				}
				if strings.Contains(err.Error(), "10.0.0.7") || strings.Contains(err.Error(), "postgres://") {
					t.Fatalf("internal detail leaked: %v", err)
				}
				for _, err := range c.SendStreamingMessage(t.Context(), userMessage("", "", wire.NewTextPart("hi"))) {
					if !errors.Is(err, tc.want) {
						t.Fatalf("stream: %v", err)
					}
				}
				if _, err := c.ListTasks(t.Context(), &wire.ListTasksRequest{}); !errors.Is(err, tc.want) {
					t.Fatalf("list: %v", err)
				}
				if _, err := c.CancelTask(t.Context(), &wire.CancelTaskRequest{ID: "x"}); !errors.Is(err, tc.want) {
					t.Fatalf("cancel: %v", err)
				}
				if _, err := c.GetTaskPushConfig(t.Context(), &wire.GetTaskPushConfigRequest{TaskID: "x", ID: "y"}); !errors.Is(err, tc.want) {
					t.Fatalf("get push: %v", err)
				}
				if _, err := c.ListTaskPushConfigs(t.Context(), &wire.ListTaskPushConfigRequest{TaskID: "x"}); !errors.Is(err, tc.want) {
					t.Fatalf("list push: %v", err)
				}
				if err := c.DeleteTaskPushConfig(t.Context(), &wire.DeleteTaskPushConfigRequest{TaskID: "x", ID: "y"}); !errors.Is(err, tc.want) {
					t.Fatalf("delete push: %v", err)
				}
				if _, err := c.CreateTaskPushConfig(t.Context(), &wire.PushConfig{TaskID: "x", URL: "https://h.example/"}); !errors.Is(err, tc.want) {
					t.Fatalf("create push: %v", err)
				}
				if err := sendErr(t, c, userMessage("", "run-1", wire.NewTextPart("hi"))); !errors.Is(err, tc.want) {
					t.Fatalf("send: %v", err)
				}
				for _, err := range c.SubscribeToTask(t.Context(), &wire.SubscribeToTaskRequest{ID: "x"}) {
					if !errors.Is(err, tc.want) {
						t.Fatalf("subscribe: %v", err)
					}
				}
			})
		})
	}
}

func TestAStreamEndsAtAnInterruptedStateEvenIfThePortStaysOpen(t *testing.T) {
	for _, state := range []a2a.State{a2a.StateInputRequired, a2a.StateAuthRequired, a2a.StateCompleted} {
		eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
			tasks.hold = true
			tasks.events = []serve.Event{
				{Task: &serve.Task{ID: "task-1", ContextID: "ctx", State: a2a.StateWorking}},
				{Status: &serve.StatusUpdate{TaskID: "task-1", ContextID: "ctx", State: state}},
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var n int
			for _, err := range c.SendStreamingMessage(ctx, userMessage("", "", wire.NewTextPart("hi"))) {
				if err != nil {
					t.Fatalf("%s: %v", state, err)
				}
				n++
			}
			if n != 2 {
				t.Fatalf("%s: %d events", state, n)
			}
		})
	}
}

func TestSubscribingStopsAtASettledStateEvenIfThePortStaysOpen(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		tasks.hold = true
		tasks.events = []serve.Event{{Status: &serve.StatusUpdate{TaskID: "run-2", ContextID: "ctx", State: a2a.StateInputRequired}}}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		for _, err := range c.SubscribeToTask(ctx, &wire.SubscribeToTaskRequest{ID: "run-2"}) {
			if err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestAPortErrorNeverReachesTheLogWithItsText(t *testing.T) {
	for _, binding := range bindings {
		t.Run(string(binding), func(t *testing.T) {
			t.Parallel()
			var logs syncBuffer
			tasks := &fakeTasks{err: errors.New("lookup failed for token obt_abc123SECRET")}
			srv := startLogging(t, tasks, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			path := serve.JSONRPCPath
			if binding == wire.TransportProtocolHTTPJSON {
				path = serve.RESTPath
			}
			c, err := a2aclient.NewFromEndpoints(t.Context(), []*wire.AgentInterface{wire.NewAgentInterface(srv.URL+path, binding)})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.GetTask(t.Context(), &wire.GetTaskRequest{ID: "x"}); !errors.Is(err, wire.ErrInternalError) {
				t.Fatal(err)
			}
			for _, err := range c.SendStreamingMessage(t.Context(), userMessage("", "", wire.NewTextPart("hi"))) {
				if !errors.Is(err, wire.ErrInternalError) {
					t.Fatal(err)
				}
			}
			out := logs.String()
			if !strings.Contains(out, "a2a request failed") || !strings.Contains(out, "error_type") {
				t.Fatalf("failure not logged: %s", out)
			}
			if strings.Contains(out, "obt_") || strings.Contains(out, "SECRET") || strings.Contains(out, `"error"`) {
				t.Fatalf("log holds the error text: %s", out)
			}
		})
	}
}

func TestAPanicInTheStreamIsLoggedByTypeOnly(t *testing.T) {
	for _, binding := range bindings {
		t.Run(string(binding), func(t *testing.T) {
			t.Parallel()
			var logs syncBuffer
			tasks := &fakeTasks{panicWith: "boom with obt_abc123SECRET"}
			srv := startLogging(t, tasks, slog.New(slog.NewJSONHandler(&logs, nil)))
			path := serve.JSONRPCPath
			if binding == wire.TransportProtocolHTTPJSON {
				path = serve.RESTPath
			}
			c, err := a2aclient.NewFromEndpoints(t.Context(), []*wire.AgentInterface{wire.NewAgentInterface(srv.URL+path, binding)})
			if err != nil {
				t.Fatal(err)
			}
			for _, err := range c.SendStreamingMessage(t.Context(), userMessage("", "", wire.NewTextPart("hi"))) {
				if err == nil || strings.Contains(err.Error(), "SECRET") {
					t.Fatalf("err %v", err)
				}
			}
			out := logs.String()
			if !strings.Contains(out, `"panic_type"`) || strings.Contains(out, "SECRET") {
				t.Fatalf("log %s", out)
			}
		})
	}
}

func TestAClientThatStopsReadingEndsTheStream(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		tasks.hold = true
		tasks.events = []serve.Event{
			{Task: &serve.Task{ID: "task-1", ContextID: "ctx", State: a2a.StateWorking}},
			{Status: &serve.StatusUpdate{TaskID: "task-1", ContextID: "ctx", State: a2a.StateWorking}},
		}
		for _, err := range c.SendStreamingMessage(t.Context(), userMessage("", "", wire.NewTextPart("hi"))) {
			if err != nil {
				t.Fatal(err)
			}
			break
		}
	})
}

func TestNewAcceptsANilLogger(t *testing.T) {
	t.Parallel()
	if h := serve.New(&fakeTasks{}, nil); h.JSONRPC == nil || h.REST == nil {
		t.Fatalf("handlers %+v", h)
	}
}

func TestAListPageSizeIsClamped(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		for _, size := range []int{5, 100, 5000} {
			if _, err := c.ListTasks(t.Context(), &wire.ListTasksRequest{PageSize: size}); err != nil {
				t.Fatal(err)
			}
		}
		var got []int
		for _, call := range tasks.Calls() {
			got = append(got, call.Query.PageSize)
		}
		if len(got) != 3 || got[0] != 5 || got[1] != 100 || got[2] != 100 {
			t.Fatalf("page sizes %v", got)
		}
	})
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestABlockingSendReportsAFailureWhileWaiting(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		tasks.subscribeErr = a2a.ErrTaskNotFound
		req := userMessage("", "", wire.NewTextPart("hi"))
		req.Config.ReturnImmediately = false
		if err := sendErr(t, c, req); !errors.Is(err, wire.ErrTaskNotFound) {
			t.Fatalf("err %v", err)
		}
	})
}

func TestAMessageThatCannotBeUnderstoodNeverReachesThePort(t *testing.T) {
	eachBinding(t, func(t *testing.T, tasks *fakeTasks, c *a2aclient.Client) {
		cases := []struct {
			name string
			req  *wire.SendMessageRequest
			want error
		}{
			{"no parts", userMessage("", ""), wire.ErrInvalidParams},
			{"empty text", userMessage("", "", wire.NewTextPart("")), wire.ErrInvalidParams},
			{"raw part", userMessage("", "", wire.NewTextPart("hi"), wire.NewRawPart([]byte("x"))), wire.ErrUnsupportedContentType},
			{"file part", userMessage("", "", wire.NewFileURLPart("https://x.example/f", "image/png")), wire.ErrUnsupportedContentType},
		}
		for _, tc := range cases {
			if err := sendErr(t, c, tc.req); !errors.Is(err, tc.want) {
				t.Fatalf("%s: %v", tc.name, err)
			}
			for _, err := range c.SendStreamingMessage(t.Context(), tc.req) {
				if !errors.Is(err, tc.want) {
					t.Fatalf("%s stream: %v", tc.name, err)
				}
			}
		}
		if len(tasks.Calls()) != 0 {
			t.Fatalf("calls %+v", tasks.Calls())
		}
	})
}

func TestARequestWithoutAMessageIsInvalid(t *testing.T) {
	tasks := &fakeTasks{}
	srv := start(t, tasks)
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{}}`,
		`{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"messageId":"m","role":"ROLE_USER","parts":[null]}}}`,
	} {
		if resp := post(t, srv.URL+serve.JSONRPCPath, body, "1.0"); !strings.Contains(resp, "-32602") {
			t.Fatalf("response %s", resp)
		}
	}
	if len(tasks.Calls()) != 0 {
		t.Fatalf("calls %+v", tasks.Calls())
	}
}

func TestAPushConfigWithoutATaskIsInvalid(t *testing.T) {
	tasks := &fakeTasks{}
	srv := start(t, tasks)
	body := `{"jsonrpc":"2.0","id":1,"method":"CreateTaskPushNotificationConfig","params":{"url":"https://hooks.example/p"}}`
	if resp := post(t, srv.URL+serve.JSONRPCPath, body, "1.0"); !strings.Contains(resp, "task id is required") {
		t.Fatalf("response %s", resp)
	}
	if len(tasks.Calls()) != 0 {
		t.Fatalf("calls %+v", tasks.Calls())
	}
}

func post(t *testing.T, url, body, version string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if version != "" {
		req.Header.Set("A2A-Version", version)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return string(raw)
}

func TestARequestWithoutTheVersionHeaderIsRefused(t *testing.T) {
	tasks := &fakeTasks{}
	srv := start(t, tasks)
	body := `{"jsonrpc":"2.0","id":1,"method":"GetTask","params":{"id":"x"}}`
	for _, version := range []string{"", "0.3"} {
		var out struct {
			Error *struct{ Code int } `json:"error"`
		}
		if err := json.Unmarshal([]byte(post(t, srv.URL+serve.JSONRPCPath, body, version)), &out); err != nil || out.Error == nil {
			t.Fatalf("version %q: %v %+v", version, err, out)
		}
	}
	if len(tasks.Calls()) != 0 {
		t.Fatalf("calls %+v", tasks.Calls())
	}
}

func TestTheRestHandlerAnswersNotFoundOutsideItsRoutes(t *testing.T) {
	srv := start(t, &fakeTasks{})
	resp, err := http.Get(srv.URL + serve.RESTPath + "/nothing")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestAPushBodyIsTheTaskAsAStreamResponse(t *testing.T) {
	t.Parallel()
	body, err := serve.PushBody(serve.Task{ID: "t1", ContextID: "c1", State: a2a.StateFailed, Message: "no model", At: time.Unix(100, 0)})
	if err != nil {
		t.Fatal(err)
	}
	var res wire.StreamResponse
	if err := res.UnmarshalJSON(body); err != nil {
		t.Fatal(err)
	}
	task, ok := res.Event.(*wire.Task)
	if !ok || task.ID != "t1" || task.ContextID != "c1" || task.Status.State != wire.TaskStateFailed || task.Status.Message == nil || task.Status.Message.Parts[0].Text() != "no model" {
		t.Fatalf("body %s", body)
	}
}
