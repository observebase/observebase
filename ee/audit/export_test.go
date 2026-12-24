package audit

import "time"

func (r *Record) At(now time.Time) { r.now = func() time.Time { return now } }

func (c Checkpoint) LateAfter(previous Checkpoint, occurred ...time.Time) time.Time {
	links := make([]link, len(occurred))
	for i, at := range occurred {
		links[i].OccurredAt = at
	}
	return c.lateSince(previous, links)
}

func Joined(periods ...Period) []Period {
	var out []Period
	for _, p := range periods {
		out = withPeriod(out, p)
	}
	return out
}
