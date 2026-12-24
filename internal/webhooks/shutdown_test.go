package webhooks

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/workspace"
)

type stoppingSender struct {
	mu     sync.Mutex
	calls  int
	stopAt int
	stop   context.CancelFunc
	err    error
}

func (s *stoppingSender) Send(context.Context, egress.SendRequest) (egress.SendResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.calls == s.stopAt {
		s.stop()
	}
	return egress.SendResult{Status: 204}, s.err
}

type stoppingPrincipals struct {
	Principals
	stop context.CancelFunc
}

func (p stoppingPrincipals) Principal(ctx context.Context, kind auth.PrincipalKind, id string) (auth.Principal, error) {
	owner, err := p.Principals.Principal(ctx, kind, id)
	p.stop()
	return owner, err
}

func (e *env) renameTimes(src string, n int) {
	e.t.Helper()
	for i := range n {
		e.rename(src, fmt.Sprint("event ", i))
	}
}

func (e *env) assertQuietStop() {
	e.t.Helper()
	if logged := e.logs.String(); strings.Contains(logged, `"level":"ERROR"`) {
		e.t.Errorf("a stopped worker logged an error: %s", logged)
	}
}

func TestAPassThatIsAlreadyCanceledClaimsNothing(t *testing.T) {
	e := newEnv(t)
	e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.rename(src, "one")
	canceled, stop := context.WithCancel(t.Context())
	stop()
	e.worker.pass(canceled)
	if sent := e.recv.take(); len(sent) != 0 {
		t.Errorf("a canceled pass sent %d", len(sent))
	}
	if sent := e.pass(); len(sent) != 1 {
		t.Errorf("the next pass sent %d", len(sent))
	}
	e.assertQuietStop()
}

func TestASendThatIsCanceledMidFlightIsNotRecordedAndGoesOutLater(t *testing.T) {
	e := newEnv(t)
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.rename(src, "one")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	e.worker.Sender = &stoppingSender{stopAt: 1, stop: stop, err: context.Canceled}
	e.worker.pass(ctx)
	if got := e.attempts(hook); len(got) != 0 {
		t.Errorf("attempts = %v", got)
	}
	if h := e.hook(hook); h.ConsecutiveFailures != 0 {
		t.Errorf("a canceled send counted as a failure: %+v", h)
	}
	e.worker.Sender = e.recv
	if sent := e.pass(); len(sent) != 1 {
		t.Errorf("the next pass sent %d", len(sent))
	}
	e.assertQuietStop()
}

func TestAWorkerStoppedBetweenTwoEventsSendsTheRestLater(t *testing.T) {
	e := newEnv(t)
	e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.renameTimes(src, 2)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	sender := &stoppingSender{stopAt: 1, stop: stop}
	e.worker.Sender = sender
	e.worker.pass(ctx)
	if sender.calls != 1 {
		t.Errorf("a stopped worker sent %d", sender.calls)
	}
	e.worker.Sender = e.recv
	if sent := e.pass(); len(sent) != 1 || !strings.Contains(string(sent[0].Body), `"name":"event 1"`) {
		t.Errorf("the next pass sent %d", len(sent))
	}
	e.assertQuietStop()
}

func TestAWorkerStoppedAfterAFullPageStopsBeforeReadingTheNext(t *testing.T) {
	e := newEnv(t)
	e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.renameTimes(src, pageSize+1)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	sender := &stoppingSender{stopAt: pageSize, stop: stop}
	e.worker.Sender = sender
	e.worker.pass(ctx)
	if sender.calls != pageSize {
		t.Errorf("a stopped worker sent %d, want %d", sender.calls, pageSize)
	}
	e.worker.Sender = e.recv
	if sent := e.pass(); len(sent) != 1 {
		t.Errorf("the next pass sent %d", len(sent))
	}
	e.assertQuietStop()
}

func TestAWorkerStoppedWhileReadingTheOwnersAudienceSendsNothing(t *testing.T) {
	e := newEnv(t)
	e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.rename(src, "one")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	e.worker.Principals = stoppingPrincipals{Principals: e.users, stop: stop}
	e.worker.pass(ctx)
	if sent := e.recv.take(); len(sent) != 0 {
		t.Errorf("sent %d", len(sent))
	}
	e.worker.Principals = e.users
	if sent := e.pass(); len(sent) != 1 {
		t.Errorf("the next pass sent %d", len(sent))
	}
	e.assertQuietStop()
}

type capturedFollowers struct {
	broker *events.Broker
	got    chan *events.Follower
}

func (c capturedFollowers) Follow(ctx context.Context) (*events.Follower, error) {
	f, err := c.broker.Follow(ctx)
	if err == nil {
		c.got <- f
	}
	return f, err
}

func TestAWorkerWhoseFollowerEndsPassesOnceMore(t *testing.T) {
	e := newEnv(t)
	hook, _ := e.create("hook", "", activity.TypeWebhookUpdated)
	src, _ := e.create("source", "", activity.TypeWebhookDeleted)
	e.rename(src, "one")
	followers := capturedFollowers{broker: events.NewBroker(e.d.Listen, e.logger, workspace.NewServed(workspace.Default())), got: make(chan *events.Follower, 1)}
	e.worker.Followers = followers
	ctx, stop := context.WithCancel(workspace.With(t.Context(), workspace.Default()))
	defer stop()
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		e.worker.Run(ctx)
	}()
	await := func(what string) {
		t.Helper()
		select {
		case <-e.recv.got:
		case <-time.After(10 * time.Second):
			t.Fatal(what)
		}
	}
	await("the first pass never sent")
	follower := <-followers.got
	e.rename(src, "two")
	follower.Close()
	await("a worker whose follower ended never passed again")
	stop()
	<-runDone
	if sent := e.recv.take(); len(sent) != 2 || !strings.HasPrefix(sent[1].Header.Get("X-Observebase-Delivery"), hook) {
		t.Errorf("sent = %v", sent)
	}
}
