package signals

import (
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"
)

var t0 = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func showMoves(moves []Move) []string {
	out := []string{}
	for _, m := range moves {
		since := ""
		if m.Since != nil {
			since = " since " + m.Since.Format("15:04")
		}
		out = append(out, fmt.Sprintf("%s %s %s %.4g->%.4g %s%s", m.Datasource, m.Service, m.Measure, m.Previous, m.Current, m.Change(), since))
	}
	return out
}

func TestRankKeepsTheBiggestMovesThatPassTheirFloorsFromTheFirstReadingOfEach(t *testing.T) {
	t.Parallel()
	steps := []Step{
		{At: t0.Add(-20 * time.Minute), PerMinute: 3},
		{At: t0.Add(-50 * time.Minute), PerMinute: 0.5},
		{At: t0.Add(-30 * time.Minute), PerMinute: math.NaN()},
		{At: t0.Add(-40 * time.Minute), PerMinute: 1},
	}
	first := Reading{Datasource: "prom", Mid: t0.Add(-time.Hour), To: t0, Services: []ServiceReading{
		{Service: "checkout", Current: Window{Calls: 7200, Errors: 120, P95Ms: 300, HasP95: true}, Previous: Window{Calls: 3600, P95Ms: 100, HasP95: true}, ErrorSteps: steps},
		{Service: "quiet", Current: Window{Calls: 30, Errors: 9}, Previous: Window{Calls: 10, Errors: 1}},
		{Service: "steady", Current: Window{Calls: 1000, Errors: 20, P95Ms: 100, HasP95: true}, Previous: Window{Calls: 1000, Errors: 20, P95Ms: 120, HasP95: true}},
		{Service: "idle"},
	}}
	second := Reading{Datasource: "ch", Mid: t0.Add(-time.Hour), To: t0, Services: []ServiceReading{
		{Service: "checkout", Current: Window{Calls: 99999}, Previous: Window{Calls: 1}},
		{Service: "quiet", Current: Window{Calls: 99999}, Previous: Window{Calls: 1}},
		{Service: "cart", Current: Window{Errors: 4}, Previous: Window{Calls: 600, Errors: 60, P95Ms: 50, HasP95: true}},
	}}
	empty := Reading{Datasource: "x", Mid: t0, To: t0, Services: []ServiceReading{{Service: "zero", Current: Window{Calls: 1e6}}}}
	want := []string{
		"ch cart requests_per_second 0.1667->0 down to 0",
		"prom checkout errors_per_minute 0->2 new since 11:40",
		"ch cart errors_per_minute 1->0.06667 down 93%",
		"prom checkout p95_latency_ms 100->300 up 3x",
		"prom checkout requests_per_second 1->2 up 2x",
	}
	if got := showMoves(Rank([]Reading{empty, first, second}, MaxMoves)); !reflect.DeepEqual(got, want) {
		t.Errorf("Rank =\n%q\nwant\n%q", got, want)
	}
	moves := Rank([]Reading{first}, MaxMoves)
	if pts := moves[0].Points; len(pts) != 4 || !pts[0].At.Equal(t0.Add(-50*time.Minute)) {
		t.Errorf("points are not in time order: %+v", pts)
	}
}

func TestMovePointsKeepTheLastThirtySteps(t *testing.T) {
	t.Parallel()
	var steps []Step
	for i := range 40 {
		steps = append(steps, Step{At: t0.Add(time.Duration(i) * time.Minute), PerMinute: float64(i)})
	}
	got := movePoints(steps)
	if len(got) != MaxMovePoints || got[0].PerMinute != 10 || got[29].PerMinute != 39 {
		t.Errorf("points = %d from %v", len(got), got[0])
	}
}

func TestOnsetIsTheFirstStepHalfwayUp(t *testing.T) {
	t.Parallel()
	steps := []Step{{At: t0, PerMinute: 1}, {At: t0.Add(time.Minute), PerMinute: math.Inf(1)}, {At: t0.Add(2 * time.Minute), PerMinute: 6}}
	if at, ok := Onset(steps, 2, 10); !ok || !at.Equal(t0.Add(2*time.Minute)) {
		t.Errorf("Onset = %v, %v", at, ok)
	}
	for _, c := range [][2]float64{{10, 10}, {10, 2}, {0, 100}} {
		if _, ok := Onset(steps, c[0], c[1]); ok {
			t.Errorf("Onset(%v) found a step", c)
		}
	}
}

func TestAChangeIsSaidTheWayTheChatShowsIt(t *testing.T) {
	t.Parallel()
	cases := []struct {
		direction string
		factor    float64
		isNew     bool
		want      string
	}{
		{DirectionUp, 0, true, "new"},
		{DirectionDown, 0, false, "down to 0"},
		{DirectionDown, 0.7, false, "down 30%"},
		{DirectionUp, 1.3, false, "up 30%"},
		{DirectionUp, 1.84, false, "up 1.8x"},
		{DirectionUp, 6, false, "up 6x"},
		{DirectionUp, 12.4, false, "up 12x"},
	}
	for _, c := range cases {
		if got := changeText(c.direction, c.factor, c.isNew); got != c.want {
			t.Errorf("changeText(%s, %v, %v) = %q, want %q", c.direction, c.factor, c.isNew, got, c.want)
		}
	}
	if scored(1, 0, 0, 1.5) != 0 || scored(math.Inf(1), 1, 0, 1.5) != 0 {
		t.Errorf("an infinite or zero ratio scored")
	}
}

func TestPairedWindowsLeaveOutServicesACutListMayHaveDropped(t *testing.T) {
	t.Parallel()
	current, previous := newWindowRead(), newWindowRead()
	current.services["a"] = Window{Calls: 1}
	current.services["b"] = Window{Calls: 2}
	previous.services["a"] = Window{Calls: 3}
	previous.services["c"] = Window{Calls: 4}
	previous.truncated = true
	got := pairWindows(current, previous)
	want := []ServiceReading{
		{Service: "a", Current: Window{Calls: 1}, Previous: Window{Calls: 3}},
		{Service: "c", Previous: Window{Calls: 4}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("pairWindows = %+v", got)
	}
	current.truncated, previous.truncated = true, false
	got = pairWindows(current, previous)
	if len(got) != 2 || got[0].Service != "a" || got[1].Service != "b" {
		t.Errorf("pairWindows with a cut current = %+v", got)
	}
}
