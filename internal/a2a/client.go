package a2a

import (
	"context"
	"iter"
	"net/http"
	"net/url"

	wire "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"

	"github.com/observebase/observebase/internal/egress"
)

type AuthKind string

const (
	AuthNone                    AuthKind = ""
	AuthBearer                  AuthKind = "bearer"
	AuthAPIKey                  AuthKind = "api_key"
	AuthOAuth2ClientCredentials AuthKind = "oauth2_client_credentials" //nolint:gosec // an auth kind, not a credential
)

type Auth struct {
	Kind     AuthKind
	Secret   string
	ClientID string
}

type Options struct {
	Auth  Auth
	Reach egress.Reach
}

type client struct {
	c *a2aclient.Client
}

func Dial(ctx context.Context, out *egress.Client, card Card, opts Options) (Agent, error) {
	if card.doc == nil || card.iface == nil {
		return nil, ErrInvalidCard
	}
	if !permitted(card.iface.URL, opts.Reach != egress.ReachPublic) {
		return nil, ErrInsecureURL
	}
	trip := bounded{next: out.CallTripper(opts.Reach)}
	httpClient := &http.Client{Transport: trip, CheckRedirect: refuseRedirect}
	creds, err := credentials(card.doc, opts, trip)
	if err != nil {
		return nil, err
	}
	doc := *card.doc
	doc.SupportedInterfaces = []*wire.AgentInterface{card.iface}
	c, err := a2aclient.NewFactory(
		a2aclient.WithDefaultsDisabled(),
		a2aclient.WithJSONRPCTransport(httpClient),
		a2aclient.WithRESTTransport(httpClient),
		a2aclient.WithCallInterceptors(creds),
	).CreateFromCard(ctx, &doc)
	if err != nil {
		return nil, ErrNoSupportedBinding
	}
	return client{c: c}, nil
}

func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func permitted(raw string, allowPrivate bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "https" || (allowPrivate && u.Scheme == "http")
}

func (c client) Send(ctx context.Context, m Message) (Task, error) {
	req := &wire.SendMessageRequest{Message: m.wire(), Config: &wire.SendMessageConfig{ReturnImmediately: true}}
	if m.Push != nil {
		req.Config.PushConfig = m.Push.wire(m.TaskID)
	}
	res, err := c.c.SendMessage(ctx, req)
	if err != nil {
		return Task{}, classify(err)
	}
	switch v := res.(type) {
	case *wire.Task:
		return taskOf(v), nil
	case *wire.Message:
		return replyTask(v), nil
	}
	return Task{}, ErrFailed
}

func (c client) Stream(ctx context.Context, m Message) iter.Seq2[Event, error] {
	req := &wire.SendMessageRequest{Message: m.wire()}
	if m.Push != nil {
		req.Config = &wire.SendMessageConfig{PushConfig: m.Push.wire(m.TaskID)}
	}
	return func(yield func(Event, error) bool) {
		for ev, err := range c.c.SendStreamingMessage(ctx, req) {
			if err != nil {
				yield(Event{}, classify(err))
				return
			}
			if !yield(eventOf(ev), nil) {
				return
			}
		}
	}
}

func (c client) Get(ctx context.Context, taskID string) (Task, error) {
	none := 0
	t, err := c.c.GetTask(ctx, &wire.GetTaskRequest{ID: wire.TaskID(taskID), HistoryLength: &none})
	if err != nil {
		return Task{}, classify(err)
	}
	return taskOf(t), nil
}

func (c client) Cancel(ctx context.Context, taskID string) (Task, error) {
	t, err := c.c.CancelTask(ctx, &wire.CancelTaskRequest{ID: wire.TaskID(taskID)})
	if err != nil {
		return Task{}, classify(err)
	}
	return taskOf(t), nil
}

func (c client) SetPush(ctx context.Context, taskID string, p Push) error {
	_, err := c.c.CreateTaskPushConfig(ctx, p.wire(taskID))
	return classify(err)
}
