package events

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

var (
	inDefault      = workspace.With(context.Background(), workspace.Default())
	otherWorkspace = workspace.Workspace{ID: uuid.New()}
	inOther        = workspace.With(context.Background(), otherWorkspace)
)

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

func newBroker(listen Listener) (*Broker, *syncBuffer) {
	logs := &syncBuffer{}
	b := NewBroker(listen, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})), workspace.NewServed(workspace.Default(), otherWorkspace))
	b.minBackoff, b.maxBackoff = time.Nanosecond, time.Nanosecond
	return b, logs
}

func next[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
	}
	var zero T
	return zero
}

func empty[T any](t *testing.T, ch <-chan T) {
	t.Helper()
	select {
	case v := <-ch:
		t.Fatalf("unexpected %v", v)
	default:
	}
}

func TestEventsReachOnlyTheirDashboardAndSequencesWakeFollowers(t *testing.T) {
	t.Parallel()
	b, logs := newBroker(nil)
	d1, _ := b.Subscribe(inDefault, "d1")
	d2, _ := b.Subscribe(inDefault, "d2")
	f, _ := b.Follow(inDefault)

	b.dispatch(inDefault, inDefaultWorkspace(`{"seq":7,"type":"version.created","dashboard_id":"d1","version":3,"author":{"kind":"user","id":"u","name":"Ada"}}`))
	got := next(t, d1.Events())
	want := Event{Type: TypeVersionCreated, DashboardID: "d1", Version: 3, Author: &Author{Kind: "user", ID: "u", Name: "Ada"}}
	if got.Type != want.Type || got.DashboardID != want.DashboardID || got.Version != want.Version || *got.Author != *want.Author {
		t.Errorf("event = %+v, want %+v", got, want)
	}
	empty(t, d2.Events())
	next(t, f.Wakes())

	b.dispatch(inDefault, inDefaultWorkspace(`{"seq":8}`))
	b.dispatch(inDefault, inDefaultWorkspace(`{"seq":9}`))
	next(t, f.Wakes())
	empty(t, f.Wakes())
	empty(t, d1.Events())

	b.dispatch(inDefault, inDefaultWorkspace(`{"type":"comment.created","dashboard_id":"d2","comment_id":"c"}`))
	if got := next(t, d2.Events()); got != (Event{Type: TypeCommentCreated, DashboardID: "d2", CommentID: "c"}) {
		t.Errorf("live event = %+v", got)
	}
	empty(t, f.Wakes())

	b.dispatch(inDefault, `not json`)
	b.dispatch(inDefault, inDefaultWorkspace(`{"type":"comment.created"}`))
	if got := logValues(logs.String(), "reason="); !reflect.DeepEqual(got, []string{"not an event object", "missing type or dashboard_id, chat_id, user_id or run_id"}) {
		t.Errorf("reasons %q in logs = %s", got, logs)
	}

	d1.Close()
	b.dispatch(inDefault, inDefaultWorkspace(`{"type":"version.created","dashboard_id":"d1"}`))
	select {
	case <-d1.Done():
	default:
		t.Error("a closed subscription is not done")
	}
	empty(t, d1.Events())
	f.Close()
	<-f.Done()
}

func TestAChatEventReachesOnlyTheSubscribersOfItsChat(t *testing.T) {
	t.Parallel()
	b, _ := newBroker(nil)
	c1, _ := b.SubscribeChat(inDefault, "c1")
	c2, _ := b.SubscribeChat(inDefault, "c2")
	d1, _ := b.Subscribe(inDefault, "c1")

	b.dispatch(inDefault, inDefaultWorkspace(`{"type":"chat.message","chat_id":"c1","message_id":"m","thread_id":"t"}`))
	if got := next(t, c1.Events()); got != (Event{Type: TypeChatMessage, ChatID: "c1", MessageID: "m", ThreadID: "t"}) {
		t.Errorf("chat event = %+v", got)
	}
	empty(t, c2.Events())
	empty(t, d1.Events())

	b.dispatch(inDefault, inDefaultWorkspace(`{"type":"thread.digest","chat_id":"c2","thread_id":"t"}`))
	if got := next(t, c2.Events()); got != (Event{Type: TypeThreadDigest, ChatID: "c2", ThreadID: "t"}) {
		t.Errorf("digest event = %+v", got)
	}
	empty(t, c1.Events())
}

func TestARunsEventsReachOnlyTheSubscribersOfThatRunAndAReconnectResyncsThem(t *testing.T) {
	t.Parallel()
	b, _ := newBroker(nil)
	r1, _ := b.SubscribeRun(inDefault, "r1")
	r2, _ := b.SubscribeRun(inDefault, "r2")
	c1, _ := b.SubscribeChat(inDefault, "r1")

	b.dispatch(inDefault, inDefaultWorkspace(`{"type":"run.text","run_id":"r1","claim_epoch":2,"start":3,"end":5,"text":"<>"}`))
	if got := next(t, r1.Events()); got != (Event{Type: TypeRunText, RunID: "r1", ClaimEpoch: 2, Start: 3, End: 5, Text: "<>"}) {
		t.Errorf("run event = %+v", got)
	}
	empty(t, r2.Events())
	empty(t, c1.Events())

	b.listening()
	if got := next(t, r2.Events()); got != (Event{Type: TypeResync, RunID: "r2"}) {
		t.Errorf("run resync = %+v", got)
	}
}

func TestAChatSubscriptionIsResyncedWithItsChatID(t *testing.T) {
	t.Parallel()
	b, _ := newBroker(nil)
	c, _ := b.SubscribeChat(inDefault, "c1")
	d, _ := b.Subscribe(inDefault, "d1")
	b.listening()
	if got := next(t, c.Events()); got != (Event{Type: TypeResync, ChatID: "c1"}) {
		t.Errorf("chat resync = %+v", got)
	}
	if got := next(t, d.Events()); got != (Event{Type: TypeResync, DashboardID: "d1"}) {
		t.Errorf("dashboard resync = %+v", got)
	}
}

func TestARoleChangeReachesOnlyTheStreamsOfItsUserInItsWorkspace(t *testing.T) {
	t.Parallel()
	b, _ := newBroker(nil)
	u1, _ := b.SubscribeUser(inDefault, "u1")
	u2, _ := b.SubscribeUser(inDefault, "u2")
	d1, _ := b.Subscribe(inDefault, "u1")
	other, _ := b.SubscribeUser(inOther, "u1")

	b.dispatch(inDefault, inDefaultWorkspace(`{"type":"role.changed","user_id":"u1"}`))
	if got := next(t, u1.Events()); got != (Event{Type: TypeRoleChanged, UserID: "u1"}) {
		t.Errorf("role event = %+v", got)
	}
	empty(t, u2.Events())
	empty(t, d1.Events())
	empty(t, other.Events())
}

func TestASlowSubscriberIsDroppedInsteadOfBlocking(t *testing.T) {
	t.Parallel()
	b, _ := newBroker(nil)
	s, _ := b.Subscribe(inDefault, "d")
	for range subscriptionBuffer + 1 {
		b.dispatch(inDefault, inDefaultWorkspace(`{"type":"comment.updated","dashboard_id":"d"}`))
	}
	<-s.Done()
	if !s.Dropped() || len(b.byID) != 0 {
		t.Errorf("dropped %v, subscriptions left %d", s.Dropped(), len(b.byID))
	}
}

func TestClosingTheBrokerEndsEverySubscriberAndRefusesNewOnes(t *testing.T) {
	t.Parallel()
	b, _ := newBroker(func(ctx context.Context, _ string, _ func(), _ func(string)) error {
		<-ctx.Done()
		return ctx.Err()
	})
	s, _ := b.Subscribe(inDefault, "d")
	f, _ := b.Follow(inDefault)
	b.Close()
	b.Close()
	<-s.Done()
	<-f.Done()
	if s.Dropped() {
		t.Error("a closed broker marks its subscribers dropped")
	}
	if _, err := b.Subscribe(inDefault, "d"); !errors.Is(err, ErrClosed) {
		t.Errorf("Subscribe err = %v", err)
	}
	if _, err := b.Follow(inDefault); !errors.Is(err, ErrClosed) {
		t.Errorf("Follow err = %v", err)
	}
	b.Run(context.Background())
}

func TestTheListenerIsRetriedAndEachReconnectResyncsSubscribers(t *testing.T) {
	t.Parallel()
	attempts := make(chan int, 8)
	n := 0
	b, logs := newBroker(func(ctx context.Context, channel string, onListening func(), handle func(string)) error {
		n++
		attempts <- n
		if channel != Channel {
			t.Errorf("channel = %q", channel)
		}
		switch n {
		case 1:
			onListening()
			handle(inDefaultWorkspace(`{"seq":1}`))
			return errors.New("connection reset")
		case 2:
			return errors.New("dial failed")
		}
		onListening()
		<-ctx.Done()
		return ctx.Err()
	})
	s, _ := b.Subscribe(inDefault, "d")
	f, _ := b.Follow(inDefault)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()
	for want := 1; want <= 3; want++ {
		if got := next(t, attempts); got != want {
			t.Fatalf("attempt %d, want %d", got, want)
		}
	}
	if got := next(t, s.Events()); got != (Event{Type: TypeResync, DashboardID: "d"}) {
		t.Errorf("first resync = %+v", got)
	}
	if got := next(t, s.Events()); got != (Event{Type: TypeResync, DashboardID: "d"}) {
		t.Errorf("second resync = %+v", got)
	}
	next(t, f.Wakes())
	cancel()
	<-done
	if got := strings.Count(logs.String(), `msg="event listener failed" error_code=event_listener_failed`); got != 2 || strings.Contains(logs.String(), "connection reset") {
		t.Errorf("want two coded failure lines without the error text: %s", logs)
	}
}

func logValues(logs, key string) []string {
	var out []string
	for line := range strings.SplitSeq(logs, "\n") {
		_, value, ok := strings.Cut(line, " "+key)
		if !ok {
			continue
		}
		if quoted, err := strconv.QuotedPrefix(value); err == nil {
			value, _ = strconv.Unquote(quoted)
		} else {
			value = strings.Fields(value)[0]
		}
		out = append(out, value)
	}
	return out
}

func TestTheRetryWaitDoublesUpToItsCapAndResetsOnceListening(t *testing.T) {
	t.Parallel()
	attempts := make(chan int, 8)
	n := 0
	b, logs := newBroker(func(ctx context.Context, _ string, onListening func(), _ func(string)) error {
		n++
		attempts <- n
		switch n {
		case 4:
			onListening()
		case 6:
			<-ctx.Done()
			return ctx.Err()
		}
		return errors.New("dial failed")
	})
	b.maxBackoff = 3 * time.Nanosecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()
	for want := 1; want <= 6; want++ {
		if got := next(t, attempts); got != want {
			t.Fatalf("attempt %d, want %d", got, want)
		}
	}
	cancel()
	<-done
	if got, want := logValues(logs.String(), "retry_in="), []string{"1ns", "2ns", "3ns", "3ns", "2ns"}; !reflect.DeepEqual(got, want) {
		t.Errorf("retry waits = %v, want %v", got, want)
	}
}

func TestAnAuthorNameIsCapped(t *testing.T) {
	t.Parallel()
	a := NewAuthor("user", "u", strings.Repeat("é", 300))
	if got := []rune(a.Name); len(got) != 256 || a.Kind != "user" || a.ID != "u" {
		t.Errorf("author = %d runes, %+v", len(got), a)
	}
	if got := NewAuthor("user", "u", "Ada").Name; got != "Ada" {
		t.Errorf("short name changed: %q", got)
	}
}

type recordingDB struct {
	dbsqlc.DBTX
	args []any
	err  error
}

func (r *recordingDB) Exec(_ context.Context, _ string, args ...any) (pgconn.CommandTag, error) {
	r.args = args
	return pgconn.CommandTag{}, r.err
}

func TestNotifySendsTheSequenceAndLiveEventOnTheOneChannel(t *testing.T) {
	t.Parallel()
	cases := []struct {
		seq  int64
		live *Event
		want string
	}{
		{5, nil, `{"seq":5}`},
		{-1, &Event{Type: TypeDashboardDeleted, DashboardID: "d"}, `{"type":"dashboard.deleted","dashboard_id":"d"}`},
		{6, &Event{Type: TypeRoleChanged, DashboardID: "d", BuildSaves: 2}, `{"seq":6,"type":"role.changed","dashboard_id":"d","build_saves":2}`},
		{-1, &Event{Type: TypeChatMessage, ChatID: "c", ThreadID: "t", MessageID: "m"}, `{"type":"chat.message","chat_id":"c","thread_id":"t","message_id":"m"}`},
		{0, &Event{Type: TypeRunText, RunID: "r", ClaimEpoch: 1, End: 3, Text: "<&>"}, `{"type":"run.text","run_id":"r","claim_epoch":1,"end":3,"text":"<&>"}`},
	}
	for _, c := range cases {
		db := &recordingDB{}
		if err := Notify(context.Background(), dbsqlc.New(db), c.seq, c.live); err != nil {
			t.Fatal(err)
		}
		if len(db.args) != 2 || db.args[0] != Channel || db.args[1] != c.want {
			t.Errorf("args = %v, want [%s %s]", db.args, Channel, c.want)
		}
	}
	changed := &recordingDB{}
	if err := NotifyRunChanged(context.Background(), dbsqlc.New(changed), "r"); err != nil || changed.args[1] != `{"type":"run.changed","run_id":"r"}` {
		t.Errorf("a changed run sends %v, %v", changed.args, err)
	}
	db := &recordingDB{}
	if err := Notify(context.Background(), dbsqlc.New(db), 0, nil); !errors.Is(err, errEmptyNotice) || db.args != nil {
		t.Errorf("empty notice err = %v", err)
	}
	db.err = errors.New("tx aborted")
	if err := Notify(context.Background(), dbsqlc.New(db), 1, nil); err == nil || err.Error() != "notify event: tx aborted" {
		t.Errorf("err = %v", err)
	}
}

type cancelOnWrite struct{ cancel context.CancelFunc }

func (c cancelOnWrite) Write(p []byte) (int, error) {
	c.cancel()
	return len(p), nil
}

func TestCancellingDuringTheRetryWaitStopsTheBrokerWithoutAnotherAttempt(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	attempts := 0
	b := NewBroker(func(context.Context, string, func(), func(string)) error {
		attempts++
		return errors.New("dial failed")
	}, slog.New(slog.NewTextHandler(cancelOnWrite{cancel}, nil)), workspace.NewServed(workspace.Default()))
	b.minBackoff, b.maxBackoff = time.Hour, time.Hour
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()
	next(t, done)
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
}

func TestAnEventReachesOnlyTheSubscribersAndFollowersOfItsWorkspace(t *testing.T) {
	t.Parallel()
	b, _ := newBroker(nil)
	mine, _ := b.Subscribe(inDefault, "d")
	theirs, _ := b.Subscribe(inOther, "d")
	myFollower, _ := b.Follow(inDefault)
	theirFollower, _ := b.Follow(inOther)

	b.dispatch(inDefault, `{"workspace":"`+otherWorkspace.ID.String()+`","seq":4,"type":"comment.created","dashboard_id":"d","comment_id":"c"}`)
	if got := next(t, theirs.Events()); got.CommentID != "c" {
		t.Errorf("event = %+v", got)
	}
	next(t, theirFollower.Wakes())
	empty(t, mine.Events())
	empty(t, myFollower.Wakes())
}

func TestAPayloadWithoutAWorkspaceOrForAnUnservedOneIsDropped(t *testing.T) {
	t.Parallel()
	b, logs := newBroker(nil)
	mine, _ := b.Subscribe(inDefault, "d")
	theirs, _ := b.Subscribe(inOther, "d")
	f, _ := b.Follow(inDefault)

	b.dispatch(inDefault, `{"seq":1,"type":"comment.created","dashboard_id":"d","comment_id":"old"}`)
	b.dispatch(inDefault, `{"workspace":"`+uuid.NewString()+`","seq":2,"type":"comment.created","dashboard_id":"d"}`)
	b.dispatch(inDefault, `{"workspace":"not-a-uuid","seq":2,"type":"comment.created","dashboard_id":"d"}`)
	empty(t, mine.Events())
	empty(t, theirs.Events())
	empty(t, f.Wakes())
	if got := strings.Count(logs.String(), "dropped"); got != 3 {
		t.Errorf("dropped payloads logged %d times, want 3: %s", got, logs)
	}
}

func inDefaultWorkspace(payload string) string {
	return strings.Replace(payload, "{", `{"workspace":"`+workspace.DefaultID+`",`, 1)
}

func TestAnEventNamesTheWorkspaceItWasSentIn(t *testing.T) {
	t.Parallel()
	db := &recordingDB{}
	if err := Notify(inOther, dbsqlc.New(db), 3, nil); err != nil {
		t.Fatal(err)
	}
	var n notice
	if err := json.Unmarshal([]byte(db.args[1].(string)), &n); err != nil || n.Workspace != otherWorkspace.ID.String() || n.Seq != 3 {
		t.Errorf("payload %v = %+v, %v", db.args, n, err)
	}
}
