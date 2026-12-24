package audit_test

import (
	"slices"
	"testing"
	"time"

	"github.com/observebase/observebase/ee/audit"
)

func TestACheckpointSaysSinceWhenItsEventsWereUnprotected(t *testing.T) {
	t.Parallel()
	signed := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	ago := func(minutes int) time.Time { return signed.Add(-time.Duration(minutes) * time.Minute) }
	earlier := func(minutes int) audit.Checkpoint {
		return audit.Checkpoint{Number: 1, SignedAt: ago(minutes)}
	}
	for _, c := range []struct {
		name     string
		previous audit.Checkpoint
		occurred []time.Time
		want     time.Time
	}{
		{"a live record", earlier(1), []time.Time{ago(1)}, time.Time{}},
		{"exactly the limit", earlier(30), nil, time.Time{}},
		{"off with no event", earlier(31), nil, ago(31)},
		{"off with newer events", earlier(90), []time.Time{ago(60), ago(5)}, ago(90)},
		{"catching up after a pause", earlier(0), []time.Time{ago(60), ago(80)}, ago(80)},
		{"a first checkpoint of new events", audit.Checkpoint{}, []time.Time{ago(2)}, time.Time{}},
		{"a first checkpoint of an old trail", audit.Checkpoint{}, []time.Time{ago(900), ago(2)}, ago(900)},
	} {
		if got := (audit.Checkpoint{Number: 2, SignedAt: signed}).LateAfter(c.previous, c.occurred...); !got.Equal(c.want) {
			t.Errorf("%s is late since %s, want %s", c.name, got, c.want)
		}
	}
}

func TestLatePeriodsThatTouchAreOnePeriod(t *testing.T) {
	t.Parallel()
	at := func(hour int) time.Time { return time.Date(2027, 3, 1, hour, 0, 0, 0, time.UTC) }
	span := func(from, to int) audit.Period { return audit.Period{From: at(from), To: at(to)} }
	open := audit.Period{From: at(9)}
	for _, c := range []struct {
		name string
		got  []audit.Period
		want []audit.Period
	}{
		{"apart", audit.Joined(span(1, 2), span(3, 4)), []audit.Period{span(1, 2), span(3, 4)}},
		{"touching", audit.Joined(span(1, 2), span(2, 4)), []audit.Period{span(1, 4)}},
		{"reaching back over two", audit.Joined(span(1, 2), span(3, 4), span(2, 5)), []audit.Period{span(1, 5)}},
		{"still off", audit.Joined(span(1, 2), open), []audit.Period{span(1, 2), open}},
		{"still off since it caught up", audit.Joined(span(8, 9), open), []audit.Period{{From: at(8)}}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
}
