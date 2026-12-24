package app

import (
	"slices"
	"testing"
)

func TestTheLastThingStartedStopsFirst(t *testing.T) {
	t.Parallel()
	var stopped []string
	var stopping stops
	for _, name := range []string{"claims", "jobs", "webhooks"} {
		stopping.add(func() { stopped = append(stopped, name) })
	}
	stopping.run()
	if want := []string{"webhooks", "jobs", "claims"}; !slices.Equal(stopped, want) {
		t.Errorf("stopped %q, want %q", stopped, want)
	}
}
