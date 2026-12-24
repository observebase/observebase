package ttlcache

import (
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newCache(ttl time.Duration, maxCost int64) (*Cache[string, int], *clock) {
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	cache := New[string, int]("test", ttl, maxCost)
	cache.now = c.now
	return cache, c
}

func keys(c *Cache[string, int], names ...string) []string {
	var held []string
	for _, n := range names {
		if _, _, ok := c.Get(n); ok {
			held = append(held, n)
		}
	}
	return held
}

func TestAnEntryExpiresAfterItsTTL(t *testing.T) {
	t.Parallel()
	c, clk := newCache(time.Minute, 10)
	stored := c.Put("a", 1, 1)
	if v, at, ok := c.Get("a"); !ok || v != 1 || !at.Equal(stored) {
		t.Fatalf("Get = %d, %v, %v", v, at, ok)
	}
	clk.t = clk.t.Add(time.Minute - time.Nanosecond)
	if _, _, ok := c.Get("a"); !ok {
		t.Fatalf("expired early")
	}
	clk.t = clk.t.Add(time.Nanosecond)
	if v, at, ok := c.Get("a"); ok || v != 0 || !at.IsZero() {
		t.Fatalf("Get after ttl = %d, %v, %v", v, at, ok)
	}
	if c.cost != 0 {
		t.Errorf("cost after expiry = %d", c.cost)
	}
}

func TestPutSweepsExpiredEntriesAndEvictsTheLeastRecentlyUsed(t *testing.T) {
	t.Parallel()
	c, clk := newCache(time.Minute, 5)
	c.Put("old", 0, 2)
	clk.t = clk.t.Add(30 * time.Second)
	c.Put("a", 1, 2)
	clk.t = clk.t.Add(31 * time.Second)
	c.Put("b", 2, 2)
	if c.cost != 4 || len(c.items) != 2 {
		t.Fatalf("expired entry not swept: cost %d items %d", c.cost, len(c.items))
	}
	c.Get("a")
	c.Put("c", 3, 2)
	if got := keys(c, "a", "b", "c"); len(got) != 2 || got[0] != "a" || got[1] != "c" {
		t.Errorf("held %v, want [a c]", got)
	}
	c.Put("a", 9, 1)
	if v, _, _ := c.Get("a"); v != 9 || c.cost != 3 {
		t.Errorf("replace: value %d cost %d", v, c.cost)
	}
	c.Put("huge", 1, 6)
	if got := keys(c, "a", "c", "huge"); len(got) != 2 {
		t.Errorf("an entry over maxCost was stored or evicted others: %v", got)
	}
	c.Put("full", 1, 5)
	if got := keys(c, "a", "c", "full"); len(got) != 1 || got[0] != "full" {
		t.Errorf("an entry costing exactly maxCost: held %v, want [full]", got)
	}
}

func TestPutSweepsAnEntryTheMomentItsTTLEnds(t *testing.T) {
	t.Parallel()
	c, clk := newCache(time.Minute, 10)
	c.Put("a", 1, 1)
	clk.t = clk.t.Add(time.Minute)
	c.Put("b", 2, 1)
	if c.cost != 1 || len(c.items) != 1 || c.items["b"] == nil {
		t.Errorf("after the ttl: cost %d items %d", c.cost, len(c.items))
	}
}

func TestAZeroTTLKeepsEntriesUntilTheCostBound(t *testing.T) {
	t.Parallel()
	c, clk := newCache(0, 2)
	c.Put("a", 1, 1)
	clk.t = clk.t.Add(24 * time.Hour)
	c.Put("b", 2, 1)
	if got := keys(c, "a", "b"); len(got) != 2 {
		t.Errorf("held %v", got)
	}
}
