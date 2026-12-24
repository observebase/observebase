package events

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	TypeResync = "resync"

	subscriptionBuffer = 32
	minBackoff         = time.Second
	maxBackoff         = 30 * time.Second
)

var ErrClosed = errors.New("event broker is closed")

type Listener func(ctx context.Context, channel string, onListening func(), handle func(payload string)) error

type subscriberKey struct {
	workspace   uuid.UUID
	dashboardID string
	chatID      string
	userID      string
	runID       string
}

func (k subscriberKey) resync() Event {
	return Event{Type: TypeResync, DashboardID: k.dashboardID, ChatID: k.chatID, RunID: k.runID}
}

type Broker struct {
	listen     Listener
	logger     *slog.Logger
	served     *workspace.Served
	minBackoff time.Duration
	maxBackoff time.Duration

	mu     sync.Mutex
	closed bool
	done   chan struct{}
	byID   map[subscriberKey]map[*Subscription]struct{}

	followers map[*Follower]struct{}
}

func NewBroker(listen Listener, logger *slog.Logger, served *workspace.Served) *Broker {
	return &Broker{
		listen:     listen,
		logger:     logger,
		served:     served,
		minBackoff: minBackoff,
		maxBackoff: maxBackoff,
		done:       make(chan struct{}),
		byID:       map[subscriberKey]map[*Subscription]struct{}{},
		followers:  map[*Follower]struct{}{},
	}
}

func (b *Broker) Run(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-b.done:
			cancel()
		case <-ctx.Done():
		}
	}()

	backoff := b.minBackoff
	for ctx.Err() == nil {
		established := false
		onListening := func() {
			established = true
			b.listening()
		}
		err := b.listen(ctx, Channel, onListening, func(payload string) { b.dispatch(ctx, payload) })
		if ctx.Err() != nil {
			return
		}
		b.logger.Warn("event listener failed", logattrs.Failure("event_listener_failed", err, slog.Duration("retry_in", backoff))...)
		if established {
			backoff = b.minBackoff
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, b.maxBackoff)
	}
}

func (b *Broker) Subscribe(ctx context.Context, dashboardID string) (*Subscription, error) {
	return b.subscribe(subscriberKey{workspace: workspaceOf(ctx), dashboardID: dashboardID})
}

func (b *Broker) SubscribeChat(ctx context.Context, chatID string) (*Subscription, error) {
	return b.subscribe(subscriberKey{workspace: workspaceOf(ctx), chatID: chatID})
}

func (b *Broker) SubscribeUser(ctx context.Context, userID string) (*Subscription, error) {
	return b.subscribe(subscriberKey{workspace: workspaceOf(ctx), userID: userID})
}

func (b *Broker) SubscribeRun(ctx context.Context, runID string) (*Subscription, error) {
	return b.subscribe(subscriberKey{workspace: workspaceOf(ctx), runID: runID})
}

func (b *Broker) subscribe(key subscriberKey) (*Subscription, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	s := &Subscription{
		broker: b,
		key:    key,
		events: make(chan Event, subscriptionBuffer),
		done:   make(chan struct{}),
	}
	subs := b.byID[key]
	if subs == nil {
		subs = map[*Subscription]struct{}{}
		b.byID[key] = subs
	}
	subs[s] = struct{}{}
	return s, nil
}

func (b *Broker) Follow(ctx context.Context) (*Follower, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	f := &Follower{
		broker:    b,
		workspace: workspaceOf(ctx),
		wakes:     make(chan struct{}, 1),
		done:      make(chan struct{}),
	}
	b.followers[f] = struct{}{}
	return f, nil
}

func (b *Broker) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	close(b.done)
	for id, subs := range b.byID {
		for s := range subs {
			s.finish()
		}
		delete(b.byID, id)
	}
	for f := range b.followers {
		f.finish()
		delete(b.followers, f)
	}
}

func (b *Broker) listening() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.wakeFollowersLocked(nil)
	for key, subs := range b.byID {
		for s := range subs {
			b.deliverLocked(s, key.resync())
		}
	}
}

func (b *Broker) dispatch(ctx context.Context, payload string) {
	var n notice
	err := json.Unmarshal([]byte(payload), &n)
	live := n.Event != nil && n.Type != "" && (n.DashboardID != "" || n.ChatID != "" || n.UserID != "" || n.RunID != "")
	if err != nil || (n.Seq <= 0 && !live) {
		b.logger.Warn("skipping malformed event payload", slog.String("reason", malformedReason(err)))
		return
	}
	ctx, ok := b.served.Admit(ctx, b.logger, Channel, n.Workspace)
	if !ok {
		return
	}
	in := workspaceOf(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	if n.Seq > 0 {
		b.wakeFollowersLocked(&in)
	}
	if !live {
		return
	}
	for s := range b.byID[subscriberKey{workspace: in, dashboardID: n.DashboardID, chatID: n.ChatID, userID: n.UserID, runID: n.RunID}] {
		b.deliverLocked(s, *n.Event)
	}
}

func workspaceOf(ctx context.Context) uuid.UUID {
	w, _ := workspace.From(ctx)
	return w.ID
}

func (b *Broker) wakeFollowersLocked(only *uuid.UUID) {
	wakes := map[uuid.UUID]*Wake{}
	for f := range b.followers {
		if only != nil && f.workspace != *only {
			continue
		}
		if wakes[f.workspace] == nil {
			wakes[f.workspace] = &Wake{}
		}
		f.latest.Store(wakes[f.workspace])
		select {
		case f.wakes <- struct{}{}:
		default:
		}
	}
}

func malformedReason(err error) string {
	if err != nil {
		return "not an event object"
	}
	return "missing type or dashboard_id, chat_id, user_id or run_id"
}

func (b *Broker) deliverLocked(s *Subscription, ev Event) {
	select {
	case s.events <- ev:
	default:
		b.logger.Debug("dropping slow event subscriber", slog.String("dashboard_id", s.key.dashboardID), slog.String("chat_id", s.key.chatID), slog.String("agent_request_id", s.key.runID))
		s.dropped.Store(true)
		b.removeLocked(s)
		s.finish()
	}
}

func (b *Broker) removeLocked(s *Subscription) {
	subs := b.byID[s.key]
	delete(subs, s)
	if len(subs) == 0 {
		delete(b.byID, s.key)
	}
}

type Subscription struct {
	broker     *Broker
	key        subscriberKey
	events     chan Event
	done       chan struct{}
	finishOnce sync.Once
	dropped    atomic.Bool
}

func (s *Subscription) Events() <-chan Event { return s.events }

func (s *Subscription) Done() <-chan struct{} { return s.done }

func (s *Subscription) Dropped() bool { return s.dropped.Load() }

func (s *Subscription) Close() {
	s.broker.mu.Lock()
	s.broker.removeLocked(s)
	s.broker.mu.Unlock()
	s.finish()
}

func (s *Subscription) finish() {
	s.finishOnce.Do(func() { close(s.done) })
}

type Follower struct {
	broker     *Broker
	workspace  uuid.UUID
	wakes      chan struct{}
	latest     atomic.Pointer[Wake]
	done       chan struct{}
	finishOnce sync.Once
}

func (f *Follower) Wakes() <-chan struct{} { return f.wakes }

func (f *Follower) LatestWake() *Wake { return f.latest.Load() }

func (f *Follower) Done() <-chan struct{} { return f.done }

func (f *Follower) Close() {
	f.broker.mu.Lock()
	delete(f.broker.followers, f)
	f.broker.mu.Unlock()
	f.finish()
}

func (f *Follower) finish() {
	f.finishOnce.Do(func() { close(f.done) })
}
