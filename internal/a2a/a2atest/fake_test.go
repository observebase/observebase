package a2atest_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/a2atest"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/domains"
)

type allowAll struct{}

func (allowAll) Allowed(context.Context) (domains.List, error) {
	p, err := domains.ParsePattern(a2atest.Host)
	return domains.List{p}, err
}

func dial(t *testing.T, fake *a2atest.Agent, auth a2a.Auth) a2a.Agent {
	t.Helper()
	out := fake.Serve(t, allowAll{})
	card, err := a2a.FetchCard(t.Context(), out, fake.CardURL(), egress.ReachPrivate)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := a2a.Dial(t.Context(), out, card, a2a.Options{Auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	return agent
}

func wait(t *testing.T, fake *a2atest.Agent) string {
	t.Helper()
	select {
	case id := <-fake.Settled():
		return id
	case <-time.After(10 * time.Second):
		t.Fatal("never settled")
	}
	return ""
}

func TestTheFakeWalksItsScriptAndRecordsWhatItReceived(t *testing.T) {
	t.Parallel()
	fake := a2atest.New(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateFailed}, Message: "gave up"})
	agent := dial(t, fake, a2a.Auth{})
	task, err := agent.Send(t.Context(), a2a.Message{ContextID: "c", Text: "hi", Data: []a2a.Data{{Schema: "s.v1", Value: map[string]int{"n": 1}}}})
	if err != nil {
		t.Fatal(err)
	}
	if wait(t, fake) != task.ID {
		t.Fatal("other task settled")
	}
	got, err := agent.Get(t.Context(), task.ID)
	if err != nil || got.State != a2a.StateFailed || got.Message != "gave up" {
		t.Fatalf("got %+v, %v", got, err)
	}
	received := fake.Received()
	if len(received) != 1 || received[0].Text != "hi" || string(received[0].Data["s.v1"]) != `{"n":1}` {
		t.Fatalf("received %+v", received)
	}
	if requests := fake.Requests(); len(requests) != 2 || requests[0].Method != http.MethodPost || requests[0].Path != a2atest.JSONRPCPath {
		t.Fatalf("requests %+v", requests)
	}
}

func TestTheFakeHoldsATaskThatNeedsAuthUntilItIsCanceled(t *testing.T) {
	t.Parallel()
	fake := a2atest.New(t, a2atest.Script{Binding: a2a.BindingHTTPJSON, Streaming: true, States: []a2a.State{a2a.StateWorking, a2a.StateAuthRequired, a2a.StateCompleted}})
	agent := dial(t, fake, a2a.Auth{})
	var task string
	for ev, err := range agent.Stream(t.Context(), a2a.Message{Text: "hi"}) {
		if err != nil {
			t.Fatal(err)
		}
		task = ev.TaskID
		if ev.State == a2a.StateAuthRequired {
			break
		}
	}
	if got, err := agent.Get(t.Context(), task); err != nil || got.State != a2a.StateAuthRequired {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got, err := agent.Cancel(t.Context(), task); err != nil || got.State != a2a.StateCanceled {
		t.Fatalf("cancel %+v, %v", got, err)
	}
}

func TestTheFakeCardFollowsTheSchemeAndAuthOfTheScript(t *testing.T) {
	t.Parallel()
	for name, s := range map[string]a2atest.Script{
		"bearer": {Bearer: "b"},
		"key":    {APIKey: "k"},
		"oauth":  {OAuth: &a2atest.OAuth{ClientID: "c", Secret: "s", Token: "t"}},
		"none":   {},
	} {
		srv := httptest.NewServer(a2atest.New(t, s))
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+a2a.CardPath, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var card struct {
			SupportedInterfaces []struct{ URL string } `json:"supportedInterfaces"`
			SecuritySchemes     map[string]json.RawMessage
		}
		err = json.NewDecoder(resp.Body).Decode(&card)
		_ = resp.Body.Close()
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(card.SupportedInterfaces) != 2 || !strings.HasPrefix(card.SupportedInterfaces[0].URL, "http://127.0.0.1:") {
			t.Errorf("%s: interfaces %+v", name, card.SupportedInterfaces)
		}
		if want := map[bool]int{true: 0, false: 1}[name == "none"]; len(card.SecuritySchemes) != want {
			t.Errorf("%s: schemes %v", name, card.SecuritySchemes)
		}
	}
}

func TestTheFakeTokenEndpointChecksTheClient(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(a2atest.New(t, a2atest.Script{OAuth: &a2atest.OAuth{ClientID: "c", Secret: "s", Token: "t"}}))
	t.Cleanup(srv.Close)
	post := func(form url.Values, user, pass string) int {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+a2atest.TokenPath, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if user != "" {
			req.SetBasicAuth(user, pass)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	grant := url.Values{"grant_type": {"client_credentials"}}
	if got := post(grant, "c", "s"); got != http.StatusOK {
		t.Errorf("basic: %d", got)
	}
	if got := post(url.Values{"grant_type": {"client_credentials"}, "client_id": {"c"}, "client_secret": {"s"}}, "", ""); got != http.StatusOK {
		t.Errorf("form: %d", got)
	}
	if got := post(grant, "c", "wrong"); got != http.StatusUnauthorized {
		t.Errorf("wrong secret: %d", got)
	}
	if got := post(url.Values{"grant_type": {"password"}}, "c", "s"); got != http.StatusUnauthorized {
		t.Errorf("wrong grant: %d", got)
	}
}

func TestTheFakeDeliversEachPushTwiceWhenAsked(t *testing.T) {
	t.Parallel()
	var deliveries atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		deliveries.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(receiver.Close)
	fake := a2atest.New(t, a2atest.Script{Push: true, DuplicatePush: true, States: []a2a.State{a2a.StateCompleted}})
	agent := dial(t, fake, a2a.Auth{})
	if _, err := agent.Send(t.Context(), a2a.Message{Text: "hi", Push: &a2a.Push{URL: receiver.URL, Token: "t"}}); err != nil {
		t.Fatal(err)
	}
	wait(t, fake)
	if n := deliveries.Load(); n == 0 || n%2 != 0 {
		t.Fatalf("deliveries %d", n)
	}
}

func TestTheFakeRefusesCallsWithoutItsCredentials(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		script a2atest.Script
		good   a2a.Auth
	}{
		"bearer": {a2atest.Script{Bearer: "b"}, a2a.Auth{Kind: a2a.AuthBearer, Secret: "b"}},
		"key":    {a2atest.Script{APIKey: "k"}, a2a.Auth{Kind: a2a.AuthAPIKey, Secret: "k"}},
		"oauth":  {a2atest.Script{OAuth: &a2atest.OAuth{ClientID: "c", Secret: "s", Token: "t"}}, a2a.Auth{Kind: a2a.AuthOAuth2ClientCredentials, ClientID: "c", Secret: "s"}},
	} {
		fake := a2atest.New(t, tc.script)
		if _, err := dial(t, fake, tc.good).Send(t.Context(), a2a.Message{Text: "hi"}); err != nil {
			t.Errorf("%s with credentials: %v", name, err)
		}
		bad := tc.good
		bad.Secret = "wrong"
		if _, err := dial(t, fake, bad).Send(t.Context(), a2a.Message{Text: "hi"}); !errors.Is(err, a2a.ErrUnauthenticated) {
			t.Errorf("%s with wrong credentials: %v", name, err)
		}
	}
}

func TestTheFakeDoesItsWorkWithWhatItReceivedBeforeMovingOn(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	worked := make(chan a2atest.Received, 1)
	fake := a2atest.New(t, a2atest.Script{Work: func(_ context.Context, got a2atest.Received) {
		worked <- got
		<-release
	}})
	agent := dial(t, fake, a2a.Auth{})
	task, err := agent.Send(t.Context(), a2a.Message{ContextID: "c", Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if got := <-worked; got.Text != "hi" || got.ContextID != "c" {
		t.Fatalf("worked on %+v", got)
	}
	if got, err := agent.Get(t.Context(), task.ID); err != nil || got.State != a2a.StateSubmitted {
		t.Fatalf("while working the task is %+v, %v", got, err)
	}
	close(release)
	if wait(t, fake) != task.ID {
		t.Fatal("other task settled")
	}
	if got, err := agent.Get(t.Context(), task.ID); err != nil || got.State != a2a.StateCompleted {
		t.Fatalf("after the work the task is %+v, %v", got, err)
	}
}

func TestTheFakeAsksItsQuestionWhenTheTaskNeedsInputAndTakesTheAnswerOnTheSameTask(t *testing.T) {
	t.Parallel()
	fake := a2atest.New(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateInputRequired, a2a.StateCompleted}, Question: "Which region?", Message: "done"})
	agent := dial(t, fake, a2a.Auth{})
	task, err := agent.Send(t.Context(), a2a.Message{ContextID: "c", Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	wait(t, fake)
	if got, err := agent.Get(t.Context(), task.ID); err != nil || got.State != a2a.StateInputRequired || got.Message != "Which region?" {
		t.Fatalf("asking, the task is %+v, %v", got, err)
	}
	if _, err := agent.Send(t.Context(), a2a.Message{ContextID: task.ContextID, TaskID: task.ID, Text: "eu"}); err != nil {
		t.Fatal(err)
	}
	wait(t, fake)
	if got, err := agent.Get(t.Context(), task.ID); err != nil || got.State != a2a.StateCompleted || got.Message != "done" {
		t.Fatalf("answered, the task is %+v, %v", got, err)
	}
}

func TestTheFakeCountsTheCancelsItReceives(t *testing.T) {
	t.Parallel()
	fake := a2atest.New(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateInputRequired}})
	agent := dial(t, fake, a2a.Auth{})
	task, err := agent.Send(t.Context(), a2a.Message{ContextID: "c", Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	wait(t, fake)
	if got := fake.Canceled(); len(got) != 0 {
		t.Fatalf("canceled before any cancel: %v", got)
	}
	if _, err := agent.Cancel(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	if got := fake.Canceled(); len(got) != 1 || got[0] != task.ID {
		t.Fatalf("canceled = %v, want the task once", got)
	}
}
