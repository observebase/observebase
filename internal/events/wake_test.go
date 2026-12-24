package events

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestFollowersOfOneWakeShareARead(t *testing.T) {
	t.Parallel()
	b, _ := newBroker(nil)
	first, _ := b.Follow(inDefault)
	second, _ := b.Follow(inDefault)
	elsewhere, _ := b.Follow(inOther)
	if first.LatestWake() != nil {
		t.Error("a follower has a wake before anything happened")
	}
	b.listening()
	if first.LatestWake() == nil || first.LatestWake() != second.LatestWake() || first.LatestWake() == elsewhere.LatestWake() {
		t.Error("followers share a wake across workspaces, or not within one")
	}
	before := first.LatestWake()
	b.dispatch(inDefault, inDefaultWorkspace(`{"seq":8}`))
	if first.LatestWake() == before || first.LatestWake() != second.LatestWake() {
		t.Error("a new event did not give the followers one new wake")
	}

	var reads atomic.Int64
	read := func() (int64, error) { return reads.Add(1), nil }
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() {
			if got, err := OncePerWake(first.LatestWake(), "page", read); err != nil || got != 1 {
				t.Errorf("shared read = %d %v", got, err)
			}
		})
	}
	all.Wait()
	for name, got := range map[string]func() (int64, error){
		"another key":  func() (int64, error) { return OncePerWake(first.LatestWake(), "other", read) },
		"another wake": func() (int64, error) { return OncePerWake(before, "page", read) },
		"no wake":      func() (int64, error) { return OncePerWake(nil, "page", read) },
	} {
		was := reads.Load()
		if n, err := got(); err != nil || n != was+1 {
			t.Errorf("%s = %d %v, want a read of its own", name, n, err)
		}
	}

	gone := errors.New("the first reader left")
	failing := func() (int64, error) { return 0, gone }
	if _, err := OncePerWake(before, "failed", failing); !errors.Is(err, gone) {
		t.Errorf("failed read = %v", err)
	}
	if _, err := OncePerWake(before, "failed", read); err != nil {
		t.Errorf("a reader got the failure of another: %v", err)
	}
}
