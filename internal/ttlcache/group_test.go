package ttlcache

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCallersOfOneKeyShareOneCall(t *testing.T) {
	t.Parallel()
	g := NewGroup[int](time.Minute, nil)
	release := make(chan struct{})
	started := make(chan struct{})
	calls := 0
	fn := func(context.Context) (int, error) {
		calls++
		close(started)
		<-release
		return 42, nil
	}
	var wg sync.WaitGroup
	results := make([]int, 3)
	wg.Go(func() { results[0], _ = g.Do(context.Background(), "k", fn) })
	<-started
	for i := 1; i < 3; i++ {
		wg.Go(func() {
			results[i], _ = g.Do(context.Background(), "k", func(context.Context) (int, error) { return 0, errors.New("second call ran") })
		})
	}
	for {
		g.mu.Lock()
		waiters := g.calls["k"].waiters
		g.mu.Unlock()
		if waiters == 3 {
			break
		}
	}
	close(release)
	wg.Wait()
	if calls != 1 || results[0] != 42 || results[1] != 42 || results[2] != 42 {
		t.Errorf("calls %d results %v", calls, results)
	}
	if v, err := g.Do(context.Background(), "k", func(context.Context) (int, error) { return 7, nil }); v != 7 || err != nil {
		t.Errorf("a finished call was reused: %d %v", v, err)
	}
}

func TestOneCallerLeavingDoesNotCancelTheOthersButTheLastDoes(t *testing.T) {
	t.Parallel()
	g := NewGroup[int](time.Minute, nil)
	started := make(chan struct{})
	release := make(chan struct{})
	canceled := make(chan struct{})
	fn := func(ctx context.Context) (int, error) {
		close(started)
		select {
		case <-release:
			return 1, nil
		case <-ctx.Done():
			close(canceled)
			<-release
			return 0, ctx.Err()
		}
	}
	first, cancelFirst := context.WithCancel(context.Background())
	firstErr := make(chan error, 1)
	go func() { _, err := g.Do(first, "k", fn); firstErr <- err }()
	<-started
	second, cancelSecond := context.WithCancel(context.Background())
	secondErr := make(chan error, 1)
	go func() { _, err := g.Do(second, "k", fn); secondErr <- err }()
	var shared *call[int]
	for shared == nil {
		g.mu.Lock()
		if c := g.calls["k"]; c.waiters == 2 {
			shared = c
		}
		g.mu.Unlock()
	}
	held := func() bool {
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.calls["k"] == shared
	}
	cancelFirst()
	if err := <-firstErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("first err = %v", err)
	}
	if shared.ctx.Err() != nil || !held() {
		t.Fatalf("the shared call was canceled or dropped while a caller still waited: %v, held %t", shared.ctx.Err(), held())
	}
	cancelSecond()
	if err := <-secondErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("second err = %v", err)
	}
	if shared.ctx.Err() == nil || held() {
		t.Errorf("the last caller leaving kept the shared call: %v, held %t", shared.ctx.Err(), held())
	}
	<-canceled
	close(release)
}

func TestAPanicIsLoggedByTypeAndAnsweredAsAnInternalError(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	g := NewGroup[string](time.Minute, slog.New(slog.NewTextHandler(&logs, nil)))
	v, err := g.Do(context.Background(), "k", func(context.Context) (string, error) { panic(errors.New("secret detail")) })
	if v != "" || !errors.Is(err, ErrPanic) {
		t.Fatalf("Do = %q, %v", v, err)
	}
	if !strings.Contains(logs.String(), "panic_type=*errors.errorString") || strings.Contains(logs.String(), "secret detail") {
		t.Errorf("log = %s", logs.String())
	}
}

func TestTheSharedCallTimesOut(t *testing.T) {
	t.Parallel()
	g := NewGroup[int](time.Millisecond, nil)
	_, err := g.Do(context.Background(), "k", func(ctx context.Context) (int, error) {
		<-ctx.Done()
		return 0, ctx.Err()
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
}
