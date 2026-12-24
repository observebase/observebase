package ratelimit

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/workspace"
)

var bare = context.Background()

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newWindow(limit int, share func(int) int) (*Window, *clock) {
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	w := New(limit, time.Minute, share)
	w.now = c.now
	return w, c
}

func TestAWindowCountsEachKeyAndResetsWhenItEnds(t *testing.T) {
	t.Parallel()
	w, c := newWindow(2, nil)
	got := []bool{w.Allow(bare, "a"), w.Allow(bare, "a"), w.Allow(bare, "a"), w.Allow(bare, "b")}
	if want := []bool{true, true, false, true}; !equal(got, want) {
		t.Fatalf("Allow = %v, want %v", got, want)
	}
	if w.Limit() != 2 {
		t.Errorf("Limit = %d", w.Limit())
	}
	start := c.t
	for _, step := range []struct {
		elapsed time.Duration
		want    int
	}{
		{0, 60},
		{20 * time.Second, 40},
		{20*time.Second + time.Millisecond, 40},
		{59*time.Second + time.Nanosecond, 1},
		{time.Minute, 1},
		{time.Hour, 1},
	} {
		c.t = start.Add(step.elapsed)
		if got := w.RetryAfterSeconds(bare); got != step.want {
			t.Errorf("RetryAfterSeconds after %s = %d, want %d", step.elapsed, got, step.want)
		}
	}
	c.t = start.Add(time.Minute - time.Nanosecond)
	if w.Allow(bare, "a") {
		t.Errorf("the window ended early")
	}
	c.t = start.Add(time.Minute)
	if !w.Allow(bare, "a") {
		t.Errorf("a new window still refuses")
	}
}

func TestTheShareDividesTheLimit(t *testing.T) {
	t.Parallel()
	w, _ := newWindow(10, func(total int) int { return total / 5 })
	if w.Limit() != 2 {
		t.Fatalf("Limit = %d, want 2", w.Limit())
	}
	got := []bool{w.Allow(bare, "k"), w.Allow(bare, "k"), w.Allow(bare, "k")}
	if want := []bool{true, true, false}; !equal(got, want) {
		t.Errorf("Allow = %v, want %v", got, want)
	}
}

func TestAFullTablePassesNewKeysOn(t *testing.T) {
	t.Parallel()
	w, _ := newWindow(1, nil)
	w.maxKeys = 2
	w.Allow(bare, "a")
	w.Allow(bare, "b")
	got := []bool{w.Allow(bare, "c"), w.Allow(bare, "c"), w.Allow(bare, "a")}
	if want := []bool{true, true, false}; !equal(got, want) {
		t.Errorf("Allow = %v, want %v", got, want)
	}
}

func TestAGateChecksTheCallersOwnLimitBeforeTheTotal(t *testing.T) {
	t.Parallel()
	per, _ := newWindow(1, nil)
	total, _ := newWindow(2, nil)
	g := Gate{PerClient: per, Total: total}
	steps := []struct {
		client string
		want   *Window
	}{
		{"a", nil},
		{"a", per},
		{"b", nil},
		{"c", total},
	}
	for i, s := range steps {
		if got := g.Allow(bare, s.client); got != s.want {
			t.Errorf("step %d (%s): refused by %p, want %p", i, s.client, got, s.want)
		}
	}
}

func TestATryTheTotalRefusesDoesNotCountAgainstTheCaller(t *testing.T) {
	t.Parallel()
	per, _ := newWindow(2, nil)
	per.window = time.Hour
	total, c := newWindow(1, nil)
	per.now = c.now
	g := Gate{PerClient: per, Total: total}
	if g.Allow(bare, "other") != nil {
		t.Fatal("the first call was refused")
	}
	for i := range 5 {
		if got := g.Allow(bare, "a"); got != total {
			t.Fatalf("try %d while the total is spent: refused by %p, want the total %p", i, got, total)
		}
	}
	for i, step := range []struct {
		newTotal bool
		want     *Window
	}{
		{true, nil},
		{false, total},
		{true, nil},
		{true, per},
	} {
		if step.newTotal {
			c.t = c.t.Add(time.Minute)
		}
		if got := g.Allow(bare, "a"); got != step.want {
			t.Errorf("step %d: refused by %p, want %p", i, got, step.want)
		}
	}
}

func TestATryGivenBackLeavesNoKeyInTheTable(t *testing.T) {
	t.Parallel()
	per, _ := newWindow(1, nil)
	per.maxKeys = 1
	total, _ := newWindow(0, nil)
	g := Gate{PerClient: per, Total: total}
	g.Allow(bare, "a")
	if !per.Allow(bare, "b") || per.Allow(bare, "b") {
		t.Error("a caller refused by the total still takes a place in the table")
	}
}

func TestAnIPv6ClientCountsByItsSlash64(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"192.0.2.7":                 "192.0.2.7",
		"::ffff:192.0.2.7":          "192.0.2.7",
		"2001:db8:1:2:aaaa::1":      "2001:db8:1:2::/64",
		"2001:db8:1:2:bbbb::9%eth0": "2001:db8:1:2::/64",
		"2001:db8:1:3::1":           "2001:db8:1:3::/64",
	}
	for in, want := range cases {
		if got := ClientKey(netip.MustParseAddr(in)); got != want {
			t.Errorf("ClientKey(%s) = %q, want %q", in, got, want)
		}
	}
}

func equal(a, b []bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTwoWorkspacesNeverShareACountAWindowOrATable(t *testing.T) {
	t.Parallel()
	mine := workspace.With(context.Background(), workspace.Default())
	theirs := workspace.With(context.Background(), workspace.Workspace{ID: uuid.New()})
	w, c := newWindow(1, nil)
	w.maxKeys = 1
	if !w.Allow(mine, "a") || w.Allow(mine, "a") {
		t.Fatal("the first workspace's own limit did not hold")
	}
	c.t = c.t.Add(30 * time.Second)
	if !w.Allow(theirs, "a") {
		t.Error("another workspace's caller was refused for the first one's count")
	}
	if w.Allow(theirs, "a") {
		t.Error("the other workspace's own limit did not hold")
	}
	w.maxKeys = 2
	w.Allow(mine, "b")
	if !w.Allow(theirs, "x") || w.Allow(theirs, "x") {
		t.Error("a table filled in one workspace passed another's new key on")
	}
	if w.RetryAfterSeconds(mine) != 30 || w.RetryAfterSeconds(theirs) != 60 {
		t.Errorf("retry after: mine %d, theirs %d, want 30 and 60", w.RetryAfterSeconds(mine), w.RetryAfterSeconds(theirs))
	}
	c.t = c.t.Add(31 * time.Second)
	if !w.Allow(mine, "a") || w.Allow(theirs, "a") {
		t.Error("the end of one workspace's window reset another's")
	}
}

func TestATotalCountsEveryWorkspaceTogether(t *testing.T) {
	t.Parallel()
	mine := workspace.With(context.Background(), workspace.Default())
	theirs := workspace.With(context.Background(), workspace.Workspace{ID: uuid.New()})
	per, c := newWindow(5, nil)
	total := NewShared(1, time.Minute, nil)
	total.now = c.now
	g := Gate{PerClient: per, Total: total}
	if g.Allow(mine, "x") != nil {
		t.Fatal("the first call was refused")
	}
	if g.Allow(theirs, "y") != total {
		t.Error("another workspace spent a total the first already used up")
	}
	if g.Allow(mine, "z") != total {
		t.Error("the total did not hold in the workspace that used it")
	}
	if total.RetryAfterSeconds(mine) != total.RetryAfterSeconds(theirs) {
		t.Error("the shared window has a different end in each workspace")
	}
}

func TestSpentReadsAKeysCountWithoutTakingFromIt(t *testing.T) {
	t.Parallel()
	w, c := newWindow(2, nil)
	if w.Spent(bare, "a") {
		t.Error("a fresh window reports a spent key")
	}
	w.Allow(bare, "a")
	w.Spent(bare, "a")
	if w.Spent(bare, "a") {
		t.Error("one of two reported spent, or reading it took from the window")
	}
	w.Allow(bare, "a")
	if !w.Spent(bare, "a") || w.Spent(bare, "b") {
		t.Errorf("after two: a spent %v, b spent %v", w.Spent(bare, "a"), w.Spent(bare, "b"))
	}
	c.t = c.t.Add(time.Minute)
	if w.Spent(bare, "a") {
		t.Error("a key is still spent after its window ended")
	}
}
