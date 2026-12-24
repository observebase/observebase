package licensing

import (
	"testing"
	"time"
)

const tick = 10 * time.Minute

var began = time.Date(2027, 3, 1, 9, 0, 0, 0, time.UTC)

func run(c clock, from time.Time, passes time.Duration) (clock, time.Time) {
	for end := from.Add(passes); from.Before(end); {
		from = from.Add(tick)
		c = c.advance(from)
	}
	return c, from
}

func TestAClockSetBackIsReadAsTheLatestTimeSeen(t *testing.T) {
	t.Parallel()
	c, at := run(clock{latest: began, readAt: began}, began, 60*24*time.Hour)
	if !c.latest.Equal(at) {
		t.Fatalf("after 60 days the latest time is %s, want %s", c.latest, at)
	}
	for _, tc := range []struct {
		back   time.Duration
		behind bool
	}{{time.Hour, false}, {24 * time.Hour, false}, {25 * time.Hour, true}, {59 * 24 * time.Hour, true}} {
		reading := at.Add(-tc.back)
		now, behind := c.now(reading)
		if want := map[bool]time.Time{false: reading, true: at}[tc.behind]; behind != tc.behind || !now.Equal(want) {
			t.Errorf("%s back reads %s, %v", tc.back, now, behind)
		}
	}
	if back := c.advance(at.Add(-59 * 24 * time.Hour)); !back.latest.Equal(at) {
		t.Errorf("the latest time moved back to %s", back.latest)
	}
}

func TestOneWrongJumpForwardLocksNobodyOutOnceTheClockIsCorrected(t *testing.T) {
	t.Parallel()
	c, at := run(clock{latest: began, readAt: began}, began, 24*time.Hour)
	const wrongFor = 2 * time.Hour
	c, _ = run(c, at.AddDate(10, 0, 0), wrongFor)
	at = at.Add(wrongFor)
	if now, behind := c.now(at); behind || !now.Equal(at) {
		t.Errorf("a clock that was ten years ahead for two hours still reads %s, want %s", now, at)
	}

	c, _ = run(c, at.AddDate(10, 0, 0), 3*24*time.Hour)
	at = at.Add(3 * 24 * time.Hour)
	if ahead := c.latest.Sub(at); ahead > 5*24*time.Hour {
		t.Errorf("three days ten years ahead left the latest time %s ahead", ahead)
	}
	c, at = run(c, at, 5*24*time.Hour)
	if now, behind := c.now(at); behind || !now.Equal(at) {
		t.Errorf("five days after the correction the clock still reads %s, want %s", now, at)
	}
}

func TestTheLatestTimeCatchesUpAfterTheServerWasStopped(t *testing.T) {
	t.Parallel()
	c := clock{latest: began, readAt: began}
	at := began.Add(10 * 24 * time.Hour)
	c = c.advance(at)
	if got := c.latest.Sub(began); got != maxClockStep {
		t.Errorf("ten days between two readings count as %s", got)
	}
	if c, at = run(c, at, 10*24*time.Hour); !c.latest.Equal(at) {
		t.Errorf("ten days later the latest time is %s, want %s", c.latest, at)
	}
}
