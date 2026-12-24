package a2atest

import (
	"context"
	"encoding/json"
	"iter"
	"net/http"
	"slices"
	"sync"
	"testing"

	wire "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/a2aproject/a2a-go/v2/a2asrv/push"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/egresstest"
)

const (
	Host         = "agent.example"
	JSONRPCPath  = "/a2a"
	RESTPath     = "/a2a/v1"
	TokenPath    = "/oauth/token" //nolint:gosec // a path, not a credential
	APIKeyHeader = "X-Api-Key"    //nolint:gosec // a header name, not a credential
)

type Script struct {
	States            []a2a.State
	Streaming         bool
	Push              bool
	DuplicatePush     bool
	HoldInputRequired bool
	Work              func(context.Context, Received)
	Message           string
	Question          string
	Artifact          string
	Binding           a2a.Binding
	Bearer            string
	APIKey            string
	OAuth             *OAuth
}

type OAuth struct {
	ClientID string
	Secret   string
	Token    string
}

type Request struct {
	Method string
	Path   string
	Header http.Header
}

type Received struct {
	ContextID string
	TaskID    string
	Text      string
	Data      map[string]json.RawMessage
}

type Agent struct {
	script  Script
	mux     *http.ServeMux
	settled chan string

	mu       sync.Mutex
	requests []Request
	received []Received
	canceled []string
	cursor   map[wire.TaskID]int
}

func New(t testing.TB, s Script) *Agent {
	t.Helper()
	if len(s.States) == 0 {
		s.States = []a2a.State{a2a.StateWorking, a2a.StateCompleted}
	}
	a := &Agent{script: s, mux: http.NewServeMux(), settled: make(chan string, 64), cursor: map[wire.TaskID]int{}}
	enforcer, err := a2asrv.NewAgentCardEnforcer(a.Card(""))
	if err != nil {
		t.Fatal(err)
	}
	opts := []a2asrv.RequestHandlerOption{a2asrv.WithCallInterceptors(enforcer)}
	if s.Push {
		sender := pushSender{inner: push.NewHTTPPushSender(&push.HTTPSenderConfig{AllowPrivateNetworks: true, FailOnError: true}), twice: s.DuplicatePush}
		opts = append(opts, a2asrv.WithPushNotifications(push.NewInMemoryStore(), sender))
	}
	handler := a2asrv.NewHandler(executor{a: a}, opts...)
	a.mux.Handle(JSONRPCPath, a.guard(a2asrv.NewJSONRPCHandler(handler)))
	a.mux.Handle(RESTPath+"/", http.StripPrefix(RESTPath, a.guard(a2asrv.NewRESTHandler(handler))))
	a.mux.HandleFunc(a2a.CardPath, a.serveCard)
	if s.OAuth != nil {
		a.mux.HandleFunc(TokenPath, a.serveToken)
	}
	return a
}

func (a *Agent) Serve(t testing.TB, allow egress.Allowlist) *egress.Client {
	t.Helper()
	return egresstest.NewClient(t, allow, a, Host)
}

func (a *Agent) CardURL() string { return "https://" + Host + a2a.CardPath }

func (a *Agent) ServeHTTP(w http.ResponseWriter, r *http.Request) { a.mux.ServeHTTP(w, r) }

func (a *Agent) Settled() <-chan string { return a.settled }

func (a *Agent) Requests() []Request {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.requests)
}

func (a *Agent) Received() []Received {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.received)
}

func (a *Agent) Canceled() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.canceled)
}

func (a *Agent) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.requests = append(a.requests, Request{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone()})
		a.mu.Unlock()
		if !a.authorized(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *Agent) authorized(r *http.Request) bool {
	switch {
	case a.script.Bearer != "":
		return r.Header.Get("Authorization") == "Bearer "+a.script.Bearer
	case a.script.APIKey != "":
		return r.Header.Get(APIKeyHeader) == a.script.APIKey
	case a.script.OAuth != nil:
		return r.Header.Get("Authorization") == "Bearer "+a.script.OAuth.Token
	}
	return true
}

func (a *Agent) Card(base string) *wire.AgentCard {
	jsonrpc := &wire.AgentInterface{URL: base + JSONRPCPath, ProtocolBinding: wire.TransportProtocolJSONRPC, ProtocolVersion: wire.Version}
	rest := &wire.AgentInterface{URL: base + RESTPath, ProtocolBinding: wire.TransportProtocolHTTPJSON, ProtocolVersion: wire.Version}
	ifaces := []*wire.AgentInterface{jsonrpc, rest}
	if a.script.Binding == a2a.BindingHTTPJSON {
		ifaces = []*wire.AgentInterface{rest, jsonrpc}
	}
	card := &wire.AgentCard{
		Name:                "Fake agent",
		Description:         "A scripted A2A agent for tests.",
		Version:             "1.0.0",
		SupportedInterfaces: ifaces,
		Capabilities:        wire.AgentCapabilities{Streaming: a.script.Streaming, PushNotifications: a.script.Push},
		DefaultInputModes:   []string{"text/plain", "application/json"},
		DefaultOutputModes:  []string{"text/plain"},
		Skills:              []wire.AgentSkill{{ID: "investigate", Name: "Investigate", Description: "Looks into a question.", Tags: []string{"test"}}},
	}
	schemes := wire.NamedSecuritySchemes{}
	switch {
	case a.script.Bearer != "":
		schemes["bearer"] = wire.HTTPAuthSecurityScheme{Scheme: "Bearer"}
	case a.script.APIKey != "":
		schemes["key"] = wire.APIKeySecurityScheme{Name: APIKeyHeader, Location: wire.APIKeySecuritySchemeLocationHeader}
	case a.script.OAuth != nil:
		schemes["oauth"] = wire.OAuth2SecurityScheme{Flows: wire.ClientCredentialsOAuthFlow{TokenURL: base + TokenPath, Scopes: map[string]string{}}}
	}
	if len(schemes) > 0 {
		card.SecuritySchemes = schemes
	}
	return card
}

func (a *Agent) serveCard(w http.ResponseWriter, r *http.Request) {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(a.Card(scheme + "://" + r.Host))
}

func (a *Agent) serveToken(w http.ResponseWriter, r *http.Request) {
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostFormValue("client_id"), r.PostFormValue("client_secret")
	}
	if id != a.script.OAuth.ClientID || secret != a.script.OAuth.Secret || r.PostFormValue("grant_type") != "client_credentials" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": a.script.OAuth.Token, "token_type": "Bearer", "expires_in": 3600})
}

func (a *Agent) record(m *wire.Message) Received {
	got := Received{ContextID: m.ContextID, TaskID: string(m.TaskID), Data: map[string]json.RawMessage{}}
	for _, p := range m.Parts {
		switch c := p.Content.(type) {
		case wire.Text:
			got.Text = string(c)
		case wire.Data:
			schema, _ := p.Metadata["schema"].(string)
			raw, err := json.Marshal(c.Value)
			if err == nil {
				got.Data[schema] = raw
			}
		}
	}
	a.mu.Lock()
	a.received = append(a.received, got)
	a.mu.Unlock()
	return got
}

func (a *Agent) next(task wire.TaskID) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cursor[task]
}

func (a *Agent) stop(task wire.TaskID, at int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cursor[task] = at
}

var wireStates = map[a2a.State]wire.TaskState{
	a2a.StateSubmitted:     wire.TaskStateSubmitted,
	a2a.StateWorking:       wire.TaskStateWorking,
	a2a.StateInputRequired: wire.TaskStateInputRequired,
	a2a.StateAuthRequired:  wire.TaskStateAuthRequired,
	a2a.StateCompleted:     wire.TaskStateCompleted,
	a2a.StateFailed:        wire.TaskStateFailed,
	a2a.StateRejected:      wire.TaskStateRejected,
	a2a.StateCanceled:      wire.TaskStateCanceled,
}

type executor struct{ a *Agent }

func (e executor) Execute(ctx context.Context, ec *a2asrv.ExecutorContext) iter.Seq2[wire.Event, error] {
	return func(yield func(wire.Event, error) bool) {
		got := e.a.record(ec.Message)
		if ec.StoredTask == nil && !yield(wire.NewSubmittedTask(ec, ec.Message), nil) {
			return
		}
		if e.a.script.Work != nil {
			e.a.script.Work(ctx, got)
		}
		states := e.a.script.States
		for i := e.a.next(ec.TaskID); i < len(states); i++ {
			state := wireStates[states[i]]
			last := i == len(states)-1
			if last && e.a.script.Artifact != "" && !yield(wire.NewArtifactEvent(ec, wire.NewTextPart(e.a.script.Artifact)), nil) {
				return
			}
			var msg *wire.Message
			if text := e.statusText(state, last); text != "" {
				msg = wire.NewMessageForTask(wire.MessageRoleAgent, ec, wire.NewTextPart(text))
			}
			if !yield(wire.NewStatusUpdateEvent(ec, state, msg), nil) {
				return
			}
			if e.holdsOpen(state) {
				e.a.stop(ec.TaskID, i+1)
				<-ctx.Done()
				return
			}
			if state.Terminal() || state == wire.TaskStateInputRequired {
				e.a.stop(ec.TaskID, i+1)
				return
			}
		}
	}
}

func (e executor) statusText(state wire.TaskState, last bool) string {
	if state == wire.TaskStateInputRequired && e.a.script.Question != "" {
		return e.a.script.Question
	}
	if last {
		return e.a.script.Message
	}
	return ""
}

func (e executor) holdsOpen(state wire.TaskState) bool {
	return state == wire.TaskStateAuthRequired || state == wire.TaskStateInputRequired && e.a.script.HoldInputRequired
}

func (e executor) Cancel(_ context.Context, ec *a2asrv.ExecutorContext) iter.Seq2[wire.Event, error] {
	return func(yield func(wire.Event, error) bool) {
		e.a.mu.Lock()
		e.a.canceled = append(e.a.canceled, string(ec.TaskID))
		e.a.mu.Unlock()
		yield(wire.NewStatusUpdateEvent(ec, wire.TaskStateCanceled, nil), nil)
	}
}

func (e executor) Cleanup(_ context.Context, ec *a2asrv.ExecutorContext, _ wire.SendMessageResult, _ error) {
	select {
	case e.a.settled <- string(ec.TaskID):
	default:
	}
}

type pushSender struct {
	inner *push.HTTPPushSender
	twice bool
}

func (s pushSender) SendPush(ctx context.Context, config *wire.PushConfig, event wire.Event) error {
	if err := s.inner.SendPush(ctx, config, event); err != nil || !s.twice {
		return err
	}
	return s.inner.SendPush(ctx, config, event)
}
