package lifecycle_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/lifecycle"
)

type state string

type action string

func door() lifecycle.Machine[state, action] {
	return lifecycle.Machine[state, action]{
		Name:     "door",
		States:   []state{"shut", "open", "gone"},
		Terminal: []state{"gone"},
		Meaning:  map[state]string{"shut": "Closed.", "open": "Open.", "gone": "Removed."},
		Arrive:   map[state]string{"shut": "door.shut", "gone": "door.gone"},
		Moves: []lifecycle.Move[state, action]{
			{Action: "build", To: []state{"shut"}, Who: []lifecycle.Who{lifecycle.Requester}},
			{Action: "open", From: []state{"shut"}, To: []state{"open"}, Event: "door.opened", Who: []lifecycle.Who{lifecycle.Editor, lifecycle.Admin}},
			{Action: "close", From: []state{"open"}, To: []state{"shut", "gone"}, Who: []lifecycle.Who{lifecycle.Editor}},
			{Action: "knock", From: []state{"shut", "open"}, Event: "door.knocked", Who: []lifecycle.Who{lifecycle.Commenter}},
			{Action: "remove", From: []state{"open"}, To: []state{"gone"}, Who: []lifecycle.Who{lifecycle.System, lifecycle.Admin}},
			{Action: "remove", From: []state{"shut", "open"}, To: []state{"gone"}, Who: []lifecycle.Who{lifecycle.System}},
		},
	}
}

func everyone(lifecycle.Who) bool { return true }

func TestWhoNamesEveryRole(t *testing.T) {
	t.Parallel()
	want := map[lifecycle.Who]string{
		lifecycle.Requester:      "requester",
		lifecycle.Starter:        "anyone who may start one",
		lifecycle.Commenter:      "commenter",
		lifecycle.Editor:         "editor",
		lifecycle.Admin:          "admin",
		lifecycle.System:         "server",
		lifecycle.InstallManager: "superuser, or an admin on a single-workspace server",
		lifecycle.Superuser:      "superuser",

		lifecycle.RequesterWhoEdits: "requester who is an editor",
		lifecycle.Who(0):            "who(0)",
	}
	for w, name := range want {
		if got := w.String(); got != name {
			t.Errorf("Who(%d) = %q, want %q", int(w), got, name)
		}
	}
}

func TestFindReturnsTheFirstMoveForTheActionFromTheState(t *testing.T) {
	t.Parallel()
	m := door()
	mv, ok := m.Find("open", "remove")
	if !ok || !reflect.DeepEqual(mv, m.Moves[4]) {
		t.Errorf("Find(open, remove) = %+v, %v", mv, ok)
	}
	if mv, ok := m.Find("gone", "open"); ok || !reflect.DeepEqual(mv, lifecycle.Move[state, action]{}) {
		t.Errorf("Find(gone, open) = %+v, %v", mv, ok)
	}
}

func TestAllowedListsEachActionOnceAndNeverServerOnlyMoves(t *testing.T) {
	t.Parallel()
	m := door()
	cases := []struct {
		from state
		can  func(lifecycle.Who) bool
		want []action
	}{
		{"shut", everyone, []action{"open", "knock"}},
		{"open", everyone, []action{"close", "knock", "remove"}},
		{"open", func(w lifecycle.Who) bool { return w == lifecycle.Commenter }, []action{"knock"}},
		{"gone", everyone, []action{}},
	}
	for _, c := range cases {
		if got := m.Allowed(c.from, c.can); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Allowed(%s) = %v, want %v", c.from, got, c.want)
		}
	}
}

func TestFromListsTheUnionOfStatesInMachineOrder(t *testing.T) {
	t.Parallel()
	m := door()
	if got := m.From("remove"); !reflect.DeepEqual(got, []string{"shut", "open"}) {
		t.Errorf("From(remove) = %v", got)
	}
	if got := m.From("build"); !reflect.DeepEqual(got, []string{}) {
		t.Errorf("From(build) = %v", got)
	}
}

func TestFromPanicsOnAnUnknownAction(t *testing.T) {
	t.Parallel()
	defer func() {
		if r := recover(); r != `lifecycle: machine "door" has no move "fly"` {
			t.Errorf("recovered %v", r)
		}
	}()
	door().From("fly")
}

func TestEventForPrefersTheMoveEventThenTheArrival(t *testing.T) {
	t.Parallel()
	m := door()
	cases := []struct {
		a    action
		to   state
		want string
	}{
		{"knock", "open", "door.knocked"},
		{"open", "open", "door.opened"},
		{"close", "shut", "door.shut"},
		{"close", "gone", "door.gone"},
		{"fly", "open", ""},
	}
	for _, c := range cases {
		if got := m.EventFor(c.a, c.to); got != c.want {
			t.Errorf("EventFor(%s, %s) = %q, want %q", c.a, c.to, got, c.want)
		}
	}
}

func TestOfferedListsActionsSomeoneTakesFromAState(t *testing.T) {
	t.Parallel()
	if got := door().Offered(); !reflect.DeepEqual(got, []action{"open", "close", "knock", "remove"}) {
		t.Errorf("Offered() = %v", got)
	}
}

func TestARefusalNamesTheStateAndWhatIsAllowed(t *testing.T) {
	t.Parallel()
	r := door().Refuse("shut", "close", everyone)
	want := &lifecycle.Refusal{Machine: "door", State: "shut", Action: "close", Allowed: []string{"open", "knock"}}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("Refuse = %+v", r)
	}
	if r.Error() != "close is not allowed while the door is shut" {
		t.Errorf("Error() = %q", r.Error())
	}
	if !errors.Is(r, lifecycle.ErrInvalidTransition) || errors.Unwrap(r) != nil {
		t.Errorf("Is/Unwrap wrong for %v", r)
	}
	cause := errors.New("held by another run")
	caused := &lifecycle.Refusal{Cause: cause}
	if caused.Error() != "held by another run" || !errors.Is(caused, cause) || !errors.Is(caused, lifecycle.ErrInvalidTransition) {
		t.Errorf("caused refusal = %v", caused)
	}
}

func TestCheckAcceptsAWellFormedMachine(t *testing.T) {
	t.Parallel()
	if err := door().Check(); err != nil {
		t.Fatal(err)
	}
	m := door()
	m.Moves = append(m.Moves, lifecycle.Move[state, action]{Action: "inspect", From: []state{"gone"}, Event: "door.inspected", Who: []lifecycle.Who{lifecycle.Admin}})
	if err := m.Check(); err != nil {
		t.Errorf("a move that stays in a terminal state: %v", err)
	}
}

func TestCheckReportsEachMalformation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		change func(*lifecycle.Machine[state, action])
		want   string
	}{
		{"duplicate state", func(m *lifecycle.Machine[state, action]) { m.States = append(m.States, "open") }, `door: duplicate state "open"`},
		{"unknown state", func(m *lifecycle.Machine[state, action]) { m.Moves[1].To = []state{"ajar"} }, `door: move "open" names unknown state "ajar"`},
		{"unreachable", func(m *lifecycle.Machine[state, action]) { m.Moves[1].To = []state{"shut"} }, `door: state "open" is not reachable`},
		{"reached only from an unreachable state", func(m *lifecycle.Machine[state, action]) { m.Moves[0].To = []state{"gone"} }, `door: state "shut" is not reachable`},
		{"leaves terminal", func(m *lifecycle.Machine[state, action]) {
			m.Moves = append(m.Moves, lifecycle.Move[state, action]{Action: "revive", From: []state{"gone"}, To: []state{"shut"}, Who: []lifecycle.Who{lifecycle.Admin}})
		}, `door: move "revive" leaves a terminal state`},
		{"no event", func(m *lifecycle.Machine[state, action]) { delete(m.Arrive, "gone") }, `door: move "close" to "gone" has no event`},
		{"nobody", func(m *lifecycle.Machine[state, action]) { m.Moves[3].Who = nil }, `door: move "knock" has nobody who may take it`},
		{"no meaning", func(m *lifecycle.Machine[state, action]) { m.Meaning["gone"] = " " }, `door: state "gone" has no meaning`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := door()
			c.change(&m)
			if err := m.Check(); err == nil || err.Error() != c.want {
				t.Errorf("Check() = %v, want %s", err, c.want)
			}
		})
	}
}

func TestDerivedStatesListTheirNames(t *testing.T) {
	t.Parallel()
	d := lifecycle.Derived{Name: "bell", States: []lifecycle.DerivedState{{Name: "ringing", When: "Someone pressed it."}, {Name: "quiet", When: "Nobody did."}}}
	if !reflect.DeepEqual(d.Names(), []string{"ringing", "quiet"}) || !d.Has("quiet") || d.Has("loud") {
		t.Errorf("Names() = %v", d.Names())
	}
}

func TestRenderWritesEachMachineAndDerivedState(t *testing.T) {
	t.Parallel()
	bell := lifecycle.Derived{Name: "bell", States: []lifecycle.DerivedState{{Name: "ringing", When: "Someone pressed it."}, {Name: "quiet", When: "Nobody did."}}}
	lamp := lifecycle.Doc{Title: "Lamp", Intro: "A lamp.", States: []lifecycle.StateDoc{{Name: "on", Meaning: "Lit."}}}
	header := lifecycle.Render()
	if header[:19] != "---\ntitle: States\nd" {
		t.Fatalf("header = %q", header)
	}
	got := lifecycle.Render(door().Doc("Door", "A door."), bell.Doc("Bell", "A bell."), lamp)
	want := header + "\n## Door\n\nA door.\n\n" +
		"| State | Meaning | Actions |\n| --- | --- | --- |\n" +
		"| `shut` | Closed. | `open`, `knock` |\n" +
		"| `open` | Open. | `close`, `knock`, `remove` |\n" +
		"| `gone` | Removed. Final. | - |\n" +
		"\n| Action | From | To | Event | By |\n| --- | --- | --- | --- | --- |\n" +
		"| `build` | - | `shut` | `door.shut` | requester |\n" +
		"| `open` | `shut` | `open` | `door.opened` | editor, admin |\n" +
		"| `close` | `open` | `shut`, `gone` | `door.shut` or `door.gone` | editor |\n" +
		"| `knock` | `shut`, `open` | - | `door.knocked` | commenter |\n" +
		"| `remove` | `open` | `gone` | `door.gone` | server, admin |\n" +
		"| `remove` | `shut`, `open` | `gone` | `door.gone` | server |\n" +
		"\n## Bell\n\nA bell.\nThis state is computed from stored fields on every read; nothing stores it.\n\n" +
		"| State | When |\n| --- | --- |\n| `ringing` | Someone pressed it. |\n| `quiet` | Nobody did. |\n" +
		"\n## Lamp\n\nA lamp.\n\n| State | Meaning | Actions |\n| --- | --- | --- |\n| `on` | Lit. | - |\n"
	if got != want {
		t.Errorf("Render =\n%s\nwant\n%s", got, want)
	}
}

func TestAbortRefusalAnswers409WithStateAndAllowedActions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		r    *lifecycle.Refusal
		want map[string]any
	}{
		{"default code and empty list", &lifecycle.Refusal{Machine: "door", State: "gone", Action: "open"}, map[string]any{
			"error": "open is not allowed while the door is gone", "code": "invalid_transition", "state": "gone", "allowed_actions": []any{},
		}},
		{"own code and reason", &lifecycle.Refusal{State: "open", Allowed: []string{"close"}, Code: "held", Reason: "lease", Cause: errors.New("held elsewhere")}, map[string]any{
			"error": "held elsewhere", "code": "held", "state": "open", "allowed_actions": []any{"close"}, "reason": "lease",
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(w)
			lifecycle.AbortRefusal(ctx, c.r)
			var got map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if w.Code != http.StatusConflict || !ctx.IsAborted() || !reflect.DeepEqual(got, c.want) {
				t.Errorf("status %d aborted %v body %v", w.Code, ctx.IsAborted(), got)
			}
		})
	}
}
