package signals

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func texts(list []Suggestion) []string {
	out := []string{}
	for _, s := range list {
		out = append(out, string(s.Kind)+"/"+string(s.Basis)+": "+s.Text)
	}
	return out
}

func TestSuggestBuildsQuestionsFromMovesThenDashboardsThenServices(t *testing.T) {
	t.Parallel()
	since := t0.Add(-25 * time.Minute)
	rollout := Rollout{Service: "cart", Version: "v2.1", At: t0.Add(-26 * time.Hour)}
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	in := SuggestInput{
		Window:   time.Hour,
		Now:      t0,
		Location: berlin,
		Moves: []Move{
			{Service: "cart", Measure: MeasureRequests, New: true},
			{Service: "checkout", Measure: MeasureErrors, Direction: DirectionUp, Since: &since},
			{Service: "checkout", Measure: MeasureLatency, Direction: DirectionUp},
			{Service: "search", Measure: MeasureRequests, Direction: DirectionDown, Factor: 0.5},
		},
		Rollouts:   []Rollout{rollout},
		Services:   []string{"frontend", "checkout"},
		Dashboards: map[string]DashboardRef{"checkout": {ID: "d1", Title: "Checkout overview"}},
		Readable:   true,
		Limit:      MaxSuggestions,
	}
	want := []string{
		"investigate/changed: Why did checkout errors rise at 12:35?",
		"ask/changed: What changed in cart after version v2.1 rolled out at 28 Feb 11:00?",
		"ask/changed: Which checkout routes are slowest right now?",
		"revise/changed: Add an errors per minute panel to Checkout overview",
		"ask/changed: Why are search requests per second down 50% against the hour before?",
		"ask/services: What is going on with frontend in the last hour?",
		"ask/services: Which services had the most errors in the last hour?",
		"ask/services: Which frontend routes are slowest right now?",
	}
	got := Suggest(in)
	if !reflect.DeepEqual(texts(got), want) {
		t.Errorf("Suggest =\n%q", texts(got))
	}
	if got[3].Dashboard == nil || got[3].Dashboard.ID != "d1" || got[0].At != &since || *got[1].At != rollout.At {
		t.Errorf("suggestion details = %+v", got)
	}

	plain := Suggest(SuggestInput{Window: 6 * time.Hour, Now: t0, Moves: []Move{{Service: "a", Measure: MeasureErrors, Direction: DirectionUp}}, Readable: true})
	if want := []string{"investigate/changed: Why did a errors rise in the last 6 hours?", "ask/start: Which services are reporting right now?"}; !reflect.DeepEqual(texts(plain), want) {
		t.Errorf("plain = %q", texts(plain))
	}
	scoped := Suggest(SuggestInput{Window: 15 * time.Minute, Services: []string{"api"}, Dashboards: map[string]DashboardRef{"api": {Title: "API"}}, Limit: 2,
		Moves: []Move{{Service: "api", Measure: MeasureRequests, Direction: DirectionUp, Factor: 2}}})
	if want := []string{"revise/changed: Add a requests per second panel to API", "ask/changed: Why are api requests per second up 2x against the 15 minutes before?"}; !reflect.DeepEqual(texts(scoped), want) {
		t.Errorf("scoped = %q", texts(scoped))
	}
	byService := Suggest(SuggestInput{Window: 2 * time.Hour, Services: []string{"api"}, Dashboards: map[string]DashboardRef{"api": {Title: "API"}}})
	if want := "revise/services: Add a p95 latency panel to API"; texts(byService)[0] != want {
		t.Errorf("byService = %q", texts(byService))
	}
}

func TestSuggestionTextIsDedupedClippedAndSaysItsWindow(t *testing.T) {
	t.Parallel()
	s := suggestions{limit: 3}
	s.add(Suggestion{Text: "Same"})
	s.add(Suggestion{Text: "same"})
	if len(s.list) != 1 {
		t.Errorf("a duplicate was added")
	}
	long := strings.Repeat("\u00e9", 70)
	if got := clip(long); got != strings.Repeat("\u00e9", 60)+"..." {
		t.Errorf("clip = %q", got)
	}
	windows := map[time.Duration][2]string{
		time.Hour:        {"the last hour", "hour before"},
		3 * time.Hour:    {"the last 3 hours", "3 hours before"},
		90 * time.Minute: {"the last 90 minutes", "90 minutes before"},
	}
	for d, want := range windows {
		if windowText(d) != want[0] || previousText(d) != want[1] {
			t.Errorf("%v: %q %q", d, windowText(d), previousText(d))
		}
	}
	if got := windowText(time.Minute); got != "the last minute" {
		t.Errorf("one minute: %q", got)
	}
	if got := clock(t0.Add(-time.Hour), t0, time.UTC); got != "11:00" {
		t.Errorf("clock today = %q", got)
	}
	if got := clock(t0.AddDate(-1, 0, 0), t0, time.UTC); got != "1 Mar 12:00" {
		t.Errorf("clock last year = %q", got)
	}
}
