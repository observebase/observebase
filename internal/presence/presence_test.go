package presence

import (
	"reflect"
	"testing"
	"time"
)

func TestPresenceIsWorkingThenListeningWithinTheWindowElseOfflineAsDocumented(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	cases := map[string]struct {
		seenAt        time.Time
		seen, working bool
		want          State
	}{
		"working while never seen":  {time.Time{}, false, true, Working},
		"working wins over stale":   {now.Add(-time.Hour), true, true, Working},
		"seen just now":             {now, true, false, Listening},
		"seen at the window edge":   {now.Add(-ListenWindow), true, false, Listening},
		"seen just past the window": {now.Add(-ListenWindow - time.Nanosecond), true, false, Offline},
		"never seen":                {now, false, false, Offline},
	}
	for name, c := range cases {
		if got := Of(c.seenAt, c.seen, c.working, now); got != c.want {
			t.Errorf("%s: Of = %q, want %q", name, got, c.want)
		}
	}
	var got []State
	for _, s := range States.States {
		if got = append(got, State(s.Name)); s.When == "" {
			t.Errorf("state %s has no description", s.Name)
		}
	}
	if want := []State{Working, Listening, Offline}; !reflect.DeepEqual(got, want) {
		t.Errorf("States = %q, want %q", got, want)
	}
}
