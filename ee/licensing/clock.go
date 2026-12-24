package licensing

import "time"

const (
	clockTolerance = 24 * time.Hour
	maxClockStep   = 12 * time.Hour
	clockCatchUp   = 2
)

type clock struct {
	latest time.Time
	readAt time.Time
}

func (c clock) advance(reading time.Time) clock {
	passed := min(max(reading.Sub(c.readAt), 0), maxClockStep)
	reached := c.latest.Add(min(clockCatchUp*passed, maxClockStep))
	if reached.After(reading) {
		reached = reading
	}
	return clock{latest: c.latest, readAt: reading}.atLeast(reached)
}

func (c clock) now(reading time.Time) (now time.Time, behind bool) {
	if reading.Before(c.latest.Add(-clockTolerance)) {
		return c.latest, true
	}
	return reading, false
}

func (c clock) atLeast(t time.Time) clock {
	if c.latest.Before(t) {
		c.latest = t
	}
	return c
}
