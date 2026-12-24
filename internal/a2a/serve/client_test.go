package serve_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"testing"

	wire "github.com/a2aproject/a2a-go/v2/a2a"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/serve"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/egress/egresstest"
)

const host = "observer.example"

type allowHost struct{}

func (allowHost) Allowed(context.Context) (domains.List, error) {
	p, err := domains.ParsePattern(host)
	return domains.List{p}, err
}

func dialServed(t *testing.T, tasks serve.Tasks, preferred a2a.Binding) (a2a.Agent, a2a.Card) {
	t.Helper()
	out := egresstest.NewClient(t, allowHost{}, mount(tasks, serve.CardConfig{PublicURL: "https://" + host}, slog.New(slog.DiscardHandler)), host)
	card, err := a2a.FetchCard(t.Context(), out, "https://"+host, egress.ReachPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if preferred == a2a.BindingHTTPJSON {
		card, err = a2a.ParseCard(restOnly(t, card), true)
		if err != nil {
			t.Fatal(err)
		}
	}
	agent, err := a2a.Dial(t.Context(), out, card, a2a.Options{Reach: egress.ReachPrivate})
	if err != nil {
		t.Fatal(err)
	}
	return agent, card
}

func restOnly(t *testing.T, card a2a.Card) []byte {
	t.Helper()
	var doc wire.AgentCard
	if err := json.Unmarshal(card.Raw, &doc); err != nil {
		t.Fatal(err)
	}
	slices.Reverse(doc.SupportedInterfaces)
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestTheOutboundClientDrivesATaskThroughBothBindings(t *testing.T) {
	for _, binding := range []a2a.Binding{a2a.BindingJSONRPC, a2a.BindingHTTPJSON} {
		t.Run(string(binding), func(t *testing.T) {
			t.Parallel()
			tasks := &fakeTasks{}
			tasks.events = []serve.Event{
				{Task: &serve.Task{ID: "task-1", ContextID: "ctx", State: a2a.StateWorking}},
				{Artifact: &serve.ArtifactUpdate{TaskID: "task-1", ContextID: "ctx", Artifact: serve.Artifact{ID: "answer", Parts: []serve.Part{{Text: "410 ms"}}}}},
				{Status: &serve.StatusUpdate{TaskID: "task-1", ContextID: "ctx", State: a2a.StateCompleted, Message: "done"}},
			}
			agent, card := dialServed(t, tasks, binding)
			if card.Binding != binding {
				t.Fatalf("binding %s", card.Binding)
			}
			task, err := agent.Send(t.Context(), a2a.Message{ContextID: "thread-1", Text: "hi", Data: []a2a.Data{{Schema: "run_input.v1", Value: map[string]any{"cause": "x"}}}})
			if err != nil {
				t.Fatal(err)
			}
			if task.ID != "task-1" || task.ContextID != "thread-1" || task.State != a2a.StateWorking {
				t.Fatalf("task %+v", task)
			}
			sent := tasks.Calls()[0].Message
			if sent.ContextID != "thread-1" || sent.Text != "hi" || len(sent.Data) != 1 || sent.Data[0].Schema != "run_input.v1" {
				t.Fatalf("sent %+v", sent)
			}
			var states []a2a.State
			var artifacts []string
			for ev, err := range agent.Stream(t.Context(), a2a.Message{TaskID: "task-1", ContextID: "thread-1", Text: "more"}) {
				if err != nil {
					t.Fatal(err)
				}
				if ev.Artifact != "" {
					artifacts = append(artifacts, ev.Artifact)
				} else {
					states = append(states, ev.State)
				}
			}
			if len(states) != 2 || states[1] != a2a.StateCompleted || len(artifacts) != 1 || artifacts[0] != "410 ms" {
				t.Fatalf("states %v artifacts %v", states, artifacts)
			}
			if got, err := agent.Get(t.Context(), "task-1"); err != nil || got.ID != "task-1" {
				t.Fatalf("get %+v %v", got, err)
			}
			if got, err := agent.Cancel(t.Context(), "task-1"); err != nil || got.State != a2a.StateCanceled {
				t.Fatalf("cancel %+v %v", got, err)
			}
			if err := agent.SetPush(t.Context(), "task-1", a2a.Push{URL: "https://hooks.example/p", Token: "tok"}); err != nil {
				t.Fatal(err)
			}
			if push := tasks.Calls()[len(tasks.Calls())-1].Push; push.TaskID != "task-1" || push.Credentials != "tok" || push.Scheme != "Bearer" {
				t.Fatalf("push %+v", push)
			}
		})
	}
}

func TestTheOutboundClientSeesPortErrorsAsItsOwn(t *testing.T) {
	t.Parallel()
	tasks := &fakeTasks{err: a2a.ErrTaskNotFound}
	agent, _ := dialServed(t, tasks, a2a.BindingJSONRPC)
	if _, err := agent.Get(t.Context(), "nope"); !errors.Is(err, a2a.ErrTaskNotFound) {
		t.Fatal(err)
	}
	tasks.err = a2a.ErrNotCancelable
	if _, err := agent.Cancel(t.Context(), "done"); !errors.Is(err, a2a.ErrNotCancelable) {
		t.Fatal(err)
	}
}
