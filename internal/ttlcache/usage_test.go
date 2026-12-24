package ttlcache

import (
	"runtime"
	"testing"
	"time"
)

func usageOf(t *testing.T, name string) Usage {
	t.Helper()
	for _, u := range Usages() {
		if u.Name == name {
			return u
		}
	}
	t.Fatalf("no usage named %s", name)
	return Usage{}
}

func TestCachesOfOneNameAreTotalledAndOnlyEntriesPushedOutCountAsEvictions(t *testing.T) {
	t.Parallel()
	clk := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	one := New[string, int]("totalled", time.Minute, 10)
	two := New[string, int]("totalled", time.Minute, 10)
	one.now = clk.now
	one.Put("a", 1, 4)
	one.Put("a", 2, 4)
	clk.t = clk.t.Add(time.Minute)
	one.Put("b", 3, 4)
	one.Put("too big", 4, 11)
	two.Put("c", 5, 6)
	if got, want := usageOf(t, "totalled"), (Usage{Name: "totalled", Entries: 2, Sized: true, Bytes: 10}); got != want {
		t.Errorf("usage = %+v, want %+v", got, want)
	}
	two.Put("d", 6, 7)
	if got, want := usageOf(t, "totalled"), (Usage{Name: "totalled", Entries: 2, Sized: true, Bytes: 11, Evictions: 1}); got != want {
		t.Errorf("usage after one entry was pushed out = %+v, want %+v", got, want)
	}
	runtime.KeepAlive(one)
	runtime.KeepAlive(two)
}

func TestACountedCacheReportsNoBytes(t *testing.T) {
	t.Parallel()
	c := NewCounted[string, int]("counted", 0, 2)
	c.Put("a", 1, 1)
	c.Put("b", 2, 1)
	c.Put("c", 3, 1)
	if got, want := usageOf(t, "counted"), (Usage{Name: "counted", Entries: 2, Evictions: 1}); got != want {
		t.Errorf("usage = %+v, want %+v", got, want)
	}
	runtime.KeepAlive(c)
}

func TestADroppedCacheLeavesTheTotalsButKeepsItsEvictions(t *testing.T) {
	t.Parallel()
	func() {
		c := New[string, int]("dropped", 0, 1)
		c.Put("a", 1, 1)
		c.Put("b", 2, 1)
	}()
	want := Usage{Name: "dropped", Sized: true, Evictions: 1}
	got := usageOf(t, "dropped")
	for deadline := time.Now().Add(10 * time.Second); got != want && time.Now().Before(deadline); got = usageOf(t, "dropped") {
		runtime.GC()
		time.Sleep(time.Millisecond)
	}
	if got != want {
		t.Errorf("usage = %+v, want %+v", got, want)
	}
}
