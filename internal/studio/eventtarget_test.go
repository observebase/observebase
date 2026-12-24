package studio

import (
	"testing"

	"github.com/observebase/observebase/internal/activity"
)

func TestEventTargetNamesTheDashboardAnEventHappenedOn(t *testing.T) {
	cases := []struct {
		name  string
		event activity.Event
		want  string
	}{
		{"an annotation on a dashboard", activity.Event{TargetKind: "annotation", TargetID: "a1", DashboardID: "d1"}, "annotation a1 of dashboard d1"},
		{"a global annotation", activity.Event{TargetKind: "annotation", TargetID: "a1"}, "annotation a1"},
		{"the dashboard itself", activity.Event{TargetKind: "dashboard", TargetID: "d1", DashboardID: "d1"}, "dashboard d1"},
		{"an annotation with a title", activity.Event{TargetKind: "annotation", TargetID: "a1", DashboardID: "d1", Data: []byte(`{"title":"Deploy payment v2"}`)}, `annotation "Deploy payment v2" a1 of dashboard d1`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := eventTarget(c.event); got != c.want {
				t.Fatalf("eventTarget = %q, want %q", got, c.want)
			}
		})
	}
}

func TestEventValueIsTheTitleWhenTheEventHasOne(t *testing.T) {
	titled := activity.Event{TargetKind: "annotation", TargetID: "a1", Data: []byte(`{"title":" Deploy \"x\" "}`)}
	if got := eventValue(titled); got != `"Deploy \"x\""` {
		t.Fatalf("eventValue = %q", got)
	}
	if got := eventValue(activity.Event{TargetKind: "run", TargetID: "r1", Data: []byte(`{}`)}); got != "run r1" {
		t.Fatalf("eventValue without a title = %q", got)
	}
}
