package cli

import (
	"context"
	"sync"
	"time"
)

type pace struct {
	poll      time.Duration
	streaming time.Duration
	reopen    time.Duration
	maxReopen time.Duration
}

var runPace = pace{poll: pollInterval, streaming: 15 * time.Second, reopen: defaultStreamRetry, maxReopen: 30 * time.Second}

type runWatch struct {
	c    *client
	id   string
	pace pace
	wake chan struct{}
	stop context.CancelFunc
	done chan struct{}

	mu      sync.Mutex
	live    bool
	changed bool
	ended   bool
}

func watchRun(ctx context.Context, c *client, id string, p pace) *runWatch {
	ctx, stop := context.WithCancel(ctx)
	w := &runWatch{c: c, id: id, pace: p, wake: make(chan struct{}, 1), stop: stop, done: make(chan struct{})}
	go func() {
		defer close(w.done)
		w.follow(ctx)
	}()
	return w
}

func (w *runWatch) close() {
	w.stop()
	<-w.done
}

func (w *runWatch) follow(ctx context.Context) {
	stream := &sseFollower{c: w.c, name: "run", path: "runs/" + w.id + "/events", idle: streamIdleTimeout, handle: w.frame}
	delay := w.pace.reopen
	for {
		received, err := stream.once(ctx)
		w.set(func() { w.live = false })
		if err != nil && !isTransient(err) && !isTooManyStreams(err) {
			return
		}
		if received {
			delay = w.pace.reopen
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(2*delay, w.pace.maxReopen)
	}
}

func (w *runWatch) frame(fr sseFrame) (string, error) {
	switch fr.event {
	case "ready", "resync", "run.changed":
		w.set(func() { w.live, w.changed = true, true })
	case "run.ended":
		w.set(func() { w.ended = true })
	}
	return "", nil
}

func (w *runWatch) set(change func()) {
	w.mu.Lock()
	change()
	w.mu.Unlock()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *runWatch) readAgain() {
	w.set(func() { w.changed = true })
}

func (w *runWatch) seen() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.changed, w.ended = false, false
}

func (w *runWatch) wait() time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case w.ended:
		return 0
	case w.live && !w.changed:
		return w.pace.streaming
	}
	return w.pace.poll
}

func (w *runWatch) next(ctx context.Context, lastRead time.Time) bool {
	for {
		due := time.NewTimer(time.Until(lastRead.Add(w.wait())))
		select {
		case <-ctx.Done():
			due.Stop()
			return false
		case <-due.C:
			return true
		case <-w.wake:
			due.Stop()
		}
	}
}
