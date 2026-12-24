package inbound_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"testing"
	"time"

	wire "github.com/a2aproject/a2a-go/v2/a2a"

	"github.com/observebase/observebase/internal/a2a/inbound"
	"github.com/observebase/observebase/internal/a2a/serve"
)

type fakePushes struct {
	due     []inbound.Push
	dueErr  error
	doneErr error
	done    []string
}

func (f *fakePushes) Due(context.Context) ([]inbound.Push, error) { return f.due, f.dueErr }

func (f *fakePushes) Done(_ context.Context, p inbound.Push) error {
	f.done = append(f.done, p.Run.ID)
	return f.doneErr
}

type posted struct {
	url    string
	header http.Header
	body   []byte
}

type fakePoster struct {
	answers map[string]func() (int, error)
	posts   []posted
}

func (f *fakePoster) Post(_ context.Context, url string, header http.Header, body []byte) (int, error) {
	f.posts = append(f.posts, posted{url: url, header: header, body: body})
	return f.answers[url]()
}

var pushNow = time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

func duePush(id string, finished time.Duration) inbound.Push {
	return inbound.Push{
		Run:        inbound.Run{ID: id, ThreadID: "thread-" + id, State: inbound.RunSucceeded, At: pushNow.Add(-finished), Answer: &inbound.Answer{Title: "Cart is fine", Markdown: "Cart is fine."}},
		Config:     serve.PushConfig{ID: "default", TaskID: id, URL: "https://hooks.example/" + id},
		FinishedAt: pushNow.Add(-finished),
	}
}

func deliver(t *testing.T, pushes *fakePushes, poster *fakePoster) error {
	t.Helper()
	return inbound.Deliver(pushes, poster, func() time.Time { return pushNow }, slog.New(slog.DiscardHandler))(t.Context())
}

func TestAFinishedTaskIsPushedWithItsCredentialsAndToken(t *testing.T) {
	t.Parallel()
	p := duePush("run-1", time.Minute)
	p.Config.Scheme, p.Config.Credentials, p.Config.Token = "Bearer", "secret", "tok"
	pushes := &fakePushes{due: []inbound.Push{p}}
	poster := &fakePoster{answers: map[string]func() (int, error){p.Config.URL: func() (int, error) { return http.StatusNoContent, nil }}}
	if err := deliver(t, pushes, poster); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pushes.done, []string{"run-1"}) || len(poster.posts) != 1 {
		t.Fatalf("done %v, %d posts", pushes.done, len(poster.posts))
	}
	got := poster.posts[0]
	if got.header.Get("Authorization") != "Bearer secret" || got.header.Get(inbound.NotificationTokenHeader) != "tok" || got.header.Get("Content-Type") != "application/json" {
		t.Errorf("header %v", got.header)
	}
	var res wire.StreamResponse
	if err := res.UnmarshalJSON(got.body); err != nil {
		t.Fatal(err)
	}
	task, ok := res.Event.(*wire.Task)
	if !ok || task.ID != "run-1" || task.ContextID != "thread-run-1" || task.Status.State != wire.TaskStateCompleted || len(task.Artifacts) != 1 {
		t.Errorf("body %s", got.body)
	}
}

func TestAPushWithoutCredentialsSendsNoAuthorization(t *testing.T) {
	t.Parallel()
	p := duePush("run-1", time.Minute)
	poster := &fakePoster{answers: map[string]func() (int, error){p.Config.URL: func() (int, error) { return http.StatusOK, nil }}}
	if err := deliver(t, &fakePushes{due: []inbound.Push{p}}, poster); err != nil {
		t.Fatal(err)
	}
	if h := poster.posts[0].header; h.Get("Authorization") != "" || h.Get(inbound.NotificationTokenHeader) != "" {
		t.Errorf("header %v", h)
	}
}

func TestAPushIsRetriedUntilItLandsIsRefusedOrIsTooOld(t *testing.T) {
	t.Parallel()
	transient := errors.New("connection reset")
	cases := []struct {
		name     string
		status   int
		err      error
		finished time.Duration
		settled  bool
	}{
		{"delivered", http.StatusAccepted, nil, time.Minute, true},
		{"refused by the receiver", http.StatusNotFound, nil, time.Minute, true},
		{"never deliverable", 0, fmt.Errorf("%w: domain not allowed", inbound.ErrUndeliverable), time.Minute, true},
		{"server error", http.StatusBadGateway, nil, time.Minute, false},
		{"too many requests", http.StatusTooManyRequests, nil, time.Minute, false},
		{"timeout", http.StatusRequestTimeout, nil, time.Minute, false},
		{"network error", 0, transient, time.Minute, false},
		{"server error after an hour", http.StatusBadGateway, nil, inbound.PushGiveUp + time.Minute, true},
		{"network error after an hour", 0, transient, inbound.PushGiveUp + time.Minute, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := duePush("run-1", tc.finished)
			pushes := &fakePushes{due: []inbound.Push{p}}
			poster := &fakePoster{answers: map[string]func() (int, error){p.Config.URL: func() (int, error) { return tc.status, tc.err }}}
			if err := deliver(t, pushes, poster); err != nil {
				t.Fatal(err)
			}
			if got := len(pushes.done) == 1; got != tc.settled {
				t.Errorf("settled = %v, want %v", got, tc.settled)
			}
		})
	}
}

func TestEveryDuePushIsTriedAndFailuresToForgetAreReported(t *testing.T) {
	t.Parallel()
	a, b := duePush("run-1", time.Minute), duePush("run-2", time.Minute)
	pushes := &fakePushes{due: []inbound.Push{a, b}, doneErr: errors.New("db down")}
	ok := func() (int, error) { return http.StatusOK, nil }
	poster := &fakePoster{answers: map[string]func() (int, error){a.Config.URL: ok, b.Config.URL: ok}}
	if err := deliver(t, pushes, poster); err == nil || len(poster.posts) != 2 || len(pushes.done) != 2 {
		t.Fatalf("err %v, %d posts, done %v", err, len(poster.posts), pushes.done)
	}
	listErr := errors.New("list failed")
	if err := deliver(t, &fakePushes{dueErr: listErr}, &fakePoster{}); !errors.Is(err, listErr) {
		t.Fatalf("list: %v", err)
	}
}
